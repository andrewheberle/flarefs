// The public lanes board. It reads board.json, which the Lanes board workflow
// writes to the lanes-board branch, straight from GitHub, so a change to the
// data needs no build of this site. lanes.py board --public makes the file.
"use strict";
{
const DATA = "https://raw.githubusercontent.com/andrewheberle/flarefs/lanes-board/board.json";
const REPO = "https://github.com/andrewheberle/flarefs/";
// GitHub's file server caches for 5 minutes, so asking more often shows nothing new.
const EVERY = 2 * 60000;
// Minutes until the page explains the data's age. It's usually a quiet spell, as the workflow's timer can be hours late.
const OLD = 45;
const STEPS = ["Build", "Checks", "Queue", "Review", "Merge"];
// The step each stage of lanes.py is at, how to say it, and whether something has gone wrong
const STAGE = {
  building: [0, "Being built"], checks: [1, "Waiting for CI"], fix: [1, "Checks failing", true],
  queue: [2, "Queued for CodeRabbit"], unqueued: [2, "Not queued for review"],
  release: [2, "Waiting, as a release is taking only fixes"],
  reviewing: [3, "CodeRabbit is reviewing"], loop: [3, "Working through its review"],
  update: [4, "Taking in main"], stacked: [4, "Waits for the PR it's stacked on"],
};
const YOURS = { merge: "Ready to merge", decision: "Needs the maintainer's decision" };
const $ = (id) => document.getElementById(id);
let data = null, failed = false;

// Everything shown comes from GitHub, so it only ever becomes text
const h = (tag, props, ...kids) => {
  const el = Object.assign(document.createElement(tag), props);
  el.append(...kids.flat().filter((k) => k != null && k !== false));
  return el;
};
const whole = (n) => Number.isSafeInteger(n) && n > 0;
// An outside PR has no title in the data, so it shows as its number only
const link = (x) => {
  const n = Number(x.pr ?? x.issue), title = typeof x.title === "string" ? x.title : "";
  if (!whole(n)) return h("span", {}, title);
  return h("a", { href: REPO + (x.pr != null ? "pull/" : "issues/") + n }, title ? `#${n} ${title}` : `#${n}`);
};
const list = (a) => (Array.isArray(a) ? a.filter((x) => x != null) : []);
const time = (t) => { const d = new Date(t); return Number.isNaN(d.getTime()) ? null : d; };
const clock = (t) => time(t)?.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) ?? "?";
const mins = (t) => Math.round(((time(t)?.getTime() ?? Date.now()) - Date.now()) / 60000);
const ago = (m) => (m < 1 ? "just now" : m < 60 ? `${m} min ago` : m < 1440 ? `${Math.floor(m / 60)} h ago` : `${Math.floor(m / 1440)} days ago`);
const rows = (items, more) => h("ul", { className: "rows" }, items.map((x) => h("li", {}, link(x), more ? h("p", { className: "soft" }, more(x)) : null)));
const fold = (label, ...kids) => h("details", {}, h("summary", {}, label), kids);

function lane(x) {
  const [at, said, wrong] = STAGE[x.stage] ?? [0, String(x.stage)];
  const issues = list(x.issues).map(Number).filter((n) => whole(n) && x.pr != null && n !== Number(x.pr)).map((n) => `#${n}`).join(", ");
  return h("div", { className: "lane" },
    h("div", {}, link(x), h("p", { className: "soft" }, said, issues && `, for ${issues}`, x.by_hand === true && " (by hand)")),
    h("ol", { className: "track", ariaLabel: said }, STEPS.map((s, i) => h("li", { className: i < at ? "done" : i === at ? (wrong ? "now wrong" : "now") : "" }, s))));
}

function draw() {
  if (!data) return;
  const yours = list(data.yours).filter((y) => y.stage !== "bot"), bots = list(data.yours).filter((y) => y.stage === "bot");
  const grill = list(data.grill), waiting = [...yours.map((y) => [YOURS[y.stage] ?? "Waiting", y]), ...grill.map((g) => ["Ready to grill", g])];
  const old = -mins(data.at);
  $("when").textContent = failed ? `Can't fetch the board's data. This is from ${ago(old)}.` : `Updated ${ago(old)}`;
  $("stale").hidden = old < OLD;
  // When the fetch fails there may be newer data, so it can't say that nothing has happened since
  $("stale").firstElementChild.textContent = `This is how things stood at ${clock(data.at)}, ${ago(old)}.` + (failed ? ""
    : " Nothing on GitHub has started an update since. Some changes, such as a \"blocked by\" link, don't start one, and may not show yet.");

  const you = $("you");
  you.hidden = false;
  you.className = waiting.length ? "" : "calm";
  you.replaceChildren(h("div", { className: "wrap" }, waiting.length
    ? [h("p", { className: "count", ariaLabel: `${waiting.length} waiting on the maintainer` }, String(waiting.length)),
       h("div", {}, h("h2", {}, "Waiting on the maintainer"), h("ul", {}, waiting.map(([why, x]) => h("li", {}, h("b", {}, why), link(x)))))]
    : h("h2", { className: "alone" }, "Nothing is waiting on the maintainer")));

  const under = list(data.underway), queue = list(data.queue), next = list(data.next), held = list(data.held), merged = list(data.merged), notes = list(data.notes);
  const wait = mins(data.slot);
  // Redrawn each minute, so remember which lists are open
  const open = [...document.querySelectorAll("details[open]")].map((d) => d.dataset.k);
  const board = $("board");
  board.hidden = false;
  board.replaceChildren(
    h("section", {}, h("h2", {}, under.length === 1 ? "1 lane open" : `${under.length} lanes open`),
      under.length ? under.map(lane) : h("p", { className: "soft" }, "Nothing is being worked on.")),
    h("div", { className: "cols" },
      h("section", {}, h("h2", {}, "Reviews"),
        h("p", { className: "slot" }, wait > 0 ? `Next slot in ${wait} min, at ${clock(data.slot)}` : "A review slot is free"),
        queue.length ? rows(queue) : h("p", { className: "soft" }, "No PR is waiting for one.")),
      h("section", {}, h("h2", {}, "Can start next"),
        next.length ? rows(next) : h("p", { className: "soft" }, "Every ready issue is held back."),
        held.length > 0 && fold(`${held.length} held back`, rows(held, (x) => String(x.why)))),
      h("section", {}, h("h2", {}, "Merged in the past day"),
        merged.length ? rows(merged.slice(0, 4), (m) => ago(-mins(m.at))) : h("p", { className: "soft" }, "Nothing yet."),
        merged.length > 4 && fold(`${merged.length - 4} more`, rows(merged.slice(4), (m) => ago(-mins(m.at))))),
      h("section", {}, h("h2", {}, "Also"),
        h("p", { className: "soft" }, `${Number(data.to_prepare) || 0} issues or families still to prepare for grilling.`),
        bots.length > 0 && fold(`${bots.length} dependency update${bots.length > 1 ? "s" : ""} to merge`, rows(bots)),
        notes.length > 0 && fold(`${notes.length} thing${notes.length > 1 ? "s" : ""} to check`, h("ul", { className: "rows" }, notes.map((n) => h("li", {}, String(n))))))));
  document.querySelectorAll("details").forEach((d) => {
    d.dataset.k = d.firstElementChild.textContent.replace(/\d+/, "");
    d.open = open.includes(d.dataset.k);
  });
}

// What the workflow wrote, or null if it isn't the board's data
function valid(x) {
  return x && typeof x === "object" && !Array.isArray(x) && typeof x.at === "string" && time(x.at) ? x : null;
}

async function load() {
  try {
    const res = await fetch(DATA, { credentials: "omit", signal: AbortSignal.timeout(20000) });
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    const got = valid(await res.json());
    if (!got) throw new Error("not the board's data");
    data = got;
    failed = false;
  } catch {
    failed = true;
    if (!data) $("when").textContent = "Can't fetch the board's data. It tries again in 2 minutes.";
  }
  draw();
}

load();
setInterval(load, EVERY);
setInterval(draw, 60000);
}
