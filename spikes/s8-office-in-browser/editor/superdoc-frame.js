// SuperDoc 1.x (the AGPL-only line; 2.x needs a proprietary engine, see
// FINDINGS.md), from its own release build, with no server.
"use strict";

(() => {
  let superdoc = null;
  let name = null;

  S8.on("open", async (msg) => {
    name = msg.name;
    const file = new File([msg.bytes], name, { type: "application/vnd.openxmlformats-officedocument.wordprocessingml.document" });
    // Kept on window too, for stage 2 to check its edit landed.
    window.s8superdoc = superdoc = new window.SuperDoc({
      selector: "#editor",
      toolbar: "#toolbar",
      document: file,
      documentMode: "editing",
      user: { name: S8.user, email: `${S8.user.toLowerCase()}@example.invalid` },
      // On by default: it posts each open to ingest.superdoc.dev.
      telemetry: { enabled: false },
      onReady: () => S8.opened(),
      onException: (e) => S8.error(`superdoc: ${e?.error?.message ?? JSON.stringify(e)}`),
    });
  });

  S8.on("save", async () => {
    const blob = await superdoc.export({ exportType: ["docx"], commentsType: "external", triggerDownload: false, isFinalDoc: false });
    S8.saved(new Uint8Array(await blob.arrayBuffer()));
  });

  S8.ready();
})();
