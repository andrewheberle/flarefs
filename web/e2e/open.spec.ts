import { readFile } from "node:fs/promises";
import { expect, test, type BrowserContext, type Page } from "@playwright/test";
import { Writer, writerKey } from "./writer";

/** The native hostname, where the writer uploads chunks with a service account's key. */
const NATIVE = "http://127.0.0.1:8788";

/** The stand-in identity provider (e2e/provider.ts). */
const PROVIDER = "http://127.0.0.1:8790";

// Playwright's usual headless browser has no PDF viewer, and downloads a PDF.
test.use({ channel: "chromium" });

/** A PDF of two blank pages. */
const PDF = `%PDF-1.4
1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj
2 0 obj<</Type/Pages/Kids[3 0 R 4 0 R]/Count 2>>endobj
3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 300 300]>>endobj
4 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 300 300]>>endobj
trailer<</Root 1 0 R>>
`;

/** Clicks the file `name` in the listing, and returns the tab it opens in. */
async function open(page: Page, name: string): Promise<Page> {
  const [tab] = await Promise.all([page.waitForEvent("popup"), page.getByRole("link", { name, exact: true }).click()]);
  return tab;
}

/** A WAV of `seconds` of a quiet tone: 8-bit mono, at 8 kHz. */
function wav(seconds: number): Uint8Array<ArrayBuffer> {
  const rate = 8000;
  const size = seconds * rate;
  const file = Buffer.alloc(44 + size);
  file.write("RIFF", 0);
  file.writeUInt32LE(36 + size, 4);
  file.write("WAVEfmt ", 8);
  file.writeUInt32LE(16, 16);
  file.writeUInt16LE(1, 20);
  file.writeUInt16LE(1, 22);
  file.writeUInt32LE(rate, 24);
  file.writeUInt32LE(rate, 28);
  file.writeUInt16LE(1, 32);
  file.writeUInt16LE(8, 34);
  file.write("data", 36);
  file.writeUInt32LE(size, 40);
  for (let i = 0; i < size; i++) {
    file[44 + i] = 128 + Math.round(8 * Math.sin((2 * Math.PI * 440 * i) / rate));
  }
  return new Uint8Array(file);
}

/** An MP4 of about two seconds, recorded in `page`, in VP9 as Chromium's test build has no H.264. */
async function mp4(page: Page): Promise<Uint8Array<ArrayBuffer>> {
  const bytes = await page.evaluate(async () => {
    const canvas = document.createElement("canvas");
    canvas.width = 160;
    canvas.height = 120;
    const context = canvas.getContext("2d");
    const recorder = new MediaRecorder(canvas.captureStream(25), { mimeType: "video/mp4;codecs=vp9" });
    const parts: Blob[] = [];
    recorder.addEventListener("dataavailable", (e) => parts.push(e.data));
    const stopped = new Promise((resolve) => {
      recorder.addEventListener("stop", resolve);
    });
    recorder.start();
    for (let i = 0; i < 50; i++) {
      if (context !== null) {
        context.fillStyle = `hsl(${String(i * 7)} 80% 50%)`;
        context.fillRect(0, 0, canvas.width, canvas.height);
      }
      await new Promise((resolve) => setTimeout(resolve, 40));
    }
    recorder.stop();
    await stopped;
    return Array.from(new Uint8Array(await new Blob(parts).arrayBuffer()));
  });
  return new Uint8Array(bytes);
}

/**
 * Signs in, writes `files` to a new folder `folder`, and shows it in the app.
 * Each file's content is made in a page of the app.
 */
async function showFolder(
  context: BrowserContext,
  page: Page,
  folder: string,
  files: Readonly<Record<string, string | ((page: Page) => Promise<Uint8Array<ArrayBuffer>>)>>,
): Promise<void> {
  await fetch(`${PROVIDER}/as?email=${encodeURIComponent("alice@example.com")}`);
  await page.goto("/login?next=/");
  await expect(page.getByRole("heading", { name: "Your Volumes" })).toBeVisible();
  const writerPage = await context.newPage();
  await writerPage.goto("/");
  const writer = await Writer.open(writerPage, "dev", NATIVE, await writerKey(NATIVE));
  await writer.mkdir([folder]);
  for (const [name, content] of Object.entries(files)) {
    await writer.writeFile([folder, name], typeof content === "string" ? content : await content(writerPage));
  }
  await page.goto(`/v/dev/${folder}/`);
}

test("a PDF and an image open in the browser", async ({ context, page }) => {
  await showFolder(context, page, "Open", {
    "pages.pdf": PDF,
    "icon.png": async () => new Uint8Array(await readFile("public/icon-192.png")),
  });

  // The viewer's toolbar counts the pages once it has read the file.
  const pdf = await open(page, "pages.pdf");
  await expect
    .poll(async () => {
      const viewer = pdf.frames().find((f) => f.url().startsWith("chrome-extension://"));
      return viewer?.locator("#pagelength").textContent({ timeout: 1000 }).catch(() => undefined);
    })
    .toBe("2");

  const image = (await open(page, "icon.png")).locator("img");
  await expect.poll(() => image.evaluate((e) => (e instanceof HTMLImageElement ? e.naturalWidth : 0))).toBe(192);
});

test("audio and video play in the browser", async ({ context, page }) => {
  await showFolder(context, page, "Play", { "tone.wav": () => Promise.resolve(wav(30)), "colours.mp4": mp4 });

  for (const name of ["tone.wav", "colours.mp4"]) {
    // Chromium's player is a video element for audio too.
    const player = (await open(page, name)).locator("video");
    const read = (key: "currentTime" | "error" | "videoWidth"): Promise<unknown> =>
      player.evaluate((e, k) => (e instanceof HTMLVideoElement ? (e[k] instanceof MediaError ? e[k].message : e[k]) : "no player"), key);
    await player.evaluate(async (e) => {
      if (e instanceof HTMLVideoElement) {
        e.muted = true;
        // What's wrong shows below, as the player's time stays at 0.
        await e.play().catch(() => undefined);
      }
    });
    await expect.poll(() => read("currentTime"), name).toBeGreaterThan(0.2);
    expect(await read("error"), name).toBeNull();
    if (name === "tone.wav") {
      // Seeking reads another range of the file.
      await player.evaluate((e) => {
        if (e instanceof HTMLVideoElement) {
          e.currentTime = 20;
        }
      });
      await expect.poll(() => read("currentTime"), name).toBeGreaterThan(20.2);
    } else {
      expect(await read("videoWidth"), name).toBe(160);
    }
  }
});

test("a page named as audio or video runs nothing", async ({ context, page }) => {
  const html = '<!doctype html><title>quiet</title><h1>Shown</h1><script>document.title = "ran"</script><img src="x" onerror="document.title = \'ran\'">';
  await showFolder(context, page, "Named", { "page.mp4": html, "page.mp3": html });
  for (const name of ["page.mp4", "page.mp3"]) {
    const tab = await open(page, name);
    await expect(tab.locator("video"), name).toHaveCount(1);
    expect(await tab.title(), name).not.toBe("ran");

    // Nor if a browser did take it for a page: the policy alone stops it.
    await tab.route("**/files/*", async (route) => {
      const response = await route.fetch();
      await route.fulfill({ response, headers: { ...response.headers(), "content-type": "text/html" } });
    });
    await tab.reload();
    await expect(tab.getByRole("heading", { name: "Shown" }), name).toBeVisible();
    expect(await tab.title(), name).toBe("quiet");
  }
});
