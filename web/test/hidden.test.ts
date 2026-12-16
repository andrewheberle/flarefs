import { describe, expect, it } from "vitest";
import { Kind } from "../src/gen/flarefs/v1/flarefs_pb";
import { isHidden, loadShowHidden, saveShowHidden } from "../src/hidden";
import { entry } from "./fake";

describe("isHidden", () => {
  it.each<{ what: string; name: string; kind?: Kind; attributes?: number; want: boolean }>([
    { what: "an ordinary file", name: "a.txt", want: false },
    { what: "an ordinary folder", name: "Docs", kind: Kind.FOLDER, want: false },
    { what: "a dotfile", name: ".env", want: true },
    { what: "a dot folder", name: ".Trash-1000", kind: Kind.FOLDER, want: true },
    { what: "a file stored as hidden", name: "desktop.ini", attributes: 0x2, want: true },
    { what: "a folder stored as hidden", name: "Cache", kind: Kind.FOLDER, attributes: 0x2, want: true },
    { what: "hidden among other attributes", name: "Thumbs.db", attributes: 0x2 | 0x4 | 0x20, want: true },
    { what: "a dotfile stored as hidden", name: ".env", attributes: 0x2, want: true },
    { what: "other attributes only", name: "a.txt", attributes: 0x1 | 0x4 | 0x20, want: false },
  ])("$what: $want", ({ name, kind, attributes, want }) => {
    expect(isHidden(entry(2, 1, name, kind, { attributes: attributes ?? 0 }))).toBe(want);
  });
});

describe("the remembered choice", () => {
  /** Storage holding `values`. */
  const storage = (values: Map<string, string>): Pick<Storage, "getItem" | "setItem"> => ({
    getItem: (key) => values.get(key) ?? null,
    setItem: (key, value) => {
      values.set(key, value);
    },
  });
  const blocked = (): never => {
    throw new Error("storage is blocked");
  };

  it("is not to show them, at first", () => {
    expect(loadShowHidden(() => storage(new Map()))).toBe(false);
  });

  it("is what was saved last", () => {
    const s = storage(new Map());
    saveShowHidden(() => s, true);
    expect(loadShowHidden(() => s)).toBe(true);
    saveShowHidden(() => s, false);
    expect(loadShowHidden(() => s)).toBe(false);
  });

  it("is not to show them where storage is blocked", () => {
    expect(() => {
      saveShowHidden(blocked, true);
    }).not.toThrow();
    expect(loadShowHidden(blocked)).toBe(false);
  });
});
