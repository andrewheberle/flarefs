import { describe, expect, it } from "vitest";
import { nameProblem as refusedByServer } from "../../server/src/volume/names";
import { nameProblem } from "../src/names";

describe("nameProblem", () => {
  const names = [
    ...Array.from({ length: 0x100 }, (_, code) => `a${String.fromCharCode(code)}b`),
    ...["a", "a.b", ".a", "a.", "a ", "x".repeat(255), "x".repeat(256)],
    ...["con", "PRN", "aux.txt", "NUL .tar.gz", "CONIN$", "conout$", "CON1", "CONSOLE", "a.con"],
    ...["COM", "LPT"].flatMap((port) => Array.from("0123456789\u00b9\u00b2\u00b3\u2074", (digit) => port + digit)),
  ];

  it("finds something wrong with exactly the names the server refuses", () => {
    expect(names.filter((name) => nameProblem(name) !== null)).toEqual(names.filter((name) => refusedByServer(name) !== null));
  });
});
