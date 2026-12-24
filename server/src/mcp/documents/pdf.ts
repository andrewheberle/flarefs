import { getDocumentProxy } from "unpdf";
import { EXTRACTION_VERSION, refused, type DocumentPart, type ExtractOptions, type Extraction } from "./extract";
import { part } from "./parts";

/**
 * The text of a PDF's pages, through PDF.js: from the page asked for, and
 * only as many as the characters asked for take, as reading one page near
 * the end of a long document is cheap. Text is taken as the page's content
 * stream draws it, so invisible and white text come out too.
 */
export async function extractPdf(bytes: Uint8Array, options: ExtractOptions): Promise<Extraction> {
  let document: Awaited<ReturnType<typeof getDocumentProxy>>;
  try {
    // A copy, as PDF.js takes the buffer it's given. No fonts are loaded,
    // and only errors are logged.
    document = await getDocumentProxy(bytes.slice(), {
      disableFontFace: true,
      useSystemFonts: false,
      stopAtErrors: true,
      verbosity: 0,
    });
  } catch (err) {
    return refused(isPasswordError(err) ? "encrypted" : "damaged");
  }
  try {
    const count = document.numPages;
    const parts: DocumentPart[] = [];
    let chars = 0;
    for (let number = Math.max(1, options.fromPage ?? 1); number <= count; number++) {
      const page = await document.getPage(number);
      const content = await page.getTextContent();
      let text = "";
      for (const item of content.items) {
        if ("str" in item) {
          text += item.str + (item.hasEOL ? "\n" : "");
        }
      }
      page.cleanup();
      const found = part("page", text, { number });
      parts.push(found);
      chars += found.text.length;
      if (options.maxChars !== undefined && chars >= options.maxChars) {
        break;
      }
    }
    return { kind: "document", version: EXTRACTION_VERSION, format: "pdf", parts, count };
  } catch (err) {
    return refused(isPasswordError(err) ? "encrypted" : "damaged");
  } finally {
    await document.loadingTask.destroy();
  }
}

/** Reports whether PDF.js refused a document for want of its password. */
function isPasswordError(err: unknown): boolean {
  return err instanceof Error && err.name === "PasswordException";
}
