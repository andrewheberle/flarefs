import { randomBytes } from "node:crypto";
import { readFile } from "node:fs/promises";
import { expect, test, type BrowserContext, type Locator, type Page, type Route } from "@playwright/test";
import { Code, Want } from "../src/gen/flarefs/v1/flarefs_pb";
import { dropAt, droppable, troubleListing, unanswered } from "./connection";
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

/** Signs the browser in as `email`, in another tab. */
async function signInElsewhere(context: BrowserContext, email: string): Promise<void> {
  await fetch(`${PROVIDER}/as?email=${encodeURIComponent(email)}`);
  const other = await context.newPage();
  await other.goto("/login?next=/");
  await expect(other.getByText(email)).toBeVisible();
}

const link = (page: Page, name: string): Locator => page.getByRole("link", { name, exact: true });
const upload = (page: Page, name: string): Locator => page.getByRole("region", { name: "Uploads" }).getByRole("listitem", { name, exact: true });

/** Chooses files to upload, through the toolbar's button. */
async function choose(page: Page, ...files: { readonly name: string; readonly content: Buffer }[]): Promise<void> {
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("toolbar").getByRole("button", { name: "Upload" }).click();
  await (await chooser).setFiles(files.map(({ name, content }) => ({ name, mimeType: "application/octet-stream", buffer: content })));
}

/** What the page downloads as `name`. */
async function download(page: Page, name: string): Promise<Buffer> {
  const started = page.waitForEvent("download");
  await page.getByRole("link", { name: `Download ${name}` }).click();
  return readFile(await (await started).path());
}

/** Drops files made in the page, by name and text, onto `target`. */
async function dropOn(target: Locator, files: Readonly<Record<string, string>>): Promise<void> {
  const transfer = await target.page().evaluateHandle((files) => {
    const data = new DataTransfer();
    for (const [name, text] of Object.entries(files)) {
      data.items.add(new File([text], name));
    }
    return data;
  }, files);
  await target.dispatchEvent("dragover", { dataTransfer: transfer });
  await target.dispatchEvent("drop", { dataTransfer: transfer });
}

test("uploads files, which another Session sees, and sends nothing the Volume has", async ({ context, page }) => {
  const writer = await start(context, page);
  await writer.mkdir(["Inbox"]);
  await page.goto("/v/dev/Inbox/");
  const puts: string[] = [];
  page.on("request", (request) => {
    if (request.method() === "PUT") {
      puts.push(request.url());
    }
  });
  // Several chunks, so it's put together again in order.
  const content = randomBytes(5 * 1024 * 1024 + 123);
  await choose(page, { name: "big.bin", content }, { name: "empty.txt", content: Buffer.alloc(0) });
  await expect(upload(page, "big.bin")).toContainText("Uploaded");
  await expect(upload(page, "empty.txt")).toContainText("Uploaded");
  const seen = await writer.list(["Inbox"]);
  expect(seen.map((e) => [e.name, Number(e.size)]).sort()).toEqual([
    ["big.bin", content.length],
    ["empty.txt", 0],
  ]);
  expect((await download(page, "big.bin")).equals(content)).toBe(true);

  const sent = puts.length;
  expect(sent).toBeGreaterThan(1);
  await choose(page, { name: "again.bin", content });
  await expect(upload(page, "again.bin")).toContainText("Uploaded");
  expect(puts).toHaveLength(sent);

  await page.getByRole("button", { name: "Clear finished" }).click();
  await expect(page.getByRole("region", { name: "Uploads" })).toHaveCount(0);
});

test("asks whether to replace a file or keep both", async ({ context, page }) => {
  const writer = await start(context, page);
  await writer.mkdir(["Taken"]);
  const old = await writer.writeFile(["Taken", "notes.txt"], "old");
  await page.goto("/v/dev/Taken/");
  await choose(page, { name: "notes.txt", content: Buffer.from("mine") });
  await expect(upload(page, "notes.txt")).toContainText('"notes.txt" already exists there.');
  await upload(page, "notes.txt").getByRole("button", { name: "Keep both" }).click();
  await expect(upload(page, "notes.txt")).toContainText('Uploaded as "notes (2).txt"');
  expect((await download(page, "notes.txt")).toString()).toBe("old");
  expect((await download(page, "notes (2).txt")).toString()).toBe("mine");
  await upload(page, "notes.txt").getByRole("button", { name: "Dismiss" }).click();

  await choose(page, { name: "notes.txt", content: Buffer.from("newer") });
  await upload(page, "notes.txt").getByRole("button", { name: "Replace" }).click();
  await expect(upload(page, "notes.txt")).toContainText("Uploaded");
  expect((await download(page, "notes.txt")).toString()).toBe("newer");
  expect((await writer.list(["Taken"])).find((e) => e.name === "notes.txt")?.id).toBe(old.id);
});

test("asks again when the file to replace has changed since it asked", async ({ context, page }) => {
  const writer = await start(context, page);
  const folder = await writer.mkdir(["Changed"]);
  await writer.writeFile(["Changed", "notes.txt"], "old");
  await page.goto("/v/dev/Changed/");
  await choose(page, { name: "notes.txt", content: Buffer.from("mine") });
  await expect(upload(page, "notes.txt")).toContainText('"notes.txt" already exists there.');
  await writer.unlink(folder.id, "notes.txt");
  await writer.writeFile(["Changed", "notes.txt"], "theirs");
  await upload(page, "notes.txt").getByRole("button", { name: "Replace" }).click();
  await expect(upload(page, "notes.txt").getByRole("alert")).toHaveText('"notes.txt" has changed there since you chose to replace it.');
  expect((await download(page, "notes.txt")).toString()).toBe("theirs");
  await upload(page, "notes.txt").getByRole("button", { name: "Replace" }).click();
  await expect(upload(page, "notes.txt")).toContainText("Uploaded");
  expect((await download(page, "notes.txt")).toString()).toBe("mine");
});

test("shows Locked for a file another Session is writing, and uploads a copy beside it", async ({ context, page }) => {
  const writer = await start(context, page);
  await writer.mkdir(["Shared"]);
  await writer.writeFile(["Shared", "plan.txt"], "theirs");
  const handle = await writer.edit(["Shared", "plan.txt"]);
  await page.goto("/v/dev/Shared/");
  await choose(page, { name: "plan.txt", content: Buffer.from("mine") });
  await upload(page, "plan.txt").getByRole("button", { name: "Replace" }).click();
  await expect(upload(page, "plan.txt").getByRole("alert")).toHaveText('Locked: "plan.txt" can\'t be replaced, as it\'s open elsewhere.');
  await upload(page, "plan.txt").getByRole("button", { name: "Upload as a copy" }).click();
  await expect(link(page, "plan (2).txt")).toBeVisible();
  expect((await download(page, "plan.txt")).toString()).toBe("theirs");
  await writer.release(handle);
});

test("takes files dropped on the page, or on a folder in it", async ({ context, page }) => {
  const writer = await start(context, page);
  await writer.mkdir(["Dropped"]);
  await writer.mkdir(["Dropped", "Inner"]);
  await page.goto("/v/dev/Dropped/");
  await expect(link(page, "Inner")).toBeVisible();
  await dropOn(page.locator("tbody"), { "here.txt": "here" });
  await expect(link(page, "here.txt")).toBeVisible();
  await dropOn(link(page, "Inner"), { "inside.txt": "inside" });
  await expect(upload(page, "inside.txt")).toContainText("Uploaded");
  expect((await writer.list(["Dropped", "Inner"])).map((e) => e.name)).toEqual(["inside.txt"]);
  await expect(link(page, "inside.txt")).toHaveCount(0);
});

/** Holds back the page's chunk uploads after the first, until the returned function is called. */
async function holdChunks(page: Page): Promise<{ readonly held: () => number; readonly release: () => Promise<void> }> {
  let first = true;
  let held = 0;
  await page.route(/\/chunks\//, async (route) => {
    if (first) {
      first = false;
      await route.continue();
      return;
    }
    // Neither answered nor failed, as on a stalled connection.
    held++;
  });
  return { held: () => held, release: () => page.unroute(/\/chunks\//) };
}

test("an upload cut off by a dropped connection leaves the file as it was, and tried again isn't Locked by itself", async ({ context, page }) => {
  const drop = await droppable(page);
  const writer = await start(context, page);
  await writer.mkdir(["Cut"]);
  await writer.writeFile(["Cut", "video.bin"], "before");
  await page.goto("/v/dev/Cut/");
  await expect(link(page, "video.bin")).toBeVisible();
  const chunks = await holdChunks(page);
  const content = randomBytes(3 * 1024 * 1024);
  await choose(page, { name: "video.bin", content });
  await upload(page, "video.bin").getByRole("button", { name: "Replace" }).click();
  await expect.poll(chunks.held).toBeGreaterThan(0);
  await drop();
  await expect(upload(page, "video.bin")).toContainText("as the connection dropped");
  await expect(link(page, "video.bin")).toBeVisible();
  expect((await download(page, "video.bin")).toString()).toBe("before");
  await chunks.release();
  await upload(page, "video.bin").getByRole("button", { name: "Try again" }).click();
  await expect(upload(page, "video.bin")).toContainText("Uploaded");
  expect((await download(page, "video.bin")).equals(content)).toBe(true);
});

test("an upload under way when the page reconnects for want of an answer sends only what's left when tried again", async ({ context, page }) => {
  const trouble = await unanswered(page, (call) => call.case === "open" && call.value.want === Want.FOLDER);
  const writer = await start(context, page);
  await writer.mkdir(["Partway"]);
  await page.goto("/v/dev/Partway/");
  const sent: string[] = [];
  page.on("request", (request) => {
    if (request.url().includes("/chunks/")) {
      sent.push(request.url());
    }
  });
  const chunks = await holdChunks(page);
  const content = randomBytes(3 * 1024 * 1024);
  const stored = page.waitForResponse(/\/chunks\//);
  await choose(page, { name: "video.bin", content });
  const first = (await stored).url();
  await expect.poll(chunks.held).toBeGreaterThan(0);
  await page.getByRole("toolbar").getByRole("button", { name: "New folder" }).click();
  await page.getByRole("dialog").getByLabel("Name").fill("Two");
  await page.keyboard.press("Enter");
  await trouble.waitOut(1);
  await expect(page.getByRole("dialog").getByRole("alert")).toHaveText('"Two" may not have been created, as the connection dropped.');
  await page.keyboard.press("Escape");
  const item = upload(page, "video.bin");
  await expect(item.getByRole("alert")).toHaveText('"video.bin" wasn\'t uploaded, as the connection dropped. Trying again sends only what\'s left.');
  await chunks.release();
  sent.length = 0;
  await item.getByRole("button", { name: "Try again" }).click();
  await expect(item.getByRole("status")).toHaveText("Uploaded");
  expect(sent.length).toBeGreaterThan(0);
  expect(sent).not.toContain(first);
  expect((await download(page, "video.bin")).equals(content)).toBe(true);
});

for (const { name, fail, reason } of [
  { name: "the server refuses", fail: (route: Route) => route.fulfill({ status: 413, body: "secret detail" }), reason: "Error 413" },
  { name: "the network fails", fail: (route: Route) => route.abort(), reason: "No answer" },
]) {
  test(`an upload with a chunk that ${name} says so in plain words`, async ({ context, page }) => {
    const writer = await start(context, page);
    await writer.mkdir([`Chunk ${reason}`]);
    await page.clock.install();
    await page.goto(`/v/dev/Chunk ${reason}/`);
    await page.route(/\/chunks\//, fail);
    await choose(page, { name: "a.bin", content: randomBytes(1024) });
    await expect(async () => {
      // Past the wait before the chunk is sent again.
      await page.clock.fastForward(8_000);
      await expect(upload(page, "a.bin").getByRole("alert")).toHaveText(`"a.bin" wasn't uploaded. ${reason}, uploading a file.`, { timeout: 200 });
    }).toPass();
  });
}

test("a new file cut off before the Volume hears of it isn't there, not even empty, until it's tried again", async ({ context, page }) => {
  const reconnect = await dropAt(page, "createFile", "before");
  const writer = await start(context, page);
  await writer.mkdir(["Unheard"]);
  await page.goto("/v/dev/Unheard/");
  await choose(page, { name: "new.txt", content: Buffer.from("mine") });
  await expect(upload(page, "new.txt")).toContainText("Checking whether it was uploaded…");
  await expect(upload(page, "new.txt").getByRole("button")).toHaveText(["Dismiss"]);
  await reconnect();
  await expect(upload(page, "new.txt").getByRole("alert")).toHaveText('"new.txt" wasn\'t uploaded, as the connection dropped. Trying again sends only what\'s left.');
  expect(await writer.list(["Unheard"])).toEqual([]);
  await upload(page, "new.txt").getByRole("button", { name: "Try again" }).click();
  await expect(upload(page, "new.txt").getByRole("status")).toHaveText("Uploaded");
  expect((await writer.list(["Unheard"])).map((e) => [e.name, Number(e.size)])).toEqual([["new.txt", 4]]);
});

test("a new file whose answer is lost shows as uploaded once the page reconnects, and is there once", async ({ context, page }) => {
  const reconnect = await dropAt(page, "createFile", "after");
  const writer = await start(context, page);
  await writer.mkdir(["Unanswered"]);
  await page.goto("/v/dev/Unanswered/");
  await choose(page, { name: "new.txt", content: Buffer.from("mine") });
  await expect(upload(page, "new.txt")).toContainText("Checking whether it was uploaded…");
  await reconnect();
  await expect(upload(page, "new.txt").getByRole("status")).toHaveText("Uploaded");
  expect((await writer.list(["Unanswered"])).map((e) => e.name)).toEqual(["new.txt"]);
  expect((await download(page, "new.txt")).toString()).toBe("mine");
});

test("a replacement whose answer is lost shows as uploaded once the page reconnects, without asking again", async ({ context, page }) => {
  const reconnect = await dropAt(page, "commit", "after");
  const writer = await start(context, page);
  await writer.mkdir(["Replaced"]);
  const old = await writer.writeFile(["Replaced", "notes.txt"], "old");
  await page.goto("/v/dev/Replaced/");
  await choose(page, { name: "notes.txt", content: Buffer.from("mine") });
  await upload(page, "notes.txt").getByRole("button", { name: "Replace" }).click();
  await expect(upload(page, "notes.txt")).toContainText("Checking whether it was uploaded…");
  await reconnect();
  await expect(upload(page, "notes.txt").getByRole("status")).toHaveText("Uploaded");
  expect((await writer.list(["Replaced"])).map((e) => [e.name, e.id])).toEqual([["notes.txt", old.id]]);
  expect((await download(page, "notes.txt")).toString()).toBe("mine");
});

test("leaving the page mid-upload unlocks the file it was replacing", async ({ context, page }) => {
  const writer = await start(context, page);
  await writer.mkdir(["Left"]);
  await writer.writeFile(["Left", "doc.bin"], "before");
  await page.goto("/v/dev/Left/");
  const chunks = await holdChunks(page);
  await choose(page, { name: "doc.bin", content: randomBytes(3 * 1024 * 1024) });
  await upload(page, "doc.bin").getByRole("button", { name: "Replace" }).click();
  await expect.poll(chunks.held).toBeGreaterThan(0);
  await expect(writer.edit(["Left", "doc.bin"])).rejects.toThrow("refused");
  page.on("dialog", (dialog) => void dialog.accept());
  await page.goto("about:blank");
  // Well within the 90 s a dropped Session would keep it.
  await expect(async () => {
    await writer.release(await writer.edit(["Left", "doc.bin"]));
  }).toPass({ timeout: 10_000 });
});

test("Back asks before it leaves a Volume whose uploads are under way", async ({ context, page }) => {
  const writer = await start(context, page);
  await writer.mkdir(["Back"]);
  await page.goto("/");
  await link(page, "FlareFS dev").click();
  await link(page, "Back").click();
  await expect(page).toHaveURL("/v/dev/Back/");
  const chunks = await holdChunks(page);
  await choose(page, { name: "big.bin", content: randomBytes(3 * 1024 * 1024) });
  await expect.poll(chunks.held).toBeGreaterThan(0);

  const asked: string[] = [];
  let stay = true;
  page.on("dialog", (dialog) => {
    asked.push(dialog.message());
    void (stay ? dialog.dismiss() : dialog.accept());
  });
  // Within the Volume, uploads go on.
  await page.evaluate(() => {
    history.back();
  });
  await expect(page).toHaveURL("/v/dev/");
  await expect(upload(page, "big.bin")).toContainText("Uploading");
  expect(asked).toEqual([]);

  // Staying leaves the focus where it was.
  await link(page, "Back").focus();
  await page.evaluate(() => {
    history.back();
  });
  await expect.poll(() => asked.length).toBe(1);
  await expect(page).toHaveURL("/v/dev/");
  await expect(link(page, "Back")).toBeFocused();
  await expect(upload(page, "big.bin")).toContainText("Uploading");
  // The history is as it was, forwards too.
  await page.evaluate(() => {
    history.forward();
  });
  await expect(page).toHaveURL("/v/dev/Back/");
  expect(asked).toHaveLength(1);

  stay = false;
  await page.evaluate(() => {
    history.go(-2);
  });
  await expect(page.getByRole("heading", { name: "Your Volumes" })).toBeVisible();
  expect(asked).toHaveLength(2);
});

test("a file dropped while the connection is down doesn't replace the page", async ({ context, page }) => {
  const drop = await droppable(page);
  const writer = await start(context, page);
  await writer.mkdir(["Down"]);
  await page.goto("/v/dev/Down/");
  await expect(page.getByRole("toolbar")).toBeVisible();
  // Keeps it from reconnecting.
  await page.route(/\/api\/volumes$/, (route) => route.abort());
  // Dropped as the folder gives way to "Reconnecting…", before the browser
  // paints it, as the folder mustn't take the file even then (#625).
  const dropped = await page.evaluateHandle(() => ({
    opened: new Promise<boolean[]>((resolve) => {
      const observer = new MutationObserver(() => {
        if (!document.body.textContent.includes("Reconnecting…")) {
          return;
        }
        observer.disconnect();
        const dataTransfer = new DataTransfer();
        dataTransfer.items.add(new File(["x"], "lost.txt"));
        // False once a listener has stopped what the browser would do.
        resolve(["dragover", "drop"].map((type) => document.body.dispatchEvent(new DragEvent(type, { bubbles: true, cancelable: true, dataTransfer }))));
      });
      observer.observe(document.body, { childList: true, characterData: true, subtree: true });
    }),
  }));
  await drop();
  const opened = await dropped.evaluate(({ opened }) => opened);
  expect(opened).toEqual([false, false]);
  await expect(page.getByRole("region", { name: "Uploads" })).toHaveCount(0);
});

test("files waiting to upload aren't uploaded as someone else who signs in", async ({ context, page }) => {
  const drop = await droppable(page);
  const writer = await start(context, page);
  await writer.mkdir(["Switch"]);
  await page.goto("/v/dev/Switch/");
  const chunks = await holdChunks(page);
  // Two upload at once, so the third waits.
  await choose(
    page,
    { name: "one.bin", content: randomBytes(3 * 1024 * 1024) },
    { name: "two.bin", content: randomBytes(3 * 1024 * 1024) },
    { name: "three.txt", content: Buffer.from("three") },
  );
  await expect.poll(chunks.held).toBeGreaterThan(1);
  await expect(upload(page, "three.txt")).toContainText("Waiting");
  await signInElsewhere(context, "bob@example.com");
  await chunks.release();
  await drop();
  await expect(upload(page, "three.txt")).toContainText("This browser is now signed in as bob@example.com");
  await expect(page.getByRole("toolbar")).toBeVisible();
  await expect(upload(page, "one.bin")).toContainText("as the connection dropped");
  await expect(link(page, "three.txt")).toHaveCount(0);
  await upload(page, "three.txt").getByRole("button", { name: "Try again" }).click();
  await expect(upload(page, "three.txt")).toContainText("Uploaded");
  await expect(link(page, "one.bin")).toHaveCount(0);
});

test("nor as someone who signs in while the page reconnects", async ({ context, page }) => {
  const drop = await droppable(page);
  const writer = await start(context, page);
  await writer.mkdir(["Race"]);
  await page.goto("/v/dev/Race/");
  const chunks = await holdChunks(page);
  await choose(
    page,
    { name: "one.bin", content: randomBytes(3 * 1024 * 1024) },
    { name: "two.bin", content: randomBytes(3 * 1024 * 1024) },
    { name: "three.txt", content: Buffer.from("three") },
  );
  await expect.poll(chunks.held).toBeGreaterThan(1);
  await chunks.release();
  // The check before the new Session still finds alice, and bob has signed in
  // by the time the page opens it.
  await page.route(
    /\/api\/volumes$/,
    async (route) => {
      const response = await route.fetch();
      expect(await response.json()).toMatchObject({ email: "alice@example.com" });
      await signInElsewhere(context, "bob@example.com");
      await route.fulfill({ response });
    },
    { times: 1 },
  );
  await drop();
  await expect(upload(page, "three.txt")).toContainText("This browser is now signed in as bob@example.com");
  await expect(page.getByRole("toolbar")).toBeVisible();
  await expect(link(page, "three.txt")).toHaveCount(0);
  await upload(page, "three.txt").getByRole("button", { name: "Try again" }).click();
  await expect(upload(page, "three.txt")).toContainText("Uploaded");
});

test("each change of who's signed in just after the page reconnects makes it reconnect once, and keeps the uploads to try again", async ({ context, page }) => {
  let sessions = 0;
  const drop = await droppable(page, () => sessions++);
  const writer = await start(context, page);
  await writer.mkdir(["Relay"]);
  await page.goto("/v/dev/Relay/");
  const chunks = await holdChunks(page);
  await choose(page, { name: "one.bin", content: randomBytes(3 * 1024 * 1024) });
  await expect.poll(chunks.held).toBeGreaterThan(0);
  await chunks.release();
  // The page checks before each Session and after it. Bob signs in between
  // the checks around the second Session, and carol around the third.
  const next = new Map([
    [2, "bob@example.com"],
    [3, "carol@example.com"],
  ]);
  await page.route(/\/api\/volumes$/, async (route) => {
    const email = next.get(sessions);
    if (email !== undefined) {
      next.delete(sessions);
      await signInElsewhere(context, email);
    }
    await route.continue();
  });
  await drop();
  await expect(upload(page, "one.bin")).toContainText("This browser is now signed in as carol@example.com", { timeout: 15_000 });
  await expect(page.getByRole("toolbar").getByRole("button", { name: "Upload" })).toBeEnabled();
  await expect(link(page, "one.bin")).toHaveCount(0);
  await upload(page, "one.bin").getByRole("button", { name: "Try again" }).click();
  await expect(upload(page, "one.bin")).toContainText("Uploaded");
  await expect(link(page, "one.bin")).toBeVisible();
  expect(sessions).toBe(4);
});

test("a phone can upload", async ({ context, page }) => {
  const writer = await start(context, page);
  await writer.mkdir(["Photos"]);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/v/dev/Photos/");
  await choose(page, { name: "IMG_20261222_a_fairly_long_name_for_a_small_screen.jpg", content: Buffer.from("x") });
  await expect(page.getByRole("region", { name: "Uploads" })).toContainText("Uploaded");
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});

test("an upload goes on when Try again is pressed in a folder that couldn't be listed", async ({ context, page }) => {
  await troubleListing(page, "Unlisted", [Code.SIGN_IN_EXPIRED]);
  await page.route(/\/session\/renew$/, (route) => route.fulfill({ status: 500 }), { times: 1 });
  const writer = await start(context, page);
  await writer.mkdir(["Goes on"]);
  await writer.mkdir(["Goes on", "Unlisted"]);
  let send = (): void => undefined;
  const sending = new Promise<void>((resolve) => {
    send = resolve;
  });
  let chunks = 0;
  await page.route(
    (url) => url.pathname.includes("/chunks/"),
    async (route) => {
      chunks++;
      await sending;
      await route.continue();
    },
  );
  await page.goto("/v/dev/Goes on/");
  const content = randomBytes(300_000);
  await choose(page, { name: "slow.bin", content });
  await expect.poll(() => chunks).toBeGreaterThan(0);
  await link(page, "Unlisted").click();
  await page.getByRole("button", { name: "Try again" }).click();
  await expect(page.locator("tbody tr")).toHaveText(["This folder is empty."]);
  await expect(upload(page, "slow.bin")).toContainText("Uploading");
  send();
  await expect(upload(page, "slow.bin")).toContainText("Uploaded");
  await link(page, "Goes on").click();
  expect((await download(page, "slow.bin")).equals(content)).toBe(true);
});
