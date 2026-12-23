import { randomBytes } from "node:crypto";
import { readFile } from "node:fs/promises";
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
  let drop = (): Promise<void> => Promise.reject(new Error("there's no connection to drop"));
  await page.routeWebSocket(/\/session$/, (ws) => {
    const server = ws.connectToServer();
    drop = async () => {
      // Anything but 1000, as a connection that fails has.
      await server.close({ code: 3001 });
      await ws.close({ code: 3001 });
    };
  });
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

test("a phone can upload", async ({ context, page }) => {
  const writer = await start(context, page);
  await writer.mkdir(["Photos"]);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/v/dev/Photos/");
  await choose(page, { name: "IMG_20261222_a_fairly_long_name_for_a_small_screen.jpg", content: Buffer.from("x") });
  await expect(page.getByRole("region", { name: "Uploads" })).toContainText("Uploaded");
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});
