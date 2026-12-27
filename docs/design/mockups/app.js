// Mock-ups for #851. Each screen has a name in the address, such as #folder or
// #delete-many, and the buttons lead from one to the next. All data is
// invented. Nothing is saved or sent.

const VOLUMES = [
  { id: "projects", label: "Projects", size: "500 GB", users: ["ana@example.com", "ben@example.com", "chloe@example.com"], viewers: ["reception@example.com"], hint: true,
    used: "312 GB, 62% of its size", lost: "None", gc: "Today, 2:10 am", on: ["ana@example.com on FRONT-DESK", "ben@example.com on SITE-LAPTOP"], dropped: "chloe@example.com on STUDIO-2" },
  { id: "finance", label: "Finance", size: "100 GB", users: ["dee@example.com"], viewers: ["ana@example.com"], hint: true,
    used: "18 GB, 18% of its size", lost: "None", gc: "Today, 2:12 am", on: [] },
  { id: "photos", label: "Site photos", size: "No limit", users: ["Everyone who can sign in"], viewers: [], hint: false,
    used: "1.4 TB", lost: "3", gc: "Yesterday, 2:09 am", on: ["chloe@example.com on STUDIO-2"] },
];
// Who saved each file last, and its earlier versions, by its place in ITEMS.
const HISTORY = {
  4: { by: "ana@example.com", on: "FRONT-DESK", at: "22 Dec 2026, 4:12 pm", old: [["19 Dec 2026, 9:30 am", "ben@example.com", "79 KB"], ["8 Dec 2026, 2:05 pm", "ana@example.com", "71 KB"]] },
  9: { by: "ben@example.com", on: "SITE-LAPTOP", at: "20 Dec 2026, 11:48 am", old: [["18 Dec 2026, 3:22 pm", "chloe@example.com", "120 KB"], ["15 Dec 2026, 10:01 am", "ben@example.com", "118 KB"], ["1 Dec 2026, 8:40 am", "ben@example.com", "97 KB"]] },
  10: { by: "chloe@example.com", on: "STUDIO-2", at: "30 Nov 2026, 1:15 pm", old: [["29 Nov 2026, 5:50 pm", "chloe@example.com", "3.1 MB"]] },
};
const LOCKED = { 9: { by: "ben@example.com", on: "SITE-LAPTOP" } };
const PATH = ["Projects", "Harbour redevelopment"];
const ITEMS = [
  ["Contracts", "folder", "14 Dec 2026"], ["Drawings", "folder", "19 Dec 2026"], ["Photos", "folder", "9 Dec 2026"], ["Site visits", "folder", "21 Dec 2026"],
  ["Budget 2027.xlsx", "sheet", "22 Dec 2026", "84 KB"], ["Concrete pour, east wall.mp4", "video", "18 Dec 2026", "412 MB"],
  ["Geotechnical report, final revision after client comments, with appendices A to F.docx", "doc", "11 Dec 2026", "6.2 MB"],
  ["Kick-off notes.docx", "doc", "2 Nov 2026", "31 KB"], ["Planning consent.pdf", "doc", "28 Oct 2026", "1.8 MB", "Read-only"],
  ["Programme.xlsx", "sheet", "20 Dec 2026", "122 KB"], ["Site plan.png", "image", "30 Nov 2026", "3.4 MB"], ["Snag list.txt", "doc", "21 Dec 2026", "2.1 KB"],
].map(([name, kind, date, size = "", tag = ""], i) => ({ i, name, kind, date, size, tag }));

const ICONS = {
  folder: '<path d="M3 6.5A1.5 1.5 0 0 1 4.5 5H9l2 2.5h8.5A1.5 1.5 0 0 1 21 9v8.5a1.5 1.5 0 0 1-1.5 1.5h-15A1.5 1.5 0 0 1 3 17.5z" fill="currentColor"/>',
  doc: '<path d="M6 3h8l4 4v14H6z"/><path d="M9 11h6M9 14.5h6"/>', sheet: '<path d="M4 5h16v14H4zM4 10h16M10 5v14"/>',
  image: '<path d="M4 5h16v14H4z"/><path d="m5 17 5-5 4 4 2-2 3 3"/><circle cx="15.5" cy="9" r="1.2"/>', video: '<path d="M4 5h16v14H4z"/><path d="m10 9 5 3-5 3z"/>',
  down: '<path d="M12 4v11m-4.5-4L12 15.5 16.5 11M5 19.5h14"/>', up: '<path d="M12 16V5M7.5 9.5 12 5l4.5 4.5M5 19.5h14"/>', plus: '<path d="M12 5v14M5 12h14"/>',
  drive: '<path d="M3 13.5h18V19H3zM3 13.5 6 5h12l3 8.5"/><path d="M17.5 16.3h.01M14.5 16.3h.01"/>',
  lock: '<path d="M6 11h12v9H6zM8.5 11V8a3.5 3.5 0 0 1 7 0v3"/>', back: '<path d="m14 6-6 6 6 6"/>', close: '<path d="m6 6 12 12M18 6 6 18"/>', pick: '<path d="m7 10 5 5 5-5"/>',
};
const icon = (n) => `<svg class="i" viewBox="0 0 24 24" aria-hidden="true">${ICONS[n]}</svg>`;
const logo = () => document.getElementById("logo").innerHTML;

// Every screen, by where it belongs. The admin page's are
// in admin.js, and the Worker's own in signin.js.
const SCREENS = {
  "Start page": { start: "Your Volumes", "start-none": "No Volumes", "start-loading": "Loading", "start-failed": "Couldn't load" },
  Folder: { folder: "Files and folders", selected: "Some selected", uploads: "Uploads, in every state", drop: "Dragging files over it", "drop-folder": "After dropping a folder", empty: "Empty", "only-hidden": "Only hidden items", loading: "Loading", big: "3,000 items" },
  "When something's wrong": { lost: "Connection dropped", "signed-out": "Sign-in ended during an upload", missing: "Folder gone", unlisted: "Couldn't list it", unavailable: "Volume not available", nowhere: "No such page" },
  Dialogs: { "new-folder": "New folder", "name-taken": "Name already taken", rename: "Rename", move: "Move", moving: "Moving", "delete": "Delete a file", "delete-many": "Delete several", deleting: "Deleting", "not-deleted": "Some not deleted", leave: "Leave while uploading" },
  "A file's details": { "file-10": "Image, with a preview (later)", "file-9": "Locked (later)", "file-8": "Read-only", "file-6": "Long name" },
  ...ADMIN_SCREENS,
  ...SIGN_IN_SCREENS,
};
const NAMES = Object.assign({}, ...Object.values(SCREENS));
const s = { screen: "folder", theme: matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light", phone: false, full: false, role: "editor", ask: null, to: null, about: null, opener: null, who: null, q: "", pg: 0, sel: new Set(), up: false, live: new Set(), say: "" };

const picked = () => ITEMS.filter((x) => s.sel.has(x.i));
const btn = (label, act, cls = "", ic = "") => `<button type="button" class="btn ${cls}" data-act="${act}">${ic ? icon(ic) : ""}${label}</button>`;
const to = (label, screen, cls = "", ic = "") => `<button type="button" class="btn ${cls}" data-go="${screen}">${ic ? icon(ic) : ""}${label}</button>`;
const check = (x) => `<label class="check"><input type="checkbox" data-sel="${x.i}" ${s.sel.has(x.i) ? "checked" : ""} aria-label="Select ${x.name}"></label>`;
// A place with an address of its own is a link, so that Ctrl-click and
// middle-click open it in a new tab.
const place = (label, screen, cls = "", more = "") => `<a href="#${screen}" ${cls ? `class="${cls}"` : ""} data-go="${screen}" ${more}>${label}</a>`;
// A file's name is a link to the file, so that Ctrl-click and middle-click
// open it as they do any link. A plain click opens the dialog.
const name = (x) => `${x.kind === "folder" ? place(x.name, x.name === "Photos" ? "empty" : "folder", "name folder-name") : `<a class="name" href="#open-${x.i}" data-file="${x.i}" aria-haspopup="dialog">${x.name}</a>`}${x.tag ? ` <span class="tag">${x.tag}</span>` : ""}`;
const down = (x) => (x.kind === "folder" ? "" : `<button type="button" class="icon-btn" data-act="Download ${x.name}" aria-label="Download ${x.name}">${icon("down")}</button>`);
const hidden = () => `<label class="toggle"><input type="checkbox" data-k="hidden"> Show hidden files</label>`;
const all = () => `<input type="checkbox" data-all aria-label="Select all" ${s.sel.size === (s.screen === "big" ? MANY : ITEMS).length ? "checked" : ""}>`;
const count = () => (s.sel.size === 1 ? "1 selected" : `${s.sel.size} selected`);
const changes = () => `${s.sel.size === 1 ? to("Rename", "rename") : ""}${to("Move", "move")}${to("Delete", s.sel.size === 1 ? "delete" : "delete-many", "bad")}`;

const upload = (name, text, { bar, acts = [], cls = "" } = {}) => `<li class="${cls}"><div><strong>${name}</strong><br><span class="${cls ? "" : "muted"}">${text}${bar === undefined ? "" : `, ${bar}%`}</span>${bar === undefined ? "" : `<progress max="100" value="${bar}" aria-label="${text} ${name}"></progress>`}</div><div class="acts">${acts.map((x) => btn(x, `${x}: ${name}`)).join("")}</div></li>`;
const FEW = () => [upload("Kick-off notes.docx", "A file with this name is already here.", { acts: ["Replace", "Keep both", "Cancel"], cls: "needs" }), upload("Aerial survey.mp4", "Uploading", { bar: 64, acts: ["Cancel"] })];
const EVERY = () => [
  upload("Kick-off notes.docx", "A file with this name is already here.", { acts: ["Replace", "Keep both", "Cancel"], cls: "needs" }),
  upload("Budget 2027.xlsx", "This file has changed here since you chose to replace it.", { acts: ["Replace", "Keep both", "Cancel"], cls: "needs" }),
  upload("Programme.xlsx", "Locked: this file can't be replaced, as it's open elsewhere.", { acts: ["Try again", "Upload as a copy", "Cancel"], cls: "needs" }),
  upload("Planning consent.pdf", "This file can't be replaced, as it's read-only.", { acts: ["Upload as a copy", "Cancel"], cls: "needs" }),
  upload("Photos", "A folder with this name is already here.", { acts: ["Keep both", "Cancel"], cls: "needs" }),
  upload("Soil samples.csv", "Not uploaded: the connection dropped.", { acts: ["Try again", "Dismiss"], cls: "failed" }),
  upload("Aerial survey.mp4", "Uploading", { bar: 64, acts: ["Cancel"] }), upload("Crane lift plan.pdf", "Checking", { bar: 20, acts: ["Cancel"] }),
  upload("Handover.docx", "Saving…"), upload("Noise readings.csv", "Checking whether it was uploaded…", { acts: ["Dismiss"] }), upload("Tender.pdf", "Waiting…", { acts: ["Cancel"] }),
  upload("Minutes.docx", 'Uploaded as "Minutes (2).docx"', { acts: ["Dismiss"] }), upload("Risk register.xlsx", "Uploaded", { acts: ["Dismiss"] }),
];
const uploads = () => { const every = s.screen === "uploads"; if (!every && !s.up) return ""; const list = every ? EVERY() : FEW(), n = list.filter((x) => x.includes('class="needs"')).length;
  return `<section class="up a-up" aria-label="Uploads" tabindex="0"><div class="top"><h2>Uploads <span role="status">${n} ${n === 1 ? "needs" : "need"} an answer</span></h2>${every ? btn("Clear finished", "Clear finished") : ""}</div><ul>${list.join("")}</ul></section>`; };

const editor = () => s.role === "editor";
const lockTag = (x) => (s.full && LOCKED[x.i] ? ` <span class="tag">Locked</span>` : "");
const head = (end) => `<header class="a-top on-ink"><div class="in"><span class="logo">${logo()}</span><span class="who">ana@example.com</span>${end}</div></header>`;
const signOut = () => to("Sign out", "out");
const crumbs = (path) => `<nav class="a-crumbs" aria-label="Folders">${place("Volumes", "start")} /${path.slice(0, -1).map((x) => ` ${place(x, "folder")} /`).join("")}</nav><h1>${path[path.length - 1]}</h1>`;
const page = (path, body) => `${head(signOut())}<main class="a-body">${crumbs(path)}${body}</main>`;
const start = (body) => `${head(`${to("Admin", "admin", "admin-link")}${signOut()}`)}<main class="a-body"><h1>Your Volumes</h1>${body}</main>`;
const state = (text, cls = "", role = "") => `<p class="state ${cls}" ${role ? `role="${role}"` : ""}><span>${text}</span></p>`;
const blank = (title, text, buttons = "") => `<div class="blank">${title ? `<h2>${title}</h2>` : ""}<p>${text}</p>${buttons ? `<div class="btns">${buttons}</div>` : ""}</div>`;
// What someone can copy, or take a picture of, for their helpdesk. It's always
// shown, as a picture wouldn't have it if it were folded away. The reference
// is the request's Ray ID, which the logs have. When nothing answered, there
// is none, and the time has to do.
const support = (why, { ref = true, copy = true } = {}) => `<section class="support" aria-label="Details for support"><p>If you need help, send these details to whoever runs FlareFS.</p><dl class="facts">${ref ? "<dt>Reference</dt><dd>9f2c41d07ab3e815</dd>" : ""}<dt>Time</dt><dd>27 Dec 2026, 05:31:07 UTC</dd><dt>Details</dt><dd>${why}</dd></dl>${copy ? `<div>${btn("Copy details", "copy")} <span role="status" id="copied"></span></div>` : ""}</section>`;
const trouble = (text, buttons, details = "") => `<div class="trouble"><p role="alert">${text}</p>${buttons}</div>${details}`;
const ghosts = (n) => `<div aria-hidden="true">${Array.from({ length: n }, (_, i) => `<div style="padding:1rem .5rem;border-top:1px solid var(--line)"><div class="ghost" style="width:${[38, 26, 44, 31, 22, 40][i % 6]}%"></div></div>`).join("")}</div>`;
const MANY = Array.from({ length: 3000 }, (_, i) => ({ i: 100 + i, name: `Reading ${String(i + 1).padStart(4, "0")}.csv`, kind: "sheet", date: "18 Dec 2026", size: `${12 + (i % 9)} KB`, tag: "" }));

function tools({ off = false } = {}) {
  const change = `${to("Upload", "folder", "main", "up").replace('data-go="folder"', 'data-act="upload"')}${to("New folder", "new-folder", "", "plus")}`;
  return `<div class="a-tools">${editor() ? (off ? change.replaceAll("<button ", "<button disabled ") : change) : ""}<span class="end">${hidden()}</span></div>`;
}
function table(items, cls = "") {
  const stale = cls === "stale", sel = editor() && !stale;
  return `<table class="a-list ${cls}"><thead><tr>${sel ? `<th class="c"><label class="check">${all()}</label></th>` : ""}<th aria-sort="ascending"><button type="button" data-act="Sort by name">Name ↑</button></th><th><button type="button" data-act="Sort by date">Modified</button></th><th class="r"><button type="button" data-act="Sort by size">Size</button></th><th class="c"><span class="sr">Download</span></th></tr></thead>
    <tbody>${items.map((x) => `<tr class="${s.sel.has(x.i) ? "on" : ""}">${sel ? `<td class="c">${check(x)}</td>` : ""}<td class="n"><div>${icon(x.kind)}<span>${name(x)}${lockTag(x)}<span class="sub">${x.date}${x.size ? `, ${x.size}` : ""}</span></span></div></td><td class="d">${x.date}</td><td class="d r">${x.size}</td><td class="c">${down(x)}</td></tr>`).join("")}</tbody></table>`;
}
const dock = (extra = "") => { const up = uploads(), tray = s.sel.size ? `<div class="tray" role="group" aria-label="Changes"><strong role="status">${count()}</strong>${changes()}<button type="button" class="icon-btn" data-clear aria-label="Clear selection">${icon("close")}</button></div>` : ""; return up || tray || extra ? `<div class="dock">${extra}${up}${tray}</div>` : ""; };
const viewer = () => (editor() ? "" : `<p class="view-note">You can view this Volume but not change it.</p>`);
const folder = (extra = "", cls = "") => page(PATH, `${viewer()}${extra}${tools({ off: cls === "stale" })}${table(ITEMS, cls)}${dock(cls === "target" ? `<p class="drop-note" role="status">Drop to upload to ${PATH[1]}</p>` : "")}`);

// What's behind each screen. The dialogs are over the folder.
const PAGES = {
  start: () => start(`<ul class="vols">${VOLUMES.map((v) => `<li>${place(`${icon("drive")}${v.label}`, "folder")}</li>`).join("")}</ul>`),
  "start-none": () => start(blank("There's nothing here for you yet", "No Volume is set up for ana@example.com on the web. Ask whoever runs FlareFS for you to add you to one.")),
  "start-loading": () => start(`<p class="muted" role="status" style="margin-bottom:1rem">Loading your Volumes…</p>${ghosts(3)}`),
  "start-failed": () => start(trouble("Your Volumes couldn't be loaded. Try again in a minute.", to("Try again", "start", "main"), support("Error 500, loading the Volumes"))),
  "drop": () => folder("", "target"),
  "drop-folder": () => folder(`<p class="state" role="alert"><span>Folders can't be uploaded, only files. Open the folder and drag in the files from it.</span></p>`),
  empty: () => page([...PATH, "Photos"], `${viewer()}${tools()}${editor() ? blank("This folder is empty", "Press Upload to add files, or drag them here.") : blank("", "This folder is empty.")}`),
  "only-hidden": () => page([...PATH, "Drawings"], `${viewer()}${tools()}${blank("Everything here is hidden", "Tick Show hidden files to see what's in this folder.")}`),
  loading: () => page(PATH, `${tools({ off: true })}<p class="muted" role="status" style="margin:.8rem 0">Loading…</p>${ghosts(6)}`),
  big: () => page([...PATH, "Sensor readings"], `${viewer()}${tools()}${table(MANY)}${dock()}`),
  lost: () => folder(state("<strong>The connection dropped.</strong> Reconnecting… You can't make changes until it's back, and this list may be out of date.", "lock", "status"), "stale"),
  missing: () => page([...PATH, "Permits"], trouble("This folder isn't here any more. Someone has moved, renamed or deleted it.", to(`Go to ${PATH[1]}`, "folder", "main"))),
  unlisted: () => page(PATH, trouble("This folder couldn't be listed. FlareFS took too long to answer.", to("Try again", "folder", "main"), support("No answer after 30 seconds, listing a folder", { ref: false }))),
  unavailable: () => `${head(signOut())}<main class="a-body"><h1>This Volume isn't available</h1>${trouble("It doesn't exist, or it isn't on the web for ana@example.com.", to("Go to your Volumes", "start", "main"))}</main>`,
  nowhere: () => `${head(signOut())}<main class="a-body"><h1>There's nothing here</h1>${trouble("The address may be mistyped, or out of date.", to("Go to your Volumes", "start", "main"))}</main>`,
  ...ADMIN_PAGES,
  ...SIGN_IN_PAGES,
};

// ---- The dialogs that ask something.
const dialog = (title, body, buttons) => `<div class="file ask" role="dialog" aria-modal="true" aria-labelledby="file-name" tabindex="-1"><header><h2 id="file-name">${title}</h2></header><div class="scroll">${body}</div><footer>${buttons}</footer></div>`;
const cancel = (label = "Cancel") => `<button type="button" class="btn" data-close>${label}</button>`;
const field = (value, wrong = "") => `<div class="field"><label for="new-name">Name</label><input id="new-name" data-k="name" type="text" value="${value}" autocomplete="off" spellcheck="false" ${wrong ? 'aria-invalid="true" aria-describedby="wrong"' : ""}>${wrong ? `<p id="wrong" class="wrong" role="alert">${wrong}</p>` : ""}</div>`;
const what = () => { const p = picked(); return p.length === 1 ? p[0].name : `${p.length} items`; };
const listed = () => `<ul class="names">${picked().map((x) => `<li>${x.name}</li>`).join("")}</ul>`;
const KEPT = "<p>There's no bin here. For 30 days, files can be restored with FlareFS on a computer, but empty files can't.</p>";
function moveDialog() {
  const into = s.to, here = into === null, folders = here ? ITEMS.filter((x) => x.kind === "folder" && !s.sel.has(x.i)).map((x) => x.name) : [];
  return dialog(`Move ${what()}`, `<nav class="a-crumbs" aria-label="Move to"><button type="button" data-act="${PATH[0]}">${PATH[0]}</button> / ${here ? `<strong>${PATH[1]}</strong>` : `<button type="button" data-into="">${PATH[1]}</button> / <strong>${into}</strong>`}</nav>
    <div class="pickfolder" role="group" aria-label="Folders here">${folders.length ? folders.map((x) => `<button type="button" data-into="${x}">${icon("folder")}${x}</button>`).join("") : `<p class="muted">No folders in here.</p>`}</div>
    <p class="muted" role="status">${here ? `${s.sel.size === 1 ? "It's" : "They're"} in this folder now. Choose another.` : `Moves to ${into}.`}</p>`, `${cancel()}${here ? off(btn("Move here", "Move here", "main"), true) : to("Move here", "moving", "main")}`);
}
const DIALOGS = {
  "new-folder": () => dialog("New folder", field(""), `${cancel()}${to("Create", "name-taken", "main")}`),
  "name-taken": () => dialog("New folder", field("Contracts", 'There\'s already a "Contracts" here. Choose another name.'), `${cancel()}${to("Create", "folder", "main")}`),
  rename: () => dialog("Rename", field(picked()[0]?.name ?? ""), `${cancel()}${to("Rename", "folder", "main")}`),
  move: moveDialog,
  moving: () => dialog(`Moving ${what()}`, `<div><p role="status">1 of 3 moved</p><progress max="3" value="1" aria-label="Moving"></progress></div><p class="muted">If you stop, what has moved already stays there.</p>`, cancel("Stop")),
  delete: () => dialog(`Delete ${what()}?`, KEPT, `${cancel()}${to("Delete", "deleting", "sure")}`),
  "delete-many": () => dialog(`Delete ${what()}?`, `${listed()}${picked().some((x) => x.kind === "folder") ? "<p><strong>This also deletes 9 items inside,</strong> 2 of them hidden.</p>" : ""}${KEPT}`, `${cancel()}${to(`Delete ${what()}`, "deleting", "sure")}`),
  deleting: () => dialog("Deleting", `<div><p role="status">5 of 12 deleted</p><progress max="12" value="5" aria-label="Deleting"></progress></div><p class="muted">If you stop, what's deleted already stays deleted.</p>`, `${cancel("Stop")}`),
  "not-deleted": () => dialog("2 items weren't deleted", `<div role="alert"><ul class="names"><li><strong>Programme.xlsx</strong> is locked, as it's open elsewhere.</li><li><strong>Planning consent.pdf</strong> is read-only.</li></ul></div><p class="muted">The other 10 were deleted.</p>`, `<button type="button" class="btn main" data-close>Close</button>`),
  leave: () => dialog("Stop uploading?", `<p>2 files are still uploading. If you leave ${PATH[0]} now, they won't be uploaded.</p>`, `${to("Leave and stop them", "start")}<button type="button" class="btn main" data-close>Stay</button>`),
  "signed-out": () => dialog("Sign in again to carry on", `<p>Your sign-in has ended. 2 files are still uploading, and signing in stops them, so you'll need to choose them again.</p>`, to("Sign in", "in", "main")),
  ...ADMIN_DIALOGS,
};

// An invented drawing, standing in for the picture in the file.
const PICTURE = `<svg viewBox="0 0 480 330" role="img" aria-label="Preview of Site plan.png"><rect width="480" height="330" fill="#f3f5f8"/><path d="M0 250C90 225 150 280 240 255S400 225 480 250V330H0Z" fill="#b9d3e6"/><path d="M0 60 480 25" stroke="#c6ccd6" stroke-width="26"/><path d="M0 60 480 25" stroke="#fff" stroke-width="2" stroke-dasharray="14 10"/><g fill="#dfe5ee" stroke="#16233b" stroke-width="2"><path d="M60 95h120v70H60zM205 85h90v110h-90zM325 75h95v60h-95zM325 155h95v50h-95z"/><path d="M60 130h120M120 95v70M205 140h90" fill="none"/></g><path d="M40 222 440 210" stroke="#16233b" stroke-width="5"/><g fill="#7fae8b"><circle cx="40" cy="190" r="11"/><circle cx="192" cy="212" r="0"/><circle cx="450" cy="150" r="12"/><circle cx="450" cy="182" r="9"/></g><g font-family="sans-serif" font-size="12" fill="#16233b"><text x="68" y="117">Shed 1</text><text x="226" y="118">Hall</text><text x="342" y="110">Office</text><text x="342" y="185">Stores</text><text x="205" y="300">Harbour</text></g></svg>`;
// What a browser can show by itself. The app downloads the rest, as now.
const opens = (x) => /\.(pdf|png|mp4|txt)$/.test(x.name);
const off = (b, why) => (why ? b.replace("<button ", "<button disabled ") : b);

const from = (label, screen, x, cls = "") => to(label, screen, cls).replace("<button ", `<button data-only="${x.i}" `);
function fileDialog(x) {
  const h = HISTORY[x.i], lock = s.full ? LOCKED[x.i] : undefined, pic = s.full && x.kind === "image", ro = x.tag === "Read-only", who = s.full && editor();
  const now = lock
    ? `<p class="state lock">${icon("lock")}<span>${editor() ? `<strong>Locked.</strong> ${lock.by} has this open on ${lock.on}. You can download it, but it can't be renamed, moved or deleted until it's closed.` : `<strong>Locked.</strong> ${lock.by} has this open on ${lock.on}. You'll get the last saved version.`}</span></p>`
    : ro ? `<p class="state">${icon("lock")}<span><strong>Read-only.</strong> ${editor() ? "This file can't be replaced or deleted." : "This file is set not to be changed."}</span></p>` : "";
  const list = `<dl class="facts"><dt>Size</dt><dd>${x.size}</dd><dt>Modified</dt><dd>${h?.at ?? x.date}</dd>${who ? `<dt>Last saved by</dt><dd>${h ? `${h.by}<br><span class="muted">on ${h.on}</span>` : "Not recorded"}</dd>` : ""}<dt>Created</dt><dd>28 Oct 2026</dd><dt>Folder</dt><dd>${PATH.join(" / ")}</dd></dl>`;
  const vers = !who ? "" : `<section class="vers"><h3>Earlier versions</h3>${!h ? `<p class="muted">There are none. When someone saves over this file, the version before is kept for 30 days.</p>`
    : `<ul>${h.old.map(([at, by, size], n) => `<li><div>${at}<br><span class="muted">${by}, ${size}</span></div><div class="acts"><button type="button" class="icon-btn" data-act="Download the version from ${at}" aria-label="Download the version from ${at}">${icon("down")}</button><button type="button" class="btn" data-ask="${n}" aria-expanded="${s.ask === n}" aria-label="Restore the version from ${at}">Restore</button></div>
      ${s.ask === n ? `<div class="ask"><p>${lock ? "This file is locked, so the earlier version can only be saved beside it." : "The version you have now is kept here, so you can undo this."}</p><div>${off(btn("Replace the current version", "Replace the current version", "main"), lock)}${btn("Save as a copy", "Save as a copy")}<button type="button" class="btn plain" data-ask="">Cancel</button></div></div>` : ""}</li>`).join("")}</ul><p class="muted">Each is kept for 30 days after it's replaced.</p>`}</section>`;
  const open = opens(x);
  return `<div class="file ${pic ? "wide" : ""}" role="dialog" aria-modal="true" aria-labelledby="file-name" tabindex="-1">
    <header>${icon(x.kind)}<h2 id="file-name">${x.name}</h2><button type="button" class="icon-btn" data-close aria-label="Close">${icon("close")}</button></header>
    <div class="scroll" tabindex="0" role="group" aria-label="File details">${now}${pic ? `<div class="cols"><div class="shot">${PICTURE}</div>${list}</div>` : list}${vers}</div>
    <footer>${open ? btn("Open", "Open in a new tab", "main") : ""}${btn("Download", "Download", open ? "" : "main", "down")}${editor() ? `<span class="gap"></span>${off(from("Rename", "rename", x), lock)}${off(from("Move", "move", x), lock)}${off(from("Delete", "delete", x, "bad"), lock || ro)}` : ""}</footer></div>`;
}

const stage = document.getElementById("stage"), app = document.getElementById("app"), bar = document.getElementById("bar"), over = document.getElementById("over");
const KEYS = ["who", "pg", "all", "sel", "live", "file", "ask", "into", "only", "go", "act", "bar", "k"];
// What identifies a control, so focus can go back to it after a redraw.
const keyOf = (e) => { if (e?.dataset?.about !== undefined && e.dataset.go) return `[data-about="${CSS.escape(e.dataset.about)}"][data-go="${e.dataset.go}"]`; for (const k of KEYS) if (e?.dataset?.[k] !== undefined) return `[data-${k}="${CSS.escape(e.dataset[k])}"]`; return null; };
const fileOf = (screen) => { const m = /^file-(\d+)$/.exec(screen), x = m ? ITEMS[Number(m[1])] : undefined; return x && x.kind !== "folder" ? x : undefined; };

function draw() {
  const at = document.activeElement, key = keyOf(at), inOver = over.contains(at), inBar = bar.contains(at), y = app.scrollTop, y2 = over.querySelector(".scroll")?.scrollTop ?? 0;
  stage.dataset.theme = s.theme; stage.classList.toggle("phone", s.phone);
  app.innerHTML = (PAGES[s.screen] ?? PAGES[BEHIND[s.screen]?.[0]] ?? folder)(); app.classList.toggle("picking", s.sel.size > 0);
  // The app itself uses <dialog>. This stays inside the phone's frame.
  const x = fileOf(s.screen), html = x ? fileDialog(x) : DIALOGS[s.screen]?.() ?? "";
  over.innerHTML = html; over.hidden = html === ""; over.style.display = html ? "" : "none"; app.inert = html !== "";
  const b = (id, label, on) => `<button type="button" data-bar="${id}" aria-pressed="${on}">${label}</button>`;
  bar.innerHTML = `<label class="grp"><span class="lab">Screen</span><select data-k="screen">${Object.entries(SCREENS).map(([g, list]) => `<optgroup label="${g}">${Object.entries(list).map(([id, label]) => `<option value="${id}" ${id === s.screen ? "selected" : ""}>${label}</option>`).join("")}</optgroup>`).join("")}${NAMES[s.screen] ? "" : `<option selected value="${s.screen}">${x?.name ?? s.screen}</option>`}</select></label>
  <span class="grp">${b("prev", "Back", false).replace(' aria-pressed="false"', "")}${b("next", "Next", false).replace(' aria-pressed="false"', "")}</span>
  <span class="grp"><span class="lab">Signed in as</span>${b("editor", "Editor", editor())}${b("viewer", "Viewer", !editor())}</span><span class="grp"><span class="lab">File details</span>${b("basic", "Now", !s.full)}${b("full", "Later", s.full)}</span>
  <span class="grp">${b("light", "Light", s.theme === "light")}${b("dark", "Dark", s.theme === "dark")}</span><span class="grp wide-only">${b("desktop", "Desktop", !s.phone)}${b("phone", "Phone", s.phone)}</span><span id="say" role="status">${s.say || "Pick a screen, or click through it."}</span>`;
  app.scrollTop = y; const sc = over.querySelector(".scroll"); if (sc) sc.scrollTop = y2;
  room();
  if (inBar) { bar.querySelector(key)?.focus(); return; }
  if (html === "") { if (key) app.querySelector(key)?.focus({ preventScroll: true }); return; }
  const back = inOver && key ? over.querySelector(key) : null, input = over.querySelector("input[type=text]");
  if (back) back.focus({ preventScroll: true });
  else if (input) { input.focus(); const dot = input.value.lastIndexOf("."); input.setSelectionRange(0, dot > 0 ? dot : input.value.length); } else over.querySelector(".file").focus();
}
// Tells the stylesheet how much the sticky toolbar and the bars at the foot
// cover, so that what gets the focus is scrolled clear of them.
function room() { for (const [name, el] of [["--over-top", ".a-tools"], ["--over-foot", ".dock"]]) app.style.setProperty(name, `${app.querySelector(el)?.offsetHeight ?? 0}px`); }
new ResizeObserver(room).observe(stage);
// Sets up what a screen needs, such as which files are selected, and shows it.
function go(screen, { keep = false, about = null, who = null, search = false } = {}) {
  s.screen = screen; s.about = about; s.who = who;
  if (screen === "grants" && !search) { s.q = ""; s.pg = 0; }
  if (screen === "grants-find" || screen === "grants-nobody") { s.q = screen === "grants-find" ? "tim" : "timo"; s.pg = 0; } s.say = ""; s.ask = null; s.to = null;
  if (DIALOGS[screen] === undefined && !fileOf(screen)) { app.scrollTop = 0; }
  const pick = (list) => { if (!keep || s.sel.size === 0) s.sel = new Set(list); };
  if (["selected", "move", "moving", "delete-many"].includes(screen)) pick([1, 4, 10]); else if (screen === "rename" || screen === "delete") pick([4]); else if (!(keep && DIALOGS[screen])) s.sel = new Set();
  if (["selected", "uploads", "drop", "rename", "move", "moving", "delete", "delete-many", "deleting", "not-deleted", "new-folder", "name-taken", "leave", "signed-out"].includes(screen)) s.role = "editor";
  s.up = screen === "leave" || screen === "signed-out" || (keep && s.up && !(screen in ADMIN_PAGES) && screen !== "start");
  if (screen === "file-10" || screen === "file-9") { if (!keep) s.full = true; } else if (!keep) s.full = false;
  if (location.hash !== `#${screen}`) history.replaceState(null, "", `#${screen}`);
  draw();
  // A new page starts at its heading, so nobody using a keyboard or a screen
  // reader loses their place.
  if (!keep && !bar.contains(document.activeElement) && !over.innerHTML) { const h = app.querySelector(".done") ?? app.querySelector("h1"); h.tabIndex = -1; h.focus({ preventScroll: true }); }
}
function shut() {
  // A new key's dialog closes only once the person says they've saved it.
  if (s.screen === "key-shown") { document.getElementById("copied").textContent = "Tick the box once you've saved it."; return over.querySelector("[data-k=saved]").focus(); }
  if (BEHIND[s.screen]) { const key = s.opener; go(BEHIND[s.screen][0], { who: s.who }); if (key) app.querySelector(key)?.focus({ preventScroll: true }); return; }
  const x = fileOf(s.screen), sel = s.sel, key = x ? `[data-file="${x.i}"]` : s.screen === "new-folder" || s.screen === "name-taken" ? '[data-go="new-folder"]' : sel.size ? `.tray [data-go="${s.screen}"]` : null;
  const up = s.up; go("folder", { keep: true }); s.sel = sel; s.up = up; draw(); if (key) app.querySelector(key)?.focus({ preventScroll: true });
}
const step = (n) => { const k = Object.keys(NAMES), i = k.indexOf(s.screen); go(k[(i + n + k.length) % k.length]); };
function fromHash() { const id = location.hash.slice(1); go(NAMES[id] || fileOf(id) ? id : "folder"); }

document.addEventListener("click", (e) => {
  if (e.target === over && s.screen !== "signed-out") return shut();
  const t = e.target.closest("button, a"); if (!t) return; const d = t.dataset; s.say = "";
  if (t.matches("a")) { const apart = e.ctrlKey || e.metaKey || e.shiftKey; if (apart && d.file === undefined) return; e.preventDefault(); if (apart) return direct(t); }
  if (d.bar) {
    if (d.bar === "prev") return step(-1); if (d.bar === "next") return step(1);
    if (d.bar === "light" || d.bar === "dark") s.theme = d.bar; else if (d.bar === "basic" || d.bar === "full") s.full = d.bar === "full";
    else if (d.bar === "editor" || d.bar === "viewer") { if (d.bar === "viewer" && DIALOGS[s.screen]) { s.say = "A Viewer never sees this dialog."; return draw(); } if (s.role === d.bar) return draw(); s.role = d.bar; s.sel.clear(); s.up = false; if (d.bar === "viewer" && ["selected", "uploads", "drop"].includes(s.screen)) return go("folder", { keep: true }); } else s.phone = d.bar === "phone";
  } else if (d.file !== undefined) return ITEMS[Number(d.file)] ? go(`file-${d.file}`, { keep: true }) : (s.say = "This file's details aren't drawn.", draw());
  else if ("close" in d) return shut();
  else if (d.only !== undefined) { s.sel = new Set([Number(d.only)]); return go(d.go, { keep: true }); }
  else if (d.go) { if ("back" in d) return back(); if (d.go === "start" && s.up && !DIALOGS[s.screen]) return go("leave", { keep: true }); if (BEHIND[d.go] && !BEHIND[s.screen]) s.opener = keyOf(t);
    if (!NAMES[d.go]) { s.say = "You'd be signed out here."; return draw(); }
    return go(d.go, { keep: DIALOGS[d.go] !== undefined, about: d.about ?? null, who: d.go.startsWith("grant") ? s.who : null }); }
  else if (d.who) return openPerson(d.who);
  else if (d.pg) { s.pg = Number(d.pg); draw(); app.querySelector("#people [role=status]").scrollIntoView({ block: "center" }); app.querySelector("[data-who]").focus({ preventScroll: true }); return; }
  else if (d.into !== undefined) s.to = d.into || null;
  else if (d.ask !== undefined) { const n = d.ask === "" ? null : Number(d.ask), was = s.ask; s.ask = n === was ? null : n; draw(); if (d.ask === "") over.querySelector(`[data-ask="${was}"]`)?.focus(); return; }
  else if (d.live) s.live.add(d.live); else if ("clear" in d) s.sel.clear();
  else if (d.act === "copy") { document.getElementById("copied").textContent = "Copied"; return; } else if (d.act === "upload") s.up = !s.up; else if (d.act) s.say = `"${d.act}" does nothing in these mock-ups.`; else return;
  draw();
});
// There's no real file here, so the mock-up only says what would happen.
function direct(a) { const x = ITEMS[Number(a.dataset.file)]; if (!x) return; s.say = opens(x) ? `"${x.name}" would open in a new tab.` : `"${x.name}" would download.`; draw(); }
document.addEventListener("auxclick", (e) => { const a = e.target.closest("a[data-file]"); if (a && e.button === 1) { e.preventDefault(); direct(a); } });
document.addEventListener("change", (e) => {
  if (e.target.dataset.k === "screen") return go(e.target.value);
  const list = s.screen === "big" ? MANY : ITEMS;
  if ("all" in e.target.dataset) { s.sel = new Set(e.target.checked ? list.map((x) => x.i) : []); s.say = ""; return draw(); }
  const i = e.target.dataset.sel; if (i === undefined) return; if (e.target.checked) s.sel.add(Number(i)); else s.sel.delete(Number(i)); s.say = ""; draw();
});
// Opens someone's Grants, or a Device's, from the list, and goes back to them.
function openPerson(x) { const n = PEOPLE.find((y) => y.who === x)?.n ?? 0; go(!x.includes("@") ? "grants-device" : x === "ana@example.com" ? "grants-self" : n ? "grants-person" : "grants-none", { who: x.includes("@") ? x : null }); }
function back() { const x = s.who; go("grants", { search: true }); if (x) app.querySelector(`[data-who="${CSS.escape(x)}"]`)?.focus(); }
document.addEventListener("submit", (e) => {
  e.preventDefault(); 
  // Enter opens the only match.
  const all = app.querySelectorAll("[data-who]"); if (all.length === 1) openPerson(all[0].dataset.who);
});
// Typing a name to confirm, and saying that a key is saved, turn a button on.
document.addEventListener("input", (e) => {
  if (e.target.id === "find") { s.q = e.target.value.replace(/[<>&"]/g, ""); s.pg = 0; document.getElementById("people").innerHTML = people(); return; }
  const want = e.target.dataset.want; if (want !== undefined) over.querySelector(".btn.sure").disabled = e.target.value.trim().toLowerCase() !== want;
  if (e.target.dataset.k === "saved") { const b = over.querySelector("[data-done]"); b.disabled = !e.target.checked; b.classList.toggle("main", e.target.checked); }
});
document.addEventListener("keydown", (e) => {
  if (e.key === "Escape") { if (over.innerHTML) { if (s.screen !== "signed-out") shut(); } else if (s.sel.size) { s.sel.clear(); draw(); } return; }
  if (e.key === "Enter" && e.target.id === "new-name") { over.querySelector("footer .btn.main, footer .btn.sure")?.click(); return; }
  if (e.key !== "Tab" || !over.innerHTML || !over.contains(document.activeElement)) return;
  // Keeps Tab in the dialog, as a <dialog> would.
  const f = [...over.querySelectorAll("button:not(:disabled), input, select, [tabindex='0']")], at = document.activeElement, first = f[0], last = f[f.length - 1];
  if (e.shiftKey && (at === first || at === over.querySelector(".file"))) { e.preventDefault(); last.focus(); } else if (!e.shiftKey && at === last) { e.preventDefault(); first.focus(); }
});
addEventListener("hashchange", fromHash);
fromHash();
