# Spike S8: editing Office documents in the browser

A throwaway harness that opens, edits and saves Word and Excel files in the browser with no editor server (#602). It tries two editors: Euro-Office as CryptPad builds it, for Word and Excel, and SuperDoc, for Word. It needs nothing of FlareFS: a small Node server stands in for the web app and for the editor's own origin.

What it found is in [FINDINGS.md](FINDINGS.md).

## Files

- `pins.json`: the releases and test files the harness uses, each with its hash.
- `fetch.mjs`: downloads what `pins.json` names, checks each hash, and unpacks it into `vendor/` and `fixtures/`. It leaves out the Arial and Calibri files in Euro-Office's release, and its help pages.
- `lib/x2t.mjs`: runs Euro-Office's converter, x2t (WebAssembly), in Node.
- `lib/ooxml.mjs`: lists what a Word or Excel file holds, feature by feature, so that a file before and after a round trip can be compared without desktop Office. `lib/ooxml.test.mjs` tests what it treats as the same.
- `stage1.mjs`: stage 1, files only. Converts each test file to Euro-Office's format and back with x2t, and opens, edits and exports each Word file with SuperDoc in Node.
- `server.mjs`: the two origins. The page, on one port, plays the web app: it lists the test files, loads one into the editor and keeps what the editor saves. The editor, on the next port, serves the editors' files with the Content Security Policy they need. It also has the relay for stage 4.
- `page/`: the page. It knows the editor's origin and talks to it only by `postMessage`.
- `editor/`: the editor's side. `euro.js` runs x2t and Euro-Office in the frame, and answers the editor's calls to its server; `superdoc-frame.js` does the same for SuperDoc. `channel.js` is the message protocol they share.
- `stage2.mjs`: stage 2, one browser. Opens each test file in each editor in headless Chromium, types into it, saves, and compares the saved file with the original. Also measures the download and the time to open, and collects Content Security Policy reports.
- `stage4.mjs`: stage 4, two browsers on one document through the relay.
- `devices.mjs`: opens the editors on an emulated phone and tablet, taps and types, and keeps screenshots in `out/devices/`.
- `.github/workflows/s8-spike.yml`, at the repo's root: runs stages 1 and 2 on Linux, and fails if a fidelity row differs from FINDINGS.md.

The editors are AGPL, and the fonts in Euro-Office's release have terms of their own. So the harness fetches them from pinned releases, and none of them is committed or uploaded: `vendor/`, `fixtures/`, `out/` and `node_modules/` are ignored. The test files are from [Apache POI's test data](https://github.com/apache/poi/tree/ae74620de8a828f4ec1466773bfb52202a3bc433/test-data) (Apache-2.0), at a pinned commit.

## Run it

You need Node 26 (see `.node-version`), and about 2 GB of disk for the editor's release and Chromium. From this folder:

```sh
npm ci
npm test                    # the comparison's own tests

node fetch.mjs              # x2t and the test files
node stage1.mjs             # prints the stage 1 tables
node stage1.mjs --expect FINDINGS.md   # as CI runs it

npx playwright install chromium
node fetch.mjs --editor     # Euro-Office's release, about 600 MB unpacked
node stage2.mjs             # about 10 minutes
node stage2.mjs --expect FINDINGS.md   # as CI runs it
node stage2.mjs --files sample.docx,WithChart.xlsx --no-sizes   # a few files, no download sizes
node stage4.mjs             # two browsers, through the relay
node devices.mjs            # an emulated phone and tablet
```

Saved files go to `out/stage1/` and `out/stage2/`, named for the editor that saved them. `out/stage2/differences.md` lists what changed in each.

`stage2.mjs` runs the editor with its Content Security Policy enforced. `S8_CSP=report node stage2.mjs` only reports violations, and `S8_CSP=off` sends none.

## Use it by hand, from a tablet or a phone

```sh
node server.mjs --lan
```

This listens on every network interface, and prints the page's address on the local network, such as `http://192.168.1.20:8601`. The editor is on the next port, 8602. Open the page's address on a tablet or a phone on the same network. If it doesn't load, the PC's firewall may be blocking ports 8601 and 8602.

On the page, choose an editor and a test file, or your own file, and **Open**. Edit, then **Save**: the saved file is kept in `out/stage2/` on the PC, and the page offers it as a download too. The time it took to open shows beside the buttons.

Anyone on the network can then reach the harness, save files into `out/stage2/` and post to its relay, so use it on a trusted network and stop it afterwards. Without `--lan`, the server listens on 127.0.0.1 only. `S8_PAGE_PORT=9000` moves both ports.

The page sends nothing anywhere but the harness. SuperDoc's telemetry, which is on by default, is turned off in `editor/superdoc-frame.js` and `stage1.mjs`.
