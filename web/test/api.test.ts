import { describe, expect, it } from "vitest";
import { fetchAccount, parseAccount } from "../src/api";

describe("parseAccount", () => {
  it("accepts the Worker's answer", () => {
    const value = { email: "a@example.com", volumes: [{ id: "dev", label: "Dev" }] };
    expect(parseAccount(value)).toEqual(value);
  });

  it.each([
    { name: "null", value: null },
    { name: "no email", value: { volumes: [] } },
    { name: "no Volumes", value: { email: "a@example.com" } },
    { name: "a Volume without a label", value: { email: "a@example.com", volumes: [{ id: "dev" }] } },
    { name: "a Volume that isn't an object", value: { email: "a@example.com", volumes: ["dev"] } },
  ])("refuses $name", ({ value }) => {
    expect(() => parseAccount(value)).toThrow();
  });
});

describe("fetchAccount", () => {
  it("asks the Worker", async () => {
    const urls: string[] = [];
    const fetcher = (input: string): Promise<Response> => {
      urls.push(input);
      return Promise.resolve(Response.json({ email: "a@example.com", volumes: [] }));
    };
    await expect(fetchAccount(fetcher as typeof fetch)).resolves.toEqual({ email: "a@example.com", volumes: [] });
    expect(urls).toEqual(["/api/volumes"]);
  });

  it("throws when the Worker refuses", async () => {
    const fetcher = (): Promise<Response> => Promise.resolve(new Response("no", { status: 403 }));
    await expect(fetchAccount(fetcher)).rejects.toThrow("403");
  });
});
