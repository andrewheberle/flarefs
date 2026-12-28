import { describe, expect, it } from "vitest";
import { RequestFailed } from "../src/api";
import { faultOf, reasonFor } from "../src/fault";
import { Code } from "../src/gen/flarefs/v1/flarefs_pb";
import { Disconnected, NotRenewed, Refused } from "../src/session";

describe("reasonFor", () => {
  it.each([
    { name: "an error's status", err: new RequestFailed({ kind: "status", status: 500 }), want: "Error 500, loading the Volumes" },
    { name: "no answer", err: new RequestFailed({ kind: "no-answer" }), want: "No answer, loading the Volumes" },
    { name: "an answer that makes no sense", err: new RequestFailed({ kind: "unexpected-answer" }), want: "Unexpected answer, loading the Volumes" },
    { name: "a call that was refused", err: new Refused(Code.ACCESS_DENIED, "secret.txt"), want: "Refused (ACCESS_DENIED), loading the Volumes" },
    // eslint-disable-next-line @typescript-eslint/no-unsafe-enum-assignment -- a newer server's code, which the enum can't have.
    { name: "a code newer than the app", err: new Refused(999 as Code, "secret.txt"), want: "Refused (999), loading the Volumes" },
    {
      name: "a sign-in that couldn't be renewed, by why",
      err: new NotRenewed("secret.txt", { cause: new RequestFailed({ kind: "no-answer" }) }),
      want: "No answer, loading the Volumes",
    },
    { name: "a connection that ended", err: new Disconnected("secret.txt"), want: "No answer, loading the Volumes" },
    { name: "any other error, without its text", err: new Error("secret.txt"), want: "Unexpected error, loading the Volumes" },
    { name: "what isn't an error", err: "secret.txt", want: "Unexpected error, loading the Volumes" },
  ])("says $name", ({ err, want }) => {
    expect(reasonFor(faultOf(err), "loading the Volumes")).toBe(want);
  });
});
