import SANDBOX from "../../../build/documents-sandbox.txt";
import {
  DOCUMENT_FORMATS,
  EMPTY_REASONS,
  EXTRACTION_VERSION,
  PART_KINDS,
  REFUSAL_REASONS,
  type DocumentPart,
  type ExtractOptions,
  type Extraction,
} from "./extract";

/**
 * Takes the text out of documents in a Dynamic Worker (ADR 0035), so a
 * hostile file can use up only its CPU and memory, not the Worker's. It has
 * a CPU limit, no network and no bindings or keys.
 */

/** The CPU a document's extraction may take, in milliseconds. */
export const DOCUMENT_CPU_MS = 5000;

/**
 * The compatibility date the Dynamic Worker runs at: the Worker's own, in
 * `wrangler.jsonc`, kept in step by hand.
 */
const COMPATIBILITY_DATE = "2026-11-29";

/**
 * The most of the Dynamic Worker's answer read, in bytes: 32 MiB, enough
 * for the most characters it gives, `MAX_EXTRACTED_CHARS` in `extract.ts`, as JSON in
 * UTF-8. More isn't decoded, as it would be in the Worker that serves
 * everything else.
 */
export const MAX_ANSWER_BYTES = 32 * 1024 * 1024;

/** The body of `response` as UTF-8 text, or `null` if it's over `limit` bytes, when the rest isn't read. */
async function readAtMost(response: Response, limit: number): Promise<string | null> {
  if (response.body === null) {
    return "";
  }
  const reader = response.body.getReader();
  const chunks: Uint8Array[] = [];
  let total = 0;
  for (;;) {
    const chunk: unknown = (await reader.read()).value;
    if (chunk === undefined) {
      break;
    }
    // The body is bytes, though the binding types it loosely.
    if (!(chunk instanceof Uint8Array)) {
      await reader.cancel();
      return null;
    }
    total += chunk.byteLength;
    if (total > limit) {
      await reader.cancel();
      return null;
    }
    chunks.push(chunk);
  }
  const all = new Uint8Array(total);
  let at = 0;
  for (const piece of chunks) {
    all.set(piece, at);
    at += piece.byteLength;
  }
  return new TextDecoder().decode(all);
}

/** What taking a document's text out gives, or that it ran out of CPU or memory, or failed. */
export type ReaderOutcome = Extraction | { readonly kind: "exhausted" };

/** What the tools take documents' text out through. */
export interface DocumentReader {
  extract(bytes: Uint8Array, options: ExtractOptions): Promise<ReaderOutcome>;
}

/** The code the Dynamic Worker runs, with its limits, no network and no bindings. */
export function sandboxCode(): WorkerLoaderWorkerCode {
  return {
    compatibilityDate: COMPATIBILITY_DATE,
    compatibilityFlags: ["nodejs_compat"],
    mainModule: "documents.js",
    modules: { "documents.js": { js: SANDBOX } },
    env: {},
    globalOutbound: null,
    limits: { cpuMs: DOCUMENT_CPU_MS },
  };
}

let sandboxName: string | null = null;

/**
 * The name the Worker Loader keeps the Dynamic Worker under: a new one for
 * each change to its code, so a deployment never runs an older one.
 */
function nameOfSandbox(): string {
  if (sandboxName === null) {
    // FNV-1a, as the name only needs to change with the code.
    let hash = 0x811c9dc5;
    for (let i = 0; i < SANDBOX.length; i++) {
      hash = Math.imul(hash ^ SANDBOX.charCodeAt(i), 0x01000193) >>> 0;
    }
    sandboxName = `flarefs-documents-v${String(EXTRACTION_VERSION)}-${hash.toString(16)}`;
  }
  return sandboxName;
}

/**
 * The {@link DocumentReader} on `env`'s DOCUMENTS binding, or `null` if the
 * Worker is deployed without one, when documents are refused.
 */
export function documentReaderOf(env: Env): DocumentReader | null {
  // The generated Env always has the binding; a deployment's config may not.
  const loader: unknown = Reflect.get(env, "DOCUMENTS");
  return isLoader(loader) ? loaderReader(loader) : null;
}

function isLoader(value: unknown): value is WorkerLoader {
  return typeof value === "object" && value !== null && typeof Reflect.get(value, "get") === "function";
}

/** A {@link DocumentReader} on the Worker Loader `loader`. */
export function loaderReader(loader: WorkerLoader): DocumentReader {
  return {
    async extract(bytes, options) {
      const worker = loader.get(nameOfSandbox(), sandboxCode);
      const url = new URL("https://documents.flarefs.invalid/extract");
      if (options.fromPage !== undefined) {
        url.searchParams.set("fromPage", String(options.fromPage));
      }
      if (options.maxChars !== undefined) {
        url.searchParams.set("maxChars", String(options.maxChars));
      }
      let answer: unknown;
      try {
        const response = await worker.getEntrypoint().fetch(url, { method: "POST", body: bytes });
        if (!response.ok) {
          return { kind: "exhausted" };
        }
        const text = await readAtMost(response, MAX_ANSWER_BYTES);
        if (text === null) {
          return { kind: "exhausted" };
        }
        answer = JSON.parse(text);
      } catch {
        // The Dynamic Worker ran out of CPU or memory, or failed: its error
        // can't say which, and may quote the document, so it's dropped.
        return { kind: "exhausted" };
      }
      return parseExtraction(answer) ?? { kind: "exhausted" };
    },
  };
}

/** Reports whether `value` is one of `options`, narrowing it to their type. */
function isOneOf<T extends string>(value: unknown, options: readonly T[]): value is T {
  // Widened, as includes takes only the options' own type, which is what's being checked.
  return typeof value === "string" && (options as readonly string[]).includes(value);
}

/**
 * Checks what the Dynamic Worker answered, which crosses a trust boundary,
 * as an {@link Extraction}.
 *
 * @returns it, or `null` if it isn't one.
 */
export function parseExtraction(value: unknown): Extraction | null {
  if (!isRecord(value)) {
    return null;
  }
  if (value.kind === "refused") {
    const { reason, format, newer } = value;
    if (!isOneOf(reason, REFUSAL_REASONS) || !isNullableString(format) || !isNullableString(newer)) {
      return null;
    }
    return { kind: "refused", reason, format, newer };
  }
  const { version, format, parts, count } = value;
  if (
    value.kind !== "document" ||
    typeof version !== "number" ||
    !isOneOf(format, DOCUMENT_FORMATS) ||
    typeof count !== "number" ||
    !Number.isSafeInteger(count) ||
    !Array.isArray(parts)
  ) {
    return null;
  }
  const checked: DocumentPart[] = [];
  for (const p of parts) {
    const part = parsePart(p);
    if (part === null) {
      return null;
    }
    checked.push(part);
  }
  return { kind: "document", version, format, parts: checked, count };
}

function parsePart(value: unknown): DocumentPart | null {
  if (!isRecord(value)) {
    return null;
  }
  const { kind, number, name, text, hidden, empty } = value;
  if (
    !isOneOf(kind, PART_KINDS) ||
    (number !== null && (typeof number !== "number" || !Number.isSafeInteger(number))) ||
    !isNullableString(name) ||
    typeof text !== "string" ||
    typeof hidden !== "boolean" ||
    (empty !== null && !isOneOf(empty, EMPTY_REASONS))
  ) {
    return null;
  }
  return { kind, number, name, text, hidden, empty };
}

function isNullableString(value: unknown): value is string | null {
  return value === null || typeof value === "string";
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}
