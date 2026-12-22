import { expect, test, type BrowserContext, type Locator, type Page } from "@playwright/test";
import { Writer, writerKey } from "./writer";

/** The native hostname, where the writer uploads chunks with a service account's key. */
const NATIVE = "http://127.0.0.1:8788";

/** The stand-in identity provider (e2e/provider.ts). */
const PROVIDER = "http://127.0.0.1:8790";

/** Signs `page` in, and opens another Session on the Volume from a second page. */
async function start(context: BrowserContext, page: Page): Promise<Writer> {
  await fetch(`${PROVIDER}/as?email=${encodeURIComponent("alice@example.com")}`);
  await page.goto("/login?next=/");
  await expect(page.getByRole("heading", { name: "Your Volumes" })).toBeVisible();
  const other = await context.newPage();
  await other.goto("/");
  return Writer.open(other, "dev", NATIVE, await writerKey(NATIVE));
}

const link = (page: Page, name: string): Locator => page.getByRole("link", { name, exact: true });
const select = (page: Page, name: string): Promise<void> => page.getByRole("checkbox", { name: `Select ${name}`, exact: true }).check();
const toolbar = (page: Page, name: string): Locator => page.getByRole("toolbar").getByRole("button", { name });

test("creates, renames, moves and deletes", async ({ context, page }) => {
  const writer = await start(context, page);
  await writer.mkdir(["Work"]);
  await writer.writeFile(["Work", "draft.txt"], "draft");
  await writer.writeFile(["Work", "old.txt"], "old");
  await page.goto("/v/dev/Work/");
  await expect(link(page, "draft.txt")).toBeVisible();
  const dialog = page.getByRole("dialog");

  // A new folder, after a name that's taken and one Windows can't use.
  await toolbar(page, "New folder").click();
  await dialog.getByLabel("Name").fill("DRAFT.txt");
  await dialog.getByRole("button", { name: "Create" }).click();
  await expect(dialog.getByRole("alert")).toHaveText('"DRAFT.txt" already exists here.');
  await dialog.getByLabel("Name").fill("a:b");
  await dialog.getByRole("button", { name: "Create" }).click();
  await expect(dialog.getByRole("alert")).toContainText("a name can't contain");
  await dialog.getByLabel("Name").fill("Done");
  await page.keyboard.press("Enter");
  await expect(dialog).toHaveCount(0);
  await expect(link(page, "Done")).toBeVisible();

  // A rename starts with the name selected, up to its extension.
  await select(page, "draft.txt");
  await toolbar(page, "Rename").click();
  await expect(dialog.getByLabel("Name")).toHaveValue("draft.txt");
  await expect(dialog.getByLabel("Name")).toBeFocused();
  await page.keyboard.type("final");
  await page.keyboard.press("Enter");
  await expect(dialog).toHaveCount(0);
  await expect(link(page, "final.txt")).toBeVisible();
  await expect(link(page, "draft.txt")).toHaveCount(0);

  // It's still selected, and moves into the new folder.
  await toolbar(page, "Move").click();
  await expect(dialog.getByRole("button", { name: "Move here" })).toBeDisabled();
  await dialog.getByRole("button", { name: "Done" }).click();
  await expect(dialog.getByText("No folders in here.")).toBeVisible();
  await dialog.getByRole("button", { name: "Move here" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(link(page, "final.txt")).toHaveCount(0);

  // A folder isn't offered as somewhere to move itself.
  await select(page, "Done");
  await toolbar(page, "Move").click();
  await expect(dialog.getByText("No folders in here.")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);

  // Both items go, with what the folder holds, once confirmed.
  await select(page, "old.txt");
  await expect(page.getByText("2 selected")).toBeVisible();
  await toolbar(page, "Delete").click();
  await expect(dialog).toContainText("Delete 2 items?");
  await expect(dialog).toContainText("This also deletes 1 item inside.");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(page.locator("tbody tr")).toHaveCount(2);
  await toolbar(page, "Delete").click();
  await dialog.getByRole("button", { name: "Delete" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.locator("tbody tr")).toHaveText(["This folder is empty."]);
  await page.reload();
  await expect(page.locator("tbody tr")).toHaveText(["This folder is empty."]);
});

/** Replies to the page's Session, held back between {@link hold} and {@link release}, as on a slow connection. */
async function slowReplies(page: Page): Promise<{ readonly hold: () => void; readonly release: () => Promise<void> }> {
  let held = false;
  const late: (() => void)[] = [];
  await page.routeWebSocket(/\/session$/, (ws) => {
    ws.connectToServer().onMessage((message) => {
      if (held) {
        late.push(() => {
          ws.send(message);
        });
      } else {
        ws.send(message);
      }
    });
  });
  return {
    hold: () => {
      held = true;
    },
    /** Waits for a reply to have been held back, and lets it through. */
    release: async () => {
      await expect.poll(() => late.length).toBeGreaterThan(0);
      held = false;
      for (const send of late.splice(0)) {
        send();
      }
    },
  };
}

test("a dialog gives focus back when it closes, and one closed early leaves the next alone", async ({ context, page }) => {
  const replies = await slowReplies(page);
  const writer = await start(context, page);
  await writer.mkdir(["Slow"]);
  await page.goto("/v/dev/Slow/");
  const dialog = page.getByRole("dialog");
  const newFolder = toolbar(page, "New folder");
  for (const close of ["Cancel", "Escape"]) {
    await newFolder.click();
    await expect(dialog.getByLabel("Name")).toBeFocused();
    await (close === "Cancel" ? dialog.getByRole("button", { name: "Cancel" }).click() : page.keyboard.press("Escape"));
    await expect(dialog).toHaveCount(0);
    await expect(newFolder).toBeFocused();
  }

  replies.hold();
  await newFolder.click();
  await dialog.getByLabel("Name").fill("First");
  await page.keyboard.press("Enter");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await newFolder.click();
  await dialog.getByLabel("Name").fill("Second");
  await replies.release();
  await expect(page.locator("tbody")).toContainText("First");
  await expect(dialog.getByLabel("Name")).toHaveValue("Second");
});

test("a stopped move starts no more items, even before the page next paints", async ({ context, page }) => {
  const replies = await slowReplies(page);
  const writer = await start(context, page);
  await writer.mkdir(["Stopped"]);
  await writer.mkdir(["Stopped", "Target"]);
  await writer.writeFile(["Stopped", "a.txt"], "a");
  await writer.writeFile(["Stopped", "b.txt"], "b");
  // Refused, so nothing in the listing changes between the two.
  await writer.hold(["Stopped", "a.txt"]);
  await page.goto("/v/dev/Stopped/");
  await select(page, "a.txt");
  await select(page, "b.txt");
  await toolbar(page, "Move").click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "Target" }).click();
  await expect(dialog.getByText("No folders in here.")).toBeVisible();
  replies.hold();
  await dialog.getByRole("button", { name: "Move here" }).click();
  // From here nothing in the page that waits for a frame or a timer runs,
  // as Preact's passive effects and their cleanups do, so that what stops
  // the move is what happens as the dialog closes.
  await dialog.getByRole("button", { name: "Stop", exact: true }).evaluate((stop: HTMLElement) => {
    window.requestAnimationFrame = () => 0;
    Reflect.set(window, "setTimeout", () => 0);
    stop.click();
  });
  await replies.release();
  // Another Session's changes take as long as moving b.txt would have.
  for (const name of ["One", "Two", "Three"]) {
    await writer.mkdir(["Stopped", name]);
    await expect(link(page, name)).toBeVisible();
  }
  await expect(link(page, "b.txt")).toBeVisible();
});

test("says a folder being deleted holds hidden items, though listings leave them out", async ({ context, page }) => {
  const writer = await start(context, page);
  await writer.mkdir(["Bare"]);
  await writer.mkdir(["Bare", "Empty-looking"]);
  await writer.mkdir(["Bare", "Empty-looking", ".git"]);
  await page.goto("/v/dev/Bare/");
  await select(page, "Empty-looking");
  await toolbar(page, "Delete").click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("This also deletes 1 item inside, all hidden.");
  await dialog.getByRole("button", { name: "Delete" }).click();
  await expect(page.locator("tbody tr")).toHaveText(["This folder is empty."]);
});

test("shows Locked for a file another Session has open, and changes the rest", async ({ context, page }) => {
  const writer = await start(context, page);
  await writer.mkdir(["Busy"]);
  await writer.mkdir(["Busy", "Sub"]);
  await writer.mkdir(["Busy", "Target"]);
  await writer.writeFile(["Busy", "open.txt"], "open");
  await writer.writeFile(["Busy", "free.txt"], "free");
  await writer.writeFile(["Busy", "Sub", "inner.txt"], "inner");
  const handles = [await writer.hold(["Busy", "open.txt"]), await writer.hold(["Busy", "Sub", "inner.txt"])];
  await page.goto("/v/dev/Busy/");
  const dialog = page.getByRole("dialog");

  await select(page, "open.txt");
  await toolbar(page, "Rename").click();
  await expect(dialog.getByLabel("Name")).toBeFocused();
  await page.keyboard.type("closed");
  await page.keyboard.press("Enter");
  await expect(dialog.getByRole("alert")).toHaveText('Locked: "open.txt" can\'t be renamed, as it\'s open elsewhere.');
  await dialog.getByRole("button", { name: "Cancel" }).click();

  await select(page, "Sub");
  await toolbar(page, "Move").click();
  await dialog.getByRole("button", { name: "Target" }).click();
  await dialog.getByRole("button", { name: "Move here" }).click();
  await expect(dialog).toContainText("2 items not moved");
  await expect(dialog).toContainText('Locked: "Sub" can\'t be moved, as something in it is open elsewhere.');
  await dialog.getByRole("button", { name: "Close" }).click();

  await page.getByRole("checkbox", { name: "Select all" }).check();
  await toolbar(page, "Delete").click();
  await dialog.getByRole("button", { name: "Delete" }).click();
  await expect(dialog).toContainText("2 items not deleted");
  await expect(dialog).toContainText('Locked: "open.txt" can\'t be deleted, as it\'s open elsewhere.');
  await expect(dialog).toContainText('Locked: "inner.txt" can\'t be deleted, as it\'s open elsewhere.');
  await dialog.getByRole("button", { name: "Close" }).click();
  await expect(page.locator("tbody tr")).toHaveCount(2);

  // Closed there, or open there sharing delete, they can go. The one still
  // open is Delete pending, which shows as gone.
  for (const handle of handles) {
    await writer.release(handle);
  }
  const shared = await writer.hold(["Busy", "open.txt"], true);
  await toolbar(page, "Delete").click();
  await dialog.getByRole("button", { name: "Delete" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.locator("tbody tr")).toHaveText(["This folder is empty."]);
  await writer.release(shared);
});

test("a phone can select and change items", async ({ context, page }) => {
  const writer = await start(context, page);
  await writer.mkdir(["Pocket"]);
  await writer.writeFile(["Pocket", "a fairly long name for a small screen.txt"], "x");
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/v/dev/Pocket/");
  await select(page, "a fairly long name for a small screen.txt");
  await toolbar(page, "Move").click();
  await expect(page.getByRole("dialog").getByRole("button", { name: "Move here" })).toBeInViewport();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});
