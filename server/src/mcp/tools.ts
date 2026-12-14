import { Code, Disposition, Kind, Want, type Entry, type Extent, type HistoricGeneration } from "../gen/flarefs/v1/flarefs_pb";
import { nameKey } from "../volume/names";
import { Refusal } from "../volume/refusal";
import { MAX_IMAGE_BYTES, MAX_TEXT_BYTES, decodeText, formatSize, sniff } from "./content";
import { ask, type WorkerSession } from "./session";

/**
 * The read-only MCP tools (ADR 0035), apart from the protocol: each takes
 * its arguments as they arrived, and returns what the MCP result carries.
 * Every tool but `list_volumes` opens a short-lived Session on the Volume,
 * so Share modes, the Generation check and the Volume's list of users apply
 * as for any client.
 */

/** The most entries a listing returns a call. */
export const PAGE_SIZE = 200;

/** A Volume as a tool call sees it. */
export interface ToolVolume {
  readonly id: string;
  readonly label: string;
}

/** What the tools reach the Volumes through. */
export interface ToolContext {
  /** The Volumes whose list includes the Principal. */
  readonly volumes: readonly ToolVolume[];
  /** Opens a Session on `volume`, one of {@link ToolContext.volumes}. */
  open(volume: ToolVolume): Promise<WorkerSession>;
  /** Reads chunk `hash` (lowercase hex) of `volume`, or `null` if it's missing. */
  read(volume: ToolVolume, hash: string): Promise<Uint8Array | null>;
}

/** One piece of a tool's result, as MCP carries it. */
export type ToolContent =
  | { readonly type: "text"; readonly text: string }
  | { readonly type: "image"; readonly data: string; readonly mimeType: string };

/** A tool's result, as MCP carries it, and what the call's log line records. */
export interface ToolOutcome {
  readonly content: ToolContent[];
  readonly isError: boolean;
  /** For the log: the file or folder the call was about, by ID, if it got that far. */
  readonly file: string | null;
  /** For the log: `ok`, or why the call failed, as a short code. */
  readonly result: string;
}

/** A tool, as the MCP server registers it. */
export interface Tool {
  readonly name: string;
  readonly title: string;
  readonly description: string;
  /** The JSON Schema of its arguments. */
  readonly inputSchema: Readonly<Record<string, unknown>>;
  run(context: ToolContext, args: unknown): Promise<ToolOutcome>;
}

/** A tool call that can't be answered, with what to tell the caller and log. */
export class ToolError extends Error {
  override readonly name = "ToolError";

  constructor(
    message: string,
    readonly result: string,
  ) {
    super(message);
  }
}

/** What a tool's body gives back: its content, and the file the call was about. */
interface Answer {
  readonly content: ToolContent[];
  readonly file: number | bigint | null;
}

const VOLUME = { type: "string", description: "The Volume's ID, as list_volumes gives it." } as const;
const PATH = {
  type: "string",
  description: "A path from the Volume's root, with / between names, such as /Projects/Plan.txt. Case doesn't matter.",
} as const;
const FILE_ID = {
  type: "string",
  description: "A file's ID, as list_folder, list_history or list_deleted give it. Give this or path.",
} as const;
const CURSOR = { type: "string", description: "The next_cursor the previous page gave, to list the next one." } as const;
const OFFSET = { type: "integer", minimum: 0, description: "For text: the byte to start reading at. 0 if not given." } as const;
const LENGTH = {
  type: "integer",
  minimum: 4,
  maximum: MAX_TEXT_BYTES,
  description: `For text: how many bytes to read, at most ${String(MAX_TEXT_BYTES)}, which is also the default.`,
} as const;

const CONTENT_RULES =
  "Returns UTF-8 text, and UTF-16 text with a byte order mark, up to 256 KiB a call, with offset and length to page through more, and PNG, JPEG, GIF and WebP images up to 5 MiB. Other files, such as Office documents, PDFs and archives, are refused with their type and size.";

/** The tools, in the order they're listed. */
export const TOOLS: readonly Tool[] = [
  {
    name: "list_volumes",
    title: "List Volumes",
    description: "Lists the FlareFS Volumes you can read, with each one's ID and label.",
    inputSchema: { type: "object", properties: {}, additionalProperties: false },
    run: (context) =>
      outcome(() =>
        Promise.resolve({
          content: json({ volumes: context.volumes.map((v) => ({ id: v.id, label: v.label })) }),
          file: null,
        }),
      ),
  },
  {
    name: "list_folder",
    title: "List a folder",
    description: `Lists a folder's files and folders, by name, at most ${String(PAGE_SIZE)} a call, without going into subfolders. Gives next_cursor when there are more.`,
    inputSchema: schema({ volume: VOLUME, path: { ...PATH, description: `${PATH.description} The root if not given.` }, cursor: CURSOR }, ["volume"]),
    run: (context, args) =>
      outcome(() =>
        withSession(context, args, async (session, a, volume) => {
          const path = optionalString(a, "path") ?? "";
          const { entry } = await ask(session, { case: "lookup", value: { path: splitPath(path) } });
          const folder = requireEntry(entry);
          if (folder.kind !== Kind.FOLDER) {
            throw new ToolError(`${path} is a file, not a folder`, "not-a-folder");
          }
          const scope = [volume.id, "folder", folder.id.toString()];
          const after = readCursor(optionalString(a, "cursor"), scope);
          const { entries } = await ask(session, { case: "readDir", value: { folder: folder.id } });
          // ReadDir orders entries by name key, as SQLite compares it: by
          // its UTF-8 bytes. Going on after the last key returned, rather
          // than an index, misses nothing when an entry before it goes.
          const start = after === null ? 0 : entries.findIndex((e) => compareKeys(nameKey(e.name), after[0] ?? "") > 0);
          const rest = start < 0 ? [] : entries.slice(start);
          const page = rest.slice(0, PAGE_SIZE);
          const last = page.at(-1);
          const next = rest.length > PAGE_SIZE && last !== undefined ? writeCursor(scope, [nameKey(last.name)]) : null;
          return {
            content: json({
              path: joinPath(splitPath(path)),
              entries: page.map(describeEntry),
              ...(next === null ? {} : { next_cursor: next }),
            }),
            file: folder.id,
          };
        }),
      ),
  },
  {
    name: "get_info",
    title: "Get a file's details",
    description:
      "Gives a file's or folder's size, times and current Generation, and whether it's Locked: open somewhere in a way that refuses others' writes, such as a document open in Office, and by whom, by email.",
    inputSchema: schema({ volume: VOLUME, path: PATH }, ["volume", "path"]),
    run: (context, args) =>
      outcome(() =>
        withSession(context, args, async (session, a) => {
          const path = requiredString(a, "path");
          const { entry } = await ask(session, { case: "lookup", value: { path: splitPath(path) } });
          const found = requireEntry(entry);
          const { holders } = await ask(session, { case: "listHolders", value: { id: found.id } });
          const lockedBy = unique(holders.filter((h) => h.share?.write !== true).map((h) => h.principal));
          return {
            content: json({
              path: joinPath(splitPath(path)),
              ...describeEntry(found),
              created: isoTime(found.createdNs),
              changed: isoTime(found.changedNs),
              read_only: (found.attributes & 0x1) !== 0,
              hidden: (found.attributes & 0x2) !== 0,
              delete_pending: found.deletePending,
              locked: lockedBy.length > 0,
              locked_by: lockedBy,
              open_by: unique(holders.map((h) => h.principal)),
            }),
            file: found.id,
          };
        }),
      ),
  },
  {
    name: "read_file",
    title: "Read a file",
    description: `Reads a file's current content. ${CONTENT_RULES}`,
    inputSchema: schema({ volume: VOLUME, path: PATH, offset: OFFSET, length: LENGTH }, ["volume", "path"]),
    run: (context, args) =>
      outcome(() =>
        withSession(context, args, async (session, a, volume) => {
          const path = requiredString(a, "path");
          // Opened as a mount opens a file only to read it: in one
          // transaction that refuses a file being deleted, registering no
          // Handle, as it reads and shares everything (ADR 0006).
          const { entry } = await ask(session, {
            case: "open",
            value: {
              path: splitPath(path),
              disposition: Disposition.OPEN,
              want: Want.FILE,
              access: { read: true },
              share: { read: true, write: true, delete: true },
            },
          });
          const file = requireEntry(entry);
          return aboutFile(file.id, async () => {
            const content = await ask(session, { case: "getExtents", value: { id: file.id } });
            return { content: await readContent(context, volume, content.extents, Number(content.size), a), file: file.id };
          });
        }),
      ),
  },
  {
    name: "list_history",
    title: "List a file's history",
    description: `Lists the earlier Generations of a file that FlareFS keeps, newest first, at most ${String(PAGE_SIZE)} a call. History follows the file's name, so it can hold Generations of files that had the name before, each with its own file_id. Works for deleted files by the file_id list_deleted gives.`,
    inputSchema: schema({ volume: VOLUME, path: PATH, file_id: FILE_ID, cursor: CURSOR }, ["volume"]),
    run: (context, args) =>
      outcome(() =>
        withSession(context, args, async (session, a, volume) => {
          const id = await fileIdOf(session, a);
          const scope = [volume.id, "history", id.toString()];
          const after = readCursor(optionalString(a, "cursor"), scope);
          const { generations } = await ask(session, { case: "listGenerations", value: { id } });
          // Newest first, by when each was superseded, then file ID and
          // Generation, as ListGenerations orders them. Going on after the
          // last one returned, rather than an index, isn't thrown off by a
          // Generation a later save adds.
          const last = after === null ? null : historyKey(after);
          const start = last === null ? 0 : generations.findIndex((g) => compareHistory(g, last) > 0);
          const rest = start < 0 ? [] : generations.slice(start);
          const page = rest.slice(0, PAGE_SIZE);
          const end = page.at(-1);
          const next =
            rest.length > PAGE_SIZE && end !== undefined
              ? writeCursor(scope, [end.supersededNs.toString(), end.id.toString(), end.generation.toString()])
              : null;
          return {
            content: json({
              file_id: id.toString(),
              generations: page.map(describeGeneration),
              ...(next === null ? {} : { next_cursor: next }),
            }),
            file: id,
          };
        }),
      ),
  },
  {
    name: "read_generation",
    title: "Read an earlier Generation",
    description: `Reads one earlier Generation of a file, as list_history gives it: name the file as for list_history, and the Generation by its generation and file_id there, as generation and from_file_id. ${CONTENT_RULES}`,
    inputSchema: schema(
      {
        volume: VOLUME,
        path: PATH,
        file_id: FILE_ID,
        generation: { type: "integer", minimum: 1, description: "The Generation, as list_history gives it." },
        from_file_id: {
          type: "string",
          description: "The file_id list_history gives with the Generation, if it isn't the file's own.",
        },
        offset: OFFSET,
        length: LENGTH,
      },
      ["volume", "generation"],
    ),
    run: (context, args) =>
      outcome(() =>
        withSession(context, args, async (session, a, volume) => {
          const id = await fileIdOf(session, a);
          const generation = requiredInteger(a, "generation", 1);
          const fromText = optionalString(a, "from_file_id");
          const from = fromText === undefined ? id : parseId(fromText, "from_file_id");
          return aboutFile(id, async () => {
            const content = await ask(session, {
              case: "getExtents",
              value: { id, fromId: from, fromGeneration: BigInt(generation) },
            });
            return { content: await readContent(context, volume, content.extents, Number(content.size), a), file: id };
          });
        }),
      ),
  },
  {
    name: "list_deleted",
    title: "List deleted files",
    description:
      "Lists deleted files whose history FlareFS still keeps, for 30 days after the delete, newest first, under a folder's path, its subfolders included, as a deleted folder's files can be found no other way, or the whole Volume. Gives each one's file_id, for list_history and read_generation.",
    inputSchema: schema(
      { volume: VOLUME, path: { ...PATH, description: `${PATH.description} The folder needn't exist any more. The whole Volume if not given.` }, cursor: CURSOR },
      ["volume"],
    ),
    run: (context, args) =>
      outcome(() =>
        withSession(context, args, async (session, a, volume) => {
          const path = splitPath(optionalString(a, "path") ?? "");
          const scope = [volume.id, "deleted", nameKey(joinPath(path))];
          const after = readCursor(optionalString(a, "cursor"), scope);
          const cursor = after === null ? { deletedNs: 0n, id: 0n } : deletedKey(after);
          const page = await ask(session, {
            case: "listDeleted",
            value: { path, limit: 100, afterDeletedNs: cursor.deletedNs, afterId: cursor.id },
          });
          const last = page.files.at(-1);
          const next = page.more && last !== undefined ? writeCursor(scope, [last.deletedNs.toString(), last.id.toString()]) : null;
          return {
            content: json({
              files: page.files.map((f) => ({
                file_id: f.id.toString(),
                path: joinPath(f.path),
                deleted: isoTime(f.deletedNs),
                size: Number(f.newest?.size ?? 0n),
                generation: Number(f.newest?.generation ?? 0n),
              })),
              ...(next === null ? {} : { next_cursor: next }),
            }),
            file: null,
          };
        }),
      ),
  },
];

/** A JSON Schema for an object with `properties`. */
function schema(properties: Record<string, unknown>, required: readonly string[]): Record<string, unknown> {
  return { type: "object", properties, required, additionalProperties: false };
}

/** Runs a tool's body, turning a failure into an error result. */
async function outcome(body: () => Promise<Answer>): Promise<ToolOutcome> {
  try {
    const answer = await body();
    return { content: answer.content, isError: false, file: answer.file === null ? null : String(answer.file), result: "ok" };
  } catch (thrown) {
    const file = thrown instanceof InFile ? String(thrown.file) : null;
    const err = thrown instanceof InFile ? thrown.cause : thrown;
    if (err instanceof ToolError) {
      return failed(err.message, err.result, file);
    }
    if (err instanceof Refusal) {
      return failed(refusalMessage(err.code), Code[err.code].toLowerCase().replaceAll("_", "-"), file);
    }
    // Still wrapped, so the caller's log line names the file.
    throw thrown;
  }
}

function failed(message: string, result: string, file: string | null): ToolOutcome {
  return { content: [{ type: "text", text: message }], isError: true, file, result };
}

/** A failure of a call that had found its file, which the log line still names. */
export class InFile extends Error {
  override readonly name = "InFile";

  constructor(
    override readonly cause: unknown,
    readonly file: bigint,
  ) {
    super("a call about a file failed");
  }
}

/** Runs `body`, a call's work on file `file`, so that a failure keeps the file's ID for the log. */
async function aboutFile(file: bigint, body: () => Promise<Answer>): Promise<Answer> {
  try {
    return await body();
  } catch (err) {
    throw new InFile(err, file);
  }
}

/** What a caller is told of a refusal; the detail may name files, so it isn't passed on whole. */
function refusalMessage(code: Code): string {
  return REFUSALS.get(code) ?? `The Volume refused the call (${Code[code]}).`;
}

/** What a caller is told of the refusals a read can meet. */
const REFUSALS: ReadonlyMap<Code, string> = new Map([
  [Code.NOT_FOUND, "No such file or folder."],
  [Code.PATH_NOT_FOUND, "A folder on the path doesn't exist."],
  [Code.NOT_A_FOLDER, "A name on the path is a file, not a folder."],
  [Code.IS_A_FOLDER, "That's a folder, not a file: list it with list_folder."],
  [Code.DELETE_PENDING, "The file is being deleted, so it can't be read. Its earlier Generations can, with list_history."],
  [Code.INVALID_NAME, "A name on the path isn't valid."],
  [Code.INVALID_ARGUMENT, "A name or value isn't valid."],
]);

/**
 * Runs `body` on a new Session on the Volume the arguments name, closing
 * it after. A Volume not on the Principal's list is answered as if it
 * didn't exist.
 */
async function withSession(
  context: ToolContext,
  args: unknown,
  body: (session: WorkerSession, args: Readonly<Record<string, unknown>>, volume: ToolVolume) => Promise<Answer>,
): Promise<Answer> {
  const a = argsOf(args);
  const id = requiredString(a, "volume");
  const volume = context.volumes.find((v) => v.id === id);
  if (volume === undefined) {
    throw new ToolError(`There's no Volume ${JSON.stringify(id)}: list_volumes gives those you can read.`, "no-volume");
  }
  const session = await context.open(volume);
  try {
    return await body(session, a, volume);
  } finally {
    session.close();
  }
}

/** The file a call names by `path` or `file_id`. */
async function fileIdOf(session: WorkerSession, a: Readonly<Record<string, unknown>>): Promise<bigint> {
  const path = optionalString(a, "path");
  const fileId = optionalString(a, "file_id");
  if ((path === undefined) === (fileId === undefined)) {
    throw new ToolError("Give either path or file_id.", "bad-arguments");
  }
  if (fileId !== undefined) {
    return parseId(fileId, "file_id");
  }
  const { entry } = await ask(session, { case: "lookup", value: { path: splitPath(path ?? "") } });
  return requireEntry(entry).id;
}

/**
 * Reads a file's content for a call: an image whole, or a window of text,
 * reading only the chunks it needs, and refusing anything else.
 */
async function readContent(
  context: ToolContext,
  volume: ToolVolume,
  extents: readonly Extent[],
  size: number,
  a: Readonly<Record<string, unknown>>,
): Promise<ToolContent[]> {
  if (size === 0) {
    return [{ type: "text", text: "" }, { type: "text", text: "[FlareFS: the file is empty]" }];
  }
  // The type is read from the first chunk, which a window from the start
  // reads again, so each chunk is read from R2 once a call.
  const chunks = new Map<string, Promise<Uint8Array | null>>();
  const readChunk = (hash: string): Promise<Uint8Array | null> => {
    let chunk = chunks.get(hash);
    if (chunk === undefined) {
      chunk = context.read(volume, hash);
      chunks.set(hash, chunk);
    }
    return chunk;
  };
  const read = (start: number, end: number): Promise<Uint8Array> => readRange(readChunk, extents, start, end);
  const head = await read(0, Math.min(size, 16));
  const sniffed = sniff(head);
  switch (sniffed.kind) {
    case "image":
      if (size > MAX_IMAGE_BYTES) {
        throw new ToolError(
          `The file is an image (${sniffed.type}) of ${formatSize(size)}, over the ${formatSize(MAX_IMAGE_BYTES)} a call returns.`,
          "too-large",
        );
      }
      return [{ type: "image", data: (await read(0, size)).toBase64(), mimeType: sniffed.type }];
    case "binary":
      throw new ToolError(refusedType(sniffed.type, size), "refused-type");
    case "maybe-text": {
      // The file's start says whether it's text, whatever window is asked
      // for: an executable's header holds NULs, though text may follow it.
      if (decodeText(head, 0, head.length === size, undefined, sniffed.encoding) === null) {
        throw new ToolError(refusedType("application/octet-stream", size), "refused-type");
      }
      const offset = optionalInteger(a, "offset", 0) ?? 0;
      const length = optionalInteger(a, "length", 4, MAX_TEXT_BYTES) ?? MAX_TEXT_BYTES;
      if (offset >= size) {
        throw new ToolError(`The offset is past the file's end, at ${String(size)} bytes.`, "bad-arguments");
      }
      const end = Math.min(size, offset + length);
      const [bytes, before] = await Promise.all([read(offset, end), read(Math.max(0, offset - 3), offset)]);
      const window = decodeText(bytes, offset, end === size, before, sniffed.encoding);
      if (window === null) {
        throw new ToolError(refusedType("application/octet-stream", size), "refused-type");
      }
      const note =
        window.start === 0 && window.end === size
          ? []
          : [
              {
                type: "text" as const,
                text: `[FlareFS: bytes ${String(window.start)} to ${String(window.end)} of ${String(size)}${window.end < size ? `; read on with offset ${String(window.end)}` : ""}]`,
              },
            ];
      return [{ type: "text", text: window.text }, ...note];
    }
    default: {
      const unhandled: never = sniffed;
      throw new Error(`unhandled type ${JSON.stringify(unhandled)}`);
    }
  }
}

function refusedType(type: string, size: number): string {
  return `The file is ${type}, ${formatSize(size)}. Only UTF-8 text, UTF-16 text with a byte order mark, and PNG, JPEG, GIF and WebP images can be read.`;
}

/** Reads bytes `start` to `end` (exclusive) of the content `extents` make up, reading only the chunks they fall in. */
async function readRange(
  readChunk: (hash: string) => Promise<Uint8Array | null>,
  extents: readonly Extent[],
  start: number,
  end: number,
): Promise<Uint8Array> {
  const out = new Uint8Array(end - start);
  let offset = 0;
  for (const extent of extents) {
    const from = Math.max(start, offset);
    const to = Math.min(end, offset + extent.length);
    if (from < to) {
      const hash = toHex(extent.sha256);
      const chunk = await readChunk(hash);
      if (chunk?.byteLength !== extent.length) {
        // The Volume hears of the loss from the read (ADR 0030); the hash
        // stays out of the result and the logs.
        throw new ToolError("Part of the file's content can't be read right now. Try again later.", "chunk-unavailable");
      }
      out.set(chunk.subarray(from - offset, to - offset), from - start);
    }
    offset += extent.length;
    if (offset >= end) {
      break;
    }
  }
  return out;
}

function toHex(bytes: Uint8Array): string {
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

/** An entry as a listing describes it. */
function describeEntry(entry: Entry): Record<string, unknown> {
  return {
    name: entry.name,
    kind: entry.kind === Kind.FOLDER ? "folder" : "file",
    file_id: entry.id.toString(),
    ...(entry.kind === Kind.FOLDER ? {} : { size: Number(entry.size), generation: Number(entry.generation) }),
    modified: isoTime(entry.writtenNs),
  };
}

function describeGeneration(g: HistoricGeneration): Record<string, unknown> {
  return {
    file_id: g.id.toString(),
    generation: Number(g.generation),
    name: g.name,
    size: Number(g.size),
    modified: isoTime(g.writtenNs),
    superseded: isoTime(g.supersededNs),
    ...(g.machine === undefined ? {} : { machine: g.machine }),
  };
}

function requireEntry(entry: Entry | undefined): Entry {
  if (entry === undefined) {
    throw new Error("the Volume answered without an entry");
  }
  return entry;
}

function json(value: unknown): ToolContent[] {
  return [{ type: "text", text: JSON.stringify(value) }];
}

function unique(values: readonly string[]): string[] {
  return [...new Set(values)];
}

/** A time in nanoseconds since the Unix epoch, as ISO 8601. */
function isoTime(ns: bigint): string {
  return new Date(Number(ns / 1_000_000n)).toISOString();
}

/** A path's names, from `/`- or `\\`-separated text. */
export function splitPath(path: string): string[] {
  return path.split(/[/\\]/).filter((name) => name !== "");
}

function joinPath(names: readonly string[]): string {
  return `/${names.join("/")}`;
}

/** The arguments as an object, refusing anything else. */
function argsOf(args: unknown): Readonly<Record<string, unknown>> {
  if (args === undefined || args === null) {
    return {};
  }
  if (typeof args !== "object" || Array.isArray(args)) {
    throw new ToolError("The arguments must be an object.", "bad-arguments");
  }
  // Checked above: a non-null, non-array object.
  return args as Record<string, unknown>;
}

function optionalString(a: Readonly<Record<string, unknown>>, name: string): string | undefined {
  const value = a[name];
  if (value === undefined || value === null) {
    return undefined;
  }
  if (typeof value !== "string") {
    throw new ToolError(`${name} must be a string.`, "bad-arguments");
  }
  return value;
}

function requiredString(a: Readonly<Record<string, unknown>>, name: string): string {
  const value = optionalString(a, name);
  if (value === undefined) {
    throw new ToolError(`${name} is required.`, "bad-arguments");
  }
  return value;
}

function optionalInteger(a: Readonly<Record<string, unknown>>, name: string, min: number, max = Number.MAX_SAFE_INTEGER): number | undefined {
  const value = a[name];
  if (value === undefined || value === null) {
    return undefined;
  }
  if (typeof value !== "number" || !Number.isSafeInteger(value) || value < min || value > max) {
    throw new ToolError(`${name} must be a whole number from ${String(min)} to ${String(max)}.`, "bad-arguments");
  }
  return value;
}

function requiredInteger(a: Readonly<Record<string, unknown>>, name: string, min: number): number {
  const value = optionalInteger(a, name, min);
  if (value === undefined) {
    throw new ToolError(`${name} is required.`, "bad-arguments");
  }
  return value;
}

/** A file ID given as decimal text. */
function parseId(text: string, name: string): bigint {
  if (!/^[1-9][0-9]{0,19}$/.test(text) || BigInt(text) > 0xffff_ffff_ffff_ffffn) {
    throw new ToolError(`${name} must be a file ID, as the listings give it.`, "bad-arguments");
  }
  return BigInt(text);
}

/**
 * A listing's cursor: where to go on from, for the listing `scope` names (its
 * Volume, its kind and what it lists). A cursor from another listing is
 * refused.
 *
 * @returns the key to go on after, or `null` to start at the beginning.
 */
function readCursor(cursor: string | undefined, scope: readonly string[]): string[] | null {
  if (cursor === undefined) {
    return null;
  }
  const parts = decodeCursor(cursor);
  if (parts.length <= scope.length || scope.some((s, i) => parts[i] !== s)) {
    throw new ToolError("The cursor isn't one this listing gave.", "bad-cursor");
  }
  return parts.slice(scope.length);
}

function writeCursor(scope: readonly string[], key: readonly string[]): string {
  return encodeCursor([...scope, ...key]);
}

/** A history cursor's key: when the last Generation listed was superseded, its file and Generation. */
function historyKey(key: readonly string[]): { supersededNs: bigint; id: bigint; generation: bigint } {
  const [supersededNs, id, generation] = key;
  if (key.length !== 3 || !isDecimal(supersededNs) || !isDecimal(id) || !isDecimal(generation)) {
    throw new ToolError("The cursor isn't one this listing gave.", "bad-cursor");
  }
  return { supersededNs: BigInt(supersededNs), id: BigInt(id), generation: BigInt(generation) };
}

/**
 * Compares `g` with `last` in ListGenerations' order: newest superseded
 * first, then by file ID and Generation, both descending.
 *
 * @returns a positive number if `g` comes after `last`.
 */
function compareHistory(g: HistoricGeneration, last: { supersededNs: bigint; id: bigint; generation: bigint }): number {
  const order = [last.supersededNs - g.supersededNs, last.id - g.id, last.generation - g.generation].find((d) => d !== 0n) ?? 0n;
  return order > 0n ? 1 : order < 0n ? -1 : 0;
}

/** A deleted files cursor's key: when the last file listed was deleted, and its ID. */
function deletedKey(key: readonly string[]): { deletedNs: bigint; id: bigint } {
  const [deletedNs, id] = key;
  if (key.length !== 2 || !isDecimal(deletedNs) || !isDecimal(id)) {
    throw new ToolError("The cursor isn't one this listing gave.", "bad-cursor");
  }
  return { deletedNs: BigInt(deletedNs), id: BigInt(id) };
}

function isDecimal(text: string | undefined): text is string {
  return text !== undefined && /^[0-9]{1,20}$/.test(text);
}

/** Compares two name keys by their UTF-8 bytes, as SQLite orders them. */
function compareKeys(a: string, b: string): number {
  const x = new TextEncoder().encode(a);
  const y = new TextEncoder().encode(b);
  for (let i = 0; i < Math.min(x.length, y.length); i++) {
    const d = (x[i] ?? 0) - (y[i] ?? 0);
    if (d !== 0) {
      return d;
    }
  }
  return x.length - y.length;
}

function encodeCursor(parts: readonly string[]): string {
  return new TextEncoder().encode(JSON.stringify(parts)).toBase64({ alphabet: "base64url", omitPadding: true });
}

function decodeCursor(cursor: string): string[] {
  try {
    const parts: unknown = JSON.parse(new TextDecoder().decode(Uint8Array.fromBase64(cursor, { alphabet: "base64url" })));
    if (Array.isArray(parts) && parts.every((p) => typeof p === "string")) {
      return parts;
    }
  } catch {
    // Not a cursor this server wrote; refused below.
  }
  throw new ToolError("The cursor isn't one this listing gave.", "bad-cursor");
}
