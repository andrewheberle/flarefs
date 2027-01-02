# Spike S8: editing Office documents in the browser

Spike S8 (#602) asked whether Word and Excel files can be edited in the browser, with no editor server, and with which editor. It tried Euro-Office as CryptPad builds it, for Word and Excel, and SuperDoc, for Word.

**Recommendation: build route A, with Euro-Office for Word and Excel, for one person at a time first.** It ran in a frame on an origin of its own, with no server of its own, and opened, edited and saved every test file but one. Desktop Word and Excel opened every file it saved without offering a repair, its macros ran, and its pivot table refreshed and took a change of fields. What it saved kept every feature on the "must survive" list in all but two files, and both of those can be detected before a file is opened. It also drops Word's and Excel's "remove personal information" setting, which FlareFS should put back after a save (see **Document settings**). Two browsers edited one document through a relay of a few dozen lines, so collaboration through a Durable Object looks feasible too. SuperDoc is out: it silently turns some charts into pictures, adds styles to text, and loses the edit to a file with a picture in a comment.

That rests on comparing each file's contents before and after, and on the maintainer's checks in desktop Office on Windows, in a desktop browser and on a phone (stage 3). **No real tablet was tried.** The brief's limit of 15 seconds to open a 1 MB document was set for a tablet, and was only met on a phone, where a file opened in well under 15 seconds. Route B (WOPI) doesn't need a spike of its own.

The spike's code was removed once it had served its purpose; it's in git history up to commit 7877645, under `spikes/s8-office-in-browser/`, with a README that says how to run it. The files named below, such as `pins.json`, are there. The CI runs it mentions went with the code. Its raw results are the tables here. ADR 0057 has what was decided from them.

**Corrected since, in triage (#800 and #833):** more kinds of files lose something than the spike found, and the editor's policy doesn't stop WebRTC. See **Found in triage**, and the note under **Content Security Policy and origins**.

## What was run, and what was only read

Run, on a Linux PC and on GitHub's `ubuntu-latest` runner, with the releases in `pins.json`:

- Euro-Office: CryptPad's [onlyoffice-editor](https://github.com/cryptpad/onlyoffice-editor) `v9.3.2+3` and [onlyoffice-x2t-wasm](https://github.com/cryptpad/onlyoffice-x2t-wasm) `v9.3.2+4`.
- SuperDoc 1.47.7, from npm. Its 2.x releases depend on `@superdoc/docx-engine`, which isn't open source (see **Licensing**), so the spike didn't install them.
- 22 test files from Apache POI's test data, at commit `ae74620`: 10 Word and 12 Excel.
- Stages 1, 2 and 4, in Node and in headless Chromium (Playwright 1.66). Stages 1 and 2 run in CI on every change to the spike.
- A phone and a tablet emulated in Chromium: an iPhone 13's screen (390 by 664) and an iPad's (810 by 1080), with touch.
- Stage 3, by the maintainer: the saved files in desktop Word and Excel on Windows, and the editor in a desktop browser and on a phone, with the test files and two files of the maintainer's own.

Only read, not run:

- A real tablet. None was tried, so the brief's 15-second limit, set for a tablet, has no tablet result.
- Euro-Office's mobile editors, which its release doesn't include.
- Route B.

## Stage 1: files only

In Node, each test file went through Euro-Office's converter, x2t, to the editor's own format and back, with no edit. Each Word file was also opened in SuperDoc's headless editor, edited and exported. Then `lib/ooxml.mjs` compared each feature before and after. It reads the parts of the file that hold the feature, and calls a feature **kept** when what it found is the same: the text, which style each paragraph has (by name, as an editor may renumber the ids), the kinds of direct formatting, each header's text, each tracked change and comment, each picture's bytes, each chart's type and series, and so on. `-` means neither file has the feature.

CI compares these two tables with every run, and fails if a row differs.

<!-- s8:stage1-word -->
| File | Editor | Edit | text | styles | direct formatting | headers and footers | tracked changes | comments | images | charts | footnotes | macros | privacy settings |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| SimpleMacro.docm | Euro-Office (x2t) | - | kept | kept | kept | - | - | - | - | - | - | kept | - |
| SimpleMacro.docm | SuperDoc | yes | kept | kept | kept | - | - | - | - | - | - | kept | - |
| Styles.docx | Euro-Office (x2t) | - | kept | kept | kept | - | - | - | - | - | - | - | - |
| Styles.docx | SuperDoc | yes | kept | kept | kept | - | - | - | - | - | - | - | - |
| VariousPictures.docx | Euro-Office (x2t) | failed: function signature mismatch | | | | | | | | | | | |
| VariousPictures.docx | SuperDoc | yes | kept | kept | kept | - | - | - | kept | - | - | - | - |
| chartex.docx | Euro-Office (x2t) | - | kept | kept | kept | - | - | - | - | kept | - | - | - |
| chartex.docx | SuperDoc | yes | kept | kept | kept | - | - | - | **added** | **changed** | - | - | - |
| comment.docx | Euro-Office (x2t) | - | - | kept | kept | - | - | kept | - | - | - | - | - |
| comment.docx | SuperDoc | yes | - | kept | kept | - | - | kept | - | - | - | - | - |
| delins.docx | Euro-Office (x2t) | - | kept | kept | kept | - | kept | - | - | - | - | - | - |
| delins.docx | SuperDoc | yes | kept | **changed** | kept | - | kept | - | - | - | - | - | - |
| footnotes.docx | Euro-Office (x2t) | - | kept | kept | kept | - | - | - | - | - | kept | - | - |
| footnotes.docx | SuperDoc | yes | kept | kept | kept | - | - | - | - | - | kept | - | - |
| headerFooter.docx | Euro-Office (x2t) | - | - | kept | kept | kept | - | - | - | - | - | - | - |
| headerFooter.docx | SuperDoc | yes | - | kept | kept | kept | - | - | - | - | - | - | - |
| sample.docx | Euro-Office (x2t) | - | kept | kept | kept | kept | - | - | - | - | - | - | **lost** |
| sample.docx | SuperDoc | yes | kept | kept | kept | kept | - | - | - | - | - | - | kept |
| testComment.docx | Euro-Office (x2t) | - | kept | kept | kept | - | - | kept | - | - | - | - | - |
| testComment.docx | SuperDoc | failed: Cannot read properties of undefined (reading 'push') | | | | | | | | | | | |

<!-- s8:stage1-excel -->
| File | Editor | Edit | cells in their rows | text | formulas | styles | headers and footers | comments | images | charts | named ranges | conditional formatting | data validation | pivot tables | macros | privacy settings |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| DataValidations-49244.xlsx | Euro-Office (x2t) | - | **changed** | kept | - | kept | - | - | - | - | - | - | kept | - | - | **lost** |
| ExcelPivotTableSample.xlsx | Euro-Office (x2t) | - | **changed** | kept | - | kept | - | - | - | - | - | - | - | kept | - | - |
| SimpleMacro.xlsm | Euro-Office (x2t) | - | **changed** | kept | - | - | - | - | - | - | - | - | - | - | kept | - |
| SimpleWithComments.xlsx | Euro-Office (x2t) | - | **changed** | kept | - | - | - | **changed** | - | - | - | - | - | - | - | - |
| WithChart.xlsx | Euro-Office (x2t) | - | **changed** | kept | - | - | - | - | - | kept | - | - | - | - | - | - |
| WithConditionalFormatting.xlsx | Euro-Office (x2t) | - | **changed** | kept | kept | - | - | - | - | - | - | kept | - | - | - | **lost** |
| WithThreeCharts.xlsx | Euro-Office (x2t) | - | **changed** | kept | kept | - | - | - | - | kept | kept | - | - | - | - | - |
| headerFooterTest.xlsx | Euro-Office (x2t) | - | **changed** | kept | - | - | kept | - | - | - | - | - | - | - | - | - |
| picture.xlsx | Euro-Office (x2t) | - | **changed** | kept | - | kept | - | - | kept | - | - | - | - | - | - | - |
| simple-table-named-range.xlsx | Euro-Office (x2t) | - | **changed** | kept | kept | - | - | - | - | - | kept | - | - | - | - | - |
| styles.xlsx | Euro-Office (x2t) | - | **changed** | kept | - | kept | - | - | - | - | - | - | - | - | - | - |
| testNames.xlsm | Euro-Office (x2t) | - | **changed** | **changed** | kept | - | - | - | - | - | kept | - | - | - | kept | - |

What the differences are:

- **Every Excel row's "cells in their rows" changes only here.** x2t writes cells one row below their own when it converts its own format straight back to Excel. The editor numbers rows from 0 and x2t from 1, so going through the editor, as stage 2 does, puts them back. It's an artifact of the round trip without the editor. The comment in `SimpleWithComments.xlsx` with its author written twice is the same.
- Euro-Office, `sample.docx`, `DataValidations-49244.xlsx` and `WithConditionalFormatting.xlsx`: x2t drops Word's and Excel's "remove personal information" setting. See **Document settings** under stage 2.
- `testNames.xlsm`: a cell's cached error changes from `#NAME?` to `#NULL!`. Excel recalculates it on opening.
- `VariousPictures.docx`: x2t stops with a WebAssembly error. Each of its pictures alone converts, so it's some combination of them. In the browser the editor shows an error, so this is a refusal, not a loss.
- SuperDoc, `chartex.docx`: two charts whose drawing names an Office 2016 chart type are replaced by their fallback pictures.
- SuperDoc, `delins.docx`: 38 runs of plain text gain the Hyperlink style, and with it an underline.
- SuperDoc, `testComment.docx`: the export fails, with a picture inside a comment.

No editor failed stage 1 outright, so stage 2 tried both.

## Stage 2: one browser, two origins

`server.mjs` serves the page on one port and the editors on the next, so they're two origins, as the web app and an editor's own hostname would be. The page loads a file and sends its bytes to the editor's frame by `postMessage`, and the editor sends the saved file back the same way. Neither editor talks to a server of its own.

- **Euro-Office.** In the frame, x2t converts the file, the editor opens it from a `blob:` URL, and CryptPad's wrapper answers the editor's calls to its server from a "mock server" in `editor/euro.js`. Saving asks the editor for its own format and converts that back with x2t. This is what CryptPad's `inner.js` and `x2t.js` do, cut down to one document.
- **SuperDoc** opens the file itself and exports it.

`stage2.mjs` opens each test file in each editor, types a marker into it, saves, and compares the saved file with the original. In Word the marker goes at the start of the document, and in Excel into cell AZ200, away from the file's own cells. The comparison leaves the marker out. CI compares these tables too.

<!-- s8:stage2-word -->
| File | Editor | Edit | text | styles | direct formatting | headers and footers | tracked changes | comments | images | charts | footnotes | macros | privacy settings |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| SimpleMacro.docm | Euro-Office | yes | kept | kept | kept | - | - | - | - | - | - | kept | - |
| Styles.docx | Euro-Office | yes | kept | kept | kept | - | - | - | - | - | - | - | - |
| VariousPictures.docx | Euro-Office | failed: RuntimeError: null function | | | | | | | | | | | |
| chartex.docx | Euro-Office | yes | kept | kept | kept | - | - | - | - | **changed** | - | - | - |
| comment.docx | Euro-Office | yes | - | kept | kept | - | - | **lost** | - | - | - | - | - |
| delins.docx | Euro-Office | yes | kept | kept | kept | - | kept | - | - | - | - | - | - |
| footnotes.docx | Euro-Office | yes | kept | kept | kept | - | - | - | - | - | kept | - | - |
| headerFooter.docx | Euro-Office | yes | - | kept | kept | kept | - | - | - | - | - | - | - |
| sample.docx | Euro-Office | yes | kept | kept | kept | kept | - | - | - | - | - | - | **lost** |
| testComment.docx | Euro-Office | yes | kept | **changed** | **changed** | - | - | kept | - | - | - | - | - |
| SimpleMacro.docm | SuperDoc | yes | kept | kept | kept | - | - | - | - | - | - | kept | - |
| Styles.docx | SuperDoc | yes | kept | kept | kept | - | - | - | - | - | - | - | - |
| VariousPictures.docx | SuperDoc | yes | kept | kept | kept | - | - | - | kept | - | - | - | - |
| chartex.docx | SuperDoc | yes | kept | kept | kept | - | - | - | **added** | **changed** | - | - | - |
| comment.docx | SuperDoc | yes | - | kept | kept | - | - | kept | - | - | - | - | - |
| delins.docx | SuperDoc | yes | kept | **changed** | kept | - | kept | - | - | - | - | - | - |
| footnotes.docx | SuperDoc | yes | kept | kept | kept | - | - | - | - | - | kept | - | - |
| headerFooter.docx | SuperDoc | yes | - | kept | kept | kept | - | - | - | - | - | - | - |
| sample.docx | SuperDoc | yes | kept | kept | kept | kept | - | - | - | - | - | - | kept |
| testComment.docx | SuperDoc | varies: fails to save, or saves without the edit | | | | | | | | | | | |

<!-- s8:stage2-excel -->
| File | Editor | Edit | cells in their rows | text | formulas | styles | headers and footers | comments | images | charts | named ranges | conditional formatting | data validation | pivot tables | macros | privacy settings |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| DataValidations-49244.xlsx | Euro-Office | yes | kept | kept | - | kept | - | - | - | - | - | - | kept | - | - | **lost** |
| ExcelPivotTableSample.xlsx | Euro-Office | yes | kept | kept | - | kept | - | - | - | - | - | - | - | kept | - | - |
| SimpleMacro.xlsm | Euro-Office | yes | kept | kept | - | - | - | - | - | - | - | - | - | - | kept | - |
| SimpleWithComments.xlsx | Euro-Office | yes | kept | kept | - | - | - | **changed** | - | - | - | - | - | - | - | - |
| WithChart.xlsx | Euro-Office | yes | kept | kept | - | - | - | - | - | kept | - | - | - | - | - | - |
| WithConditionalFormatting.xlsx | Euro-Office | yes | kept | kept | kept | - | - | - | - | - | - | kept | - | - | - | **lost** |
| WithThreeCharts.xlsx | Euro-Office | yes | kept | kept | kept | - | - | - | - | kept | kept | - | - | - | - | - |
| headerFooterTest.xlsx | Euro-Office | yes | kept | kept | - | - | kept | - | - | - | - | - | - | - | - | - |
| picture.xlsx | Euro-Office | yes | kept | kept | - | kept | - | - | kept | - | - | - | - | - | - | - |
| simple-table-named-range.xlsx | Euro-Office | yes | kept | kept | kept | - | - | - | - | - | kept | - | - | - | - | - |
| styles.xlsx | Euro-Office | yes | kept | kept | - | kept | - | - | - | - | - | - | - | - | - | - |
| testNames.xlsm | Euro-Office | yes | kept | kept | kept | - | - | - | - | - | kept | - | - | - | kept | - |

What the differences are:

- **Euro-Office, `comment.docx`: the comment is lost.** The file has a comment on a point, with a `commentReference` but no range around it, as LibreOffice writes one. Euro-Office keeps it as a comment on the whole document, in a part of its own (`commentsDocument.xml`, with a relationship type at `schemas.onlyoffice.com`) that Word ignores. Comments on a range, as Word writes them, are kept (`testComment.docx`). x2t alone keeps it (stage 1), so it's the editor. **This is a silent loss of a feature on the "must survive" list.** It can be detected before opening: a `w:commentReference` whose id has no `w:commentRangeStart`.
- **Euro-Office, `chartex.docx`: two charts are dropped.** Their drawings name an Office 2016 chart type (`mc:Choice Requires="cx"`, with a picture as fallback), and the editor drops the drawing, fallback and all. The file's four ordinary charts are kept. **This is a silent loss too,** of charts of the types Office 2016 added (waterfall, histogram, treemap, sunburst, box and whisker, funnel). It can be detected before opening: an `mc:AlternateContent` whose `mc:Choice` requires `cx`, or a part of the `chartEx` type.
- Euro-Office, `testComment.docx`: the run that holds the comment's mark loses its character style, `annotation reference`, and its theme fonts. That changes how the mark looks, not the comment.
- Euro-Office, `VariousPictures.docx`: the editor shows an error, as in stage 1. Nothing is saved, so nothing is lost silently.
- **Euro-Office, `sample.docx`, `DataValidations-49244.xlsx` and `WithConditionalFormatting.xlsx`: Word's and Excel's "remove personal information" setting is lost.** See **Document settings** below.
- Euro-Office, `SimpleWithComments.xlsx`: the cells' old-style notes come back as threaded comments, Excel's newer kind. Their text and authors are kept. See **Excel's notes** below.
- Euro-Office, `delins.docx`: the file has Track Changes on, so the edit itself became a tracked insertion by the harness's user. That's what Word does. SuperDoc ignores the setting and makes the edit untracked.
- SuperDoc, as in stage 1: `chartex.docx` and `delins.docx` change. `testComment.docx` either fails to save, as in Node, or saves **without the edit**: which one differs from run to run and machine to machine, so CI checks only that the row is there. The harness makes SuperDoc's edit through its API, as stage 1 does, since typed keys sometimes went to the file's comment instead.

Two things the comparison doesn't see: how the formatting looks, and whether desktop Office would open the file without repairing it. Stage 3 covers both.

### Pivot tables and macros

Both survived Euro-Office, saved as `.docm` and `.xlsm`: the VBA project's bytes are unchanged, and the pivot table's parts are all there. In stage 3, desktop Word and Excel ran the macros in `SimpleMacro.docm` and `SimpleMacro.xlsm`, and Excel refreshed the pivot table in `ExcelPivotTableSample.xlsx` and took a change of its fields, so [cryptpad#2316](https://github.com/cryptpad/cryptpad/issues/2316) (a pivot table that can't be changed after a round trip) didn't show in this file.

**So FlareFS needn't refuse them.** That's one sample of pivot tables and two small macros, so it's thin: a file with a pivot table whose source is on another sheet, or one that CryptPad's issue describes, may still break. The design should keep both easy to refuse, by these tests, if one turns up:

- **Macros:** a part named `vbaProject.bin`, or the `.docm`, `.xlsm`, `.dotm` or `.xltm` extension. An `.xlsm` saved as `.xlsx` would lose them, so the harness saves to the file's own extension, and FlareFS must too.
- **Pivot tables:** a part of the `pivotTable` or `pivotCacheDefinition` relationship type.

The two losses above are detected the same way, by reading the file's parts before it opens. FlareFS's web app could do it in the browser with a zip reader, before handing the file to the editor.

### Document settings

Stage 3 found what the comparison didn't look at: `sample.docx` is set to **remove personal information on save** (File, Options, Trust Center), and the file Euro-Office saves isn't. The comparison now has a column for it. Comparing each Word file's `settings.xml` before and after shows what else goes:

| Lost in some files | What it does |
|---|---|
| `removePersonalInformation`, `removeDateAndTime` (`sample.docx`) | Word takes the author's name, and the date and time, off comments, tracked changes and the file's properties when it saves |
| `doNotTrackMoves`, `embedSystemFonts`, `savePreviewPicture` (`headerFooter.docx`) | How Word tracks moved text, whether it embeds fonts, and a preview picture |
| `doNotAutofitConstrainedTables`, `doNotVertAlignCellWithSp`, `doNotBreakConstrainedForcedTable`, `useAnsiKerningPairs`, `cachedColBalance`, `splitPgBreakAndParaMark` (`headerFooter.docx`) | Compatibility options for laying out older documents, which can move text on a page |
| `bordersDoNotSurroundHeader`, `bordersDoNotSurroundFooter` (`testComment.docx`) | Whether a page border goes round the header and footer |
| `doNotDisplayPageBoundaries`, `proofState`, the drawing grid, `rsids` (several) | How Word shows the document, and its own bookkeeping |

Euro-Office adds an empty `documentProtection` element (no protection) and `trackRevisions` set to off, which change nothing. x2t alone drops the same settings (stage 1), and the string `removePersonalInformation` isn't in x2t or the editor at all, so neither knows it and nothing in the editor can keep it.

**What FlareFS should do: put the two privacy settings back.** Someone who turned the setting on would otherwise go on adding their name to the file, and to every later save in desktop Word, without being told. The web app has the original file when it saves, so it can copy `w:removePersonalInformation` and `w:removeDateAndTime` from the original's `word/settings.xml` into the saved one: two empty elements, which change nothing else. Refusing the file would be safe too, but putting the setting back is simple, and keeps these files editable. The editor also writes the user's name into the comments and tracked changes it makes, as Word does; with the setting back, desktop Word takes the names off at its next save, as it would have.

The layout options are a smaller risk: a document from an older Word could lay out differently after an edit in the browser. Stage 3 didn't see that, in the maintainer's own files or the test files. The design could put them back the same way, or leave them.

**Excel's setting of the same kind is lost too.** `DataValidations-49244.xlsx` and `WithConditionalFormatting.xlsx` have `filterPrivacy="1"` on `workbookPr`, and the files Euro-Office saves don't, already in x2t (stage 1). The fix is the same: copy the attribute back from the original's `xl/workbook.xml`.

### Excel's notes

Old-style Excel comments ("notes" since Excel 365), as in `SimpleWithComments.xlsx`, come back from Euro-Office as threaded comments, which have replies: stage 3 saw Excel offer **Reply** on them. Their text and authors are kept. It's the editor, not x2t, which keeps notes as notes (stage 1).

For versions of Excel without threaded comments (Excel 2019 and earlier), the saved file also has a note for each comment, in the old part (`xl/comments1.xml`), with the author's name and the text, as Excel itself writes them. Read from the file, not tried in an older Excel: those versions would show the note, with its text, and an author that reads as an id (`tc={...}`), where Excel's own fallback notes say they're threaded comments.

That's a change of form, not a loss, so FlareFS needn't refuse these files. An office still on Excel 2019 or earlier would notice it.

### Download and time to open

Measured on loopback, in headless Chromium on the PC and on GitHub's runner. "Cached" is a second open in the same browser profile, after the first has filled the HTTP cache. Each origin serves its files with Brotli, as Cloudflare would.

| Editor | File | First open downloads | First open takes (PC) | First open takes (CI) | Cached open downloads | Cached open takes (PC) | Cached open takes (CI) |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Euro-Office | sample.docx (14 KB) | 15.5 MB | 4.6 s | 2.0 s | 0 MB | 3.6 s | 1.5 s |
| Euro-Office | WithChart.xlsx (9 KB) | 14.6 MB | 3.5 s | 1.4 s | 0 MB | 3.9 s | 1.5 s |
| SuperDoc | sample.docx (14 KB) | 1.5 MB | 2.7 s | 1.0 s | 0 MB | 1.3 s | 0.5 s |

Euro-Office's first open of a Word file is x2t (6.9 MB, nearly all of it `x2t.wasm`), the editor's code (4.1 MB), fonts (3.4 MB) and its interface (0.8 MB). Both are under the brief's 20 MB. An open is mostly the browser compiling x2t and laying out the document, not downloading, which is why a cached open isn't much faster on the PC. Whether a 1 MB document opens within 15 seconds on a tablet over Wi-Fi is for stage 3.

Two things for hosting:

- `x2t.wasm` is 38 MB uncompressed, over the 25 MiB a file in Workers Static Assets may be. It would be served compressed, from R2, or in pieces.
- Euro-Office fetches its CJK fallback font, `WenQuan.ttf` (9 MB, 4.2 MB with Brotli), the first time it applies another person's change (stage 4), and probably the first time it meets text that needs it. It's a candidate for leaving out or replacing with a smaller font.

### Content Security Policy and origins

The editor's origin sends this policy, where `<page>` is the page's origin. Stage 2 runs with it enforced, and neither editor reported a violation. CI fails if one does:

```
default-src 'self';
script-src 'self' 'unsafe-inline' 'unsafe-eval' 'wasm-unsafe-eval';
style-src 'self' 'unsafe-inline';
img-src 'self' blob: data:;
font-src 'self' blob: data:;
connect-src 'self' blob: data:;
worker-src 'self' blob:;
frame-src 'self' blob:;
frame-ancestors 'self' <page>;
base-uri 'none'; form-action 'none'; object-src 'none'
```

- Euro-Office needs `unsafe-inline` for scripts, as its pages have inline scripts and event handlers, and `unsafe-eval` and `wasm-unsafe-eval` for its code and x2t. It runs its editor in a frame of its own origin (`frame-src 'self'`), and the wrapper reaches into that frame, so the wrapper and the editor must share an origin.
- SuperDoc needed no more than the same policy. It would likely run with less, but the spike didn't narrow it.
- The page's own policy is `default-src 'self'; frame-src <editor>`. It needs nothing of the editor's permissions, and talks to it only by `postMessage`, each side checking the other's origin. The harness tells the editor the page's origin in the frame's URL; a real editor would have it fixed in its config.
- So the web app stays as strict as it is (`serveApp` in `server/src/worker.ts`), and the editor goes on a hostname of its own, as the brief's Q7 expected. `connect-src 'self'` keeps the editor's ordinary requests, such as `fetch` and WebSockets, to its own origin.
- **Corrected in triage (#833): this policy doesn't keep a document in the editor.** This section first said that `connect-src 'self'` keeps the editor from sending a document anywhere but its own origin. It doesn't cover WebRTC. In a test in Chromium, a script on the editor's page could send data out over WebRTC, from a sandboxed frame too, and Chromium ignored the policy setting meant to block it, `webrtc 'block'`. ADR 0057 accepts this as a known gap.

## Found in triage

*Added from #800's triage, after the spike.* The harness ran again, with the same pinned releases, on 36 more of Apache POI's files, in headless Chromium. It found losses and failures that the 22 files above don't show:

| File has | What happened | Can it be detected first? |
|---|---|---|
| A digital signature (3 files) | Saved without the signature, and no warning | Yes: a `digital-signature/origin` relationship |
| An Excel 4 macro sheet (1 file) | The sheet is gone, and no warning | Yes: an `xlMacrosheet` relationship |
| Fonts embedded in the document (1 file) | The fonts are gone | Yes: `font` relationships |
| EMF or WMF pictures, as embedded objects often have (8 files) | 6 failed to open, with an x2t memory error. In one of two Chromium builds the whole tab crashed. The other 2 opened | Partly: the picture is easy to find, but not all fail |
| A password to open (2 files) | Refused, with an error | Yes |
| Read-only or sheet protection (2 files) | Protection kept, and the test's typing was refused | No need |

So the two losses in stage 2 aren't the only ones that FlareFS has to look for before it opens a file.

## Stage 3: checks by hand

Done by the maintainer, from the checklist on the PR, with desktop Office on Windows, a desktop browser and a phone on the same network as `node server.mjs --lan`.

| Check | Result |
|---|---|
| Every `euro-` file from stage 2, opened in desktop Word or Excel | All opened without an error or an offer to repair |
| The same, compared with the originals by eye | Two differences the comparison hadn't reported: `sample.docx` loses its "remove personal information" setting (see **Document settings**), and the notes in `SimpleWithComments.xlsx` become threaded comments (see **Excel's notes**). Two it had: the comment on a point in `comment.docx` is missing, and `VariousPictures.docx` has no saved file |
| Macros in `euro-SimpleMacro.docm` and `euro-SimpleMacro.xlsm` | There, and they run |
| Pivot table in `euro-ExcelPivotTableSample.xlsx` | Opened after Excel's prompt to enable content; refreshing it and moving its fields worked |
| Desktop browser: the test files and two of the maintainer's own, a Word document and a workbook, edited and saved | Editing works. The saved files opened in desktop Office. One also opened in Word on a phone, with the changes |
| Phone: the maintainer's files in Euro-Office | Usable, though its interface isn't made for a phone. A file opened in much less than 15 seconds |
| Tablet | Not tried, and no more checks are planned for now |

**The brief's limit of 15 seconds to open a 1 MB document, with the editor cached, was set for a tablet, and was only met on a phone.** A phone is the smaller and usually slower device, so a tablet will likely meet it too, but no real tablet was tried. The phone's model and browser, and the exact times, weren't recorded.

### What the emulated phone and tablet showed

From `devices.mjs`. In Chromium, with an iPad's screen, both editors opened in about the same time as on the desktop, and a tap and typing put text where the tap was. Euro-Office shows its desktop interface, which fits a tablet. On an iPhone's screen it shows the same desktop interface, cramped: the document doesn't fit the width, and most of the toolbar is behind **More**. Typing works. SuperDoc on the phone has a short toolbar, but also doesn't fit the page to the screen.

From this, the emulated phone looked unusable for more than a word. **The maintainer found a real phone usable, though not ideal**, and the files saved there opened in desktop Office, so the emulation undersold it. Emulation in Chromium isn't Safari, which iPhones and iPads use whatever the browser's name.

### What a phone interface would take

Read, not run. ONLYOFFICE's source, which Euro-Office forks, has separate mobile editors for documents and spreadsheets (`apps/documenteditor/mobile` and `apps/spreadsheeteditor/mobile` in `web-apps`, built with React and Framework7). CryptPad's release has none of their files, and CryptPad tracks its mobile view as broken ([cryptpad#2289](https://github.com/cryptpad/cryptpad/issues/2289), [cryptpad#2093](https://github.com/cryptpad/cryptpad/issues/2093)). A phone interface would mean:

- building those editors from Euro-Office's source, with the same `sdkjs` as the desktop editor, which they share;
- making CryptPad's wrapper and mock server load them, as they load only the desktop editor now;
- testing them on real phones.

That's days to weeks, not hours, and its download is unmeasured: the mobile editors' own code would replace the desktop interface's 0.8 MB, and x2t, `sdkjs` and the fonts would stay. As the desktop interface is already usable on a phone, a phone interface makes editing there comfortable rather than possible. It fits a roadmap item, which is the second follow-up below.

## Stage 4: two browsers on one document

**It works for Word and Excel in Euro-Office, after one attempt and two fixes.** `stage4.mjs` opens a test file in two browser profiles, Alice and Bob, in one room of the harness's relay, which keeps the room's messages in order and hands them out by long polling. Alice types a word at the start, and Bob one at the end. Then each saves, and both saved files must hold both words. A third, Carol, joins after the edits and saves at once, so her file must hold them from the room's history alone.

| File | Alice's save | Bob's save | Carol's save (joined late) | Bob waited to type | Relay messages | Relay bytes |
| --- | --- | --- | --- | --- | --- | --- |
| sample.docx | both | both | both | 2.2 s | 11 (hello 4, changes 7) | 6,232 |
| WithChart.xlsx | both | both | both | 0.1 s | 8 (hello 4, locks 2, changes 2) | 3,206 |

The relay carries what CryptPad's server carries for the editor: who is in the room, the locks the editor asks for (Excel locks the cells being edited; Word in its fast mode doesn't), and each batch of changes, with the sender's locks. Every client applies the batches in the relay's order, its own included, and a late joiner applies them all as it opens.

What it took, and what's still open:

- **The editor applies another person's changes only when they're marked as the last part of a batch** (`endSaveChanges`), and releases the locks sent with them. The first attempt left that out, and only the late joiner saw the other's changes.
- **While the editor applies another person's change, it takes no input, and typing in that time is lost without a word.** The first change in a Word document made it fetch `WenQuan.ttf`, 4.2 MB, and nothing could be typed until it arrived. Over Wi-Fi that's seconds. The harness now waits for the editor before typing. A real editor would preload the font, or a smaller one, when collaboration starts.
- The relay doesn't carry cursors, so nobody sees where the others are. The editor sends one on each move, which a real relay would pass on, and which the cost below counts.
- Not tried: reconnecting, two people in the same paragraph or cell, undo across users, and saving for the group. The brief's design has one browser save for the room. In the harness each saves for itself.

SuperDoc wasn't tried. It's out on fidelity, and its collaboration is a different design (Yjs).

## Licensing

These are questions, not answers. Nothing here is legal advice.

| # | Question | Who can answer |
|---|---|---|
| 1 | Is the editor, served from its own hostname in its own frame and talking to the MIT web app only by `postMessage`, a separate program from FlareFS, so that the AGPL's terms reach only the editor? | A lawyer who knows open source licences, for example through the Software Freedom Conservancy or the FSF's licensing team |
| 2 | Would any change to FlareFS's own licence be needed at all, with the editor kept separate? If FlareFS were relicensed (to the AGPL, say), what would it mean for people who already use it under MIT? Versions already released stay MIT for them, but would anything else change for operators who deploy it, or for forks? | The same lawyer. The maintainer, as FlareFS's only contributor, can relicense |
| 3 | Each FlareFS operator who turns editing on serves the editor to their users over a network. What does the AGPL's section 13 ask of them: a link to the pinned release's source, and to the source of any change FlareFS makes to it? | The same lawyer |
| 4 | Euro-Office's additional terms, under the AGPL's section 7, ask for notices to be kept, changes to be marked, and the interface to name ONLYOFFICE as the original developer. Does CryptPad's build meet them, and what must FlareFS's editor page show? | Euro-Office's maintainers and CryptPad (XWiki SAS), with the lawyer |
| 5 | Is ONLYOFFICE's dispute with Euro-Office settled, or could it reach someone who serves Euro-Office? | The lawyer, from ONLYOFFICE's (Ascensio System SIA's) and Euro-Office's published statements |
| 6 | May FlareFS use the names "Euro-Office" and "ONLYOFFICE" in its interface and documentation, given that the terms grant no trademark rights? | The trademark holders |
| 7 | The release's fonts and dictionaries each have their own licences. The harness leaves out Arial and Calibri, whose notices name Monotype and Microsoft, and stands in Arimo and Carlito. Which of the rest (WenQuanYi Zen Hei, under the GPL with a font exception, and the dictionaries, under the GPL, LGPL, MPL and others) may operators serve, and with what notices? | The lawyer, from each file's licence |
| 8 | SuperDoc, if it were ever used: is 1.x, which npm tags `legacy` and which is AGPL-3.0, still maintained? SuperDoc 2.x depends on `@superdoc/docx-engine`, whose licence isn't open source and forbids, among other things, benchmarking it and analysing it with AI. Is a commercial licence the only way to 2.x? | SuperDoc's vendor |

SuperDoc 1.x also sends telemetry, on by default, to `ingest.superdoc.dev`. The harness turns it off. One early run in Node, of one test file, sent it before the harness did; it holds no FlareFS data.

## Route B, on paper

Not run, as the brief says. Route B would add a server that sees decrypted documents (against ADR 0023's boundary), US$8-16 a month for each operator plus any editor licence, and a design for WOPI's 30-minute locks. Route A worked without any of that, and stage 3 didn't rule Euro-Office out, so route B doesn't need a spike of its own. It would if a real tablet turned out too slow or unusable.

## Cost, against the README's office

The spike itself changes no billable usage. For the design that follows:

**Editing by one person** costs what an upload that replaces a file does (#212), plus opening the file for writing. At the README's guess for uploads, 100 edits a month for each of 25 people, that's 2,500 opens and saves: about 7 messages each with the open and close, so about 18k messages (0.9k DO requests at 20:1), 0.3M rows read and 55k written a month, and a download and an upload of the file's chunks. That's the same as the upload line already in the README, and moves none of the table's figures. The editor's files are static: from Workers Static Assets they cost nothing, and from R2 a Class B read for each file the browser hasn't cached, a few thousand a month at most.

**Collaboration through a Durable Object**, one room for each open document. From stage 4, Word in its fast mode sends a batch of changes about once a second while someone types, and a cursor on each move. Excel sends a lock and a batch for each cell. Assume:

- 50 sessions a month in which two people edit together, two for each of the 25 people, of 30 minutes each, with each person typing half the time;
- about 1 batch and 1 cursor a second while typing, so about 1,800 incoming messages for each person, 3,600 a session, and 180k a month. Outgoing messages aren't billed;
- each batch kept as a row until a save, for recovering unsaved edits, so about 900 rows written for each person, 90k a month, and as many removed after each save.

| Meter | A month | Against what the README's office uses |
|---|---|---|
| DO requests | 180k messages at 20:1 is 9k, plus 100 WebSocket upgrades | 0.88M becomes 0.89M of the included 1M |
| DO duration | 50 rooms awake 30 minutes each at 128 MB: about 11k GB-s | 329k becomes 340k GB-s of the included 400k (85%) |
| DO rows written | about 90k, and as many deleted | 0.2% of the included 50M |
| DO rows read | a late joiner reads the room's rows: a few thousand | negligible |

So collaboration at this level costs nothing more, but uses about 3% of the included DO duration, which is already the meter closest to its limit after DO requests. A room left open with nobody typing hibernates, so duration follows the time people spend editing together. Ten times the guess, 500 sessions a month, would put DO duration over the included amount by about 40k GB-s, about $0.50 a month.

## Follow-ups, if the answer is to build

Drafts for the maintainer to file.

### 1. ADR: edit Word and Excel files in the browser (amends ADR 0025)

> ADR 0025 leaves editing out of the web app. Spike S8 (#602) found that Euro-Office, as CryptPad builds it, edits Word and Excel files in the browser with no editor server, on an origin of its own. This ADR decides whether FlareFS offers it, and how:
>
> - The editor runs on a hostname of its own, with the Content Security Policy in S8's `FINDINGS.md`. The web app's own policy doesn't change. The two talk only by `postMessage`, and the editor's pages accept messages only from the web app's origin, fixed in their config. (S8's harness takes it from the frame's URL, which a real editor mustn't.)
> - The web app opens the file for writing through its **Session**, so the one-writer rule (ADR 0043) holds: a document open in desktop Word shows as **Locked** in the browser, and the reverse. It keeps the **Handle** listed while the editor is open, and saves through the upload path (#212).
> - Before opening, the web app reads the file's parts and refuses files the editor would damage, offering the download instead: Office 2016 chart types (`mc:Choice Requires="cx"`, or a `chartEx` part) and comments on a point (a `w:commentReference` with no `w:commentRangeStart`). Files with macros or pivot tables are edited, saved to their own extension; S8 tried one sample of each, so the same check can refuse them if a later file breaks.
> - After a save, the web app puts back the "remove personal information" settings from the original, as the editor drops them: Word's `w:removePersonalInformation` and `w:removeDateAndTime`, and Excel's `filterPrivacy`. Old-style Excel notes come back as threaded comments, which the ADR accepts as a change of form.
> - Laptops and desktops first. Tablets are expected to work, but S8 tried none, so a tablet is checked against S8's limit (a 1 MB document open within 15 seconds, editor cached) before the ADR is accepted.
> - What happens to unsaved edits when a tab loses its **Session** for more than 90 s (ADR 0040).
> - The editor's licensing, from the answers to S8's questions, and whether it's on by default.
>
> Cost: editing by one person costs what an upload that replaces a file does, which the README's table already counts. Collaboration, if a later ADR adds it, is estimated in S8's `FINDINGS.md` at about 9k DO requests and 11k GB-s of DO duration a month for the README's office.

### 2. Roadmap: edit documents on a phone

> Spike S8 (#602) found that Euro-Office's release has only its desktop interface. On a real phone that's usable, though not ideal: a file opened well within S8's 15 seconds, and edits saved there opened in desktop Office. ONLYOFFICE's source has mobile editors for documents and spreadsheets, made for touch and small screens, which CryptPad doesn't build. This item is to build them from Euro-Office's source, make CryptPad's wrapper load them, measure their download, and test them on real phones, so that editing on a phone is comfortable rather than only possible. Not before editing on laptops and desktops has shipped.
