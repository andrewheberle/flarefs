import { extractDocument } from "./extract";

/**
 * The Dynamic Worker documents are parsed in (ADR 0035), bundled on its own
 * by `npm run bundle` and loaded by {@link loaderReader}. It has no network
 * and no bindings: it's given a file's bytes in a request's body, and
 * answers with the {@link extractDocument} result as JSON.
 */
export default {
  async fetch(request: Request): Promise<Response> {
    const url = new URL(request.url);
    const number = (name: string): number | undefined => {
      const value = Number(url.searchParams.get(name) ?? Number.NaN);
      return Number.isSafeInteger(value) && value > 0 ? value : undefined;
    };
    const bytes = new Uint8Array(await request.arrayBuffer());
    return Response.json(await extractDocument(bytes, { fromPage: number("fromPage"), maxChars: number("maxChars") }));
  },
};
