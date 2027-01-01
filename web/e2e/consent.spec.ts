import { createHash, randomBytes } from "node:crypto";
import { readFileSync } from "node:fs";
import { expect, test, type Page } from "@playwright/test";

/** The native hostname, which is also the Worker's OAuth server. */
const NATIVE = "http://127.0.0.1:8788";

/** The stand-in identity provider (e2e/provider.ts), on another origin than the Worker. */
const PROVIDER = "http://127.0.0.1:8790";

/** Where the MCP client takes its answer. Nothing listens there: the tests watch the browser ask for it. */
const CLIENT_REDIRECT = "https://agent.example/callback";

/** Registers an MCP client, as claude.ai does, and returns its client ID. */
async function registerClient(name: string, redirect: string): Promise<string> {
  const response = await fetch(`${NATIVE}/oauth/register`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      client_name: name,
      redirect_uris: [redirect],
      token_endpoint_auth_method: "none",
      grant_types: ["authorization_code", "refresh_token"],
      response_types: ["code"],
    }),
  });
  expect(response.status).toBe(201);
  const body: unknown = await response.json();
  const id: unknown = typeof body === "object" && body !== null ? Reflect.get(body, "client_id") : undefined;
  expect(typeof id).toBe("string");
  return String(id);
}

/** Opens the consent page in `page` for a new MCP client called `name`, which takes its answer at `redirect`. */
async function openConsent(page: Page, name = "An agent", redirect = CLIENT_REDIRECT): Promise<void> {
  const url = new URL(`${NATIVE}/authorize`);
  url.searchParams.set("response_type", "code");
  url.searchParams.set("client_id", await registerClient(name, redirect));
  url.searchParams.set("redirect_uri", redirect);
  url.searchParams.set("state", "client-state");
  url.searchParams.set("code_challenge", createHash("sha256").update(randomBytes(32).toString("base64url")).digest("base64url"));
  url.searchParams.set("code_challenge_method", "S256");
  url.searchParams.set("resource", `${NATIVE}/mcp`);
  await page.goto(url.toString());
  await expect(page.getByRole("heading", { name: `Allow ${name} to read your files?` })).toBeVisible();
}

/**
 * Clicks `button` on the consent page and returns the client's redirect URI
 * as the browser asked for it. A browser holds the redirects after a form's
 * post to the page's form-action, so this fails if the policy stops them.
 */
async function answer(page: Page, button: string): Promise<URL> {
  const back = page.waitForRequest((r) => r.url().startsWith(CLIENT_REDIRECT), { timeout: 10_000 });
  await page.getByRole("button", { name: button }).click();
  return new URL((await back).url());
}

test("denying an MCP client sends the browser back to the client with access_denied", async ({ page }) => {
  await openConsent(page);
  const back = await answer(page, "Deny");
  expect(back.searchParams.get("error")).toBe("access_denied");
  expect(back.searchParams.get("state")).toBe("client-state");
});

for (const width of [390, 1280]) {
  test(`a long name and address without spaces wrap inside the consent page, ${String(width)} px wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    const name = "W".repeat(100);
    const host = `${"w".repeat(63)}.${"w".repeat(63)}.example`;
    await openConsent(page, name, `https://${host}/callback`);
    // The name twice, then the address.
    const texts = page.locator("strong");
    await expect(texts).toHaveText([name, name, host]);
    const inside = await texts.evaluateAll((elements) =>
      elements.map((element) => {
        const box = element.closest("main")?.getBoundingClientRect();
        return box !== undefined && Array.from(element.getClientRects()).every((r) => r.left >= box.left && r.right <= box.right);
      }),
    );
    expect(inside).toEqual([true, true, true]);
  });
}

/** Where `flarefs login` takes its answer. Nothing listens there: the tests watch the browser ask for it. */
const COMMAND_LINE_REDIRECT = "http://127.0.0.1:9/callback";

/** Opens the page `flarefs login` starts with in `page`, for a new Device. */
async function openCommandLine(page: Page): Promise<void> {
  const login: unknown = await (await fetch(`${NATIVE}/v1/login`)).json();
  const id: unknown = typeof login === "object" && login !== null ? Reflect.get(login, "client_id") : undefined;
  expect(typeof id).toBe("string");
  const url = new URL(`${NATIVE}/authorize`);
  url.searchParams.set("response_type", "code");
  url.searchParams.set("client_id", String(id));
  url.searchParams.set("redirect_uri", COMMAND_LINE_REDIRECT);
  url.searchParams.set("state", "client-state");
  url.searchParams.set("code_challenge", createHash("sha256").update(randomBytes(32).toString("base64url")).digest("base64url"));
  url.searchParams.set("code_challenge_method", "S256");
  url.searchParams.set("resource", `${NATIVE}/v1`);
  url.searchParams.set("device_id", randomBytes(16).toString("hex"));
  await page.goto(url.toString());
  await expect(page.getByRole("heading", { name: "Sign in to the FlareFS command line?" })).toBeVisible();
}

/** The two pages that ask, each with the button that says yes, and where the client takes its answer. */
const ASKING = [
  { name: "the command line's page", open: openCommandLine, yes: "Continue", redirect: COMMAND_LINE_REDIRECT },
  { name: "the consent page", open: (page: Page) => openConsent(page), yes: "Allow", redirect: CLIENT_REDIRECT },
] as const;

/** Where the stand-in provider sends the browser on to, on another origin than its own. */
const ELSEWHERE = "http://localhost:8790/elsewhere";

/**
 * Keeps the browser on the page that goes on to the provider, whose answer
 * then has no content, so a slow run can't be sent on halfway through a test.
 */
async function hold(page: Page): Promise<void> {
  await page.route(`${PROVIDER}/authorize*`, (route) => route.fulfill({ status: 204 }));
}

/**
 * Waits for the page that goes on to the provider to try that by itself, as
 * it does only once, while {@link hold} keeps the browser on it, having done
 * `act`. Until then, its own going on can take the place of a Back that the
 * server is slow to answer.
 */
async function triedToGoOn(page: Page, act: () => Promise<unknown>): Promise<void> {
  const tried = page.waitForResponse((r) => r.url().startsWith(`${PROVIDER}/authorize`));
  await act();
  await tried;
}

/**
 * Goes back from a page that goes on by itself, which shows `heading`. The end
 * of its own going on can be reported as Back's, though Back carries on, and
 * so can the end of a Back that leads on to a client, where nothing listens.
 * So it's whether the browser leaves the page that counts, and only if it
 * doesn't is Back pressed again.
 */
async function goBackFrom(page: Page, heading: string): Promise<void> {
  await page.goBack().catch((err: unknown) => {
    if (!/net::ERR_(ABORTED|NAME_NOT_RESOLVED)/.test(String(err))) {
      throw err;
    }
  });
  const left = await expect(page.getByRole("heading", { name: heading }))
    .toBeHidden()
    .then(
      () => true,
      () => false,
    );
  if (!left) {
    await page.goBack();
  }
}

/** Where an MCP client takes its answer that sends the browser on to another site, {@link APP_HOME}. */
const APP = `${PROVIDER}/app`;

/** Where the browser ends up then, on another origin than {@link APP}. */
const APP_HOME = "http://localhost:8790/app-home";

/** Opens the consent page for an MCP client at {@link APP}. */
function openApp(page: Page): Promise<void> {
  return openConsent(page, "An agent", APP);
}

/** Lets the browser go on to the provider again. */
async function release(page: Page): Promise<void> {
  await page.unroute(`${PROVIDER}/authorize*`);
}

for (const javaScriptEnabled of [true, false]) {
  test.describe(`with script ${javaScriptEnabled ? "on" : "off"}`, () => {
    test.use({ javaScriptEnabled });

    for (const { name, open, yes, redirect } of ASKING) {
      /** The client's redirect URI as the browser asks for it, once `act` is done. */
      const answered = async (page: Page, act: () => Promise<unknown>): Promise<URL> => {
        const back = page.waitForRequest((r) => r.url().startsWith(redirect), { timeout: 15_000 });
        await act();
        return new URL((await back).url());
      };

      /** Says yes, and waits for the page that goes on to the provider. */
      const sayYes = async (page: Page): Promise<void> => {
        await page.getByRole("button", { name: yes }).click();
        await expect(page.getByRole("heading", { name: "Taking you to sign in…" })).toBeVisible();
      };

      /** Goes back to the page that asked, on a page {@link hold} holds, and says yes again. */
      const startAgain = async (page: Page): Promise<void> => {
        if (yes === "Continue") {
          await goBackFrom(page, "Taking you to sign in…");
          await release(page);
          await sayYes(page);
        } else {
          // This browser approved the MCP client, so it isn't asked again, and goes on to the client, where nothing listens.
          await goBackFrom(page, "Taking you to sign in…");
        }
      };

      test(`${name} goes on by itself, with ${yes}, to a provider that redirects to another site`, async ({ page }) => {
        const elsewhere = page.waitForRequest((r) => r.url().startsWith(ELSEWHERE));
        await open(page);
        let shown = 0;
        const back = await answered(page, async () => {
          await sayYes(page);
          shown = Date.now();
        });
        expect(Date.now() - shown).toBeGreaterThan(1000);
        await elsewhere;
        expect(back.searchParams.get("code")).not.toBeNull();
        expect(back.searchParams.get("state")).toBe("client-state");
      });

      test(`${name} goes on with the next page's link, by keyboard`, async ({ page }) => {
        await hold(page);
        await open(page);
        // The page goes on by itself only once, so after this only the link can.
        await triedToGoOn(page, async () => {
          await page.getByRole("button", { name: yes }).focus();
          await page.keyboard.press("Enter");
          await expect(page.getByRole("heading", { name: "Taking you to sign in…" })).toBeVisible();
        });
        await release(page);
        await page.keyboard.press("Tab");
        await expect(page.getByRole("link", { name: "Go to sign-in" })).toBeFocused();
        const back = await answered(page, () => page.keyboard.press("Enter"));
        expect(back.searchParams.get("code")).not.toBeNull();
      });

      test(`${name} works again after Back on the next page`, async ({ page }) => {
        await hold(page);
        await open(page);
        await triedToGoOn(page, () => sayYes(page));
        const back = await answered(page, () => startAgain(page));
        expect(back.searchParams.get("code")).not.toBeNull();
      });

      test(`${name} works again after Back at the provider`, async ({ page }) => {
        // The provider shows a page of its own until it's let go on.
        const own = "<h1>The provider's own page</h1>";
        await page.route(`${PROVIDER}/authorize*`, (route) => route.fulfill({ contentType: "text/html", body: own }));
        await open(page);
        await sayYes(page);
        await expect(page.getByRole("heading", { name: "The provider's own page" })).toBeVisible();
        await release(page);
        await hold(page);
        await triedToGoOn(page, async () => {
          await page.goBack();
          await expect(page.getByRole("heading", { name: "Taking you to sign in…" })).toBeVisible();
        });
        const back = await answered(page, () => startAgain(page));
        expect(back.searchParams.get("code")).not.toBeNull();
      });
    }

    const goingBack = (page: Page) => page.getByRole("heading", { name: "Taking you back…" });

    /** Waits for the browser to be at the app's own page, and checks that it was told no. */
    const refused = async (page: Page): Promise<void> => {
      await expect(page.getByRole("heading", { name: "The app's own page" })).toBeVisible({ timeout: 15_000 });
      const at = new URL(page.url());
      expect(at.origin + at.pathname).toBe(APP_HOME);
      expect(at.searchParams.get("error")).toBe("access_denied");
      expect(at.searchParams.get("state")).toBe("client-state");
      expect(at.searchParams.get("code")).toBeNull();
    };

    test("Deny goes back by itself to an app that redirects to another site", async ({ page }) => {
      await openApp(page);
      await page.getByRole("button", { name: "Deny" }).click();
      await expect(goingBack(page)).toBeVisible();
      const shown = Date.now();
      await refused(page);
      expect(Date.now() - shown).toBeGreaterThan(1000);
    });

    test("Deny goes back to the app with the next page's link, by keyboard", async ({ page }) => {
      await page.route(`${APP}?*`, (route) => route.fulfill({ status: 204 }));
      await openApp(page);
      const byItself = page.waitForResponse((r) => r.url().startsWith(`${APP}?`));
      await page.getByRole("button", { name: "Deny" }).focus();
      await page.keyboard.press("Enter");
      await expect(goingBack(page)).toBeVisible();
      // The page goes on by itself only once, so from here only the link can.
      await byItself;
      await page.unroute(`${APP}?*`);
      await page.keyboard.press("Tab");
      await expect(page.getByRole("link", { name: "Go back to the app" })).toBeFocused();
      await page.keyboard.press("Enter");
      await refused(page);
    });

    test("the consent page can be answered again after Deny, with Back from the app", async ({ page }) => {
      await openApp(page);
      await page.getByRole("button", { name: "Deny" }).click();
      await refused(page);
      await page.route(`${APP}?*`, (route) => route.fulfill({ status: 204 }));
      // As in triedToGoOn, the page goes on once more before Back is pressed again.
      const tried = page.waitForResponse((r) => r.url().startsWith(`${APP}?`));
      await page.goBack();
      await expect(goingBack(page)).toBeVisible();
      await tried;
      await goBackFrom(page, "Taking you back…");
      await expect(page.getByRole("heading", { name: "Allow An agent to read your files?" })).toBeVisible();
      await page.unroute(`${APP}?*`);
      await page.getByRole("button", { name: "Allow" }).click();
      await expect(page.getByRole("heading", { name: "The app's own page" })).toBeVisible({ timeout: 15_000 });
      expect(new URL(page.url()).searchParams.get("code")).not.toBeNull();
    });

    test("the command line's page can be answered by keyboard, and Cancel goes back with access_denied", async ({ page }) => {
      await openCommandLine(page);
      await page.keyboard.press("Tab");
      await expect(page.getByRole("button", { name: "Continue" })).toBeFocused();
      await page.keyboard.press("Tab");
      await expect(page.getByRole("button", { name: "Cancel" })).toBeFocused();
      const back = page.waitForRequest((r) => r.url().startsWith(COMMAND_LINE_REDIRECT));
      await page.keyboard.press("Space");
      const { searchParams } = new URL((await back).url());
      expect(searchParams.get("error")).toBe("access_denied");
      expect(searchParams.get("state")).toBe("client-state");
    });
  });
}

/** The web app's address for a sign-in's answer. Opened by itself, it shows the error page. */
const CALLBACK = "/login/callback";

/** The Worker's own pages: between them, they have every part the colours apply to. */
const PAGES = [
  { name: "consent", open: (page: Page) => openConsent(page, "An agent", "http://127.0.0.1:9/callback") },
  { name: "command line", open: openCommandLine },
  {
    name: "next",
    open: async (page: Page) => {
      await hold(page);
      await openCommandLine(page);
      await page.getByRole("button", { name: "Continue" }).click();
      await expect(page.getByRole("heading", { name: "Taking you to sign in…" })).toBeVisible();
    },
  },
  {
    name: "back",
    open: async (page: Page) => {
      await page.route(`${APP}?*`, (route) => route.fulfill({ status: 204 }));
      await openApp(page);
      await page.getByRole("button", { name: "Deny" }).click();
      await expect(page.getByRole("heading", { name: "Taking you back…" })).toBeVisible();
    },
  },
  {
    name: "error",
    open: async (page: Page) => {
      await page.goto(CALLBACK);
      await expect(page.getByRole("heading", { name: "This sign-in can't go on" })).toBeVisible();
    },
  },
] as const;

/** The logo each setting shows, as the brand kit has it. */
const LOGOS = {
  light: readFileSync(new URL("../../docs/brand/lockups/flarefs-horizontal.svg", import.meta.url), "utf8"),
  dark: readFileSync(new URL("../../docs/brand/lockups/flarefs-horizontal-reversed-transparent.svg", import.meta.url), "utf8"),
};

/** The colours of the text on each page: a light page's as they've been, and a dark one's from `docs/brand/INTERFACE.md`. */
const TEXT_COLOURS = {
  light: {
    consent: ["rgb(22, 35, 59) on rgb(255, 255, 255)", "rgb(255, 255, 255) on rgb(22, 35, 59)"],
    "command line": ["rgb(22, 35, 59) on rgb(255, 255, 255)", "rgb(255, 255, 255) on rgb(22, 35, 59)"],
    next: ["rgb(22, 35, 59) on rgb(255, 255, 255)"],
    back: ["rgb(22, 35, 59) on rgb(255, 255, 255)"],
    error: ["rgb(22, 35, 59) on rgb(255, 255, 255)"],
  },
  dark: {
    // The warning and the main button, besides the text.
    consent: ["rgb(22, 35, 59) on rgb(255, 194, 51)", "rgb(238, 242, 249) on rgb(24, 36, 60)", "rgb(255, 227, 161) on rgb(58, 47, 18)"],
    "command line": ["rgb(22, 35, 59) on rgb(255, 194, 51)", "rgb(238, 242, 249) on rgb(24, 36, 60)", "rgb(255, 227, 161) on rgb(58, 47, 18)"],
    next: ["rgb(238, 242, 249) on rgb(24, 36, 60)"],
    back: ["rgb(238, 242, 249) on rgb(24, 36, 60)"],
    error: ["rgb(238, 242, 249) on rgb(24, 36, 60)"],
  },
};

/** A pair of colours on the page, and their contrast. */
interface Pair {
  readonly what: string;
  readonly colours: string;
  readonly ratio: number;
}

/**
 * Measures the contrast of what's on the page, as the browser computed it:
 * of each text with what's behind it, and of each button's edge, or its fill
 * if it has none, and the focus ring of each link and button, with what's
 * around it. A ring that isn't drawn has a contrast of 0.
 */
function measure(page: Page): Promise<{ text: Pair[]; edges: Pair[]; rings: Pair[] }> {
  return page.evaluate(() => {
    const rgb = (colour: string): number[] => (colour.match(/[\d.]+/g) ?? []).map(Number);
    const luminance = (colour: string): number => {
      const [r = 0, g = 0, b = 0] = rgb(colour).map((v) => (v / 255 <= 0.04045 ? v / 255 / 12.92 : ((v / 255 + 0.055) / 1.055) ** 2.4));
      return 0.2126 * r + 0.7152 * g + 0.0722 * b;
    };
    const pair = (what: string, a: string, b: string): Pair => {
      const [dark = 0, light = 0] = [luminance(a), luminance(b)].sort((x, y) => x - y);
      return { what, colours: `${a} on ${b}`, ratio: Math.floor(((light + 0.05) / (dark + 0.05)) * 100) / 100 };
    };
    const behind = (element: Element | null): string => {
      for (let e = element; e !== null; e = e.parentElement) {
        const colour = getComputedStyle(e).backgroundColor;
        if (rgb(colour)[3] !== 0) {
          return colour;
        }
      }
      return "rgb(255, 255, 255)";
    };
    // A line that isn't drawn still has a computed colour.
    const drawn = (style: string, width: string): boolean => style !== "none" && style !== "hidden" && width !== "0px";
    const label = (e: Element): string => `${e.localName}${e.className === "" ? "" : `.${e.className}`} "${e.textContent.trim().slice(0, 20)}"`;
    const all = Array.from(document.querySelectorAll("main *"));
    const text = all
      .filter((e) => Array.from(e.childNodes).some((n) => n.nodeType === Node.TEXT_NODE && n.nodeValue?.trim() !== ""))
      .map((e) => pair(label(e), getComputedStyle(e).color, behind(e)));
    const edges = all
      .filter((e) => e.localName === "button")
      .map((e) => {
        const style = getComputedStyle(e);
        const edge = drawn(style.borderTopStyle, style.borderTopWidth) ? style.borderTopColor : behind(e);
        return pair(label(e), edge, behind(e.parentElement));
      });
    const rings = all
      .filter((e): e is HTMLElement => e instanceof HTMLElement && e.matches("a, button"))
      .map((e) => {
        e.focus({ focusVisible: true });
        const style = getComputedStyle(e);
        const ring = pair(label(e), style.outlineColor, behind(e.parentElement));
        return drawn(style.outlineStyle, style.outlineWidth) ? ring : { ...ring, ratio: 0 };
      });
    return { text, edges, rings };
  });
}

for (const { name, open } of PAGES) {
  for (const colorScheme of ["light", "dark"] as const) {
    for (const width of [390, 1280]) {
      test(`the ${name} page follows a ${colorScheme} browser, and can be read, ${String(width)} px wide`, async ({ page }, info) => {
        await page.emulateMedia({ colorScheme });
        await page.setViewportSize({ width, height: 844 });
        const requests: string[] = [];
        page.on("request", (r) => requests.push(new URL(r.url()).protocol === "data:" ? "data:" : r.resourceType()));
        await open(page);
        expect([...new Set(requests.filter((r) => r !== "data:"))]).toEqual(["document"]);

        // The page behind everything is light or dark, and so are the browser's own parts.
        const [background = 0] = await page.evaluate(() => (getComputedStyle(document.body).backgroundColor.match(/\d+/g) ?? []).map(Number));
        expect(background > 127).toBe(colorScheme === "light");
        expect(await page.evaluate(() => getComputedStyle(document.documentElement).colorScheme)).toBe("light dark");

        // The logo is the one for that background, and is announced once.
        const logo = page.getByRole("img", { name: "FlareFS" });
        await expect(logo).toHaveCount(1);
        await expect(logo).toBeVisible();
        const shown = await logo.evaluate((e) => (e instanceof HTMLImageElement && e.naturalWidth > 0 ? e.currentSrc : ""));
        expect(Buffer.from(shown.replace("data:image/svg+xml;base64,", ""), "base64").toString()).toBe(LOGOS[colorScheme]);
        expect((await page.locator("body").ariaSnapshot()).split("\n").filter((line) => /^\s*- (img .*FlareFS|text: FlareFS$)/.test(line))).toHaveLength(1);

        const { text, edges, rings } = await measure(page);
        await info.attach("contrast", { body: JSON.stringify({ text, edges, rings }, null, 2), contentType: "application/json" });
        expect([...new Set(text.map((p) => p.colours))].sort()).toEqual(TEXT_COLOURS[colorScheme][name]);
        expect(text.filter((p) => p.ratio < 4.5)).toEqual([]);
        expect(edges.filter((p) => p.ratio < 3)).toEqual([]);
        if (colorScheme === "dark") {
          expect(rings.length).toBeGreaterThan(0);
          expect(rings.filter((p) => p.ratio < 3)).toEqual([]);
        }
        // No wider than the window, so nothing scrolls sideways.
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
      });
    }
  }
}
