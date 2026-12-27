// The pages the Worker shows by itself: signing in and out, giving an agent
// access, and errors. app.js draws them. They run no script, so
// light or dark follows the browser's setting.

const SIGN_IN_SCREENS = {
  "Signing in": { "in": "Sign in", "in-kept": "Sign in, box ticked last time", out: "Signed out", "in-cancelled": "Refused or cancelled", "in-late": "Took too long", "in-unfinished": "Couldn't be finished", "in-app": "Started wrongly by another app", broken: "FlareFS isn't working" },
  "Giving an agent access": { consent: "An agent on this computer", "consent-site": "An agent on a website", "consent-long": "A very long name" },
};
const small = (title, body) => `<div class="w-page"><header class="a-top"><div class="in"><span class="logo">${logo()}</span></div></header><main class="w-body"><h1>${title}</h1>${body}</main></div>`;
const signIn = (ticked) => small("Sign in to FlareFS", `<form><label class="keep"><input type="checkbox" data-k="keep" aria-describedby="keep-hint" ${ticked ? "checked" : ""}><span>Keep me signed in on this browser</span></label>
  <p id="keep-hint" class="muted">If you leave this unticked, you're signed out when you close the browser, or after 12 hours.</p>${to("Sign in", "start", "main")}</form>
  <p class="w-more muted">On a shared computer, use a private window, and close it when you've finished.</p>`);
const ended = (title, text, why = "", next = to("Sign in again", "in", "main")) => small(title, `<p>${text}</p>${next}${why ? support(why, { copy: false }) : ""}`);
function consentPage(name, where, { site = "", warn = "" } = {}) {
  return small(`Allow ${name} to read your files?`, `<p>It could read every file in the FlareFS Volumes you can use, for as long as you keep using it. Where you can edit, that includes earlier versions and deleted files. It can't change or delete anything.</p>
  <p>It could also see the emails of other people who have files open and, where you can edit, of those who saved or deleted them.</p>
  <dl class="facts"><dt>Its name</dt><dd>${name}<br><span class="muted">It chose this name, and FlareFS hasn't checked it</span></dd>${site ? `<dt>Its address</dt><dd>${site}</dd>` : ""}<dt>Access goes to</dt><dd>${where}</dd></dl>
  ${warn ? `<p class="note">${warn}</p>` : ""}
  <form class="btns">${btn("Allow", "Allow", "main")}${btn("Deny", "Deny")}</form><p class="w-more muted">If you allow it, you'll sign in next.</p>`);
}
const SIGN_IN_PAGES = {
  "in": () => signIn(false),
  "in-kept": () => signIn(true),
  out: () => ended("You've signed out", "You're signed out of FlareFS in this browser. You may still be signed in to the account you used, so on a shared computer, sign out of that too."),
  "in-cancelled": () => ended("You weren't signed in", "The sign-in was refused or cancelled.", "Sign-in refused (access_denied)"),
  "in-late": () => ended("This sign-in can't go on", "It didn't start in this browser, or it took too long.", "Sign-in not recognised (state-mismatch)"),
  "in-unfinished": () => ended("You weren't signed in", "Something went wrong while finishing the sign-in. Try again in a minute.", "Sign-in not finished (exchange-refused, 400)"),
  "in-app": () => ended("This sign-in can't go on", "The app you came from didn't ask in the right way. Go back to it and start again.", "Request refused (invalid redirect URI)", ""),
  broken: () => ended("FlareFS isn't working right now", "This isn't because of anything you did. Try again in a few minutes.", "Unexpected error (500)", to("Try again", "start", "main")),
  consent: () => consentPage("Report helper", 'A program on this computer<br><span class="muted">127.0.0.1</span>', { warn: "<strong>Allow this only if you just started that program.</strong> Any program on this computer could be asking." }),
  "consent-site": () => consentPage("Report helper", "reports.example.com", { site: "reports.example.com" }),
  "consent-long": () => consentPage("Quarterly-Compliance-Reporting-And-Document-Summary-Assistant-For-Harbour-Redevelopment", "summaries.example.net"),
};
