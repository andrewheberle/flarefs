// Euro-Office, as CryptPad builds it, without its server.
//
// x2t (WebAssembly) converts the file to the editor's own format in this
// page, the editor loads it from a blob: URL, and CryptPad's wrapper answers
// the editor's calls to its server through a "mock server" defined here. On
// save, the editor hands back its own format and x2t converts it to OOXML.
// This follows CryptPad's www/common/onlyoffice/inner.js and
// www/common/outer/x2t.js, cut down to one document and no CryptPad.
//
// With a room in the URL, edits and locks also go through the relay
// (stage 4), as CryptPad sends them through its own server.
"use strict";

(() => {
  const KIND = { docx: "word", docm: "word", xlsx: "cell", xlsm: "cell" };
  // AVS_OFFICESTUDIO_FILE_DOCUMENT_DOCM and _SPREADSHEET_XLSM: x2t keeps a
  // file's macros only when told the target holds them.
  const FORMAT_TO = { docm: 0x40 + 0x0b, xlsm: 0x100 + 0x05 };
  const extOf = (n) => n.split(".").pop().toLowerCase();

  let x2tPromise = null;
  function loadX2t() {
    x2tPromise ??= new Promise((resolve, reject) => {
      window.Module = {
        noInitialRun: true,
        noExitRuntime: true,
        onRuntimeInitialized: () => resolve(window.Module),
        onAbort: reject,
      };
      const s = document.createElement("script");
      // x2t's own prelude reads its src as an absolute URL.
      s.src = `${location.origin}/x2t/x2t.js`;
      s.onerror = () => reject(new Error("x2t.js didn't load"));
      document.head.append(s);
    });
    return x2tPromise;
  }

  function rmr(FS, p) {
    if (!FS.analyzePath(p).exists) return;
    if (FS.isDir(FS.stat(p).mode)) {
      for (const e of FS.readdir(p)) if (e !== "." && e !== "..") rmr(FS, `${p}/${e}`);
      FS.rmdir(p);
    } else FS.unlink(p);
  }

  function convert(X, input, from, to) {
    const FS = X.FS;
    FS.writeFile(`/working/${from}`, input);
    const fmt = FORMAT_TO[extOf(to)];
    FS.writeFile(
      "/working/params.xml",
      '<?xml version="1.0" encoding="utf-8"?>' +
        '<TaskQueueDataConvert xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:xsd="http://www.w3.org/2001/XMLSchema">' +
        "<m_sFontDir>/working/fonts/</m_sFontDir>" +
        "<m_sThemeDir>/working/themes</m_sThemeDir>" +
        `<m_sFileFrom>/working/${from}</m_sFileFrom>` +
        `<m_sFileTo>/working/${to}</m_sFileTo>` +
        (fmt ? `<m_nFormatTo>${fmt}</m_nFormatTo>` : "") +
        "<m_bIsNoBase64>false</m_bIsNoBase64>" +
        "</TaskQueueDataConvert>",
    );
    const code = X.ccall("main1", "number", ["string"], ["/working/params.xml"]);
    if (code !== 0) throw new Error(`x2t ${from} -> ${to}: exit code ${code}`);
    const out = FS.readFile(`/working/${to}`);
    FS.unlink(`/working/${from}`);
    FS.unlink(`/working/${to}`);
    return out;
  }

  let docEditor = null;
  let fileExt = null;
  let kind = null;
  const media = {};

  // Who is editing. A second user, in stage 4, gets another index.
  const random = (n) => crypto.getRandomValues(new Uint32Array(1))[0] % n;
  const myIndex = 2 + random(1000);
  const myId = String(random(1e9));
  const myUnique = myId + myIndex;
  const participants = new Map([
    [myUnique, { id: myUnique, idOriginal: myId, username: S8.user, indexUser: myIndex, connectionId: myUnique, isCloseCoAuthoring: false, view: false }],
  ]);
  // CryptPad always lists a "History" user, so the editor never thinks it's
  // alone and keeps sending its changes. The harness does the same.
  const history = { id: "1", idOriginal: "1", username: "History", indexUser: 1, connectionId: "history", isCloseCoAuthoring: false, view: false };
  const getParticipants = () => ({ index: myIndex, list: [history, ...participants.values()] });

  // Locks, by owner. Word locks are keyed by block, Excel's are a list.
  const locks = new Map();
  const allLocks = () => {
    if (kind === "cell") return [...locks.values()].flatMap((m) => [...m.values()]);
    const out = {};
    for (const m of locks.values()) for (const [k, v] of m) out[k] = v;
    return out;
  };

  // Stage 4: the relay. Messages are kept in order by the relay, and every
  // client applies them in that order, its own included.
  const relay = {
    seq: 0,
    changes: [], // every change so far, for a late joiner
    changesIndex: 0,
    pending: new Map(), // my saveChanges waiting for the relay to order them
    async post(msg) {
      const r = await fetch(`/relay?room=${encodeURIComponent(S8.room)}`, { method: "POST", body: JSON.stringify({ from: myUnique, ...msg }) });
      return (await r.json()).seq;
    },
    async poll(onMessage) {
      for (;;) {
        try {
          const r = await fetch(`/relay?room=${encodeURIComponent(S8.room)}&since=${this.seq}`);
          const { seq, messages } = await r.json();
          for (const m of messages) onMessage(JSON.parse(m));
          this.seq = seq;
        } catch (e) {
          S8.event(`relay: ${e}`);
          await new Promise((ok) => setTimeout(ok, 1000));
        }
      }
    },
  };

  const send = (m) => docEditor.sendMessageToOO(m);

  function parseChanges(changes) {
    let list;
    try {
      list = JSON.parse(changes);
    } catch {
      return [];
    }
    return list.map((c) => ({ docid: "fresh", change: `"${c}"`, time: Date.now(), user: myUnique, useridoriginal: myId }));
  }

  function fromEditor(msg) {
    switch (msg.type) {
      case "auth":
        // The wrapper answers it, with getInitialChanges below.
        break;
      case "isSaveLock":
        send({ type: "saveLock", saveLock: false });
        break;
      case "getLock": {
        const block = msg.block && msg.block[0];
        const lock = { time: Date.now(), user: myUnique, block };
        const mine = locks.get(myUnique) ?? new Map();
        mine.set(kind === "cell" || typeof block !== "string" ? crypto.randomUUID() : block, lock);
        locks.set(myUnique, mine);
        if (S8.room) {
          relay.post({ kind: "locks", locks: [...mine] }).then(() => send({ type: "getLock", locks: allLocks() }));
        } else send({ type: "getLock", locks: allLocks() });
        break;
      }
      case "getMessages":
        send({ type: "message" });
        break;
      case "saveChanges": {
        const changes = parseChanges(msg.changes);
        const finish = () => {
          if (!msg.endSaveChanges) send({ type: "savePartChanges", changesIndex: -1, time: Date.now() });
          else send({ type: "unSaveLock", index: relay.changesIndex, time: Date.now() });
          locks.delete(myUnique);
        };
        if (S8.room) {
          const id = crypto.randomUUID();
          relay.pending.set(id, finish);
          // As CryptPad relays it: the editor only applies a set of changes
          // that's marked as the last of its parts, and releases the locks
          // that come with it.
          relay.post({
            kind: "changes",
            id,
            changes,
            locks: [...(locks.get(myUnique)?.values() ?? [])],
            excelAdditionalInfo: msg.excelAdditionalInfo ?? null,
            startSaveChanges: msg.startSaveChanges,
            endSaveChanges: msg.endSaveChanges,
          });
        } else {
          relay.changesIndex++;
          finish();
        }
        break;
      }
      case "unLockDocument":
        if (msg.releaseLocks && locks.has(myUnique)) {
          const mine = [...locks.get(myUnique).values()];
          locks.delete(myUnique);
          if (S8.room) relay.post({ kind: "release", locks: mine });
        }
        if (msg.isSave) send({ type: "unSaveLock", time: -1, index: -1 });
        break;
      case "cursor":
      case "forceSaveStart":
      case "openDocument":
        break;
      default:
        S8.event(`editor sent ${msg.type}`);
    }
  }

  function fromRelay(m) {
    if (m.kind === "hello" && m.from !== myUnique) {
      if (!participants.has(m.from)) {
        participants.set(m.from, m.participant);
        if (docEditor && ready) send({ type: "connectState", participantsTimestamp: Date.now(), participants: getParticipants().list, waitAuth: false });
        // Answer, so the newcomer lists this user too.
        relay.post({ kind: "hello", participant: participants.get(myUnique) });
      }
      return;
    }
    if (m.kind === "locks" && m.from !== myUnique) {
      locks.set(m.from, new Map(m.locks));
      if (ready) send({ type: "getLock", locks: allLocks() });
      return;
    }
    if (m.kind === "release" && m.from !== myUnique) {
      locks.delete(m.from);
      if (ready && kind === "cell") send({ type: "releaseLock", locks: m.locks });
      return;
    }
    if (m.kind === "changes") {
      relay.changes.push(...m.changes);
      relay.changesIndex++;
      if (m.from === myUnique) {
        relay.pending.get(m.id)?.();
        relay.pending.delete(m.id);
      } else {
        locks.delete(m.from);
        if (ready) {
          send({
            type: "saveChanges",
            changes: m.changes,
            changesIndex: relay.changesIndex,
            locks: m.locks,
            excelAdditionalInfo: m.excelAdditionalInfo,
            startSaveChanges: m.startSaveChanges,
            endSaveChanges: m.endSaveChanges,
          });
        }
      }
    }
  }

  let ready = false;

  S8.on("open", async ({ name, bytes }) => {
    fileExt = extOf(name);
    kind = KIND[fileExt];
    if (!kind) throw new Error(`can't open .${fileExt}`);
    const X = await loadX2t();
    rmr(X.FS, "/working");
    for (const d of ["/working", "/working/media", "/working/fonts", "/working/themes"]) X.FS.mkdir(d);
    const bin = convert(X, new Uint8Array(bytes), `in.${fileExt}`, "Editor.bin");
    for (const f of X.FS.readdir("/working/media")) {
      if (f === "." || f === "..") continue;
      media[f] = URL.createObjectURL(new Blob([X.FS.readFile(`/working/media/${f}`)]));
    }

    if (S8.room) {
      // Catch up on what the room already did, before the editor asks.
      const r = await fetch(`/relay?room=${encodeURIComponent(S8.room)}&since=0`);
      const { seq, messages } = await r.json();
      for (const m of messages) fromRelay(JSON.parse(m));
      relay.seq = seq;
      relay.post({ kind: "hello", participant: participants.get(myUnique) });
      relay.poll(fromRelay);
    }

    const config = {
      document: {
        fileType: fileExt,
        key: "fresh",
        title: name,
        url: URL.createObjectURL(new Blob([bin])),
        permissions: { download: false, print: false, protect: kind === "cell" },
      },
      documentType: kind,
      width: "100%",
      height: "100%",
      editorConfig: {
        customization: { compactHeader: true, chat: false, comments: true, hideRightMenu: true, uiTheme: "theme-classic-light" },
        user: { id: myId, firstname: S8.user, name: S8.user },
        mode: "edit",
        lang: "en",
      },
      events: {
        onDocumentReady: () => {
          ready = true;
          S8.opened();
        },
        onError: (e) => S8.error(`editor: ${JSON.stringify(e?.data ?? e)}`),
      },
    };
    window.APP = window.APP ?? {};
    docEditor = new window.DocsAPI.DocEditor("placeholder", config);
    docEditor.connectMockServer({
      getParticipants,
      getInitialChanges: () => relay.changes,
      getImageURL: async (n) => media[n] ?? media[n.replace(/^media\//, "")] ?? "",
      onMessage: fromEditor,
    });
  });

  S8.on("save", async () => {
    const w = docEditor.getIframe().contentWindow;
    const ed = w.editor || w.editorCell;
    const bin = ed.asc_nativeGetFile();
    const X = await loadX2t();
    // Images added while editing are only blob: URLs in the editor; the
    // converter needs their bytes beside the file's own.
    const urls = w.AscCommon?.g_oDocumentUrls?.getUrls?.() ?? {};
    for (const [k, u] of Object.entries(urls)) {
      const n = k.replace(/^media\//, "");
      if (!/^(blob|data):/.test(u) || X.FS.analyzePath(`/working/media/${n}`).exists) continue;
      X.FS.writeFile(`/working/media/${n}`, new Uint8Array(await (await fetch(u)).arrayBuffer()));
    }
    S8.saved(convert(X, typeof bin === "string" ? bin : new Uint8Array(bin), "Editor.bin", `out.${fileExt}`));
  });

  S8.ready();
})();
