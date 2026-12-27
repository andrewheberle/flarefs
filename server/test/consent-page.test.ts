import { describe, expect, it } from "vitest";
import { consentPage } from "../src/pages";

/** The consent page's HTML for a client that calls itself `clientName`. */
function render(clientName: string, redirectHost = "agent.example"): Promise<string> {
  return consentPage(
    { clientName, redirectHost, redirectIsLoopback: false, handle: "a-handle", action: "/authorize", onward: [] },
    new Headers(),
  ).text();
}

/** The name as the page shows it, in HTML, having checked that it's the same in both places. */
async function shownName(clientName: string): Promise<string> {
  const html = await render(clientName);
  const heading = /<h1>Allow <strong><bdi>([^<]*)<\/bdi><\/strong> to read your files\?<\/h1>/.exec(html)?.[1];
  const text = /<p><strong><bdi>([^<]*)<\/bdi><\/strong> asks to read/.exec(html)?.[1];
  expect(heading).toBeDefined();
  expect(text).toBe(heading);
  return heading ?? "";
}

describe("a client's name on the consent page", () => {
  it.each([
    { name: "an ordinary one", given: "Claude Desktop" },
    { name: "an accented one", given: "Café Zoë" },
    { name: "a Hebrew one", given: "עוזר הקבצים" },
    { name: "an Arabic one", given: "مساعد الملفات" },
    { name: "a Persian one, with its joiner control", given: "می‌خواهم" },
    { name: "a Japanese one", given: "ファイル助手" },
    { name: "one with a joined emoji", given: "Family 👨‍👩‍👧‍👦 files" },
  ])("shows $name unchanged, set apart from the words around it", async ({ given }) => {
    expect(await shownName(given)).toBe(given);
  });

  it.each([
    { name: "control characters", given: "A\u0000ge\u001b\u007fn\u0085t", shown: "Agent" },
    { name: "line breaks", given: "Ag\r\ne\u2028n\u2029t\n", shown: "Agent" },
    { name: "characters that change the direction of text", given: "\u202eA\u202ag\u202be\u202dn\u202ct\u2066\u2067\u2068\u2069\u200e\u200f\u061c", shown: "Agent" },
    { name: "spaces around it, and runs of them", given: "  My \u00a0\u3000  agent ", shown: "My agent" },
    { name: "spaces that only a removed character parted", given: "My \u202e agent", shown: "My agent" },
  ])("takes out $name", async ({ given, shown }) => {
    expect(await shownName(given)).toBe(shown);
  });

  it.each([
    { name: "of 100 characters whole", given: "a".repeat(100), shown: "a".repeat(100) },
    { name: "of 101 cut at 100", given: "a".repeat(101), shown: `${"a".repeat(100)}…` },
    { name: "of 100 once its spaces are one, whole", given: `${"a".repeat(50)}   ${"b".repeat(49)}`, shown: `${"a".repeat(50)} ${"b".repeat(49)}` },
    { name: "with a joined emoji as its 100th character, keeping all of it", given: `${"a".repeat(99)}👨‍👩‍👧‍👦bc`, shown: `${"a".repeat(99)}👨‍👩‍👧‍👦…` },
    { name: "with an emoji after the cut, leaving out all of it", given: `${"a".repeat(100)}😀`, shown: `${"a".repeat(100)}…` },
    { name: "with a letter and its accent apart at the cut, keeping both", given: `${"a".repeat(99)}e\u0301bc`, shown: `${"a".repeat(99)}e\u0301…` },
    { name: "with a space at the cut, leaving it out", given: `${"a".repeat(99)} bc`, shown: `${"a".repeat(99)}…` },
  ])("shows a name $name", async ({ given, shown }) => {
    expect(await shownName(given)).toBe(shown);
  });

  it.each([
    { name: "marks", given: `Agent e${"\u0301".repeat(5000)}` },
    { name: "joined emoji", given: `Agent ${"👩\u200d".repeat(5000)}👩` },
  ])("takes out what counts as one character but is made of thousands of $name", async ({ given }) => {
    expect(await shownName(given)).toBe("Agent");
    expect(await shownName(`${given} two`)).toBe("Agent two");
  });

  it.each([
    { name: "empty", given: "" },
    { name: "only spaces", given: " \u00a0\u3000" },
    { name: "only characters to take out", given: "\u0000\r\n\u202e\u2069" },
    { name: "only characters that don't show", given: "\u200b \u200d\u2060\u00ad\u3164\u2800" },
    { name: "100 characters that don't show", given: "\u200b".repeat(100) },
    { name: "101 characters that don't show", given: "\u200b".repeat(101) },
    { name: "only characters that don't show up to where it's cut", given: `${"\u200b".repeat(100)}Agent` },
  ])("says so when the name is $name", async ({ given }) => {
    expect(await shownName(given)).toBe("An app without a name");
  });

  it("escapes HTML, also what taking characters out leaves", async () => {
    expect(await shownName(`<b>"A" & 'B'</b>`)).toBe("&#60;b&#62;&#34;A&#34; &#38; &#39;B&#39;&#60;/b&#62;");
    expect(await shownName("<scr\u0000ipt>")).toBe("&#60;script&#62;");
  });
});

describe("the address on the consent page", () => {
  it("is shown whole, however long it is", async () => {
    const host = `${"a-long-label.".repeat(19)}example`;
    expect(await render("Agent", host)).toContain(`<strong>${host}</strong>`);
  });
});
