import { describe, expect, it } from "vitest";
import { authenticateAdmin } from "../src/auth";
import { TEST_ADMIN_TOKEN } from "./token";

describe("authenticateAdmin", () => {
  it.each([
    { name: "no Authorization header", header: undefined, ok: false },
    { name: "another scheme", header: `Basic ${TEST_ADMIN_TOKEN}`, ok: false },
    { name: "the wrong token", header: `Bearer ${TEST_ADMIN_TOKEN}x`, ok: false },
    { name: "an empty token", header: "Bearer ", ok: false },
    { name: "the right token", header: `Bearer ${TEST_ADMIN_TOKEN}`, ok: true },
  ])("with $name", async ({ header, ok }) => {
    const request = new Request("https://flarefs.test/", {
      headers: header === undefined ? {} : { Authorization: header },
    });
    expect(await authenticateAdmin(request, TEST_ADMIN_TOKEN)).toBe(ok);
  });
});
