/**
 * A small XML scanner for the parts of Office documents: start tags with
 * their attributes, end tags and text, by local name, the namespace prefix
 * left off. It expands only XML's five named entities and character
 * references, never a DTD's, so a document can't define an entity that
 * grows (the "billion laughs").
 */

/** One thing the scanner meets in a part. */
export type XmlEvent =
  | {
      readonly type: "open";
      readonly name: string;
      /** By local name, an unprefixed attribute's taking precedence, and by full name too. */
      readonly attributes: ReadonlyMap<string, string>;
      readonly empty: boolean;
    }
  | { readonly type: "close"; readonly name: string }
  | { readonly type: "text"; readonly text: string };

/** A part that isn't well enough formed to read. */
export class XmlError extends Error {
  override readonly name = "XmlError";
}

const NAMED: Readonly<Record<string, string>> = { lt: "<", gt: ">", amp: "&", quot: '"', apos: "'" };

/** Expands the entity and character references in `text`. */
export function unescapeXml(text: string): string {
  if (!text.includes("&")) {
    return text;
  }
  return text.replace(/&(#x[0-9a-fA-F]+|#[0-9]+|[a-zA-Z]+);/g, (whole, ref: string) => {
    if (ref.startsWith("#")) {
      const code = ref.startsWith("#x") ? parseInt(ref.slice(2), 16) : parseInt(ref.slice(1), 10);
      return code > 0 && code <= 0x10ffff && !(code >= 0xd800 && code <= 0xdfff) ? String.fromCodePoint(code) : "";
    }
    return NAMED[ref] ?? whole;
  });
}

/** `name` without its namespace prefix. */
function local(name: string): string {
  const colon = name.indexOf(":");
  return colon < 0 ? name : name.slice(colon + 1);
}

const ATTRIBUTE = /([^\s=/>]+)\s*=\s*("([^"]*)"|'([^']*)')/g;

/**
 * Scans `xml`, a part's text, giving what it holds in order. A part whose
 * elements aren't all closed, each by its own end tag, is refused, so a cut
 * off part isn't read as a whole one.
 */
export function* scanXml(xml: string): Generator<XmlEvent> {
  let at = 0;
  // The elements open, by full name, the innermost last.
  const open: string[] = [];
  while (at < xml.length) {
    const lt = xml.indexOf("<", at);
    if (lt < 0) {
      yield* textEvent(xml.slice(at));
      break;
    }
    if (lt > at) {
      yield* textEvent(xml.slice(at, lt));
    }
    if (xml.startsWith("<!--", lt)) {
      at = after(xml, "-->", lt + 4);
    } else if (xml.startsWith("<![CDATA[", lt)) {
      const end = xml.indexOf("]]>", lt + 9);
      if (end < 0) {
        throw new XmlError("an unclosed CDATA section");
      }
      yield { type: "text", text: xml.slice(lt + 9, end) };
      at = end + 3;
    } else if (xml.startsWith("<?", lt)) {
      at = after(xml, "?>", lt + 2);
    } else if (xml.startsWith("<!", lt)) {
      // A DOCTYPE, whose entities are never expanded. Its internal subset,
      // in brackets, can hold ">".
      const bracket = xml.indexOf("[", lt);
      const close = xml.indexOf(">", lt);
      at = bracket >= 0 && bracket < close ? after(xml, "]", bracket) : lt;
      at = after(xml, ">", at);
    } else {
      const gt = tagEnd(xml, lt);
      const tag = xml.slice(lt + 1, gt);
      at = gt + 1;
      if (tag.startsWith("/")) {
        const qualified = tag.slice(1).trim();
        if (open.pop() !== qualified) {
          throw new XmlError("an end tag that doesn't match the element open");
        }
        yield { type: "close", name: local(qualified) };
        continue;
      }
      const empty = tag.endsWith("/");
      const body = empty ? tag.slice(0, -1) : tag;
      const space = body.search(/\s/);
      const qualifiedName = space < 0 ? body : body.slice(0, space);
      const name = local(qualifiedName);
      if (!empty) {
        open.push(qualifiedName);
      }
      const attributes = new Map<string, string>();
      const prefixed = new Set<string>();
      if (space >= 0) {
        for (const m of body.slice(space).matchAll(ATTRIBUTE)) {
          const qualified = m[1] ?? "";
          const value = unescapeXml(m[3] ?? m[4] ?? "");
          // By local name, where an unprefixed attribute keeps its own, and
          // by its full name too.
          if (qualified === local(qualified) || !attributes.has(local(qualified)) || prefixed.has(local(qualified))) {
            attributes.set(local(qualified), value);
            if (qualified !== local(qualified)) {
              prefixed.add(local(qualified));
            }
          }
          attributes.set(qualified, value);
        }
      }
      yield { type: "open", name, attributes, empty };
      if (empty) {
        yield { type: "close", name };
      }
    }
  }
  if (open.length > 0) {
    throw new XmlError("elements left open at the end");
  }
}

function* textEvent(raw: string): Generator<XmlEvent> {
  yield { type: "text", text: unescapeXml(raw) };
}

/** Where `marker` ends, from `from`, refusing a part that never has it. */
function after(xml: string, marker: string, from: number): number {
  const end = xml.indexOf(marker, from);
  if (end < 0) {
    throw new XmlError(`no ${marker} to close a construct`);
  }
  return end + marker.length;
}

/** Where the tag starting at `lt` ends: its `>`, outside quoted attribute values. */
function tagEnd(xml: string, lt: number): number {
  let quote: string | null = null;
  for (let i = lt + 1; i < xml.length; i++) {
    const c = xml[i];
    if (quote !== null) {
      if (c === quote) {
        quote = null;
      }
    } else if (c === '"' || c === "'") {
      quote = c;
    } else if (c === ">") {
      return i;
    }
  }
  throw new XmlError("an unclosed tag");
}

/** Whether a boolean attribute, such as `w:val` on `w:vanish`, is on: it is when left out. */
export function isOn(value: string | undefined): boolean {
  return value === undefined || !["0", "false", "off", "none"].includes(value);
}
