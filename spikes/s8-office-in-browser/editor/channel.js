// The editor's side of the page's messages. Only the page's origin, given in
// the URL and checked by frame-ancestors, may send to it.
"use strict";

const S8 = (() => {
  const params = new URLSearchParams(location.search);
  const parentOrigin = params.get("parent");
  const post = (msg, transfer) => window.parent.postMessage(msg, parentOrigin, transfer);
  const handlers = {};
  window.addEventListener("message", (ev) => {
    if (ev.origin !== parentOrigin || ev.source !== window.parent) return;
    const h = handlers[ev.data?.type];
    if (h) {
      Promise.resolve()
        .then(() => h(ev.data))
        .catch((e) => post({ type: "error", message: String(e?.stack ?? e) }));
    }
  });
  window.addEventListener("error", (e) => post({ type: "event", text: `error: ${e.message}` }));
  return {
    params,
    room: params.get("room") || "",
    user: params.get("user") || "Tester",
    on: (type, fn) => (handlers[type] = fn),
    ready: () => post({ type: "ready" }),
    opened: () => post({ type: "opened" }),
    saved: (bytes) => post({ type: "saved", bytes }, [bytes.buffer]),
    error: (message) => post({ type: "error", message }),
    event: (text) => post({ type: "event", text }),
  };
})();
