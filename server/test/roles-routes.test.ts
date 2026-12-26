import { Client, StreamableHTTPClientTransport, type CallToolResult } from "@modelcontextprotocol/client";
import { fromBinary } from "@bufbuild/protobuf";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ExportPageSchema } from "../src/gen/flarefs/v1/export_pb";
import { Code, Disposition, Role, Want, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { TOOLS, type ToolContext } from "../src/mcp/tools";
import { CHUNK_PASS_HEADER } from "../src/pass";
import { TEST_PRINCIPAL, connect, hello, restoreObjectVolumes, setObjectVolumes, type Call, type TestClient } from "./client";
import { devAuth, issueKey } from "./key";
import { ORIGIN, oauthEnv, signInCli, signInMcp, standInForProvider, type Provider } from "./oidc";
import { sealedKeyOf } from "./sealed";
import { WEB_HOSTNAME, WEB_ORIGIN, send, signInWeb } from "./web";

/**
 * What a Viewer reaches through the Worker's routes (ADR 0053): a mount's, the
 * web app's, the MCP server's and a Backup's. The object's own check of each
 * call is in roles.test.ts.
 */

const BOB = "bob@example.com";

/** Bob, and two service accounts, are Viewers of the dev Volume, and everyone else is an Editor. */
const VOLUMES = [{ id: "dev", label: "FlareFS dev", users: ["*", "svc:dev"], viewers: [BOB, "svc:view-mount", "svc:view-backup"] }];

const environment = (): Env => oauthEnv({ FLAREFS_VOLUMES: VOLUMES, FLAREFS_WEB: { hostname: WEB_HOSTNAME } });

const TEXT = "what the file says now";
const OLD_TEXT = "what it said before";

let provider: Provider;
let writer: TestClient;
let folder = "";
let fileId = 0n;
let deletedId = 0n;

beforeEach(async () => {
  provider = await standInForProvider();
  setObjectVolumes(VOLUMES);
  writer = await connect();
  await writer.call(hello(TEST_PRINCIPAL));
  // A file with an earlier Generation, and a deleted one.
  folder = `routes-${crypto.randomUUID()}`;
  await writer.call({ case: "open", value: { path: [folder], disposition: Disposition.CREATE, want: Want.FOLDER } });
  fileId = await write("file.txt", [OLD_TEXT, TEXT]);
  deletedId = await write("deleted.txt", ["what was deleted"]);
  const { folders } = resultOf(await writer.call({ case: "lookup", value: { path: [folder, "deleted.txt"] } }), "lookup");
  await writer.call({ case: "unlink", value: { folder: folders.at(-1) ?? 0n, name: "deleted.txt" } });
});

afterEach(() => {
  writer.close();
  restoreObjectVolumes();
  vi.restoreAllMocks();
});

/** What a Reply of `kind` carries. */
type ResultOf<C> = Extract<Reply["result"], { case: C }> extends { value: infer V } ? V : never;

function resultOf<C extends NonNullable<Reply["result"]["case"]>>(reply: Reply, kind: C): ResultOf<C> {
  const { result } = reply;
  if (result.case !== kind) {
    throw new Error(`expected ${kind}, got ${String(result.case)}`);
  }
  // Narrowed by the check above; TypeScript can't carry it through the generic.
  return result.value as ResultOf<C>;
}

interface Chunk {
  readonly body: Uint8Array<ArrayBuffer>;
  readonly hash: string;
}

async function chunkOf(text: string): Promise<Chunk> {
  const body = new TextEncoder().encode(text);
  return { body, hash: new Uint8Array(await crypto.subtle.digest("SHA-256", body)).toHex() };
}

const upload = ({ body }: Chunk, headers: Record<string, string>): RequestInit => ({
  method: "PUT",
  body,
  headers: { ...headers, "Content-Length": String(body.byteLength) },
});

function native(path: string, init: RequestInit): Promise<Response> {
  return send(new Request(`${ORIGIN}/v1/volumes/dev/${path}`, init), environment());
}

/** Commits each of `texts` to a new file in turn, and returns its ID. */
async function write(name: string, texts: readonly string[]): Promise<bigint> {
  const opened = resultOf(
    await writer.call({ case: "open", value: { path: [folder, name], disposition: Disposition.CREATE, access: { read: true, write: true }, share: { read: true } } }),
    "open",
  );
  const id = opened.entry?.id ?? 0n;
  for (const [i, text] of texts.entries()) {
    const chunk = await chunkOf(text);
    expect((await native(`chunks/${chunk.hash}`, upload(chunk, await devAuth()))).ok).toBe(true);
    const length = chunk.body.byteLength;
    resultOf(
      await writer.call({
        case: "commit",
        value: { id, handle: opened.handle, baseGeneration: BigInt(i), size: BigInt(length), extents: [{ sha256: Uint8Array.fromHex(chunk.hash), length }] },
      }),
      "commit",
    );
  }
  await writer.call({ case: "release", value: { handle: opened.handle } });
  return id;
}

/** Opens a Session on the dev Volume with `credential`, as a mount on `device`. */
async function mount(credential: string, device: string): Promise<{ client: TestClient; role: Role; pass: string }> {
  const client = await connect({ Authorization: `Bearer ${credential}` }, (request) => send(request, environment()));
  const { role, chunkPass } = resultOf(
    await client.call({ case: "hello", value: { protocolVersion: 1, machine: "a mount", deviceId: device, renewsSignIn: true } }),
    "hello",
  );
  return { client, role, pass: chunkPass };
}

/** Checks that `client` can list, look up, open and read the current file, and nothing of the past, and can't create a file. */
async function expectReadsOnly(client: TestClient): Promise<void> {
  const { entry, folders } = resultOf(await client.call({ case: "lookup", value: { path: [folder, "file.txt"] } }), "lookup");
  expect(entry?.id).toBe(fileId);
  const listed = resultOf(await client.call({ case: "readDir", value: { folder: folders.at(-1) ?? 0n } }), "readDir");
  expect(listed.entries.map((e) => e.name)).toEqual(["file.txt"]);
  const access = { access: { read: true }, share: { read: true, write: true, delete: true } };
  resultOf(await client.call({ case: "open", value: { path: [folder, "file.txt"], disposition: Disposition.OPEN, ...access } }), "open");
  const { extents } = resultOf(await client.call({ case: "getExtents", value: { id: fileId } }), "getExtents");
  expect(extents.map((e) => e.sha256.toHex())).toEqual([(await chunkOf(TEXT)).hash]);
  const refused: Call[] = [
    { case: "getExtents", value: { id: fileId, fromId: fileId, fromGeneration: 1n } },
    { case: "listGenerations", value: { id: deletedId } },
    { case: "listDeleted", value: {} },
    { case: "open", value: { path: [folder, "new.txt"], disposition: Disposition.CREATE } },
  ];
  for (const call of refused) {
    expect((await client.call(call)).result).toMatchObject({ case: "error", value: { code: Code.ACCESS_DENIED } });
  }
}

const newDevice = (): string => crypto.randomUUID().replaceAll("-", "");

describe("a Viewer's mount", () => {
  it("reads the current files, and downloads chunks but uploads none, with a Chunk pass or without", async () => {
    const device = newDevice();
    const { access_token } = await signInCli(provider, device, { email: BOB }, environment());
    const { client, role, pass } = await mount(access_token, device);
    expect(role).toBe(Role.VIEWER);
    await expectReadsOnly(client);
    client.close();

    expect(pass).not.toBe("");
    const now = await chunkOf(TEXT);
    // A pass alone shows that it's the pass that's taken.
    const credentials: Record<string, string>[] = [{ Authorization: `Bearer ${access_token}` }, { [CHUNK_PASS_HEADER]: pass }];
    for (const headers of credentials) {
      const read = await native(`chunks/${now.hash}`, { headers });
      expect([read.status, await read.text()]).toEqual([200, TEXT]);
      const chunk = await chunkOf(crypto.randomUUID());
      expect((await native(`chunks/${chunk.hash}`, upload(chunk, headers))).status).toBe(403);
      // Nor one that's there already, which isn't a Viewer's to know.
      expect((await native(`chunks/${now.hash}`, upload(now, headers))).status).toBe(403);
      expect((await native(`chunks/${chunk.hash}`, { headers: await devAuth() })).status).toBe(404);
    }
  });

  it("uploads with a Chunk pass again once they're an Editor, and not from when they're made a Viewer", async () => {
    const device = newDevice();
    const { access_token } = await signInCli(provider, device, { email: "alice@example.com" }, environment());
    const { client, pass } = await mount(access_token, device);
    client.close();
    const chunk = await chunkOf(crypto.randomUUID());
    const put = (volumes: unknown): Promise<Response> =>
      send(
        new Request(`${ORIGIN}/v1/volumes/dev/chunks/${chunk.hash}`, upload(chunk, { [CHUNK_PASS_HEADER]: pass })),
        oauthEnv({ FLAREFS_VOLUMES: volumes }),
      );
    expect((await put([{ id: "dev", label: "FlareFS dev", viewers: ["*"] }])).status).toBe(403);
    expect((await put(VOLUMES)).status).toBe(201);
  });
});

describe("a Viewer in the web app", () => {
  it("is let in, reads and downloads the current files, and uploads nothing", async () => {
    const { browser } = await signInWeb(provider, { email: BOB }, "/", environment());
    expect(await (await browser.fetch(`${WEB_ORIGIN}/api/volumes`)).json()).toMatchObject({ volumes: [{ id: "dev" }] });
    const client = await connect({ Origin: WEB_ORIGIN }, (request) => browser.fetch(`${WEB_ORIGIN}/v1/volumes/dev/session`, { headers: request.headers }));
    expect(resultOf(await client.call(hello("a browser")), "hello").role).toBe(Role.VIEWER);
    await expectReadsOnly(client);
    client.close();

    const download = await browser.fetch(`${WEB_ORIGIN}/v1/volumes/dev/files/${String(fileId)}`);
    expect([download.status, await download.text()]).toEqual([200, TEXT]);
    expect((await browser.fetch(`${WEB_ORIGIN}/v1/volumes/dev/files/${String(deletedId)}`)).status).toBe(404);

    const chunk = await chunkOf(crypto.randomUUID());
    expect((await browser.fetch(`${WEB_ORIGIN}/v1/volumes/dev/chunks/${chunk.hash}`, upload(chunk, { Origin: WEB_ORIGIN }))).status).toBe(403);
    expect((await native(`chunks/${chunk.hash}`, { headers: await devAuth() })).status).toBe(404);
  });
});

describe("a Viewer's agent", () => {
  /** The arguments for each tool, and whether a Viewer may use it. A tool that isn't here fails the first test. */
  const tools: Readonly<Record<string, { readonly may: boolean; readonly args: () => Record<string, unknown> }>> = {
    list_volumes: { may: true, args: () => ({}) },
    list_folder: { may: true, args: () => ({ volume: "dev", path: `/${folder}` }) },
    get_info: { may: true, args: () => ({ volume: "dev", path: `/${folder}/file.txt` }) },
    read_file: { may: true, args: () => ({ volume: "dev", path: `/${folder}/file.txt` }) },
    list_history: { may: false, args: () => ({ volume: "dev", path: `/${folder}/file.txt` }) },
    read_generation: { may: false, args: () => ({ volume: "dev", path: `/${folder}/file.txt`, generation: 1 }) },
    list_deleted: { may: false, args: () => ({ volume: "dev", path: `/${folder}` }) },
    diff_generations: { may: false, args: () => ({ volume: "dev", path: `/${folder}/file.txt` }) },
  };

  async function call(token: string, name: string, worker: Env): Promise<CallToolResult> {
    const client = new Client({ name: "flarefs-test", version: "1" });
    await client.connect(
      new StreamableHTTPClientTransport(new URL(`${ORIGIN}/mcp`), {
        fetch: (url, init) => send(new Request(url, init), worker),
        requestInit: { headers: { Authorization: `Bearer ${token}` } },
      }),
    );
    try {
      return await client.callTool({ name, arguments: tools[name]?.args() ?? {} });
    } finally {
      await client.close();
    }
  }

  const textOf = (result: CallToolResult): string => result.content.map((c) => (c.type === "text" ? c.text : "")).join("\n");

  it("has every tool in a group", () => {
    expect(Object.keys(tools).sort()).toEqual(TOOLS.map((t) => t.name).sort());
  });

  it.each(Object.entries(tools))("%s: may a Viewer use it? $may", async (name, { may }) => {
    const bob = (await signInMcp(provider, { email: BOB })).access_token;
    const result = await call(bob, name, environment());
    expect(result.isError ?? false).toBe(!may);
    if (may) {
      expect(textOf(result)).not.toContain(OLD_TEXT);
      return;
    }
    expect(textOf(result)).toContain("You're a Viewer of this Volume");
    // Told so too by a Worker that still has them as an Editor, when the Volume's object refuses the call.
    const older = await call(bob, name, oauthEnv({ FLAREFS_VOLUMES: [{ id: "dev", label: "FlareFS dev", users: ["*"] }] }));
    expect(older.isError).toBe(true);
    expect(textOf(older)).toContain("You're a Viewer of this Volume");
    // And an Editor may.
    const alice = (await signInMcp(provider)).access_token;
    expect((await call(alice, name, environment())).isError ?? false).toBe(false);
  });

  it("is refused an Editor's tools before a Session is opened", async () => {
    const open = vi.fn(() => Promise.reject(new Error("opened a Session")));
    const context: ToolContext = {
      volumes: [{ id: "dev", label: "FlareFS dev", role: "viewer" }],
      open,
      read: () => Promise.reject(new Error("read a chunk")),
      converter: null,
    };
    for (const tool of TOOLS.filter((t) => tools[t.name]?.may === false)) {
      expect((await tool.run(context, tools[tool.name]?.args() ?? {})).isError, tool.name).toBe(true);
    }
    expect(open).not.toHaveBeenCalled();
  });

  it("reads the current content", async () => {
    const bob = (await signInMcp(provider, { email: BOB })).access_token;
    expect(textOf(await call(bob, "read_file", environment()))).toContain(TEXT);
  });
});

describe("a Service account listed as a Viewer", () => {
  it("mounts and reads with the client scope, and uploads nothing", async () => {
    const { key, device } = await issueKey("view-mount", ["client"]);
    const { client, role } = await mount(key, device);
    expect(role).toBe(Role.VIEWER);
    await expectReadsOnly(client);
    client.close();
    const headers = { Authorization: `Bearer ${key}` };
    expect(await (await native(`chunks/${(await chunkOf(TEXT)).hash}`, { headers })).text()).toBe(TEXT);
    const chunk = await chunkOf(crypto.randomUUID());
    expect((await native(`chunks/${chunk.hash}`, upload(chunk, headers))).status).toBe(403);
    // Its key still doesn't reach what a Backup reads.
    expect((await native("backup/export", { headers })).status).toBe(401);
  });

  it("takes a Backup with the backup scope, history included", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { key } = await issueKey("view-backup", ["backup"]);
    const headers = { Authorization: `Bearer ${key}` };
    const names = new Set<string>();
    for (let query = ""; ; ) {
      const response = await native(`backup/export${query}`, { headers });
      expect(response.status).toBe(200);
      const page = fromBinary(ExportPageSchema, new Uint8Array(await response.arrayBuffer()));
      for (const record of page.records.filter((r) => r.chunks.length > 0)) {
        for (let at = 0; at < record.chunks.length; at += 32) {
          names.add(record.chunks.subarray(at, at + 32).toHex());
        }
      }
      if (page.progress.case === "finished") {
        break;
      }
      query = `?cursor=${encodeURIComponent(page.progress.value ?? "")}`;
    }
    // The current content, the earlier Generation's and the deleted file's.
    for (const text of [TEXT, OLD_TEXT, "what was deleted"]) {
      const name = (await sealedKeyOf((await chunkOf(text)).hash)).split("/").at(-1) ?? "";
      expect(names).toContain(name);
      expect((await native(`backup/chunks/${name}`, { headers })).status).toBe(200);
    }
  });
});
