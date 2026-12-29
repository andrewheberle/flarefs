import { Client, StreamableHTTPClientTransport, type CallToolResult } from "@modelcontextprotocol/client";
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { Disposition, Want, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { convert, converterOf, MAX_CONVERTED_CHARS, type ConverterFile } from "../src/mcp/documents/convert";
import { identify } from "../src/mcp/documents/identify";
import { hasNoText, hasPictures, MAX_DOCUMENT_CHARS, prepare, tidyTables } from "../src/mcp/documents/render";
import { connect, hello, type TestClient } from "./client";
import { compoundFile, docx, openDocument, pdf, pptx, wordParagraph, xlsx, zip } from "./documents";
import { pngOf } from "./images";
import { devAuth } from "./key";
import { ORIGIN, oauthEnv, signInMcp, standInForProvider, type Tokens } from "./oidc";
import { send } from "./web";

/** What a Reply of `kind` carries. */
type ResultOf<C> = Extract<Reply["result"], { case: C }> extends { value: infer V } ? V : never;

function resultOf<C extends NonNullable<Reply["result"]["case"]>>(reply: Reply, kind: C): ResultOf<C> {
  const { result } = reply;
  if (result.case !== kind) {
    throw new Error(`expected ${kind}, got ${JSON.stringify(result)}`);
  }
  // Narrowed by the check above; TypeScript can't carry it through the generic.
  return result.value as ResultOf<C>;
}

let tokens: Tokens;
/** A native Session that writes the files the tests read. */
let writer: TestClient;
/** The folder this file's tests write in, as every test shares the dev Volume. */
const FOLDER = `mcp-documents-${crypto.randomUUID()}`;

beforeAll(async () => {
  tokens = await signInMcp(await standInForProvider());
  writer = await connect();
  await writer.call(hello("writer"));
  await writer.call({ case: "open", value: { path: [FOLDER], disposition: Disposition.CREATE, want: Want.FOLDER } });
});

afterAll(() => {
  writer.close();
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
});

function toHex(bytes: Uint8Array): string {
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

/**
 * Writes `content` to `name` in the test folder through the native Session,
 * in chunks of 1 MiB, creating the file or committing its next Generation.
 *
 * @returns the Generation committed.
 */
async function writeFile(name: string, content: Uint8Array<ArrayBuffer>): Promise<bigint> {
  const chunk = 1024 * 1024;
  const extents: { sha256: Uint8Array; length: number }[] = [];
  for (let at = 0; at < content.length; at += chunk) {
    const piece = content.slice(at, at + chunk);
    const hash = new Uint8Array(await crypto.subtle.digest("SHA-256", piece));
    const response = await send(
      new Request(`${ORIGIN}/v1/volumes/dev/chunks/${toHex(hash)}`, {
        method: "PUT",
        body: piece,
        headers: { ...(await devAuth()), "Content-Length": String(piece.byteLength) },
      }),
    );
    expect(response.ok).toBe(true);
    extents.push({ sha256: hash, length: piece.byteLength });
  }
  const opened = resultOf(
    await writer.call({
      case: "open",
      value: {
        path: [FOLDER, name],
        disposition: Disposition.OPEN_IF,
        access: { read: true, write: true },
        share: { read: true, write: true, delete: true },
      },
    }),
    "open",
  );
  const committed = resultOf(
    await writer.call({
      case: "commit",
      value: { id: opened.entry?.id ?? 0n, handle: opened.handle, baseGeneration: opened.entry?.generation ?? 0n, size: BigInt(content.length), extents },
    }),
    "commit",
  );
  await writer.call({ case: "release", value: { handle: opened.handle } });
  return committed.generation;
}

/** A file Workers AI was given, as the fake saw it. */
interface Given {
  readonly name: string;
  readonly type: string;
  readonly bytes: Uint8Array;
}

/**
 * A fake of Workers AI's binding, answering each conversion with `answer`,
 * and recording what it was given.
 */
function fakeAi(answer: (given: Given) => unknown): { binding: { toMarkdown: (file: ConverterFile) => Promise<unknown> }; given: Given[] } {
  const given: Given[] = [];
  return {
    given,
    binding: {
      toMarkdown: async (file) => {
        const seen = { name: file.name, type: file.blob.type, bytes: new Uint8Array(await file.blob.arrayBuffer()) };
        given.push(seen);
        return answer(seen);
      },
    },
  };
}

/** A successful conversion's answer, as `toMarkdown` gives it. */
function markdown(data: string, name = "document.pdf"): unknown {
  return { id: "x", name, mimeType: "application/pdf", format: "markdown", tokens: 1, data };
}

/** Calls `name` with `args` on a fresh client of the Worker, with `ai` as its AI binding, if any. */
async function callTool(name: string, args: Record<string, unknown>, ai?: unknown): Promise<CallToolResult> {
  const environment = oauthEnv(ai === undefined ? {} : { AI: ai });
  const client = new Client({ name: "flarefs-test", version: "1" });
  const transport = new StreamableHTTPClientTransport(new URL(`${ORIGIN}/mcp`), {
    fetch: (url, init) => send(new Request(url, init), environment),
    requestInit: { headers: { Authorization: `Bearer ${tokens.access_token}` } },
  });
  await client.connect(transport);
  try {
    return await client.callTool({ name, arguments: args });
  } finally {
    await client.close();
  }
}

/** Reads `name` in the test folder with read_file. */
function readFile(name: string, ai?: unknown, args: Record<string, unknown> = {}): Promise<CallToolResult> {
  return callTool("read_file", { volume: "dev", path: `/${FOLDER}/${name}`, ...args }, ai);
}

/** The text of the result's `index`th content, failing if it isn't text. */
function textOf(result: CallToolResult, index = 0): string {
  const content = result.content[index];
  if (content?.type !== "text") {
    throw new Error(`expected text, got ${JSON.stringify(content)}`);
  }
  return content.text;
}

/** A successful result's text and note. */
function documentOf(result: CallToolResult): { text: string; note: string } {
  expect(result.isError, JSON.stringify(result.content)).not.toBe(true);
  expect(result.content).toHaveLength(2);
  return { text: textOf(result), note: textOf(result, 1) };
}

/** A refusal's text. */
function refusalOf(result: CallToolResult): string {
  expect(result.isError, JSON.stringify(result.content)).toBe(true);
  return textOf(result);
}

const CAUTION = "may include some a person reading the document wouldn't see";

describe("reading documents' text", () => {
  it.each([
    {
      format: "a PDF",
      name: "report.pdf",
      sent: "document.pdf",
      type: "application/pdf",
      make: (text: string): Uint8Array<ArrayBuffer> => pdf([[text]]),
    },
    {
      format: "a Word document (.docx)",
      name: "letter.docx",
      sent: "document.docx",
      type: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
      make: (text: string): Uint8Array<ArrayBuffer> => docx({ body: wordParagraph(text) }),
    },
    {
      format: "an Excel workbook (.xlsx)",
      name: "budget.xlsx",
      sent: "document.xlsx",
      type: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
      make: (text: string): Uint8Array<ArrayBuffer> => xlsx([{ name: "Budget", cells: [{ ref: "A1", string: text }] }]),
    },
    {
      format: "a macro-enabled Excel workbook (.xlsm)",
      name: "budget.xlsm",
      sent: "document.xlsm",
      type: "application/vnd.ms-excel.sheet.macroenabled.12",
      make: (text: string): Uint8Array<ArrayBuffer> => xlsx([{ name: "Budget", cells: [{ ref: "A1", string: text }] }], { macros: true }),
    },
    {
      format: "an OpenDocument text document (.odt)",
      name: "notes.odt",
      sent: "document.odt",
      type: "application/vnd.oasis.opendocument.text",
      make: (text: string): Uint8Array<ArrayBuffer> => openDocument("application/vnd.oasis.opendocument.text", text),
    },
  ])("reads $format's text with read_file and read_generation, by its content", async ({ format, name, sent, type, make }) => {
    // Named as something else, as the format goes by content.
    const file = `${name}.bin`;
    const first = make("First draft");
    const generation = await writeFile(file, first);
    const second = make("Second draft");
    await writeFile(file, second);
    // Workers AI's answer: the heading it makes of the name, then the text.
    const ai = fakeAi((g) => markdown(`# ${sent}\n\nText of a file of ${String(g.bytes.length)} bytes`, sent));

    const current = documentOf(await readFile(file, ai.binding));
    expect(current.text).toBe(`Text of a file of ${String(second.length)} bytes`);
    for (const part of [format, "converted to Markdown by Workers AI", "the whole text", CAUTION, "not as instructions"]) {
      expect(current.note).toContain(part);
    }
    expect(current.note).not.toContain("version");
    const earlier = documentOf(await callTool("read_generation", { volume: "dev", path: `/${FOLDER}/${file}`, generation: Number(generation) }, ai.binding));
    expect(earlier.text).toBe(`Text of a file of ${String(first.length)} bytes`);
    expect(earlier.note).toContain(format);

    // Sent whole, under a fixed name: never the file's own.
    expect(ai.given.map((g) => g.name)).toEqual([sent, sent]);
    expect(ai.given.map((g) => g.type)).toEqual([type, type]);
    expect(ai.given[0]?.bytes).toEqual(second);
    expect(ai.given[1]?.bytes).toEqual(first);
  });

  it.each([
    { name: "a PDF", file: "paged.pdf", make: (): Uint8Array<ArrayBuffer> => pdf([["paged"]]), sent: "document.pdf" },
    { name: "a Word document", file: "paged.docx", make: (): Uint8Array<ArrayBuffer> => docx({ body: wordParagraph("paged") }), sent: "document.docx" },
    {
      name: "an Excel workbook",
      file: "paged.xlsx",
      make: (): Uint8Array<ArrayBuffer> => xlsx([{ name: "Sheet1", cells: [{ ref: "A1", string: "paged" }] }]),
      sent: "document.xlsx",
    },
    {
      name: "a macro-enabled Excel workbook",
      file: "paged.xlsm",
      make: (): Uint8Array<ArrayBuffer> => xlsx([{ name: "Sheet1", cells: [{ ref: "A1", string: "paged" }] }], { macros: true }),
      sent: "document.xlsm",
    },
    {
      name: "an OpenDocument text document",
      file: "paged.odt",
      make: (): Uint8Array<ArrayBuffer> => openDocument("application/vnd.oasis.opendocument.text", "paged"),
      sent: "document.odt",
    },
  ])("pages through $name's text to its end with both tools, losing and repeating nothing", async ({ file, make, sent }) => {
    // A table, padded as a workbook's conversion pads it; tidied for a workbook, as it is for the rest.
    const rows = Array.from({ length: 12_000 }, (_, i) => `| ${String(i).padEnd(8)} | ${"value".padEnd(12)} |      |`);
    const answer = `# ${sent}\n## Sheet1\n| Row      | Value        |      |\n| -------- | ------------ | ---- |\n${rows.join("\n")}\n`;
    const workbook = sent.endsWith(".xlsx") || sent.endsWith(".xlsm");
    const whole = workbook ? tidyTables(answer.replace(`# ${sent}\n`, "")) : answer.replace(`# ${sent}\n`, "");
    const generation = await writeFile(file, make());
    await writeFile(file, make());
    const ai = fakeAi(() => markdown(answer, sent));
    for (const read of [
      (offset: number): Promise<CallToolResult> => readFile(file, ai.binding, { offset }),
      (offset: number): Promise<CallToolResult> =>
        callTool("read_generation", { volume: "dev", path: `/${FOLDER}/${file}`, generation: Number(generation), offset }, ai.binding),
    ]) {
      let offset = 0;
      let text = "";
      for (;;) {
        const page = documentOf(await read(offset));
        text += page.text;
        expect(page.note).toContain(CAUTION);
        const next = /read on with offset (\d+)/.exec(page.note);
        if (next === null) {
          break;
        }
        offset = Number(next[1]);
      }
      expect(offset).toBeGreaterThan(0);
      expect(text).toBe(whole);
    }
  });

  it("pages through a long text by offset to its end, losing and repeating nothing, with both tools", async () => {
    // Lines of varied length, some with characters of two UTF-16 units.
    const lines = Array.from({ length: 6000 }, (_, i) => `Line ${String(i)} ${"😀".repeat(i % 7)}${"x".repeat(i % 61)}`);
    const whole = lines.join("\n");
    const generation = await writeFile("long.docx", docx({ body: wordParagraph("long") }));
    await writeFile("long.docx", docx({ body: wordParagraph("longer") }));
    const ai = fakeAi(() => markdown(`# document.docx\n\n${whole}`, "document.docx"));
    for (const read of [
      (offset: number): Promise<CallToolResult> => readFile("long.docx", ai.binding, { offset }),
      (offset: number): Promise<CallToolResult> =>
        callTool("read_generation", { volume: "dev", path: `/${FOLDER}/long.docx`, generation: Number(generation), offset }, ai.binding),
    ]) {
      let offset = 0;
      let text = "";
      let calls = 0;
      for (;;) {
        const page = documentOf(await read(offset));
        calls++;
        expect(page.text.length).toBeLessThanOrEqual(MAX_DOCUMENT_CHARS);
        text += page.text;
        const next = /read on with offset (\d+)/.exec(page.note);
        if (next === null) {
          expect(page.note).toContain(`of ${String(whole.length)}, the end`);
          break;
        }
        // Each page ends at a line's end.
        expect(page.text.endsWith("\n")).toBe(true);
        offset = Number(next[1]);
      }
      expect(calls).toBeGreaterThan(1);
      expect(text).toBe(whole);
    }
  });

  it("reads an unchanged document to its end with the version sent each time", async () => {
    const whole = Array.from({ length: 25_000 }, (_, i) => `Line ${String(i)}`).join("\n");
    await writeFile("versioned.docx", docx({ body: wordParagraph("versioned") }));
    const ai = fakeAi(() => markdown(`# document.docx\n\n${whole}`, "document.docx"));
    let text = "";
    let next: { offset: number; version?: string } | null = { offset: 0 };
    while (next !== null) {
      const page = documentOf(await readFile("versioned.docx", ai.binding, next));
      text += page.text;
      const on = /read on with offset (\d+) and version (\d+-\d+)\./.exec(page.note);
      if (on === null) {
        expect(page.note).toMatch(/, the end, from version \d+-1\./);
      }
      next = on === null ? null : { offset: Number(on[1]), version: on[2] ?? "" };
    }
    expect(ai.given.length).toBeGreaterThan(1);
    expect(text).toBe(whole);
  });

  it.each([
    { name: "saved", file: "saved.docx", replace: false, generation: 2n },
    { name: "replaced by another with the same Generation number", file: "replaced.docx", replace: true, generation: 1n },
  ])("refuses the next page of a document $name since the version sent, converting nothing", async ({ file, replace, generation }) => {
    await writeFile(file, docx({ body: wordParagraph("old") }));
    const ai = fakeAi(() => markdown("a".repeat(MAX_DOCUMENT_CHARS + 10)));
    const first = documentOf(await readFile(file, ai.binding));
    const version = /and version (\d+-1)\./.exec(first.note)?.[1];
    expect(version).toBeDefined();
    const newer = docx({ body: wordParagraph("new") });
    expect(await writeFile(replace ? `${file}.tmp` : file, newer)).toBe(generation);
    if (replace) {
      // As a program that saves by renaming a new file over the old one.
      const { entry } = resultOf(await writer.call({ case: "lookup", value: { path: [FOLDER] } }), "lookup");
      const folder = entry?.id ?? 0n;
      resultOf(await writer.call({ case: "posixRename", value: { folder, name: `${file}.tmp`, toFolder: folder, toName: file } }), "posixRename");
    }
    const message = refusalOf(await readFile(file, ai.binding, { offset: MAX_DOCUMENT_CHARS, version }));
    expect(message).toContain(`has changed since you read version ${version ?? ""}`);
    expect(message).toContain("Start again from offset 0");
    expect(ai.given).toHaveLength(1);
  });

  it("never splits a character in two between pages", async () => {
    // No line ends, and a character of two units across the cut.
    const whole = `${"a".repeat(MAX_DOCUMENT_CHARS - 1)}😀${"b".repeat(10)}`;
    await writeFile("emoji.pdf", pdf([["emoji"]]));
    const ai = fakeAi(() => markdown(whole));
    const first = documentOf(await readFile("emoji.pdf", ai.binding));
    expect(first.text).toBe("a".repeat(MAX_DOCUMENT_CHARS - 1));
    expect(first.note).toContain(`read on with offset ${String(MAX_DOCUMENT_CHARS - 1)}`);
    const second = documentOf(await readFile("emoji.pdf", ai.binding, { offset: MAX_DOCUMENT_CHARS - 1 }));
    expect(second.text).toBe(`😀${"b".repeat(10)}`);
    // An offset inside the character starts after it.
    const inside = documentOf(await readFile("emoji.pdf", ai.binding, { offset: MAX_DOCUMENT_CHARS }));
    expect(inside.text).toBe("b".repeat(10));
  });

  it("refuses an offset past the text's end", async () => {
    await writeFile("short.pdf", pdf([["short"]]));
    const ai = fakeAi(() => markdown("# document.pdf\nshort"));
    expect(refusalOf(await readFile("short.pdf", ai.binding, { offset: 5 }))).toContain("past the text's end, at 5 characters");
  });

  it("tidies a workbook's tables before splitting them into calls", async () => {
    await writeFile("wide.xlsx", xlsx([{ name: "Sheet1", cells: [{ ref: "A1", string: "x" }] }]));
    const table = [
      "# document.xlsx",
      "## Sheet1",
      "| Name       | Amount     | Note       |            |",
      "| ---------- | ---------- | ---------- | ---------- |",
      "| Rent       |            | Monthly    |            |",
      "|            |            |            |            |",
      "| Food       | 300        |            |            |",
    ].join("\n");
    const ai = fakeAi(() => markdown(table, "document.xlsx"));
    const result = documentOf(await readFile("wide.xlsx", ai.binding));
    expect(result.text).toBe(["## Sheet1", "| Name | Amount | Note |", "| --- | --- | --- |", "| Rent | | Monthly |", "| Food | 300 |"].join("\n"));
  });

  it("leaves other formats' tables as they are", async () => {
    await writeFile("table.docx", docx({ body: wordParagraph("x") }));
    const table = "| A    | B    |\n| ---- | ---- |\n|      |      |";
    const ai = fakeAi(() => markdown(`# document.docx\n${table}`, "document.docx"));
    expect(documentOf(await readFile("table.docx", ai.binding)).text).toBe(table);
  });

  it.each([
    {
      name: "a scan",
      file: "scan.pdf",
      make: (): Uint8Array<ArrayBuffer> => pdf([[]]),
      answer: "# document.pdf\n## Metadata\n- Title=Annual report\n- Author=Alice\n## Contents\n### Page 1\n",
      noText: true,
      pictures: false,
    },
    {
      name: "one picture with alt text",
      file: "picture.docx",
      make: (): Uint8Array<ArrayBuffer> => docx({ body: wordParagraph("") }),
      answer: "# document.docx\n![A screenshot of the sales dashboard](image1.png)\n",
      noText: true,
      pictures: true,
    },
    {
      name: "one picture without alt text",
      file: "bare.docx",
      make: (): Uint8Array<ArrayBuffer> => docx({ body: wordParagraph("") }),
      answer: "# document.docx\n![]()\n",
      noText: true,
      pictures: true,
    },
    {
      name: "pictures with brackets in their alt text and source",
      file: "brackets.docx",
      make: (): Uint8Array<ArrayBuffer> => docx({ body: wordParagraph("") }),
      answer: "# document.docx\n![Sales [2026]](a.png)\n![Sales \\[2026\\]](a.png)\n![Sales](a(1).png)\n",
      noText: true,
      pictures: true,
    },
    {
      name: "a workbook that gives only a heading",
      file: "heading.xlsx",
      make: (): Uint8Array<ArrayBuffer> => xlsx([{ name: "Sheet1", cells: [{ ref: "A1", string: "x" }] }]),
      answer: "# document.xlsx\n",
      noText: true,
      pictures: false,
    },
    {
      name: "text and a picture",
      file: "both.docx",
      make: (): Uint8Array<ArrayBuffer> => docx({ body: wordParagraph("") }),
      answer: "# document.docx\nSales rose.\n![]()\n",
      noText: false,
      pictures: true,
    },
  ])("returns the result of $name, with a note on what's missing", async ({ file, make, answer, noText, pictures }) => {
    await writeFile(file, make());
    const ai = fakeAi(() => markdown(answer));
    const result = documentOf(await readFile(file, ai.binding));
    // Always returned, as even alt text helps.
    expect(result.text).toBe(answer.replace(/^# document\.\w+\n/, ""));
    expect(result.note.includes("No text was found besides headings, metadata and pictures' descriptions")).toBe(noText);
    expect(result.note.includes("may be a scan, or only pictures")).toBe(noText);
    expect(result.note.includes("has pictures, which you can't see here")).toBe(pictures);
    expect(result.note).toContain(CAUTION);
  });

  it("still returns images as images and text as text, never sending them to Workers AI", async () => {
    await writeFile("photo.png", pngOf(1, 1, 64));
    await writeFile("table.csv", new TextEncoder().encode("a,b\n1,2\n"));
    await writeFile("page.html", new TextEncoder().encode("<p>Hello</p>"));
    const ai = fakeAi(() => markdown("never"));
    expect((await readFile("photo.png", ai.binding)).content[0]?.type).toBe("image");
    expect(textOf(await readFile("table.csv", ai.binding))).toBe("a,b\n1,2\n");
    expect(textOf(await readFile("page.html", ai.binding))).toBe("<p>Hello</p>");
    expect(ai.given).toHaveLength(0);
  });
});

describe("refusing documents", () => {
  it("refuses a document by its format when the Worker has no AI binding, reading everything else", async () => {
    await writeFile("unbound.docx", docx({ body: wordParagraph("x") }));
    await writeFile("unbound.txt", new TextEncoder().encode("plain"));
    const message = refusalOf(await readFile("unbound.docx"));
    expect(message).toContain("a Word document (.docx)");
    expect(message).toContain("doesn't have reading documents turned on");
    expect(textOf(await readFile("unbound.txt"))).toBe("plain");
  });

  it.each([
    {
      name: "a PDF over 5 MiB",
      file: "unbound-big.pdf",
      make: (): Uint8Array<ArrayBuffer> => {
        const padded = new Uint8Array(5 * 1024 * 1024 + 1);
        padded.set(pdf([["big"]]));
        return padded;
      },
      what: "a PDF, 5.0 MiB",
    },
    { name: "an older Word document", file: "unbound.doc", make: (): Uint8Array<ArrayBuffer> => compoundFile("WordDocument"), what: "an older Word document (.doc), 2.0 KiB" },
    { name: "a password-protected Office document", file: "unbound-locked.docx", make: (): Uint8Array<ArrayBuffer> => compoundFile("EncryptedPackage"), what: "an Office document, 2.0 KiB" },
  ])("refuses $name only for the Worker having no AI binding", async ({ file, make, what }) => {
    await writeFile(file, make());
    expect(refusalOf(await readFile(file))).toBe(
      `The file is ${what}. This FlareFS server doesn't have reading documents turned on, so only text and images can be read.`,
    );
  });

  it("refuses a document over 5 MiB with its size and the limit, before sending it", async () => {
    const big = pdf([["big"]]);
    const padded = new Uint8Array(5 * 1024 * 1024 + 1);
    padded.set(big);
    await writeFile("big.pdf", padded);
    const ai = fakeAi(() => markdown("never"));
    const message = refusalOf(await readFile("big.pdf", ai.binding));
    expect(message).toContain("a PDF");
    expect(message).toContain("5242881 bytes, over 5242880");
    expect(message).toContain("over the 5.0 MiB");
    expect(ai.given).toHaveLength(0);
  });

  it("gives up a conversion that hasn't answered in 30 seconds", async () => {
    await writeFile("slow.pdf", pdf([["slow"]]));
    let called: () => void = () => undefined;
    const asked = new Promise<void>((resolve) => {
      called = resolve;
    });
    const ai = {
      toMarkdown: (): Promise<unknown> => {
        called();
        return new Promise(() => undefined);
      },
    };
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const result = readFile("slow.pdf", ai);
    await asked;
    await vi.advanceTimersByTimeAsync(30_000);
    const message = refusalOf(await result);
    expect(message).toContain("didn't convert it within 30 seconds");
  });

  it("gives up a conversion after the time it's given", async () => {
    const conversion = await convert({ toMarkdown: () => new Promise(() => undefined) }, new Uint8Array(1), "pdf", 10);
    expect(conversion).toEqual({ kind: "timeout" });
  });

  it("refuses a result of over 8 million characters", async () => {
    await writeFile("huge-text.pdf", pdf([["huge"]]));
    const ai = fakeAi(() => markdown("a".repeat(MAX_CONVERTED_CHARS + 1)));
    const message = refusalOf(await readFile("huge-text.pdf", ai.binding));
    expect(message).toContain("8,000,001 characters, over the 8,000,000");
  });

  it.each([
    { name: "a damaged file", file: "damaged.docx", make: (): Uint8Array<ArrayBuffer> => docx({ body: "<w:p" }), want: "may be damaged or protected by a password" },
    { name: "a password-protected PDF", file: "locked.pdf", make: (): Uint8Array<ArrayBuffer> => pdf([["x"]], { encrypted: true }), want: "protected by a password, so its text" },
  ])("refuses $name in words of its own, not the library's", async ({ file, make, want }) => {
    await writeFile(file, make());
    const error = "Error: failed to parse at https://internal.example/parser.rs:42 (secret detail)";
    const ai = fakeAi(() => ({ id: "x", name: "document", mimeType: "application/pdf", format: "error", error }));
    const logs = [vi.spyOn(console, "log"), vi.spyOn(console, "error"), vi.spyOn(console, "warn"), vi.spyOn(console, "info")];
    const message = refusalOf(await readFile(file, ai.binding));
    expect(message).toContain(want);
    expect(message).not.toContain("internal.example");
    expect(message).not.toContain("secret detail");
    expect(JSON.stringify(logs.flatMap((l) => l.mock.calls))).not.toContain("secret detail");
    expect(ai.given).toHaveLength(1);
  });

  it.each([
    { name: "a password-protected Office document", file: "locked.docx", make: (): Uint8Array<ArrayBuffer> => compoundFile("EncryptedPackage"), want: ["protected by a password"] },
    { name: "an older Word document", file: "old.doc", make: (): Uint8Array<ArrayBuffer> => compoundFile("WordDocument"), want: [".doc)", "Saved as a Word document (.docx)"] },
    { name: "an older Excel workbook", file: "old.xls", make: (): Uint8Array<ArrayBuffer> => compoundFile("Workbook"), want: [".xls)", "Saved as an Excel workbook (.xlsx)"] },
    { name: "an older PowerPoint presentation", file: "old.ppt", make: (): Uint8Array<ArrayBuffer> => compoundFile("PowerPoint Document"), want: [".ppt)", "Saved as a PDF"] },
    { name: "an older Excel workbook with a Word document in it", file: "word-in.xls", make: (): Uint8Array<ArrayBuffer> => compoundFile("Workbook", "WordDocument"), want: ["an older Excel workbook (.xls)"] },
    { name: "an older Excel workbook with a protected file in it", file: "locked-in.xls", make: (): Uint8Array<ArrayBuffer> => compoundFile("Workbook", "EncryptedPackage"), want: ["an older Excel workbook (.xls)", "Saved as an Excel workbook (.xlsx)"] },
    { name: "another compound file with a Word document in it", file: "word-in.msg", make: (): Uint8Array<ArrayBuffer> => compoundFile("__substg1.0_0037001F", "WordDocument"), want: ["a compound file (application/x-ole-storage)"] },
    { name: "an unknown compound file", file: "thing.msg", make: (): Uint8Array<ArrayBuffer> => compoundFile("__substg1.0_0037001F"), want: ["a compound file (application/x-ole-storage)"] },
    { name: "a macro-enabled Word document", file: "macros.docm", make: (): Uint8Array<ArrayBuffer> => docx({ body: wordParagraph("x"), macros: true }), want: [".docm)", "Saved as a Word document (.docx)"] },
    { name: "a PowerPoint presentation", file: "deck.pptx", make: (): Uint8Array<ArrayBuffer> => pptx([{ paragraphs: ["x"] }]), want: [".pptx)", "Saved as a PDF"] },
    { name: "a macro-enabled PowerPoint presentation", file: "deck.pptm", make: (): Uint8Array<ArrayBuffer> => pptx([{ paragraphs: ["x"] }], { macros: true }), want: [".pptm)", "Saved as a PDF"] },
    {
      name: "an OpenDocument spreadsheet",
      file: "sheet.ods",
      make: (): Uint8Array<ArrayBuffer> => openDocument("application/vnd.oasis.opendocument.spreadsheet", "x"),
      want: [".ods)", "Saved as an Excel workbook (.xlsx)"],
    },
    {
      name: "an OpenDocument presentation",
      file: "deck.odp",
      make: (): Uint8Array<ArrayBuffer> => openDocument("application/vnd.oasis.opendocument.presentation", "x"),
      want: [".odp)", "Saved as a PDF"],
    },
    {
      name: "an OpenDocument text document protected by a password",
      file: "locked.odt",
      make: (): Uint8Array<ArrayBuffer> =>
        zip([
          { name: "mimetype", data: "application/vnd.oasis.opendocument.text", stored: true },
          { name: "content.xml", data: new Uint8Array([1, 2, 3, 4]), stored: true },
          {
            name: "META-INF/manifest.xml",
            data: '<manifest:manifest xmlns:manifest="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0"><manifest:file-entry manifest:full-path="content.xml"><manifest:encryption-data manifest:checksum-type="SHA1/1K"/></manifest:file-entry></manifest:manifest>',
          },
        ]),
      want: ["an OpenDocument text document (.odt) protected by a password"],
    },
    { name: "an EPUB", file: "book.epub", make: (): Uint8Array<ArrayBuffer> => openDocument("application/epub+zip", "x"), want: ["application/epub+zip"] },
    { name: "another archive", file: "photos.zip", make: (): Uint8Array<ArrayBuffer> => zip([{ name: "a.txt", data: "a" }]), want: ["application/zip"] },
    { name: "a damaged archive", file: "cut.docx", make: (): Uint8Array<ArrayBuffer> => docx({ body: wordParagraph("x") }).slice(0, 200), want: ["application/zip"] },
  ])("refuses $name before sending it", async ({ file, make, want }) => {
    await writeFile(file, make());
    const ai = fakeAi(() => markdown("never"));
    const message = refusalOf(await readFile(file, ai.binding));
    for (const part of want) {
      expect(message).toContain(part);
    }
    expect(ai.given).toHaveLength(0);
  });

  it.each([
    { name: "nothing", answer: null, want: "doesn't understand" },
    { name: "a list", answer: [markdown("x")], want: "doesn't understand" },
    { name: "data that isn't text", answer: { format: "markdown", data: 42 }, want: "doesn't understand" },
    { name: "an unknown format", answer: { format: "html", data: "x" }, want: "doesn't understand" },
  ])("refuses an answer of $name", async ({ answer, want }) => {
    await writeFile("shape.pdf", pdf([["x"]]));
    const ai = fakeAi(() => answer);
    expect(refusalOf(await readFile("shape.pdf", ai.binding))).toContain(want);
  });

  it("refuses a conversion whose call fails, without its error", async () => {
    await writeFile("unreachable.pdf", pdf([["x"]]));
    const ai = { toMarkdown: (): Promise<unknown> => Promise.reject(new Error("secret detail")) };
    const message = refusalOf(await readFile("unreachable.pdf", ai));
    expect(message).toContain("failed to convert it");
    expect(message).not.toContain("secret detail");
  });
});

describe("logging documents", () => {
  it("logs a failed conversion's format, size and time, and not its error", async () => {
    const content = pdf([["x"]]);
    await writeFile("failing.pdf", content);
    const ai = fakeAi(() => ({ format: "error", error: "secret detail" }));
    const logs = vi.spyOn(console, "log");
    refusalOf(await readFile("failing.pdf", ai.binding));
    const line = logs.mock.calls.map(([l]: unknown[]) => l).find((l) => JSON.stringify(l).includes("mcp tool call"));
    expect(line).toMatchObject({ result: "damaged", document: { format: "pdf", bytes: content.length, chars: 0 } });
    expect(JSON.stringify(logs.mock.calls)).not.toContain("secret detail");
  });

  it("logs a document's format, sizes and time, and nothing of its name, text or metadata", async () => {
    const file = "Board minutes - confidential.pdf";
    const content = pdf([["Merger with Initech"]], { title: "Project Falcon", author: "Alice Example" });
    await writeFile(file, content);
    const answer = "# document.pdf\n## Metadata\n- Title=Project Falcon\n- Author=Alice Example\n## Contents\n### Page 1\nMerger with Initech\n";
    const ai = fakeAi(() => markdown(answer));
    const spies = [vi.spyOn(console, "log"), vi.spyOn(console, "error"), vi.spyOn(console, "warn"), vi.spyOn(console, "info"), vi.spyOn(console, "debug")];
    documentOf(await readFile(file, ai.binding));
    const lines = spies.flatMap((s) => s.mock.calls);
    const all = JSON.stringify(lines);
    for (const secret of ["Board minutes", "confidential", "Merger", "Initech", "Project Falcon", "Alice Example"]) {
      expect(all).not.toContain(secret);
    }
    const line = lines.map(([l]: unknown[]) => l).find((l) => JSON.stringify(l).includes("mcp tool call"));
    expect(line).toMatchObject({ tool: "read_file", result: "ok", document: { format: "pdf", bytes: content.length, chars: answer.length } });
    expect(JSON.stringify(line)).toMatch(/"ms":\d+/);
  });
});

describe("tidying tables", () => {
  it.each([
    {
      name: "keeps an empty cell in the middle of a row, and drops those at its end",
      input: "| A  | B  | C  |\n| -- | -- | -- |\n| 1  |    | 3  |\n| 4  |    |    |",
      want: "| A | B | C |\n| --- | --- | --- |\n| 1 | | 3 |\n| 4 |",
    },
    {
      name: "keeps a cell's escaped bar",
      input: "| A      | B  |\n| ------ | -- |\n| x \\| y | 2  |",
      want: "| A | B |\n| --- | --- |\n| x \\| y | 2 |",
    },
    {
      name: "drops a row of only empty cells",
      input: "| A |\n| - |\n|   |\n| 1 |",
      want: "| A |\n| --- |\n| 1 |",
    },
    {
      name: "keeps the heading and separator as wide as the widest row",
      input: "|   |   |   |\n| - | - | - |\n| a |   | c |",
      want: "| | | |\n| --- | --- | --- |\n| a | | c |",
    },
    {
      name: "keeps alignment",
      input: "| A | B | C |\n| :-- | --: | :-: |\n| 1 | 2 | 3 |",
      want: "| A | B | C |\n| :--- | ---: | :---: |\n| 1 | 2 | 3 |",
    },
    {
      name: "leaves text outside a table as it is",
      input: "Some   text  |  with a bar\n|  starts   with a bar  |\n\n| A  |\n| -- |\n| 1  |\n\n  indented   text",
      want: "Some   text  |  with a bar\n|  starts   with a bar  |\n\n| A |\n| --- |\n| 1 |\n\n  indented   text",
    },
  ])("$name", ({ input, want }) => {
    expect(tidyTables(input)).toBe(want);
  });

  it("tidies a table of more rows than a call takes arguments", () => {
    const rows = Array.from({ length: 200_000 }, (_, i) => `| ${String(i)} |    |`);
    const tidied = tidyTables(["| A |    |", "| - | -- |", ...rows].join("\n")).split("\n");
    expect(tidied).toHaveLength(200_002);
    expect(tidied[0]).toBe("| A |");
    expect(tidied.at(-1)).toBe("| 199999 |");
  });

  it("drops only the heading of the name the document was sent under", () => {
    expect(prepare("# document.docx\n\nText", "docx")).toBe("Text");
    expect(prepare("# document.docx", "docx")).toBe("");
    expect(prepare("# document.docx Summary\nText", "docx")).toBe("# document.docx Summary\nText");
  });

  it("finds pictures in one pass, however many unclosed markers there are", () => {
    expect(hasPictures("a ![x](y) b")).toBe(true);
    expect(hasPictures("![]()")).toBe(true);
    expect(hasPictures("![a] (b) ![c]d(e)")).toBe(false);
    expect(hasPictures("![a]b ![c](d)")).toBe(true);
    const markers = "![".repeat(200_000);
    const began = Date.now();
    expect(hasPictures(markers)).toBe(false);
    expect(hasNoText(`${markers}]`, "docx")).toBe(false);
    expect(hasPictures(`${markers}](x)`)).toBe(true);
    expect(Date.now() - began).toBeLessThan(1000);
  });

  it.each([
    { name: "brackets in pairs in the description", markdown: "![Sales [2026]](a.png)", picture: true },
    { name: "brackets in pairs within others", markdown: "![a [b [c]] [d]](a.png)", picture: true },
    { name: "a link in the description", markdown: "![a [b](c) d](a.png)", picture: true },
    { name: "a picture in the description", markdown: "![a ![b](c) d](a.png)", picture: true },
    { name: "escaped brackets in the description", markdown: "![Sales \\[2026\\]](a.png)", picture: true },
    { name: "a lone escaped bracket in the description", markdown: "![Sales 2026\\]](a.png)", picture: true },
    { name: "a lone [ in the description", markdown: "![Range [0, 1)](a.png)", picture: true },
    { name: "round brackets in pairs in the source", markdown: "![Sales](a(1).png)", picture: true },
    { name: "round brackets in pairs within others in the source", markdown: "![Sales](a(b(1)(2)).png)", picture: true },
    { name: "a lone ( in the source", markdown: "![Sales](a(1.png)", picture: true },
    { name: "a lone ] in the description", markdown: "![Sales] 2026](a.png)", picture: false },
  ])("finds a picture with $name: $picture", ({ markdown: text, picture }) => {
    expect(hasPictures(text)).toBe(picture);
    // The whole of it is the picture, so nothing of it is left as text.
    expect(hasNoText(`${text}\n`, "docx")).toBe(picture);
    // And nothing after it is taken for part of it.
    expect(hasNoText(`${text}\nText (with brackets) after it)`, "docx")).toBe(false);
  });

  it.each([
    { name: "an unpaired ] and round brackets in a later paragraph", markdown: "![R [0, 1)](a.png)\n\n(0, 5](note)" },
    { name: "the same, with Windows line ends", markdown: "![R [0, 1)](a.png)\r\n\r\n(0, 5](note)" },
    { name: "the same, after a blank line with spaces and a tab", markdown: "![R [0, 1)](a.png)\n \t \n(0, 5](note)" },
    { name: "the same, with Windows line ends and a space", markdown: "![R [0, 1)](a.png)\r\n \r\n(0, 5](note)" },
    { name: "an unpaired ) in the next cell of a table", markdown: "| ![x](a(1.png) | 1) |" },
  ])("doesn't take text after a picture with a lone bracket for part of it, with $name", ({ markdown: text }) => {
    expect(hasPictures(text)).toBe(true);
    expect(hasNoText(text, "docx")).toBe(false);
  });

  it("takes a blank line in a picture's description for part of it", () => {
    expect(hasNoText("![A chart\n\nDescription made by a program](a.png)", "docx")).toBe(true);
  });

  it("finds pictures in one pass, however deep their brackets are", () => {
    const many = 200_000;
    const began = Date.now();
    expect(hasPictures("![[".repeat(many))).toBe(false);
    expect(hasNoText("![](".repeat(many), "docx")).toBe(false);
    expect(hasNoText("![](a(".repeat(many) + ")".repeat(many), "docx")).toBe(false);
    expect(hasNoText("![]()".repeat(many), "docx")).toBe(true);
    expect(Date.now() - began).toBeLessThan(1000);
  });

  it("finds no text in headings, metadata and pictures alone", () => {
    expect(hasNoText("## Page 1\n![alt](x.png)\n## Metadata\n- Title=Report\n## Contents", "pdf")).toBe(true);
    expect(hasNoText("## Sheet1\n| Name |\n| --- |\n| Rent |", "xlsx")).toBe(false);
    // Only a PDF's metadata is the conversion's own.
    expect(hasNoText("## Metadata\nThe fields we collect.", "docx")).toBe(false);
  });
});

describe("the AI binding", () => {
  it("is used only if it can convert", () => {
    expect(converterOf(undefined)).toBeNull();
    expect(converterOf({ run: () => undefined })).toBeNull();
    expect(converterOf({ toMarkdown: () => Promise.resolve(null) })).not.toBeNull();
  });
});

describe("telling documents apart", () => {
  /** What `identify` says of `bytes`, of the type `sniff` gave. */
  function identified(type: string, bytes: Uint8Array): ReturnType<typeof identify> {
    return identify(type, bytes.length, (start, end) => Promise.resolve(bytes.slice(start, end)));
  }

  /** `bytes` with the 32-bit little-endian `value` at `at`. */
  function patched(bytes: Uint8Array<ArrayBuffer>, at: number, value: number, width: 2 | 4 = 4): Uint8Array<ArrayBuffer> {
    const copy = bytes.slice();
    const view = new DataView(copy.buffer);
    if (width === 2) {
      view.setUint16(at, value, true);
    } else {
      view.setUint32(at, value, true);
    }
    return copy;
  }

  /** Where `archive`'s central directory starts, from its end record. */
  function directoryOf(archive: Uint8Array<ArrayBuffer>): number {
    return new DataView(archive.buffer).getUint32(archive.length - 6, true);
  }

  const WORD = "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml";
  const types = { name: "[Content_Types].xml", data: `<Types><Override ContentType="${WORD}"/></Types>` };

  it.each([
    { name: "a stored content types entry", archive: (): Uint8Array<ArrayBuffer> => zip([{ ...types, stored: true }]), want: { kind: "document", format: "docx" } },
    { name: "an encrypted content types entry", archive: (): Uint8Array<ArrayBuffer> => zip([{ ...types, encrypted: true }]), want: { kind: "other", type: "application/zip" } },
    {
      name: "a content types entry of an unknown method",
      archive: (): Uint8Array<ArrayBuffer> => patched(zip([types]), directoryOf(zip([types])) + 10, 12, 2),
      want: { kind: "other", type: "application/zip" },
    },
    {
      name: "a content types entry whose local header is missing",
      archive: (): Uint8Array<ArrayBuffer> => patched(zip([types]), 0, 0),
      want: { kind: "other", type: "application/zip" },
    },
    {
      name: "a content types entry that runs past the end",
      archive: (): Uint8Array<ArrayBuffer> => patched(zip([types]), directoryOf(zip([types])) + 20, 1_000_000),
      want: { kind: "other", type: "application/zip" },
    },
    {
      name: "a content types entry that doesn't inflate",
      archive: (): Uint8Array<ArrayBuffer> => {
        const archive = zip([types]);
        archive.fill(0xff, 30 + types.name.length, 40 + types.name.length);
        return archive;
      },
      want: { kind: "other", type: "application/zip" },
    },
    {
      name: "content types in single quotes",
      archive: (): Uint8Array<ArrayBuffer> =>
        zip([{ name: "[Content_Types].xml", data: "<Types><Override ContentType='application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml'/></Types>" }]),
      want: { kind: "document", format: "xlsx" },
    },
    { name: "an unknown package", archive: (): Uint8Array<ArrayBuffer> => zip([{ name: "[Content_Types].xml", data: "<Types/>" }]), want: { kind: "other", type: "application/zip" } },
    {
      name: "a damaged directory",
      archive: (): Uint8Array<ArrayBuffer> => patched(zip([types]), directoryOf(zip([types])), 0),
      want: { kind: "other", type: "application/zip" },
    },
    {
      name: "a directory past the end",
      archive: (): Uint8Array<ArrayBuffer> => patched(zip([types]), zip([types]).length - 6, 1_000_000),
      want: { kind: "other", type: "application/zip" },
    },
    {
      name: "a mimetype that isn't a type",
      archive: (): Uint8Array<ArrayBuffer> => zip([{ name: "mimetype", data: "not a type!", stored: true }]),
      want: { kind: "other", type: "application/zip" },
    },
    {
      name: "a mimetype that's encrypted",
      archive: (): Uint8Array<ArrayBuffer> => zip([{ name: "mimetype", data: "application/vnd.oasis.opendocument.text", stored: true, encrypted: true }]),
      want: { kind: "other", type: "application/zip" },
    },
  ])("tells $name", async ({ archive, want }) => {
    expect(await identified("application/zip", archive())).toEqual(want);
  });

  const EXCEL = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml";
  const archive = { kind: "other", type: "application/zip" };
  const word = { kind: "document", format: "docx" };

  it.each([
    { name: "two main types", xml: `<Types><Override ContentType="${WORD}"/><Override ContentType="${EXCEL}"/></Types>`, want: archive },
    { name: "two main types, one with a character reference", xml: `<Types><Override ContentType="${WORD}"/><Override ContentType="${EXCEL.replace("+", "&#x0000002b;")}"/></Types>`, want: archive },
    { name: "a main type only in a comment", xml: `<Types><!-- <Override ContentType="${WORD}"/> --></Types>`, want: archive },
    { name: "a main type and another in a comment", xml: `<Types><!-- > <Override ContentType="${EXCEL}"/> --><Override ContentType="${WORD}"/></Types>`, want: word },
    { name: "a main type only in a CDATA section", xml: `<Types><![CDATA[<Override ContentType="${WORD}"/>]]></Types>`, want: archive },
    { name: "a main type only in a processing instruction", xml: `<Types><?x <Override ContentType="${WORD}"/>?></Types>`, want: archive },
    { name: "a main type only inside another attribute", xml: `<Types><Override PartName='ContentType="${WORD}"' ContentType="application/xml"/></Types>`, want: archive },
    { name: "a main type only on an element of another name", xml: `<Types><Note ContentType="${WORD}"/></Types>`, want: archive },
    { name: "a main type after a comment that never ends", xml: `<Types><!-- <Override ContentType="${WORD}"/></Types>`, want: archive },
    { name: "a main type in a file with a document type", xml: `<!DOCTYPE Types><Types><Override ContentType="${WORD}"/></Types>`, want: archive },
    { name: "a tag that isn't XML", xml: `<Types><Override ContentType="${WORD}"/><Override ContentType=x/></Types>`, want: archive },
    { name: "an element that never ends", xml: `<Types><Override ContentType="${WORD}"/>`, want: archive },
    { name: "an end tag of another element", xml: `<Types><Override ContentType="${WORD}"/></Type>`, want: archive },
    { name: "a reference to a character XML doesn't allow", xml: `<Types><Override ContentType="&#11;${WORD}"/></Types>`, want: archive },
    { name: "a reference past the last character", xml: `<Types><Override ContentType="${WORD}"/><Override ContentType="&#1114112;"/></Types>`, want: archive },
    { name: "an entity XML doesn't define", xml: `<Types><Override ContentType="${WORD}"/><Override ContentType="&x;"/></Types>`, want: archive },
    { name: "a reference with a capital X", xml: `<Types><Override ContentType="${WORD.replace("+", "&#X2B;")}"/></Types>`, want: archive },
    { name: "a main type with references", xml: `<Types><Override ContentType="${WORD.replace("+", "&#x2B;").replace("d", "&#100;")}"/><Default ContentType="a&amp;b"/></Types>`, want: word },
    { name: "a comment with two hyphens in it", xml: `<Types><!-- a -- b --><Override ContentType="${WORD}"/></Types>`, want: archive },
    { name: "a comment that ends in three hyphens", xml: `<Types><!-- a ---><Override ContentType="${WORD}"/></Types>`, want: archive },
    { name: "an empty comment", xml: `<Types><!----><Override ContentType="${WORD}"/></Types>`, want: word },
    { name: "an undefined entity in another attribute", xml: `<Types><Override PartName="&x;" ContentType="${WORD}"/></Types>`, want: archive },
    { name: "an undefined entity on another element", xml: `<Types a="&x;"><Override ContentType="${WORD}"/></Types>`, want: archive },
    { name: "an attribute given twice", xml: `<Types><Override PartName="/a" PartName="/b" ContentType="${WORD}"/></Types>`, want: archive },
    { name: "two roots", xml: `<Types><Override ContentType="${WORD}"/></Types><Types/>`, want: archive },
    { name: "text after its root", xml: `<Types><Override ContentType="${WORD}"/></Types> x`, want: archive },
    { name: "text before its root", xml: `x<Types><Override ContentType="${WORD}"/></Types>`, want: archive },
    { name: "a CDATA section after its root", xml: `<Types><Override ContentType="${WORD}"/></Types><![CDATA[x]]>`, want: archive },
    { name: "an undefined entity between its tags", xml: `<Types>&x;<Override ContentType="${WORD}"/></Types>`, want: archive },
    { name: "comments and spaces around its root", xml: `<!-- a -->\n<Types><Override ContentType="${WORD}"/></Types>\n<!-- b -->\n`, want: word },
    { name: "one main type twice", xml: `<Types><Default Extension="xml" ContentType="${WORD}"/><Override PartName="/a.xml" ContentType="${WORD}"/></Types>`, want: word },
    {
      name: "one main type, with a prefix, a declaration, spaces and an end tag",
      xml: `\ufeff<?xml version="1.0"?>\n<ct:Types xmlns:ct="x">\n<ct:Override\n PartName = "/a>b.xml"\n ContentType = '${WORD}' ></ct:Override>\n</ct:Types>\n`,
      want: word,
    },
  ])("goes by the XML of a package that has $name", async ({ xml, want }) => {
    expect(await identified("application/zip", zip([{ name: "[Content_Types].xml", data: xml }]))).toEqual(want);
  });

  it("doesn't choose between two content types entries", async () => {
    const entry = (type: string): { name: string; data: string } => ({ name: types.name, data: `<Types><Override ContentType="${type}"/></Types>` });
    expect(await identified("application/zip", zip([entry(WORD), entry(EXCEL)]))).toEqual(archive);
  });

  it("stops reading a content types entry at 5 MiB, whatever size the archive claims", async () => {
    const limit = 5 * 1024 * 1024;
    const padded = (length: number): Uint8Array<ArrayBuffer> => zip([{ ...types, data: types.data.padEnd(length, " "), claimedSize: types.data.length }]);
    expect(await identified("application/zip", padded(limit))).toEqual(word);
    // The padding would make no difference if it were read.
    expect(await identified("application/zip", padded(limit + 1))).toEqual(archive);
  });

  it.each([
    { name: "too short", bytes: (): Uint8Array<ArrayBuffer> => compoundFile("WordDocument").slice(0, 300) },
    { name: "of an unknown sector size", bytes: (): Uint8Array<ArrayBuffer> => patched(compoundFile("WordDocument"), 0x1e, 7, 2) },
    { name: "whose directory is past the end", bytes: (): Uint8Array<ArrayBuffer> => patched(compoundFile("WordDocument"), 0x30, 1000) },
    { name: "whose FAT is past the end", bytes: (): Uint8Array<ArrayBuffer> => patched(compoundFile("WordDocument"), 0x4c, 1000) },
    { name: "whose DIFAT is past the end", bytes: (): Uint8Array<ArrayBuffer> => patched(patched(compoundFile("WordDocument"), 0x2c, 110), 0x44, 1000) },
  ])("names a compound file $name as a compound file", async ({ bytes }) => {
    expect(await identified("application/x-ole-storage", bytes())).toEqual({
      kind: "unread",
      what: "a compound file (application/x-ole-storage), such as an older Office document",
      saveAs: null,
    });
  });

  /** Where entry `index` of the directory of a file {@link compoundFile} made starts. */
  const entryAt = (index: number): number => 1024 + index * 128;

  it("finds a compound file's stream to the left of another entry as well as to the right", async () => {
    const right = compoundFile("Workbook", "WordDocument");
    const left = patched(patched(right, entryAt(2) + 0x44, 1), entryAt(2) + 0x48, 0xffffffff);
    for (const file of [left, right]) {
      expect(await identified("application/x-ole-storage", file)).toMatchObject({ what: "an older Excel workbook (.xls)" });
    }
  });

  it.each([
    { name: "go round in a circle", to: 2 },
    { name: "lead past its end", to: 1000 },
    { name: "lead to an entry that isn't used", to: 3, unused: true },
  ])("names a compound file whose directory's links $name as a compound file", async ({ to, unused }) => {
    const file = patched(compoundFile("Workbook", "WordDocument"), entryAt(1) + 0x48, to);
    if (unused === true) {
      file.fill(0, entryAt(3), entryAt(4));
    }
    expect(await identified("application/x-ole-storage", file)).toMatchObject({ kind: "unread", saveAs: null });
  });

  it("follows a compound file's DIFAT for the FAT sectors past the header's 109", async () => {
    // 110 FAT sectors, the last listed in a DIFAT sector: sector 2, whose zeros name sector 0.
    const file = patched(patched(compoundFile("Workbook"), 0x2c, 110), 0x44, 2);
    expect(await identified("application/x-ole-storage", file)).toMatchObject({ kind: "unread", what: "an older Excel workbook (.xls)" });
  });

  it("leaves other types as they are", async () => {
    expect(await identified("application/gzip", new Uint8Array(4))).toEqual({ kind: "other", type: "application/gzip" });
  });
});
