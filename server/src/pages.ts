import favicon from "../../docs/brand/web/favicon.svg";
import lockup from "../../docs/brand/lockups/flarefs-horizontal.svg";
import lockupReversed from "../../docs/brand/lockups/flarefs-horizontal-reversed-transparent.svg";

/**
 * The pages FlareFS itself shows while someone signs in (ADR 0034): the
 * consent page, the command line's page, the pages that go on to the
 * provider or back to the app, and the error page. They carry the brand from `docs/brand/`,
 * whose SVGs the build inlines, and run no script: their Content Security
 * Policy allows only their own style, images as data URIs, and forms
 * posted back to this origin, and forbids framing. A browser holds the
 * redirects after a form's post to the policy's form-action as well, so the
 * command line's page, whose Cancel redirects, also allows where that goes.
 */

/** Deep Ink and Flare Gold (`docs/brand/GUIDELINES.md`). */
const INK = "#16233B";
const GOLD = "#FFC233";

/** An SVG as a data URI, so the page fetches nothing. */
function dataUri(svg: string): string {
  return `data:image/svg+xml;base64,${btoa(svg)}`;
}

const FAVICON = dataUri(favicon);

/** The logo, reversed on a dark page. It's one image with one name, so a screen reader says it once. */
const LOGO = `<picture><source media="(prefers-color-scheme: dark)" srcset="${dataUri(lockupReversed)}"><img src="${dataUri(lockup)}" alt="FlareFS"></picture>`;

/**
 * The pages' colours by role, light then dark. The dark ones are from
 * `docs/brand/INTERFACE.md`. The light ones are the pages' own
 * until they get the new look (#867).
 */
const COLOURS = `:root{color-scheme:light dark;--page:#f4f5f7;--raised:#fff;--ink:${INK};--edge:${INK};--action:${INK};--on-action:#fff;--focus:${GOLD};--warn-bg:transparent;--warn-ink:${INK};--warn-edge:${INK}}
@media (prefers-color-scheme:dark){:root{--page:#0f1829;--raised:#18243c;--ink:#eef2f9;--edge:#7e8ba6;--action:${GOLD};--on-action:${INK};--warn-bg:#3a2f12;--warn-ink:#ffe3a1;--warn-edge:${GOLD}}}`;

/** The form of a page that asks before a sign-in goes on. */
export interface SignInForm {
  /** The form's handle, which binds the answer to this browser. */
  readonly handle: string;
  /** Where the form posts. */
  readonly action: string;
}

/** What a consent page shows: the facts ADR 0034 requires, from the request's client. */
export interface ConsentPage extends SignInForm {
  /** The client's name, which it chose itself unless {@link ConsentPage.clientDomain} is set. */
  readonly clientName: string;
  /** For a client ID metadata document client, the domain its client ID is on. */
  readonly clientDomain?: string;
  /** Where the client's tokens will go. */
  readonly redirectHost: string;
  /** Whether that's this machine, where any program could be listening. */
  readonly redirectIsLoopback: boolean;
}

/**
 * Renders the consent page, with `headers` (the library's binding cookie and
 * anti-framing headers) added to. Its answers lead only to pages on this
 * origin: {@link signInNextPage} and {@link backToAppPage}.
 */
export function consentPage(page: ConsentPage, headers: Headers): Response {
  const name = `<strong><bdi>${escape(shownClientName(page.clientName))}</bdi></strong>`;
  const domain = page.clientDomain === undefined ? "" : `<p class="small">Its address is <strong>${escape(page.clientDomain)}</strong>.</p>`;
  const loopback = page.redirectIsLoopback
    ? `<p class="warn">It will send your access to a program on this computer. Allow it only if you just started that program.</p>`
    : "";
  const body = `<h1>Allow ${name} to read your files?</h1>
<p>${name} asks to read the files in the FlareFS Volumes you can use, for as long as you keep using it. If you allow it, you'll sign in next.</p>
${domain}
<p class="small">It will be sent to <strong>${escape(page.redirectHost)}</strong>.</p>
${loopback}
<form method="post" action="${escape(page.action)}">
<input type="hidden" name="handle" value="${escape(page.handle)}">
<button type="submit" name="decision" value="allow" class="primary">Allow</button>
<button type="submit" name="decision" value="deny">Deny</button>
</form>`;
  return render("Allow access to FlareFS?", body, 200, headers);
}

/**
 * The words of the command line's page, in one place, as they're to change
 * once a sign-in can also start outside the command line (ADR 0044).
 */
const COMMAND_LINE_WORDS = {
  title: "Sign in to the FlareFS command line?",
  /** HTML, for the commands' names. */
  asks: "The <strong>flarefs</strong> command line is asking to sign in as you, and will be able to use your files.",
  /** HTML, for the commands' names. */
  onlyIf:
    "Continue only if you've just run <strong>flarefs login</strong> yourself, on this computer or another. If you're asked to paste an address, paste it only into that command.",
  goOn: "Continue",
  cancel: "Cancel",
} as const;

/** What the command line's page needs: its form, and the Device that's signing in. */
export interface CommandLinePage extends SignInForm {
  /** The Device ID the sign-in gave, which the form sends back. */
  readonly device: string;
  /**
   * The client's redirect URI, where the browser goes if the answer is no or
   * the sign-in can't start. It becomes a form-action source, without which
   * the browser stops at the redirect. If the answer is yes, the browser goes
   * to {@link signInNextPage}, on this origin.
   */
  readonly redirectUri: string;
}

/**
 * Renders the page that `flarefs login` opens, which asks whether to go on
 * to the provider, with `headers` (the library's binding cookie and
 * anti-framing headers) added to.
 */
export function commandLinePage(page: CommandLinePage, headers: Headers): Response {
  const body = `<h1>${COMMAND_LINE_WORDS.title}</h1>
<p>${COMMAND_LINE_WORDS.asks}</p>
<p class="warn">${COMMAND_LINE_WORDS.onlyIf}</p>
<form method="post" action="${escape(page.action)}">
<input type="hidden" name="handle" value="${escape(page.handle)}">
<input type="hidden" name="device_id" value="${escape(page.device)}">
<button type="submit" name="decision" value="allow" class="primary">${COMMAND_LINE_WORDS.goOn}</button>
<button type="submit" name="decision" value="deny">${COMMAND_LINE_WORDS.cancel}</button>
</form>`;
  return render(COMMAND_LINE_WORDS.title, body, 200, headers, formSource(page.redirectUri));
}

/** The words of a page that goes on by itself. */
interface NextWords {
  readonly title: string;
  readonly link: string;
}

/** The words of the page that goes on to the provider. */
const NEXT_WORDS: NextWords = { title: "Taking you to sign in…", link: "Go to sign-in" };

/** The words of the page that goes back to the app. */
const BACK_WORDS: NextWords = { title: "Taking you back…", link: "Go back to the app" };

/** How long those pages stay up, so that they can be read. */
const NEXT_SECONDS = 2;

/** Renders the page that follows Continue or Allow, which goes on to the provider at `url`, with `headers` added to. */
export function signInNextPage(url: string, headers: Headers = new Headers()): Response {
  return nextPage(NEXT_WORDS, url, headers);
}

/**
 * Renders the page that follows Deny, or an Allow whose sign-in can't start,
 * which goes back to the app at `url`, with `headers` added to.
 */
export function backToAppPage(url: string, headers: Headers = new Headers()): Response {
  return nextPage(BACK_WORDS, url, headers);
}

/**
 * Renders a page that goes on to `url` by itself, with a link for a browser
 * that doesn't. That's a navigation of its own, so the form-action of the page
 * before doesn't apply to it, wherever `url` redirects.
 */
function nextPage(words: NextWords, url: string, headers: Headers): Response {
  const body = `<h1>${words.title}</h1>
<p><a href="${escape(url)}">${words.link}</a></p>`;
  return render(words.title, body, 200, headers, [], `<meta http-equiv="refresh" content="${String(NEXT_SECONDS)};url=${escape(url)}">\n`);
}

/** The most characters of a client's name to show, counted as a reader would. */
const MAX_NAME_CHARACTERS = 100;

/**
 * The most code points one character of a client's name may have. The longest
 * emoji have about 10. A character has no limit of its own, so without this
 * one a letter could carry enough marks to cover the page.
 */
const MAX_CHARACTER_CODE_POINTS = 16;

/**
 * An OAuth client's name, fit to show to a person. The client chose it, so
 * it could hold anything: control characters, line breaks and characters that
 * change the direction of text are taken out, a run of spaces becomes one,
 * and a long name is cut, between two characters. A name with nothing left to
 * see becomes "An app without a name".
 *
 * It's still text, to be escaped for HTML. Show it in a `<bdi>`, so that a
 * name written from right to left doesn't reorder the words around it.
 */
export function shownClientName(name: string): string {
  const clean = name
    .replace(/[\p{Cc}\p{Zl}\p{Zp}\p{Bidi_Control}]/gu, "")
    .replace(/\s+/g, " ")
    .trim();
  let shown = "";
  let characters = 0;
  let cut = false;
  for (const { segment } of new Intl.Segmenter("en", { granularity: "grapheme" }).segment(clean)) {
    // Leaving a character out can bring two spaces together.
    if (Array.from(segment).length > MAX_CHARACTER_CODE_POINTS || (segment === " " && shown.endsWith(" "))) {
      continue;
    }
    if (characters === MAX_NAME_CHARACTERS) {
      cut = true;
      break;
    }
    shown += segment;
    characters += 1;
  }
  // Joiners and the like are kept, as some scripts need them, but show nothing by themselves. Nor does U+2800, a Braille blank.
  if (!/[^\s\u2800\p{Default_Ignorable_Code_Point}]/u.test(shown)) {
    return "An app without a name";
  }
  return `${shown.trim()}${cut ? "…" : ""}`;
}

/** A link on a page, such as to sign in again. */
export interface PageLink {
  readonly href: string;
  readonly text: string;
}

/**
 * Renders a page saying how a sign-in ended: one that can't go on and has
 * nowhere safe to send the browser back to, or a sign-out. `link` offers
 * the next step, such as signing in again.
 */
export function errorPage(title: string, detail: string, status: number, headers: Headers = new Headers(), link?: PageLink): Response {
  const next = link === undefined ? "" : `\n<p><a href="${escape(link.href)}">${escape(link.text)}</a></p>`;
  const body = `<h1>${escape(title)}</h1>
<p>${escape(detail)}</p>${next}`;
  return render(title, body, status, headers);
}

/**
 * The form-action source for a URL a form's answer redirects to: its origin,
 * or for a custom scheme, which has none, the scheme. Nothing for a URL that
 * doesn't parse.
 */
function formSource(url: string): string[] {
  if (!URL.canParse(url)) {
    return [];
  }
  const parsed = new URL(url);
  return [parsed.protocol === "http:" || parsed.protocol === "https:" ? parsed.origin : parsed.protocol];
}

/** Renders a page of `body`, which its form may only post to this origin and `formAction`, with the HTML `head` in its head. */
function render(title: string, body: string, status: number, headers: Headers, formAction: readonly string[] = [], head = ""): Response {
  const nonce = btoa(String.fromCharCode(...crypto.getRandomValues(new Uint8Array(16))));
  const html = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="referrer" content="no-referrer">
<title>${escape(title)} · FlareFS</title>
${head}<link rel="icon" type="image/svg+xml" href="${FAVICON}">
<style nonce="${nonce}">
${COLOURS}
body{margin:0;background:var(--page);color:var(--ink);font-family:"Noto Sans",system-ui,-apple-system,"Segoe UI",sans-serif;line-height:1.5}
main{max-width:32rem;margin:4rem auto;padding:2rem;background:var(--raised);border-radius:12px;box-shadow:0 1px 3px rgba(22,35,59,.15)}
.logo{display:block;width:180px;margin:0 0 2rem}
.logo img{width:100%}
h1{font-size:1.35rem;margin:0 0 1rem}
strong{overflow-wrap:anywhere}
.small{font-size:.9rem}
.warn{border-left:4px solid var(--warn-edge);padding-left:.75rem;background:var(--warn-bg);color:var(--warn-ink)}
button{font:inherit;padding:.5rem 1.25rem;margin:1rem .5rem 0 0;border-radius:6px;border:1px solid var(--edge);background:var(--raised);color:var(--ink);cursor:pointer}
button.primary{border-color:var(--action);background:var(--action);color:var(--on-action)}
a{color:var(--ink);font-weight:600}
button.primary:focus-visible{outline:3px solid var(--focus);outline-offset:2px}
@media (prefers-color-scheme:dark){
.warn{padding:.5rem .75rem;border-radius:6px}
a:focus-visible,button:focus-visible{outline:3px solid var(--focus);outline-offset:2px}
}
</style>
</head>
<body>
<main>
<div class="logo">${LOGO}</div>
${body}
</main>
</body>
</html>`;
  const out = new Headers(headers);
  out.set("Content-Type", "text/html; charset=utf-8");
  out.set(
    "Content-Security-Policy",
    `default-src 'none'; style-src 'nonce-${nonce}'; img-src data:; form-action ${["'self'", ...new Set(formAction)].join(" ")}; frame-ancestors 'none'; base-uri 'none'`,
  );
  out.set("X-Frame-Options", "DENY");
  out.set("X-Content-Type-Options", "nosniff");
  out.set("Referrer-Policy", "no-referrer");
  out.set("Cache-Control", "no-store");
  return new Response(html, { status, headers: out });
}

/** Escapes text for HTML, in content and in quoted attributes. */
export function escape(text: string): string {
  return text.replace(/[&<>"']/g, (c) => `&#${String(c.charCodeAt(0))};`);
}
