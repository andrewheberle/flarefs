import { expect, test, type BrowserContext, type Locator, type Page } from "@playwright/test";
import { announcements } from "./announced";
import { dropAt, droppable, slowReplies, stayDown, troubleReading, unanswered } from "./connection";
import { expectHeadingFocused, pressOn, tabTo } from "./keyboard";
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
  await expect(dialog.getByRole("alert")).toHaveText('"a:b" can\'t be created, as a name can\'t contain control characters or any of < > : " / \\ | ? *.');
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
    // Removed, not only closed, which is when the app can open another. By its
    // element, as a closed dialog has no role.
    await expect(page.locator("dialog")).toHaveCount(0);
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

/** Checks that nothing in `dialog` is wider than it, and that its buttons can be reached. */
async function expectDialogFits(dialog: Locator): Promise<void> {
  // What scrolls by itself is the dialog, and the Move dialog's list of folders.
  const wider = await dialog.evaluate((d) => [d, ...d.querySelectorAll(".folders")].filter((e) => e.scrollWidth > e.clientWidth).map((e) => e.tagName));
  expect(wider).toEqual([]);
  for (const button of await dialog.locator(".choices button").all()) {
    await button.scrollIntoViewIfNeeded();
    await expect(button).toBeInViewport({ ratio: 1 });
  }
}

test("a long name with no spaces wraps in the Move dialog, on a phone", async ({ context, page }) => {
  const writer = await start(context, page);
  const long = "m".repeat(200);
  const top = await writer.mkdir(["Wraps"]);
  const { id } = await writer.mkdir(["Wraps", long]);
  await writer.mkdir(["Wraps", long, "Inner"]);
  await writer.writeFile(["Wraps", "a.txt"], "a");
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/v/dev/Wraps/");
  await select(page, "a.txt");
  await toolbar(page, "Move").click();
  const dialog = page.getByRole("dialog");
  const crumbs = dialog.getByRole("navigation", { name: "Move to" });
  // In the list, then as the folder shown, then as one above it.
  const offered = dialog.getByRole("list", { name: "Folders here" }).getByRole("button", { name: long });
  await expect(offered).toBeVisible();
  await expectDialogFits(dialog);
  await offered.click();
  const inner = dialog.getByRole("button", { name: "Inner" });
  await expect(inner).toBeVisible();
  await expect(crumbs.locator("[aria-current]")).toHaveText(long);
  await expectDialogFits(dialog);
  await inner.click();
  await expect(dialog.getByText("No folders in here.")).toBeVisible();
  await expect(crumbs.getByRole("button", { name: long })).toBeVisible();
  await expectDialogFits(dialog);
  // Gone again, as another test tabs past every folder at the top of the Volume.
  await writer.rmdir(id, "Inner");
  await writer.rmdir(top.id, long);
  await writer.unlink(top.id, "a.txt");
  await writer.rmdir(top.parent, "Wraps");
});

test("a long name with no spaces wraps in the messages of a refused change, on a phone", async ({ context, page }) => {
  const writer = await start(context, page);
  const long = "m".repeat(200);
  const top = await writer.mkdir(["Refusals"]);
  await writer.mkdir(["Refusals", "Target"]);
  await writer.writeFile(["Refusals", long], "x");
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/v/dev/Refusals/");
  const dialog = page.getByRole("dialog");
  const alert = dialog.getByRole("alert");

  await toolbar(page, "New folder").click();
  await dialog.getByLabel("Name").fill(long);
  await dialog.getByRole("button", { name: "Create" }).click();
  await expect(alert).toHaveText(`"${long}" already exists here.`);
  await expectDialogFits(dialog);
  await dialog.getByRole("button", { name: "Cancel" }).click();

  const handle = await writer.hold(["Refusals", long]);
  await select(page, long);
  await toolbar(page, "Rename").click();
  await dialog.getByLabel("Name").fill("short");
  await dialog.getByRole("button", { name: "Rename" }).click();
  await expect(alert).toHaveText(`Locked: "${long}" can't be renamed, as it's open elsewhere.`);
  await expectDialogFits(dialog);
  await dialog.getByRole("button", { name: "Cancel" }).click();

  await toolbar(page, "Move").click();
  await dialog.getByRole("button", { name: "Target" }).click();
  await dialog.getByRole("button", { name: "Move here" }).click();
  await expect(dialog).toContainText(`Locked: "${long}" can't be moved, as it's open elsewhere.`);
  await expectDialogFits(dialog);
  await dialog.getByRole("button", { name: "Close" }).click();

  await toolbar(page, "Delete").click();
  await expectDialogFits(dialog);
  await dialog.getByRole("button", { name: "Delete" }).click();
  await expect(dialog).toContainText(`Locked: "${long}" can't be deleted, as it's open elsewhere.`);
  await expectDialogFits(dialog);
  await writer.release(handle);
  // Gone again, as another test tabs past every folder at the top of the Volume.
  await writer.unlink(top.id, long);
  await writer.rmdir(top.id, "Target");
  await writer.rmdir(top.parent, "Refusals");
});

test("a dialog's buttons keep their words whole in a narrow window, such as a phone's zoomed in", async ({ context, page }) => {
  const writer = await start(context, page);
  await writer.writeFile(["narrow.txt"], "x");
  await page.setViewportSize({ width: 195, height: 422 });
  await page.goto("/v/dev/");
  await select(page, "narrow.txt");
  await toolbar(page, "Move").click();
  const cancel = page.getByRole("dialog").getByRole("button", { name: "Cancel" });
  await expect(cancel).toBeVisible();
  const lines = await cancel.evaluate((button) => {
    const text = document.createRange();
    text.selectNodeContents(button);
    return text.getClientRects().length;
  });
  expect(lines).toBe(1);
});

/** Matches the notice in the page or in a dialog that the connection is down. */
const DOWN = "The connection dropped. Reconnecting…";

test("a dropped connection keeps the selection, and the name typed in an open dialog", async ({ context, page }) => {
  const drop = await droppable(page);
  const writer = await start(context, page);
  await writer.mkdir(["Kept"]);
  await writer.writeFile(["Kept", "draft.txt"], "draft");
  await page.goto("/v/dev/Kept/");
  await select(page, "draft.txt");
  await toolbar(page, "Rename").click();
  const dialog = page.getByRole("dialog");
  const name = dialog.getByLabel("Name");
  await name.fill("final.txt");
  const reconnect = await stayDown(page);
  await drop();
  await expect(dialog.getByText(DOWN)).toBeVisible();
  await expect(dialog.getByRole("button", { name: "Rename" })).toBeDisabled();
  await expect(name).toBeFocused();
  // Neither Enter nor the button starts it, now or later.
  await page.keyboard.press("Enter");
  await dialog.getByRole("button", { name: "Rename" }).click({ force: true });
  await name.focus();
  await page.keyboard.press("End");
  await page.keyboard.type("!");
  await reconnect();
  await expect(dialog.getByText(DOWN)).toHaveCount(0);
  await expect(name).toHaveValue("final.txt!");
  await expect(name).toBeFocused();
  await expect(dialog.getByRole("alert")).toHaveCount(0);
  expect((await writer.list(["Kept"])).map((e) => e.name)).toEqual(["draft.txt"]);
  await page.keyboard.press("Backspace");
  await page.keyboard.press("Enter");
  await expect(dialog).toHaveCount(0);
  await expect(link(page, "final.txt")).toBeVisible();
  await expect(page.getByRole("checkbox", { name: "Select final.txt" })).toBeChecked();
});

test("a dropped connection keeps the focus on a dialog's main button, and where a move had got to", async ({ context, page }) => {
  const drop = await droppable(page);
  const writer = await start(context, page);
  await writer.mkdir(["Halfway"]);
  await writer.mkdir(["Halfway", "Target"]);
  await writer.writeFile(["Halfway", "a.txt"], "a");
  await page.goto("/v/dev/Halfway/");
  await select(page, "a.txt");
  await toolbar(page, "Move").click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "Target" }).click();
  await expect(dialog.getByText("No folders in here.")).toBeVisible();
  const move = dialog.getByRole("button", { name: "Move here" });
  await move.focus();
  const reconnect = await stayDown(page);
  await drop();
  await expect(move).toBeDisabled();
  await page.keyboard.press("Enter");
  await expect(move).toBeFocused();
  await reconnect();
  await expect(move).toBeEnabled();
  await expect(move).toBeFocused();
  expect((await writer.list(["Halfway"])).map((e) => e.name).sort()).toEqual(["Target", "a.txt"]);
  await page.keyboard.press("Enter");
  await expect(dialog).toHaveCount(0);
  expect((await writer.list(["Halfway", "Target"])).map((e) => e.name)).toEqual(["a.txt"]);
});

test("an open dialog says the connection dropped, and is back, once each", async ({ context, page }) => {
  const announced = await announcements(page);
  const drop = await droppable(page);
  const writer = await start(context, page);
  await writer.mkdir(["Told"]);
  await page.goto("/v/dev/Told/");
  await toolbar(page, "New folder").click();
  const dialog = page.getByRole("dialog");
  const status = dialog.getByRole("status");
  await expect(status).toHaveText("");
  const reconnect = await stayDown(page);
  await drop();
  await expect(status).toHaveText(DOWN);
  await reconnect();
  await expect(status).toHaveText("Connected.");
  expect(await announced()).toEqual([DOWN, "Connected."]);
});

test("no change can be started while the connection is down", async ({ context, page }) => {
  const drop = await droppable(page);
  const writer = await start(context, page);
  await writer.mkdir(["Still"]);
  await writer.mkdir(["Still", "Inner"]);
  await writer.writeFile(["Still", "a.txt"], "a");
  await page.goto("/v/dev/Still/");
  await expect(link(page, "a.txt")).toBeVisible();
  const reconnect = await stayDown(page);
  await drop();
  await expect(page.getByText(DOWN)).toBeVisible();
  const dialog = page.getByRole("dialog");
  let choosing = false;
  page.on("filechooser", () => {
    choosing = true;
  });
  const refused = async (...names: string[]): Promise<void> => {
    for (const name of names) {
      const button = toolbar(page, name);
      await expect(button, name).toBeDisabled();
      await button.click({ force: true });
      await button.focus();
      await page.keyboard.press("Enter");
      await page.keyboard.press("Space");
      await expect(dialog, name).toHaveCount(0);
    }
  };
  await refused("New folder", "Upload");
  await select(page, "a.txt");
  await refused("Rename", "Move", "Delete");
  for (const onto of [page.locator("thead"), link(page, "Inner")]) {
    const files = await page.evaluateHandle(() => {
      const data = new DataTransfer();
      data.items.add(new File(["x"], "dropped.txt"));
      return data;
    });
    await onto.dispatchEvent("dragover", { dataTransfer: files });
    await onto.dispatchEvent("drop", { dataTransfer: files });
  }
  await reconnect();
  await expect(toolbar(page, "Rename")).toBeEnabled();
  await expect(page.getByRole("region", { name: "Uploads" })).toHaveCount(0);
  await expect(dialog).toHaveCount(0);
  expect(choosing).toBe(false);
  expect((await writer.list(["Still"])).map((e) => e.name).sort()).toEqual(["Inner", "a.txt"]);
  expect(await writer.list(["Still", "Inner"])).toEqual([]);
});

test("a deletion cut off as it checks what's inside checks again, and one cut off as it deletes says so", async ({ context, page }) => {
  const replies = await slowReplies(page);
  const writer = await start(context, page);
  await writer.mkdir(["Going"]);
  await writer.mkdir(["Going", "Full"]);
  await writer.mkdir(["Going", "Full", "Inside"]);
  await page.goto("/v/dev/Going/");
  await select(page, "Full");
  replies.hold();
  await toolbar(page, "Delete").click();
  const dialog = page.getByRole("dialog");
  await replies.drop();
  await expect(dialog).toContainText("Checking what's inside…");
  await expect(dialog).toContainText("This also deletes 1 item inside.");
  const confirm = dialog.getByRole("button", { name: "Delete" });
  await expect(confirm).toBeEnabled();
  replies.hold();
  await confirm.click();
  await replies.drop();
  await expect(dialog).toContainText("may not have been deleted");
  await expect(dialog.getByRole("alert")).toContainText('"Inside" may not have been deleted, as the connection dropped.');
  await expect(page.getByText(DOWN)).toHaveCount(0);
  await expect(dialog.getByRole("alert")).toBeVisible();
  // The Volume had only been asked to open the folder inside.
  expect((await writer.list(["Going", "Full"])).map((e) => e.name)).toEqual(["Inside"]);
});

test("a rename that gets no answer for 30 seconds may not have been made, and can be tried again", async ({ context, page }) => {
  const trouble = await unanswered(page, (call) => call.case === "rename");
  const writer = await start(context, page);
  await writer.mkdir(["Hushed"]);
  await writer.writeFile(["Hushed", "a.txt"], "a");
  await page.goto("/v/dev/Hushed/");
  await select(page, "a.txt");
  await toolbar(page, "Rename").click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Name").fill("b.txt");
  const rename = dialog.getByRole("button", { name: "Rename" });
  await rename.click();
  await trouble.waitOut(1);
  await expect(dialog.getByRole("alert")).toHaveText('"a.txt" may not have been renamed, as the connection dropped.');
  trouble.answer();
  await expect(rename).toBeEnabled();
  await rename.click();
  await expect(dialog).toHaveCount(0);
  await expect(link(page, "b.txt")).toBeVisible();
  expect((await writer.list(["Hushed"])).map((e) => e.name)).toEqual(["b.txt"]);
});

test("a delete's check that's never answered is made on two connections, then says it couldn't check", async ({ context, page }) => {
  let full = 0n;
  const trouble = await unanswered(page, (call) => call.case === "readDir" && call.value.folder === full);
  const writer = await start(context, page);
  await writer.mkdir(["Unchecked"]);
  await writer.mkdir(["Unchecked", "Full"]);
  full = (await writer.list(["Unchecked"]))[0]?.id ?? 0n;
  await page.goto("/v/dev/Unchecked/");
  await select(page, "Full");
  await toolbar(page, "Delete").click();
  const dialog = page.getByRole("dialog");
  await trouble.waitOut(1);
  await expect(dialog).toContainText("Checking what's inside…");
  await trouble.waitOut(2);
  await expect(dialog.getByRole("alert")).toHaveText("Couldn't check what's inside. No answer, checking what to delete.");
  await expect(page.getByText(DOWN)).toHaveCount(0);
  await expect(dialog.getByRole("button", { name: "Delete" })).toBeDisabled();
  await page.clock.fastForward(120_000);
  await page.waitForTimeout(1_500);
  expect(trouble.connections()).toBe(3);
  expect(trouble.left()).toBe(2);
});

test("a folder to move to that's never answered is asked for on two connections, then the dialog says so", async ({ context, page }) => {
  const trouble = await unanswered(page, (call) => call.case === "lookup" && call.value.path.at(-1) === "Mute");
  const writer = await start(context, page);
  await writer.mkdir(["Unmoved"]);
  await writer.mkdir(["Unmoved", "Mute"]);
  await writer.writeFile(["Unmoved", "a.txt"], "a");
  await page.goto("/v/dev/Unmoved/");
  await select(page, "a.txt");
  await toolbar(page, "Move").click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "Mute" }).click();
  await trouble.waitOut(1);
  await trouble.waitOut(2);
  await expect(dialog).toContainText("This folder couldn't be listed. No answer, listing a folder.");
  await expect(page.getByText(DOWN)).toHaveCount(0);
  expect(trouble.connections()).toBe(3);
});

test("Move here waits for the folder to move to to be read again once the connection is back", async ({ context, page }) => {
  const trouble = await troubleReading(page, "Target", "held");
  const writer = await start(context, page);
  await writer.mkdir(["Reread"]);
  await writer.mkdir(["Reread", "Target"]);
  await writer.writeFile(["Reread", "a.txt"], "a");
  await page.goto("/v/dev/Reread/");
  await select(page, "a.txt");
  await toolbar(page, "Move").click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "Target" }).click();
  const move = dialog.getByRole("button", { name: "Move here" });
  await expect(move).toBeEnabled();
  await trouble.drop();
  await expect(page.getByText(DOWN)).not.toHaveCount(0);
  await expect(page.getByText(DOWN)).toHaveCount(0);
  await expect(move).toBeDisabled();
  await trouble.release();
  await expect(move).toBeEnabled();
});

test("an open dialog can't change a folder that couldn't be read again", async ({ context, page }) => {
  const trouble = await troubleReading(page, "Unread", "refused");
  const writer = await start(context, page);
  await writer.mkdir(["Unread"]);
  await page.goto("/v/dev/Unread/");
  await toolbar(page, "New folder").click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Name").fill("Mine");
  await trouble.drop();
  await expect(dialog.getByText("This folder couldn't be listed, so nothing can be changed in it now.")).toBeVisible();
  await expect(dialog.getByText(DOWN)).toHaveCount(0);
  await expect(dialog.getByRole("button", { name: "Create" })).toBeDisabled();
  await page.keyboard.press("Enter");
  await expect(dialog.getByLabel("Name")).toHaveValue("Mine");
  await expect(dialog.getByRole("alert")).toHaveCount(0);
  expect(await writer.list(["Unread"])).toEqual([]);
});

test("files chosen while the connection is down aren't uploaded, now or later, and the page says so", async ({ context, page }) => {
  const drop = await droppable(page);
  const writer = await start(context, page);
  await writer.mkdir(["Late"]);
  await page.goto("/v/dev/Late/");
  const opened = page.waitForEvent("filechooser");
  await toolbar(page, "Upload").click();
  const chooser = await opened;
  const reconnect = await stayDown(page);
  await drop();
  await expect(page.getByText(DOWN)).toBeVisible();
  await chooser.setFiles({ name: "late.txt", mimeType: "text/plain", buffer: Buffer.from("late") });
  await expect(page.getByRole("alert")).toHaveText("Those files weren't uploaded, as the connection dropped. Choose them again once it's back.");
  await reconnect();
  await expect(toolbar(page, "Upload")).toBeEnabled();
  await expect(page.getByRole("region", { name: "Uploads" })).toHaveCount(0);
  expect(await writer.list(["Late"])).toEqual([]);

  // Chosen once it's back, they're taken, though the connection dropped
  // while they were being chosen.
  const openedAgain = page.waitForEvent("filechooser");
  await toolbar(page, "Upload").click();
  const second = await openedAgain;
  await drop();
  await expect(page.getByText(DOWN)).toBeVisible();
  await expect(page.getByText(DOWN)).toHaveCount(0);
  await second.setFiles({ name: "late.txt", mimeType: "text/plain", buffer: Buffer.from("late") });
  await expect(link(page, "late.txt")).toBeVisible();
});

for (const when of ["before", "after"] as const) {
  test(`a rename cut off ${when} the Volume makes it may not have been made, and isn't repeated`, async ({ context, page }) => {
    const reconnect = await dropAt(page, "rename", when);
    const writer = await start(context, page);
    const folder = `Cut off ${when}`;
    await writer.mkdir([folder]);
    await writer.writeFile([folder, "old.txt"], "x");
    await page.goto(`/v/dev/${folder}/`);
    await select(page, "old.txt");
    await toolbar(page, "Rename").click();
    const dialog = page.getByRole("dialog");
    await dialog.getByLabel("Name").fill("new.txt");
    await page.keyboard.press("Enter");
    const alert = dialog.getByRole("alert");
    await expect(alert).toHaveText('"old.txt" may not have been renamed, as the connection dropped.');
    await reconnect();
    await expect(dialog.getByText(DOWN)).toHaveCount(0);
    await expect(alert).toBeVisible();
    await expect(dialog.getByLabel("Name")).toHaveValue("new.txt");
    const now = when === "before" ? "old.txt" : "new.txt";
    expect((await writer.list([folder])).map((e) => e.name)).toEqual([now]);
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await expect(link(page, now)).toBeVisible();
    await expect(page.locator("tbody tr")).toHaveCount(1);
  });
}

/** Renames `from` to `to` in the folder open in `page`, and waits for the dialog to say that the connection dropped, then for it to be back. */
async function cutOffRename(page: Page, reconnect: () => Promise<void>, from: string, to: string): Promise<void> {
  await select(page, from);
  await toolbar(page, "Rename").click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Name").fill(to);
  await page.keyboard.press("Enter");
  await expect(dialog.getByRole("alert")).toHaveText(`"${from}" may not have been renamed, as the connection dropped.`);
  await reconnect();
  await expect(dialog.getByRole("button", { name: "Rename" })).toBeEnabled();
}

for (const { again, kind, when, to, retaken, calls } of [
  { again: "with the same name", kind: "file", when: "after", to: "new.txt", retaken: false, calls: 1 },
  { again: "with another name", kind: "file", when: "after", to: "third.txt", retaken: false, calls: 2 },
  { again: "with the old name", kind: "file", when: "after", to: "old.txt", retaken: false, calls: 2 },
  { again: "with the same name, once a new item has the old one", kind: "file", when: "after", to: "new.txt", retaken: true, calls: 1 },
  { again: "with another name", kind: "folder", when: "after", to: "third.txt", retaken: false, calls: 2 },
  { again: "with the same name", kind: "file", when: "before", to: "new.txt", retaken: false, calls: 2 },
] as const) {
  test(`a ${kind}'s rename cut off ${when} the Volume makes it can be tried again ${again}`, async ({ context, page }) => {
    let sent = 0;
    const reconnect = await dropAt(page, "rename", when, () => sent++);
    const writer = await start(context, page);
    const folder = `Again ${kind} ${when} ${again}`;
    await writer.mkdir([folder]);
    const { id } = await (kind === "file" ? writer.writeFile([folder, "old.txt"], "x") : writer.mkdir([folder, "old.txt"]));
    await page.goto(`/v/dev/${encodeURIComponent(folder)}/`);
    await cutOffRename(page, reconnect, "old.txt", "new.txt");
    if (retaken) {
      await writer.writeFile([folder, "old.txt"], "y");
      await expect(link(page, "old.txt")).toBeVisible();
    }
    const dialog = page.getByRole("dialog");
    await dialog.getByLabel("Name").fill(to);
    await dialog.getByRole("button", { name: "Rename" }).click();
    await expect(dialog).toHaveCount(0);
    await expect(link(page, to)).toBeVisible();
    await expect(page.locator("tbody tr")).toHaveCount(retaken ? 2 : 1);
    expect((await writer.list([folder])).find((e) => e.id === id)?.name).toBe(to);
    expect(sent).toBe(calls);
  });
}

test("a rename tried again after its answer was lost names the item as it is now if it's refused", async ({ context, page }) => {
  const reconnect = await dropAt(page, "rename", "after");
  const writer = await start(context, page);
  await writer.mkdir(["Refused again"]);
  await writer.writeFile(["Refused again", "old.txt"], "x");
  await writer.writeFile(["Refused again", "taken.txt"], "y");
  await page.goto("/v/dev/Refused%20again/");
  await cutOffRename(page, reconnect, "old.txt", "new.txt");
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Name").fill("taken.txt");
  await page.keyboard.press("Enter");
  await expect(dialog.getByRole("alert")).toHaveText('"new.txt" can\'t be renamed, as "taken.txt" already exists there.');
  // What was asked for first is still remembered.
  await dialog.getByLabel("Name").fill("third.txt");
  await page.keyboard.press("Enter");
  await expect(dialog).toHaveCount(0);
  expect((await writer.list(["Refused again"])).map((e) => e.name).sort()).toEqual(["taken.txt", "third.txt"]);
});

test("a rename tried again after its answer was lost still says so if someone else has renamed the item since", async ({ context, page }) => {
  const reconnect = await dropAt(page, "rename", "after");
  const writer = await start(context, page);
  const folder = await writer.mkdir(["Theirs"]);
  await writer.writeFile(["Theirs", "old.txt"], "x");
  await page.goto("/v/dev/Theirs/");
  await cutOffRename(page, reconnect, "old.txt", "new.txt");
  await writer.rename(folder.id, "new.txt", "theirs.txt");
  await expect(link(page, "theirs.txt")).toBeVisible();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "Rename" }).click();
  await expect(dialog.getByRole("alert")).toHaveText(
    '"old.txt" can\'t be renamed, as it\'s no longer there: someone else has moved, renamed or deleted it.',
  );
  expect((await writer.list(["Theirs"])).map((e) => e.name)).toEqual(["theirs.txt"]);
});

test("pressing Rename with the name unchanged leaves someone else's change of its case alone", async ({ context, page }) => {
  const writer = await start(context, page);
  const folder = await writer.mkdir(["Case"]);
  await writer.writeFile(["Case", "old.txt"], "x");
  await page.goto("/v/dev/Case/");
  await select(page, "old.txt");
  await toolbar(page, "Rename").click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByLabel("Name")).toHaveValue("old.txt");
  await writer.rename(folder.id, "old.txt", "OLD.TXT");
  await expect(link(page, "OLD.TXT")).toBeVisible();
  await dialog.getByRole("button", { name: "Rename" }).click();
  await expect(dialog).toHaveCount(0);
  expect((await writer.list(["Case"])).map((e) => e.name)).toEqual(["OLD.TXT"]);
});

/** Signs the browser in as bob, in another tab. */
async function bobSignsIn(context: BrowserContext): Promise<void> {
  await fetch(`${PROVIDER}/as?email=${encodeURIComponent("bob@example.com")}`);
  const other = await context.newPage();
  await other.goto("/login?next=/");
  await expect(other.getByText("bob@example.com")).toBeVisible();
}

for (const [when, expected] of [
  ["before", 2],
  // The check before the first new Session found alice, so the page opens
  // another once the check after it finds bob.
  ["while", 3],
  ["just after", 3],
] as const) {
  test(`someone else who signs in ${when} the page reconnects finds nothing of the first person's`, async ({ context, page }) => {
    let sessions = 0;
    const drop = await droppable(page, () => sessions++);
    const writer = await start(context, page);
    const folder = `Handover ${when}`;
    await writer.mkdir([folder]);
    await writer.writeFile([folder, "a.txt"], "a");
    await page.goto(`/v/dev/${folder}/`);
    await select(page, "a.txt");
    expect(sessions).toBe(1);
    await toolbar(page, "Rename").click();
    const dialog = page.getByRole("dialog");
    await dialog.getByLabel("Name").fill("private.txt");
    if (when === "before") {
      const reconnect = await stayDown(page);
      await drop();
      await expect(dialog.getByText(DOWN)).toBeVisible();
      await bobSignsIn(context);
      await reconnect();
    } else if (when === "just after") {
      // The new Session is alice's, and bob has signed in by the time the
      // page checks again. The check before the next Session is held back.
      let checks = 0;
      let reconnect = (): void => undefined;
      const held = new Promise<void>((resolve) => {
        reconnect = resolve;
      });
      await page.route(/\/api\/volumes$/, async (route) => {
        checks++;
        if (checks === 2) {
          await bobSignsIn(context);
        } else if (checks === 3) {
          await held;
        }
        await route.continue();
      });
      await drop();
      // What was alice's goes at once, before the page is back.
      await expect.poll(() => checks).toBe(3);
      await expect(dialog).toHaveCount(0);
      await expect(link(page, "a.txt")).toHaveCount(0);
      await expect(page.getByText("The connection dropped. Reconnecting…")).toBeVisible();
      expect(sessions).toBe(2);
      reconnect();
    } else {
      // The check before the new Session still finds alice, and bob has
      // signed in by the time the page opens it.
      await page.route(
        /\/api\/volumes$/,
        async (route) => {
          const response = await route.fetch();
          expect(await response.json()).toMatchObject({ email: "alice@example.com" });
          await bobSignsIn(context);
          await route.fulfill({ response });
        },
        { times: 1 },
      );
      await drop();
    }
    await expect(dialog).toHaveCount(0);
    await expect(toolbar(page, "New folder")).toBeEnabled();
    await expect(page.getByRole("checkbox", { name: "Select a.txt" })).not.toBeChecked();
    // What had the focus went with the first person's page.
    await expect(page.locator("h1")).toBeFocused();
    await toolbar(page, "New folder").click();
    await dialog.getByLabel("Name").fill("Bob's");
    await page.keyboard.press("Enter");
    await expect(dialog).toHaveCount(0);
    await expect(link(page, "Bob's")).toBeVisible();
    expect(sessions).toBe(expected);
  });
}

test("someone else who signs in just after the page reconnects, and can't use the Volume, is told so", async ({ context, page }) => {
  let sessions = 0;
  const drop = await droppable(page, () => sessions++);
  const writer = await start(context, page);
  await writer.mkdir(["Not yours"]);
  await writer.writeFile(["Not yours", "a.txt"], "a");
  await page.goto("/v/dev/Not yours/");
  await select(page, "a.txt");
  await toolbar(page, "Rename").click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.route(/\/api\/volumes$/, (route) =>
    sessions === 1 ? route.continue() : route.fulfill({ json: { email: "bob@example.com", volumes: [] } }),
  );
  await drop();
  await expect(page.getByRole("alert")).toHaveText("This Volume doesn't exist, or isn't on the web for you.");
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(link(page, "a.txt")).toHaveCount(0);
  await expect(page.getByText("Reconnecting…")).toHaveCount(0);
  expect(sessions).toBe(2);
});

const box = (page: Page, name: string): Locator => page.getByRole("checkbox", { name: `Select ${name}`, exact: true });

/** Counts the file choosers `page` opens. */
function fileChoosers(page: Page): () => number {
  let opened = 0;
  page.on("filechooser", () => {
    opened++;
  });
  return () => opened;
}

test("stepping through folders in the Move dialog puts the focus on the name of the one shown", async ({ context, page }) => {
  const writer = await start(context, page);
  await writer.mkdir(["Steps"]);
  await writer.mkdir(["Steps", "One"]);
  await writer.mkdir(["Steps", "One", "Two"]);
  await writer.writeFile(["Steps", "a.txt"], "a");
  await page.goto("/v/dev/Steps/");
  await pressOn(page, box(page, "a.txt"), "Space");
  await pressOn(page, toolbar(page, "Move"), "Enter", "Shift+Tab");
  const dialog = page.getByRole("dialog");
  const crumbs = dialog.getByRole("navigation", { name: "Move to" });
  const shown = crumbs.locator("[aria-current]");
  const step = async (button: Locator, name: string, key: "Tab" | "Shift+Tab" = "Tab"): Promise<void> => {
    await pressOn(page, button, "Enter", key);
    await expect(shown).toHaveText(name);
    await expect(shown).toBeFocused();
  };
  await step(dialog.getByRole("button", { name: "One" }), "One");
  await step(dialog.getByRole("button", { name: "Two" }), "Two");
  await step(crumbs.getByRole("button", { name: "Steps" }), "Steps", "Shift+Tab");
  await step(crumbs.getByRole("button", { name: "FlareFS dev" }), "FlareFS dev", "Shift+Tab");

  // Someone else's change takes the focus only with the folder that had it.
  await step(dialog.getByRole("button", { name: "Steps", exact: true }), "Steps");
  const one = dialog.getByRole("button", { name: "One" });
  await tabTo(page, one);
  const { id } = await writer.mkdir(["Steps", "Before"]);
  await expect(dialog.getByRole("button", { name: "Before" })).toBeVisible();
  await expect(one).toBeFocused();
  const steps = (await writer.list([])).find((e) => e.name === "Steps");
  await writer.move(steps?.id ?? 0n, "One", id);
  await expect(one).toHaveCount(0);
  await expect(shown).toBeFocused();
});

test("after a delete by keyboard, the focus goes to the row that followed, the one before, then the heading", async ({ context, page }) => {
  const choosers = fileChoosers(page);
  const writer = await start(context, page);
  await writer.mkdir(["Remove"]);
  for (const name of ["a", "b", "c", "d", "e"]) {
    await writer.writeFile(["Remove", `${name}.txt`], name);
  }
  await page.goto("/v/dev/Remove/");
  const dialog = page.getByRole("dialog");
  const remove = async (...names: string[]): Promise<void> => {
    for (const name of names) {
      // From wherever the focus is, which can be after the first of them.
      await pressOn(page, box(page, name), "Space");
    }
    await pressOn(page, toolbar(page, "Delete"), "Enter", "Shift+Tab");
    const confirm = dialog.getByRole("button", { name: "Delete" });
    await expect(confirm).toBeEnabled();
    await pressOn(page, confirm);
    await expect(dialog).toHaveCount(0);
    for (const name of names) {
      await expect(link(page, name)).toHaveCount(0);
    }
  };
  await remove("b.txt");
  await expect(box(page, "c.txt")).toBeFocused();
  // Enter straight after does nothing, and nothing is selected.
  await page.keyboard.press("Enter");
  await expect(box(page, "c.txt")).toBeFocused();
  await expect(box(page, "c.txt")).not.toBeChecked();
  // Two, with one left between them: the row after the last.
  await tabTo(page, box(page, "a.txt"), "Shift+Tab");
  await remove("a.txt", "d.txt");
  await expect(box(page, "e.txt")).toBeFocused();
  // The last: the one before.
  await remove("e.txt");
  await expect(box(page, "c.txt")).toBeFocused();
  // The only one: the heading.
  await remove("c.txt");
  await expect(page.locator("tbody tr")).toHaveText(["This folder is empty."]);
  await expectHeadingFocused(page, "Remove");
  await page.keyboard.press("Enter");
  // The file chooser would open by the time another change shows.
  await writer.mkdir(["Remove", "Later"]);
  await expect(link(page, "Later")).toBeVisible();
  expect(choosers()).toBe(0);
});

test("after a move out of the folder, the focus goes to the row that followed", async ({ context, page }) => {
  const writer = await start(context, page);
  await writer.mkdir(["Outbox"]);
  await writer.mkdir(["Outbox", "Target"]);
  await writer.writeFile(["Outbox", "a.txt"], "a");
  await writer.writeFile(["Outbox", "b.txt"], "b");
  await page.goto("/v/dev/Outbox/");
  await pressOn(page, box(page, "a.txt"), "Space");
  await pressOn(page, toolbar(page, "Move"), "Enter", "Shift+Tab");
  const dialog = page.getByRole("dialog");
  await pressOn(page, dialog.getByRole("button", { name: "Target" }));
  const move = dialog.getByRole("button", { name: "Move here" });
  await expect(move).toBeEnabled();
  await pressOn(page, move);
  await expect(dialog).toHaveCount(0);
  await expect(link(page, "a.txt")).toHaveCount(0);
  await expect(box(page, "b.txt")).toBeFocused();
});

test("someone else's change moves the focus only when the row that had it has gone", async ({ context, page }) => {
  const choosers = fileChoosers(page);
  const writer = await start(context, page);
  const folder = await writer.mkdir(["Shared"]);
  for (const name of ["b", "c", "d"]) {
    await writer.writeFile(["Shared", `${name}.txt`], name);
  }
  await page.goto("/v/dev/Shared/");
  await tabTo(page, link(page, "c.txt"));

  // Rows come, go and change places around it, and it's renamed itself.
  await writer.writeFile(["Shared", "a.txt"], "a");
  await expect(link(page, "a.txt")).toBeVisible();
  await expect(link(page, "c.txt")).toBeFocused();
  await writer.unlink(folder.id, "b.txt");
  await expect(link(page, "b.txt")).toHaveCount(0);
  await expect(link(page, "c.txt")).toBeFocused();
  await writer.rename(folder.id, "c.txt", "z.txt");
  await expect(page.locator("tbody tr").last()).toContainText("z.txt");
  await expect(link(page, "z.txt")).toBeFocused();
  await writer.rename(folder.id, "z.txt", "A.txt.first");
  await expect(link(page, "A.txt.first")).toBeFocused();
  await writer.rename(folder.id, "A.txt.first", "c.txt");
  await expect(link(page, "c.txt")).toBeFocused();

  await writer.unlink(folder.id, "c.txt");
  await expect(box(page, "d.txt")).toBeFocused();
  await writer.unlink(folder.id, "d.txt");
  await expect(box(page, "a.txt")).toBeFocused();

  // The selected row's buttons go with it, and aren't replaced under the focus.
  await page.keyboard.press("Space");
  await tabTo(page, toolbar(page, "Delete"), "Shift+Tab");
  await writer.writeFile(["Shared", "b.txt"], "b");
  await expect(link(page, "b.txt")).toBeVisible();
  await expect(toolbar(page, "Delete")).toBeFocused();
  await writer.unlink(folder.id, "a.txt");
  await expect(link(page, "a.txt")).toHaveCount(0);
  await expect(box(page, "b.txt")).toBeFocused();
  await writer.unlink(folder.id, "b.txt");
  await expectHeadingFocused(page, "Shared");

  // The same while a dialog is open, once it's closed.
  await writer.writeFile(["Shared", "a.txt"], "a");
  await writer.writeFile(["Shared", "b.txt"], "b");
  await pressOn(page, box(page, "a.txt"), "Space");
  await pressOn(page, toolbar(page, "Rename"), "Enter", "Shift+Tab");
  const name = page.getByRole("dialog").getByLabel("Name");
  await expect(name).toBeFocused();
  await writer.unlink(folder.id, "a.txt");
  await expect(link(page, "a.txt")).toHaveCount(0);
  await expect(name).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(box(page, "b.txt")).toBeFocused();

  // And when the folder itself goes.
  const root = (await writer.list([])).find((e) => e.name === "Shared");
  await writer.unlink(folder.id, "b.txt");
  await expectHeadingFocused(page, "Shared");
  await tabTo(page, toolbar(page, "Upload"));
  await writer.rename(root?.parent ?? 0n, "Shared", "Unshared");
  await expect(page.getByRole("alert")).toHaveText(/moved or deleted/);
  await expectHeadingFocused(page, "Shared");
  expect(choosers()).toBe(0);
});

test("a row that changes places keeps the focus, in view, in a browser that can't move elements without losing it", async ({ context, page }) => {
  await page.addInitScript(() => {
    Reflect.deleteProperty(Element.prototype, "moveBefore");
  });
  const writer = await start(context, page);
  const folder = await writer.mkdir(["Places"]);
  for (const name of ["a", "b", "c"]) {
    await writer.writeFile(["Places", `${name}.txt`], name);
  }
  // Too small to show the first row and the last at once.
  await page.setViewportSize({ width: 1280, height: 200 });
  await page.goto("/v/dev/Places/");
  expect(await page.evaluate(() => "moveBefore" in Element.prototype)).toBe(false);
  await tabTo(page, link(page, "a.txt"));
  await writer.rename(folder.id, "a.txt", "z.txt");
  await expect(page.locator("tbody tr").last()).toContainText("z.txt");
  await expect(link(page, "z.txt")).toBeFocused();
  await expect(link(page, "z.txt")).toBeInViewport({ ratio: 1 });
  await writer.rename(folder.id, "z.txt", "0.txt");
  await expect(page.locator("tbody tr").first()).toContainText("0.txt");
  await expect(link(page, "0.txt")).toBeFocused();
  await expect(link(page, "0.txt")).toBeInViewport({ ratio: 1 });
});

test("after a delete, the focus goes to the row that follows now, if someone else added it meanwhile", async ({ context, page }) => {
  const writer = await start(context, page);
  await writer.mkdir(["Meanwhile"]);
  await writer.writeFile(["Meanwhile", "a.txt"], "a");
  await page.goto("/v/dev/Meanwhile/");
  const dialog = page.getByRole("dialog");
  // The only row, then one with another after it.
  for (const [gone, added] of [
    ["a.txt", "z.txt"],
    ["z.txt", "b.txt"],
    ["b.txt", "c.txt"],
  ] as const) {
    if (gone === "b.txt") {
      await writer.writeFile(["Meanwhile", "d.txt"], "d");
      await expect(link(page, "d.txt")).toBeVisible();
    }
    await tabTo(page, toolbar(page, "Upload"));
    await pressOn(page, box(page, gone), "Space");
    await pressOn(page, toolbar(page, "Delete"), "Enter", "Shift+Tab");
    const confirm = dialog.getByRole("button", { name: "Delete" });
    await expect(confirm).toBeEnabled();
    await writer.writeFile(["Meanwhile", added], "new");
    await expect(page.locator("tbody")).toContainText(added);
    await pressOn(page, confirm);
    await expect(dialog).toHaveCount(0);
    await expect(box(page, added)).toBeFocused();
  }
});
