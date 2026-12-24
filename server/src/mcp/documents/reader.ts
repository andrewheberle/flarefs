import SANDBOX from "../../../build/documents-sandbox.txt";
import { EXTRACTION_VERSION, type DocumentPart, type ExtractOptions, type Extraction } from "./extract";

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
        answer = await response.json();
      } catch {
        // The Dynamic Worker ran out of CPU or memory, or failed: its error
        // can't say which, and may quote the document, so it's dropped.
        return { kind: "exhausted" };
      }
      return parseExtraction(answer) ?? { kind: "exhausted" };
    },
  };
}

const FORMATS = new Set(["pdf", "docx", "docm", "xlsx", "xlsm", "pptx", "pptm"]);
const KINDS = new Set(["page", "slide", "notes", "sheet", "body", "header", "footer", "footnotes", "endnotes", "comments"]);
const EMPTY = new Set(["no-text", "not-cells"]);
const REASONS = new Set(["encrypted", "damaged", "too-large", "too-large-unzipped", "older-format", "not-a-document"]);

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
    const { reason, format } = value;
    if (typeof reason !== "string" || !REASONS.has(reason) || (format !== null && typeof format !== "string")) {
      return null;
    }
    // Checked against the set of reasons above.
    return { kind: "refused", reason: reason as Extract<Extraction, { kind: "refused" }>["reason"], format };
  }
  const { version, format, parts, count } = value;
  if (
    value.kind !== "document" ||
    typeof version !== "number" ||
    typeof format !== "string" ||
    !FORMATS.has(format) ||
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
  // Checked against the set of formats above.
  return { kind: "document", version, format: format as Extract<Extraction, { kind: "document" }>["format"], parts: checked, count };
}

function parsePart(value: unknown): DocumentPart | null {
  if (!isRecord(value)) {
    return null;
  }
  const { kind, number, name, text, hidden, empty } = value;
  if (
    typeof kind !== "string" ||
    !KINDS.has(kind) ||
    (number !== null && (typeof number !== "number" || !Number.isSafeInteger(number))) ||
    (name !== null && typeof name !== "string") ||
    typeof text !== "string" ||
    typeof hidden !== "boolean" ||
    (empty !== null && (typeof empty !== "string" || !EMPTY.has(empty)))
  ) {
    return null;
  }
  // Checked against the sets of kinds and reasons above.
  return { kind: kind as DocumentPart["kind"], number, name, text, hidden, empty: empty as DocumentPart["empty"] };
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}
