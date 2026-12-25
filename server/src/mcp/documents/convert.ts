import { FORMATS, type DocumentFormat } from "./identify";

/**
 * Converts a document to Markdown with Workers AI's `toMarkdown`, treating
 * its answer as untrusted: its shape and length are checked, and the
 * library's own error text, which can hold links and internals, is never
 * passed on or logged.
 */

/** A file as `toMarkdown` takes it. */
export interface ConverterFile {
  readonly name: string;
  readonly blob: Blob;
}

/** What converts documents: Workers AI's binding, or a fake in the tests. */
export interface DocumentConverter {
  toMarkdown(file: ConverterFile): Promise<unknown>;
}

/** How long a conversion is waited for before it's given up: 30 seconds. */
export const CONVERSION_TIMEOUT_MS = 30_000;

/** The most characters a conversion can give before it's refused: 8 million. */
export const MAX_CONVERTED_CHARS = 8_000_000;

/** What a conversion came to. */
export type Conversion =
  | { readonly kind: "ok"; readonly markdown: string }
  /** Workers AI couldn't convert the file: it's damaged or protected by a password. */
  | { readonly kind: "error" }
  /** No answer in time. */
  | { readonly kind: "timeout" }
  /** The call itself failed. */
  | { readonly kind: "failed" }
  /** An answer of a shape `toMarkdown` doesn't give. */
  | { readonly kind: "malformed" }
  | { readonly kind: "too-much-text"; readonly chars: number };

/** The name a document of `format` is sent under: never its own, which stays in the Volume. */
export function convertedName(format: DocumentFormat): string {
  return `document.${FORMATS[format].extension}`;
}

/** Converts `bytes`, a document of `format`, giving up after `timeoutMs`. */
export async function convert(
  converter: DocumentConverter,
  bytes: Uint8Array<ArrayBuffer>,
  format: DocumentFormat,
  timeoutMs: number = CONVERSION_TIMEOUT_MS,
): Promise<Conversion> {
  const file = { name: convertedName(format), blob: new Blob([bytes], { type: FORMATS[format].mimeType }) };
  let timer: ReturnType<typeof setTimeout> | undefined;
  const timeout = new Promise<Conversion>((resolve) => {
    timer = setTimeout(() => {
      resolve({ kind: "timeout" });
    }, timeoutMs);
  });
  const answer = converter.toMarkdown(file).then(
    (result) => check(result),
    // The error may carry the library's text, so only that it failed is kept.
    (): Conversion => ({ kind: "failed" }),
  );
  try {
    return await Promise.race([answer, timeout]);
  } finally {
    clearTimeout(timer);
  }
}

/** Checks `toMarkdown`'s answer for one file. */
function check(result: unknown): Conversion {
  if (typeof result !== "object" || result === null || Array.isArray(result)) {
    return { kind: "malformed" };
  }
  const format: unknown = Reflect.get(result, "format");
  const data: unknown = Reflect.get(result, "data");
  switch (format) {
    case "error":
      return { kind: "error" };
    case "markdown":
    case "text":
      if (typeof data !== "string") {
        return { kind: "malformed" };
      }
      if (data.length > MAX_CONVERTED_CHARS) {
        return { kind: "too-much-text", chars: data.length };
      }
      return { kind: "ok", markdown: data };
    default:
      return { kind: "malformed" };
  }
}

/**
 * The converter the Worker's optional AI binding, `binding`, gives, or
 * `null` if it has none, so documents are refused. The binding isn't in
 * the generated `Env`, as `wrangler.jsonc` leaves it out, so its shape is
 * checked here.
 */
export function converterOf(binding: unknown): DocumentConverter | null {
  if (typeof binding !== "object" || binding === null) {
    return null;
  }
  const toMarkdown: unknown = Reflect.get(binding, "toMarkdown");
  if (typeof toMarkdown !== "function") {
    return null;
  }
  return {
    toMarkdown: (file): Promise<unknown> => Promise.resolve(Reflect.apply(toMarkdown, binding, [file])),
  };
}
