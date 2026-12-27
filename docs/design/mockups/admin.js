// The admin page's screens. app.js draws them, and holds what they share with
// the file browser. All data is invented, and the key works nowhere.

const ACCOUNTS = [
  { name: "nightly-backup", use: "Takes Backups, and nothing else", on: ["Projects, can view", "Finance, can view"], keys: [{ id: "3f9a61c07be2d845", made: "14 Jan 2026 by dee@example.com", ends: "14 Jan 2027", soon: "18 days left" }] },
  { name: "ci", use: "Mounts Volumes", on: ["Projects, can edit"], keys: [{ id: "b27c04e9518fa3d6", made: "2 Mar 2026", ends: "2 Mar 2027" }, { id: "90d5e1b8a4427cf3", made: "21 Dec 2026 by ana@example.com", ends: "21 Dec 2027" }] },
  { name: "report-agent", use: "Reads Volumes as an agent (MCP)", on: [], keys: [{ id: "c81e7740ad96b25f", made: "9 Nov 2026 by ana@example.com", ends: "7 Feb 2027" }] },
  { name: "old-scanner", use: "Mounts Volumes", on: ["Finance, can edit"], keys: [] },
];
const DEVICE = "5c1f8e02b7d94a36a0e3d4417f6b92c8";
const GRANTS = [
  { id: "g1", who: "ben@example.com", client: "FlareFS on a computer", device: DEVICE, made: "4 Nov 2026, 8:12 am" },
  { id: "g2", who: "ben@example.com", client: "FlareFS on a computer", device: "e94b70d1265c4f8fb3a80c97d21e5f64", made: "16 Dec 2026, 1:40 pm" },
  { id: "g3", who: "ben@example.com", client: "FlareFS web app", device: null, made: "22 Dec 2026, 9:05 am" },
  { id: "g7", who: "ben@example.com", client: "Agent that calls itself Report helper", agent: true, device: null, made: "23 Dec 2026, 2:16 pm" },
  { id: "g4", who: "reception@example.com", client: "FlareFS on a computer", device: DEVICE, made: "19 Dec 2026, 7:58 am" },
  { id: "g5", who: "ana@example.com", client: "FlareFS web app", device: null, made: "27 Dec 2026, 8:31 am" },
  { id: "g6", who: "ana@example.com", client: "FlareFS on a computer", device: "17a6c3f05e2b4d98812fd06be47c39a5", made: "3 Oct 2026, 10:22 am" },
];
// Everyone with a Grant or named on a Volume, and how many Grants they have.
const PEOPLE = [["ana", 2], ["ben", 4], ["chloe", 0], ["dee", 3], ["reception", 1], ["tim.wojciechowski", 3],
  ..."amara.osei bridget.lund carlos.mendes dana.whitlock edwin.tran farah.aziz greta.holm hugo.pereira imogen.shaw jonas.keller keiko.mori leon.abara maya.lindqvist nadia.rahman oscar.quinn petra.novak quentin.hale rosa.delgado samir.khoury tessa.byrne umar.farouk vera.olsen walter.ngata xenia.popov yusuf.demir zoe.marchetti alan.birch beth.corrigan colin.dray daria.volkova elias.stone fiona.mcrae gita.menon harold.finch iris.okafor jamal.reid kirsten.vale lars.eklund mina.sato noel.hartley olive.trent paul.szabo".split(" ").map((x, i) => [x, [1, 2, 1, 3, 2][i % 5]])]
  .map(([x, n]) => ({ who: `${x}@example.com`, n })).sort((a, b) => a.who.localeCompare(b.who));
const KEY = `flarefs_sa_${"0123456789abcdef".repeat(2)}_example-only-this-key-works-nowhere-00000000`;

const ADMIN_SCREENS = {
  "Admin: Volumes": { admin: "Volumes", "admin-live": "Live figures", "admin-loading": "Loading", "admin-failed": "Couldn't load", "admin-gone": "Page changed by an update", "admin-not": "Not an admin" },
  "Admin: Service accounts": { accounts: "Service accounts", "accounts-none": "None yet", "accounts-loading": "Loading", "accounts-failed": "Couldn't load", "accounts-old": "Sign-in too old for changes", "accounts-made": "After saving a new key", "accounts-lost": "New key's reply lost", "accounts-key-gone": "After revoking a key", "accounts-gone": "After revoking an account" },
  "Service account dialogs": { "account-new": "New service account", "account-taken": "Name already taken", "account-refused": "Not allowed to make it", "key-new": "New key", "key-refused": "Not allowed to make the key", "key-shown": "The new key, shown once", "key-revoke": "Revoke a key", "account-revoke": "Revoke an account", "account-stale": "Sign-in ran out in a dialog" },
  "Admin: Grants": { grants: "Everyone", "grants-find": "Finding someone by part of a name", "grants-nobody": "Nobody matches", "grants-loading": "Loading", "grants-failed": "Couldn't load", "grants-person": "A person's Grants", "grants-device": "A Device's Grants", "grants-self": "Your own Grants", "grants-none": "No Grants", "grants-old": "Sign-in too old for changes", "grants-one-gone": "After revoking one", "grants-gone": "After revoking all of a person's", "grants-device-gone": "After revoking all on a Device" },
  "Grant dialogs": { "grant-revoke": "Revoke one", "grants-revoke": "Revoke all of a person's", "grants-revoke-device": "Revoke all on a Device", "grants-revoke-self": "Revoke all of your own", "grant-failed": "Couldn't revoke" },
};
// The page behind each dialog, and what it's about when opened from the menu.
const BEHIND = {
  "account-new": ["accounts"], "account-taken": ["accounts"], "account-refused": ["accounts"], "key-new": ["accounts", "nightly-backup"], "key-refused": ["accounts", "old-scanner"], "key-shown": ["accounts", "nightly-backup"], "key-revoke": ["accounts", "ci/b27c04e9518fa3d6"], "account-revoke": ["accounts", "ci"], "account-stale": ["accounts-old", "ci"],
  "grant-revoke": ["grants-person", "g1"], "grants-revoke": ["grants-person", "ben@example.com"], "grants-revoke-device": ["grants-device"], "grants-revoke-self": ["grants-self", "ana@example.com"], "grant-failed": ["grants-person", "g1"],
};
const about = () => s.about ?? BEHIND[s.screen]?.[1] ?? null;
const ask = (label, screen, on, cls = "", said = "") => `<button type="button" class="btn ${cls}" data-go="${screen}" data-about="${on}" ${said ? `aria-label="${said}"` : ""}>${label}</button>`;

const SECTIONS = { Volumes: "admin", "Service accounts": "accounts", Grants: "grants" };
const adminPage = (tab, body, end = "", title = tab) => `${head(to("Back to files", "start"))}
  <nav class="a-admin" aria-label="Admin"><div class="in"><strong>Admin</strong>${Object.entries(SECTIONS).map(([x, id]) => `<button type="button" data-go="${id}" ${x === tab ? 'aria-current="page"' : ""}>${x}</button>`).join("")}</div></nav>
  <main class="a-body">${title === tab ? "" : `<nav class="a-crumbs" aria-label="Back"><button type="button" data-go="${SECTIONS[tab]}" data-back>${tab}</button> /</nav>`}<div class="a-head"><h1>${title}</h1>${end}</div>${body}</main>`;
const lead = (text) => `<p class="lead muted">${text}</p>`;
const done = (text) => `<p class="state done" role="status"><span>${text}</span></p>`;
const again = () => `<div class="state lock"><div><p><strong>Sign in again to make changes.</strong> Changes need a sign-in from the last hour. You'll come back to this page.</p>${btn("Sign in again", "Sign in again", "main")}</div></div>`;

// ---- Volumes
const facts = (v) => `<dl class="facts"><dt>Size</dt><dd>${v.size}</dd><dt>Can edit</dt><dd>${v.users.join("<br>")}</dd><dt>Can view</dt><dd>${v.viewers.join("<br>") || "Nobody else"}</dd></dl>`;
const live = (v) => `<dl class="facts"><dt>Used space</dt><dd>${v.used}</dd><dt>Lost chunks</dt><dd>${v.lost}</dd><dt>Last clean-up</dt><dd>${v.gc}</dd><dt>Connected now</dt><dd>${v.on.join("<br>") || "Nobody"}</dd>${v.dropped ? `<dt>Connection dropped</dt><dd>${v.dropped}<br><span class="muted">May come back in the next minute or so</span></dd>` : ""}</dl>`;
const volume = (v) => `<section class="a-vol"><h2>${v.label}</h2>${facts(v)}${s.live.has(v.id) || s.screen === "admin-live" ? `<div class="live">${live(v)}</div>` : `<div><button type="button" class="btn" data-live="${v.id}" aria-label="Show live figures for ${v.label}">Show live figures</button></div>${v.hint ? "" : `<p class="note live-note">If nobody has used this Volume yet, showing its figures stores it near you for good, rather than near the people who'll use it.</p>`}`}</section>`;
const CONFIG = lead("Sizes and who can use a Volume are set in the Worker's config.");

// ---- Service accounts
const LEAD = lead("For scripts, scheduled Backups and agents, which have no person to sign in.");
const make = () => to("New service account", "account-new", "main", "plus");
function account(a, { gone = null, old = false, fresh = null } = {}) {
  const keys = [...a.keys.filter((k) => k.id !== gone), ...(fresh === a.name ? [{ id: "6e02d9f7c3b1584a", made: "today by ana@example.com", ends: "27 Dec 2027", fresh: true }] : [])], full = keys.length > 1;
  return `<section class="a-vol a-acct"><div><h2>${a.name}</h2><p class="muted">${a.use}</p></div><div class="mid">
    <dl class="facts"><dt>Volumes</dt><dd>${a.on.join("<br>") || "None yet"}</dd></dl>
    ${a.on.length ? "" : `<p class="note">This account can't reach anything yet. Add <strong>svc:${a.name}</strong> to a Volume in the Worker's config.</p>`}
    <div><h3>Keys</h3>${keys.length ? `<ul class="rows">${keys.map((k) => `<li><div>Expires ${k.ends}${k.soon ? ` <span class="tag warn">${k.soon}</span>` : ""}${k.fresh ? ` <span class="tag">New</span>` : ""}<br><span class="muted">Made ${k.made}. ID ${k.id}</span></div>${old ? "" : ask("Revoke", "key-revoke", `${a.name}/${k.id}`, "bad", `Revoke the key that expires ${k.ends}`)}</li>`).join("")}</ul>` : `<p>None, so nothing can use this account.</p>`}</div>
    ${old ? "" : `<div class="btns">${full ? "" : ask("New key", "key-new", a.name, "", `New key for ${a.name}`)}${ask("Revoke account", "account-revoke", a.name, "bad", `Revoke account ${a.name}`)}</div>${full ? `<p class="muted">An account can have two keys at most. Revoke one to make another.</p>` : ""}`}
  </div></section>`;
}
const accountsPage = (note = "", opts = {}, list = ACCOUNTS) => adminPage("Service accounts", `${LEAD}${note}${list.map((a) => account(a, opts)).join("")}`, opts.old ? "" : make());
const LATER = "It can take a minute or two to apply everywhere.";

// ---- Grants
const PER_PAGE = 20;
const many = (n) => (n === 0 ? "No Grants" : n === 1 ? "1 Grant" : `${n} Grants`);
const who = (x, more, label = x) => `<li><button type="button" data-who="${x}"><span>${label}</span><span class="muted">${more}</span></button></li>`;
// The people who match what's typed. It's redrawn as someone types, apart
// from the field.
function people() {
  const q = s.q.trim().toLowerCase(), list = PEOPLE.filter((x) => x.who.includes(q)), pages = Math.max(1, Math.ceil(list.length / PER_PAGE)), at = Math.min(s.pg, pages - 1), first = at * PER_PAGE;
  if (/^[0-9a-f]{32}$/.test(q)) return `<p class="muted" role="status">That's a Device ID.</p><ul class="people">${who(q, "Show its Grants", `Device ${q.slice(0, 8)}…`)}</ul>`;
  if (list.length === 0) return /^\S+@\S+\.\S+$/.test(q) ? `<p class="muted" role="status">${q} isn't in the list.</p><ul class="people">${who(q, "Look anyway")}</ul>` : blank(`Nobody matches "${q}"`, "Try fewer letters, or another part of their email. If you know the whole email or the Device ID, type that.");
  const range = pages > 1 ? `${first + 1} to ${Math.min(first + PER_PAGE, list.length)} of ${list.length}` : `${list.length}`;
  const turn = (label, n, no) => `<button type="button" class="btn" data-pg="${n}" ${no ? "disabled" : ""}>${label}</button>`;
  return `<p class="muted" role="status">${range} ${list.length === 1 ? "person" : "people"}</p><ul class="people">${list.slice(first, first + PER_PAGE).map((x) => who(x.who, many(x.n))).join("")}</ul>${pages > 1 ? `<nav class="turn" aria-label="Pages">${turn("Previous", at - 1, at === 0)}<span>Page ${at + 1} of ${pages}</span>${turn("Next", at + 1, at === pages - 1)}</nav>` : ""}`;
}
const LEAD_GRANTS = lead("A Grant lets one client act for someone: a computer, this web app or an agent. Revoke one to cut that client off.");
const everyone = () => adminPage("Grants", `${LEAD_GRANTS}<form class="find" role="search"><div class="field"><label for="find">Find by any part of an email, or a Device ID</label><input id="find" data-k="find" type="text" value="${s.q}" autocomplete="off" autocapitalize="none" spellcheck="false"></div></form><div id="people">${people()}</div>`);
const row = (g, old, byDevice) => `<li><div><strong>${byDevice ? g.who : g.client}</strong><br><span class="muted">Made ${g.made}${byDevice ? `, ${g.client}` : ""}${!byDevice && g.device ? `<br>Device <span class="id">${g.device}</span>` : ""}</span></div>${old ? "" : ask("Revoke", "grant-revoke", g.id, "bad", `Revoke ${byDevice ? g.who : g.client}, made ${g.made}`)}</li>`;
// Someone's Grants. Those not written out above are made up from their number.
const of = (x) => { const own = GRANTS.filter((g) => g.who === x), n = PEOPLE.find((y) => y.who === x)?.n ?? 0; return own.length ? own : Array.from({ length: n }, (_, i) => ({ id: `${x}#${i}`, who: x, client: i === 1 ? "FlareFS web app" : "FlareFS on a computer", device: i === 1 ? null : `${i}d3b86e4f07a4c1295be60d8f27a91c${i}`, made: `${[14, 3, 21][i]} ${["Oct", "Dec", "Dec"][i]} 2026, 9:${20 + i} am` })); };
const grantOf = (id) => GRANTS.find((g) => g.id === id) ?? of(String(id).split("#")[0]).find((g) => g.id === id) ?? GRANTS[0];
const whose = () => s.who ?? ({ "grants-self": "ana@example.com", "grants-revoke-self": "ana@example.com", "grants-none": "chloe@example.com" })[s.screen] ?? "ben@example.com";
const person = (list, { old = false, note = "" } = {}) => adminPage("Grants", `${note}<ul class="rows">${list.map((g) => row(g, old, false)).join("")}</ul>`, old || !list.length ? "" : ask(list.length > 1 ? `Revoke all ${list.length}` : "Revoke all", whose() === "ana@example.com" ? "grants-revoke-self" : "grants-revoke", whose(), "bad"), whose());
const device = (body, end = "") => adminPage("Grants", body, end, `Device ${DEVICE.slice(0, 8)}…`);

const ADMIN_PAGES = {
  admin: () => adminPage("Volumes", `${CONFIG}${VOLUMES.map(volume).join("")}`),
  "admin-live": () => adminPage("Volumes", `${CONFIG}${VOLUMES.map(volume).join("")}`),
  "admin-loading": () => adminPage("Volumes", `<p class="lead muted" role="status">Loading the Volumes…</p>${ghosts(4)}`),
  "admin-failed": () => adminPage("Volumes", trouble("The Volumes couldn't be loaded. Try again in a minute.", to("Try again", "admin", "main"), support("Error 500, loading the Volumes for the admin page"))),
  "admin-gone": () => `${head(to("Back to files", "start"))}<main class="a-body"><h1>FlareFS has been updated</h1>${trouble("Reload to get the new version of this page.", to("Reload", "admin", "main"))}</main>`,
  "admin-not": () => PAGES.nowhere(),
  accounts: () => accountsPage(),
  "accounts-none": () => adminPage("Service accounts", blank("No service accounts yet", "Make one for each script, scheduled Backup or agent that needs to use a Volume without a person signing in.", make())),
  "accounts-loading": () => adminPage("Service accounts", `<p class="lead muted" role="status">Loading the service accounts…</p>${ghosts(4)}`),
  "accounts-failed": () => adminPage("Service accounts", trouble("The service accounts couldn't be loaded. FlareFS took too long to answer.", to("Try again", "accounts", "main"), support("No answer after 30 seconds, loading the service accounts", { ref: false }))),
  "accounts-old": () => accountsPage(again(), { old: true }),
  "accounts-made": () => { const name = about() ?? "nightly-backup"; const made = !ACCOUNTS.some((a) => a.name === name);
    if (made) return accountsPage(done(`<strong>${name} is ready.</strong> Wait a minute before using its key, as it can be refused until then.`), { fresh: name }, [{ name, use: "Mounts Volumes", on: [], keys: [] }, ...ACCOUNTS]);
    return accountsPage(done(`<strong>${name} has a new key.</strong> Wait a minute before using it, as it can be refused until then. Once it works everywhere it's needed, revoke the old one.`), { fresh: name }); },
  "accounts-lost": () => accountsPage(`<div class="state lock" role="alert"><div><p><strong>The connection dropped before the new key arrived.</strong> The key was made for nightly-backup, but nobody has seen it and it can't be shown again. Revoke it, then make another.</p>${ask("Revoke that key", "key-revoke", "nightly-backup/6e02d9f7c3b1584a", "main")}</div></div>`, { fresh: "nightly-backup" }),
  "accounts-key-gone": () => { const [name, id] = (about() ?? "ci/b27c04e9518fa3d6").split("/"); return accountsPage(done(`<strong>Revoked a key of ${name}</strong> and closed 1 Session. ${LATER}`), { gone: id }); },
  "accounts-gone": () => { const name = about() ?? "ci"; return accountsPage(done(`<strong>Revoked ${name}</strong> and closed 1 Session. ${LATER} You can take <strong>svc:${name}</strong> out of the Worker's config.`), {}, ACCOUNTS.filter((a) => a.name !== name)); },
  grants: everyone,
  "grants-find": everyone,
  "grants-nobody": everyone,
  "grants-loading": () => adminPage("Grants", `<p class="lead muted" role="status">Loading everyone with a Grant…</p>${ghosts(6)}`),
  "grants-failed": () => adminPage("Grants", trouble("The list of people couldn't be loaded. Try again in a minute.", to("Try again", "grants", "main"), support("Error 500, loading everyone with a Grant"))),
  "grants-person": () => person(of(whose())),
  "grants-self": () => person(of(whose()), { note: `<p class="note">These are your own. One of them is this browser's.</p>` }),
  "grants-device": () => device(`<p class="lead id muted">${DEVICE}</p><ul class="rows">${GRANTS.filter((g) => g.device === DEVICE).map((g) => row(g, false, true)).join("")}</ul>`, ask("Revoke all 2", "grants-revoke-device", DEVICE, "bad")),
  "grants-none": () => adminPage("Grants", blank("No Grants", "They may still be connected, as a connection can outlast its Grant. Revoking closes any that are open.", ask("Revoke anyway", "grants-revoke", whose(), "bad")), "", whose()),
  "grants-old": () => person(of(whose()), { old: true, note: again() }),
  "grants-one-gone": () => { const g = grantOf(about()), rest = of(g.who).filter((x) => x.id !== g.id); s.who = g.who; return person(rest, { note: `${done(`<strong>Revoked 1 Grant</strong> and closed 1 Session. ${LATER}`)}${rest.length ? "" : `<p class="muted">No Grants left.</p>`}` }); },
  "grants-gone": () => { const n = of(whose()).length; return adminPage("Grants", done(`${n ? `<strong>Revoked ${many(n)}</strong> and closed 2 Sessions.` : "<strong>Closed 1 Session.</strong> There were no Grants to revoke."} If they signed in during the last few minutes, look again soon, as a new Grant can take a while to appear.`), "", whose()); },
  "grants-device-gone": () => device(done(`<strong>Revoked 2 Grants</strong> and closed 2 Sessions. ${LATER}`)),
};

// ---- Dialogs
const DAYS = `<div class="field"><label for="days">Key lasts</label><select id="days" data-k="days"><option>30 days, until 26 Jan 2027</option><option>90 days, until 27 Mar 2027</option><option selected>1 year, until 27 Dec 2027</option></select><p class="muted">A year is the most.</p></div>`;
const USES = [["Mount Volumes", "For scripts, CI and servers"], ["Read Volumes as an agent", "Through the MCP server"], ["Both of those", ""], ["Take Backups", "Encrypted copies, and nothing else"]];
function newAccount({ value = "", wrong = "", use = 0, refused = "" } = {}) {
  return dialog("New service account", `${refused}${field(value, wrong)}<p class="muted under">Lower-case letters, digits and dashes, 32 at most.</p>
    <fieldset class="uses"><legend>What it can do</legend>${USES.map(([x, more], i) => `<label><input type="radio" name="use" value="${i}" ${i === use ? "checked" : ""}><span>${x}${more ? `<br><span class="muted">${more}</span>` : ""}</span></label>`).join("")}</fieldset>${DAYS}`, `${cancel()}${to("Create", "key-shown", "main").replace("<button ", '<button data-about="ci-nightly" ')}`);
}
const typed = (label, want) => `<div class="field"><label for="new-name">${label}</label><input id="new-name" data-k="name" data-want="${want}" type="text" value="" autocomplete="off" autocapitalize="none" spellcheck="false"></div>`;
const sure = (label, screen, on, locked = false) => `<button type="button" class="btn sure" data-go="${screen}" data-about="${on}" ${locked ? "disabled" : ""}>${label}</button>`;
const refusedBy = (text) => `<div class="state lock" role="alert"><p>${text}</p></div>`;
const STAYS = "<li>Changes not uploaded yet stay on their computer.</li><li>Downloads can go on for up to an hour.</li>";
const backIn = (who) => `<li>${who} can sign in again while a Volume lists them.</li>`;
const stops = (does, not) => `<p>${does}</p><div><h3>What it doesn't stop</h3><ul class="points">${not}</ul></div>`;
const oneGrant = (failed = "") => { const g = grantOf(about()), self = g.who === "ana@example.com", web = g.client === "FlareFS web app";
  return dialog("Revoke this Grant?", `${failed}<p><strong>${g.client}</strong>, made ${g.made} by ${g.who}.</p>${self && web ? refusedBy("This may be the browser you're using. If it is, you'll be signed out.") : ""}${stops(web ? "That browser is signed out at once, and its uploads stop." : g.agent ? "The agent can't read anything more." : "Its Volumes disconnect at once, and files it has open are unlocked.", g.agent ? backIn("They") : web ? `<li>Downloads can go on for a minute or two.</li>${backIn(self ? "You" : "They")}` : `${STAYS}${backIn(self ? "You" : "They")}`)}`, `${cancel()}${sure("Revoke Grant", "grants-one-gone", g.id)}`); };

const ADMIN_DIALOGS = {
  "account-new": () => newAccount(),
  "account-taken": () => newAccount({ value: "ci", wrong: "There's already a service account called ci. Choose another name." }),
  "account-refused": () => newAccount({ value: "payroll-sync", refused: refusedBy("<strong>Nothing was made.</strong> The config already lists svc:payroll-sync on Finance, where it can edit and you can only view. Ask an admin who can edit Finance to make it.") }),
  "key-new": () => { const a = ACCOUNTS.find((x) => x.name === about()); return dialog(`New key for ${about()}`, `${a?.keys.length ? "<p>The key it has now keeps working until you revoke it or it expires.</p>" : ""}${DAYS}`, `${cancel()}${ask("Make key", "key-shown", about(), "main")}`); },
  "key-refused": () => dialog(`New key for ${about()}`, `${refusedBy(`<strong>No key was made.</strong> ${about()} can edit Finance, and you can only view it. Ask an admin who can edit Finance to make the key.`)}`, `${cancel("Close")}`),
  "key-shown": () => dialog(`Key for ${about()}`, `<p><strong>Save this key now.</strong> It's shown only once.</p><div class="key"><code id="key" tabindex="0" role="group" aria-label="The key">${KEY}</code></div><div>${btn("Copy", "copy", "main")} <span class="muted" role="status" id="copied"></span></div><p class="muted">Keep it where the script or server reads its secrets. Anyone who has it can use this account until 27 Dec 2027.</p><label class="saved"><input type="checkbox" data-k="saved"> I've saved this key</label>`, `<button type="button" class="btn" data-go="accounts-made" data-about="${about()}" data-done disabled>Done</button>`),
  "key-revoke": () => { const [name, id] = about().split("/"), k = ACCOUNTS.find((a) => a.name === name)?.keys.find((x) => x.id === id), last = (ACCOUNTS.find((a) => a.name === name)?.keys.length ?? 0) < 2 && k;
    return dialog("Revoke this key?", `<p>${name}'s key ${k ? `that expires ${k.ends}` : "made just now"}, ID <span class="id">${id}</span>.</p><p>Whatever uses it is disconnected at once and can't get back in. ${last ? "It's the only key this account has." : "The account's other key keeps working."}</p><p class="muted">Downloads can go on for a minute or two.</p>`, `${cancel()}${sure("Revoke key", "accounts-key-gone", about())}`); },
  "account-revoke": () => { const a = ACCOUNTS.find((x) => x.name === about()), n = a?.keys.length ?? 0; return dialog(`Revoke ${about()}?`, `<p>${n ? `${n === 1 ? "Its key stops" : `Its ${n} keys stop`} working, and whatever uses ${n === 1 ? "it" : "them"} is disconnected at once.` : "It has no keys, so nothing is using it."} This can't be undone.</p>${typed(`Type <strong>${about()}</strong> to confirm`, about())}`, `${cancel()}${sure("Revoke account", "accounts-gone", about(), true)}`); },
  "account-stale": () => dialog("Nothing was changed", `<p>Changes need a sign-in from the last hour, and yours has just passed that. Sign in again, then revoke ${about()} from this page.</p>`, `${cancel("Not now")}${btn("Sign in again", "Sign in again", "main")}`),
  "grant-revoke": () => oneGrant(),
  "grant-failed": () => oneGrant(refusedBy("<strong>This may not have finished.</strong> The connection dropped. It's safe to revoke again.")),
  "grants-revoke": () => dialog(`Revoke everything for ${about()}?`, `${stops("All their computers, browsers and agents are disconnected at once, and files they have open are unlocked.", `${STAYS}<li>They can sign in again while a Volume lists them. To keep them out, turn off their account where they sign in first, and take them out of the Worker's config after.</li>`)}${typed("Type their email to confirm", about())}`, `${cancel()}${sure("Revoke all", "grants-gone", about(), true)}`),
  "grants-revoke-self": () => dialog("Revoke all of your own?", `${refusedBy("<strong>You'll be signed out of this page too,</strong> and need to sign in again.")}${stops("All your computers, browsers and agents are disconnected at once, and files you have open are unlocked.", "<li>Changes not uploaded yet stay on your computer.</li><li>Downloads can go on for up to an hour.</li>")}${typed("Type your email to confirm", about())}`, `${cancel()}${sure("Revoke all and sign out", "signed-out-page", about(), true)}`),
  "grants-revoke-device": () => dialog("Revoke both Grants on this Device?", `<p class="id">${DEVICE}</p>${stops("ben@example.com and reception@example.com are disconnected there at once, and files they have open there are unlocked. Their other computers carry on.", `${STAYS}${backIn("They")}`)}`, `${cancel()}${sure("Revoke both", "grants-device-gone", DEVICE)}`),
};
