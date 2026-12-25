// The page: it stands in for FlareFS's web app, which would hold the file
// open for writing through its Session. It never runs the editor's code: it
// frames the editor's origin and talks to it only by messages.
"use strict";

const editorOrigin = `${location.protocol}//${location.hostname}:${Number(location.port) + 1}`;
const $ = (id) => document.getElementById(id);
const params = new URLSearchParams(location.search);

// What the automated runs read.
window.s8 = { state: "idle", log: [] };
const status = (s) => {
  $("status").textContent = s;
  window.s8.log.push(s);
};

let current = null; // { name, bytes }
let frame = null;

async function listFixtures() {
  const names = await (await fetch("/api/fixtures")).json();
  for (const n of names) $("fixture").append(new Option(n, n));
  if (params.get("file")) $("fixture").value = params.get("file");
  if (params.get("editor")) $("editor").value = params.get("editor");
}

async function chosenFile() {
  const own = $("own").files[0];
  if (own) return { name: own.name, bytes: await own.arrayBuffer() };
  const name = $("fixture").value;
  return { name, bytes: await (await fetch(`/fixtures/${encodeURIComponent(name)}`)).arrayBuffer() };
}

async function open() {
  current = await chosenFile();
  // Only the harness's own editors, whatever the URL asks for.
  const which = { euro: "euro", superdoc: "superdoc" }[$("editor").value];
  if (!which) return status("no such editor");
  window.s8 = { ...window.s8, state: "loading", editor: which, name: current.name, started: performance.now() };
  status(`loading ${which}`);
  $("save").disabled = true;
  $("download").hidden = true;
  frame?.remove();
  frame = document.createElement("iframe");
  frame.title = "Editor";
  // The room is for stage 4: two pages that open the same room edit together.
  const room = params.get("room") ?? "";
  frame.src = `${editorOrigin}/${which}.html?parent=${encodeURIComponent(location.origin)}&room=${encodeURIComponent(room)}&user=${encodeURIComponent(params.get("user") ?? "Tester")}`;
  $("frame").replaceWith(frame);
  frame.id = "frame";
}

window.addEventListener("message", (ev) => {
  if (ev.origin !== editorOrigin || ev.source !== frame?.contentWindow) return;
  const msg = ev.data;
  switch (msg.type) {
    case "ready":
      // The editor's page has loaded: hand it the file. The buffer is copied,
      // so the page keeps its own.
      status(`opening ${current.name}`);
      frame.contentWindow.postMessage({ type: "open", name: current.name, bytes: current.bytes.slice(0) }, editorOrigin);
      break;
    case "opened":
      window.s8.state = "open";
      window.s8.openMs = Math.round(performance.now() - window.s8.started);
      status(`open in ${window.s8.openMs} ms`);
      $("save").disabled = false;
      break;
    case "saved": {
      window.s8.state = "saved";
      window.s8.savedBytes = msg.bytes.byteLength;
      const blob = new Blob([msg.bytes]);
      $("download").href = URL.createObjectURL(blob);
      $("download").download = current.name;
      $("download").hidden = false;
      const name = `${window.s8.editor}-${params.get("user") ? params.get("user") + "-" : ""}${current.name}`;
      fetch(`/api/saved?name=${encodeURIComponent(name)}`, { method: "POST", body: blob }).then(() => {
        window.s8.stored = name;
        status(`saved, ${msg.bytes.byteLength} bytes, as out/stage2/${name}`);
      });
      break;
    }
    case "error":
      window.s8.state = "error";
      window.s8.error = msg.message;
      status(`error: ${msg.message}`);
      break;
    case "event":
      window.s8.log.push(msg.text);
      break;
  }
});

$("open").addEventListener("click", open);
$("save").addEventListener("click", () => {
  window.s8.state = "saving";
  status("saving");
  frame.contentWindow.postMessage({ type: "save" }, editorOrigin);
});

listFixtures().then(() => {
  if (params.get("autoopen")) open();
});
