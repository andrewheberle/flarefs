// Throwaway: Commits N extents to a FlareFS Worker and reports the outcome.
import { create, fromBinary, toBinary } from "@bufbuild/protobuf";
import { ClientMessageSchema, Disposition, ServerMessageSchema } from "../../server/src/gen/flarefs/v1/flarefs_pb.ts";

const BASE = process.env.BASE ?? "http://localhost:8787";
const TOKEN = process.env.TOKEN ?? "";
const VOLUME = process.env.VOLUME ?? "dev";
const COUNT = Number(process.argv[2]);
const LENGTH = 1_048_576;
const auth = { Authorization: `Bearer ${TOKEN}` };

const ws = new WebSocket(`${BASE.replace("http", "ws")}/v1/volumes/${VOLUME}/session`, { headers: auth } as never);
ws.binaryType = "arraybuffer";
const waiting = new Map<bigint, (r: any) => void>();
ws.addEventListener("message", (e) => {
  const m = fromBinary(ServerMessageSchema, new Uint8Array(e.data as ArrayBuffer));
  if (m.kind.case === "reply") waiting.get(m.kind.value.id)?.(m.kind.value);
});
ws.addEventListener("close", (e) => {
  for (const resolve of waiting.values()) resolve({ result: { case: "closed", value: `${e.code} ${e.reason}` } });
});
await new Promise((resolve, reject) => { ws.addEventListener("open", resolve); ws.addEventListener("error", reject); });
let next = 1n;
const call = (c: unknown): Promise<any> => {
  const id = next++;
  return new Promise((resolve) => {
    waiting.set(id, resolve);
    ws.send(toBinary(ClientMessageSchema, create(ClientMessageSchema, { id, call: c as never })));
  });
};
const outcomeOf = (r: any, kind: string): string =>
  r.result.case === kind ? "ok" : `${String(r.result.case)} ${JSON.stringify(r.result.value, (_, v) => (typeof v === "bigint" ? v.toString() : v))}`;
await call({ case: "hello", value: { protocolVersion: 1, machine: "commit-probe" } });

if (process.argv[3] === "missing") {
  const hashes = Array.from({ length: COUNT }, () => crypto.getRandomValues(new Uint8Array(32)));
  const t = performance.now();
  const r = await call({ case: "missingChunks", value: { hashes } });
  console.log(JSON.stringify({ count: COUNT, call: "missingChunks", ms: Math.round(performance.now() - t), outcome: outcomeOf(r, "missingChunks") }));
  process.exit(0);
}

const chunk = new Uint8Array(LENGTH);
for (let i = 0; i < LENGTH; i += 65_536) crypto.getRandomValues(chunk.subarray(i, i + 65_536));
const sha256 = new Uint8Array(await crypto.subtle.digest("SHA-256", chunk));
const hex = Array.from(sha256, (b) => b.toString(16).padStart(2, "0")).join("");
const put = await fetch(`${BASE}/v1/volumes/${VOLUME}/chunks/${hex}`, { method: "PUT", body: chunk, headers: auth });
if (put.status !== 201 && put.status !== 200) throw new Error(`PUT ${put.status}`);

const name = `commit-probe-${crypto.randomUUID()}`;
const opened = await call({ case: "open", value: { path: [name], disposition: Disposition.CREATE, access: { read: true, write: true, delete: true }, share: { read: true, write: true, delete: true } } });
const { id } = opened.result.value.entry;
const { handle } = opened.result.value;
const extents = Array.from({ length: COUNT }, () => ({ sha256, length: LENGTH }));

let t = performance.now();
const committed = await call({ case: "commit", value: { id, handle, baseGeneration: 0n, size: BigInt(COUNT) * BigInt(LENGTH), extents } });
const commitMs = Math.round(performance.now() - t);
let getExtentsMs = -1;
let read = "skipped";
if (committed.result.case === "commit") {
  t = performance.now();
  const r = await call({ case: "getExtents", value: { id } });
  getExtentsMs = Math.round(performance.now() - t);
  read = r.result.case === "getExtents" ? `ok ${String(r.result.value.extents.length)}` : outcomeOf(r, "getExtents");
}
console.log(JSON.stringify({ count: COUNT, commitMs, commit: outcomeOf(committed, "commit"), getExtentsMs, read }));
await call({ case: "setDelete", value: { id, handle, deletePending: true } });
await call({ case: "release", value: { handle } });
process.exit(0);
