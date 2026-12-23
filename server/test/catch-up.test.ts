import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ChangeKind, Disposition, Want, type Change, type HelloResult, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { setSessionHeaders } from "../src/mcp/session";
import { CATCH_UP_SLICE, EXPIRED_CLOSE, MAX_HELLO_CATCH_UP, type VolumeObject } from "../src/volume/object";
import { TEST_PRINCIPAL, connect, type Call, type TestClient } from "./client";

/** A Hello catches its client up from the changes log (ADR 0048). */

type Stub = DurableObjectStub<VolumeObject>;

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

/** A Volume of the test's own, so no other test's changes are in its log. */
function volume(): Stub {
  return env.VOLUMES.get(env.VOLUMES.idFromName(`catch-up-${crypto.randomUUID()}`));
}

/** What a reconnecting client's Hello carries. */
interface From {
  readonly sinceSeq?: bigint;
  readonly incarnation?: Uint8Array;
  readonly renewsSignIn?: boolean;
  readonly resume?: { readonly session: string; readonly secret: Uint8Array; readonly handles: bigint[] };
}

/** Opens a WebSocket, whose sign-in expires at `expires`, in milliseconds since the epoch, if given. */
function open(stub: Stub, expires?: number): Promise<TestClient> {
  return connect({}, (request) => {
    const headers = new Headers(request.headers);
    setSessionHeaders(headers, { name: TEST_PRINCIPAL, ...(expires === undefined ? {} : { expires }) }, { label: "Catch-up" }, false);
    return stub.fetch(new Request(request, { headers }));
  });
}

/** A Session, its HelloResult, and what it had been sent by then. */
interface Started {
  readonly client: TestClient;
  readonly result: HelloResult;
  readonly caught: readonly Change[];
}

async function greet(client: TestClient, from: From = {}): Promise<Started> {
  const reply = await client.call({ case: "hello", value: { protocolVersion: 1, machine: "laptop", ...from } });
  if (reply.result.case !== "hello") {
    throw new Error(`expected a HelloResult, got ${JSON.stringify(reply.result.value)}`);
  }
  return { client, result: reply.result.value, caught: [...client.pushed] };
}

async function start(stub: Stub, from: From = {}): Promise<Started> {
  return greet(await open(stub), from);
}

/** Where a client that was last told `result` catches up from. */
function since({ seq, incarnation }: HelloResult): From {
  return { sinceSeq: seq ?? -1n, incarnation };
}

function creating(path: string[], want = Want.UNSPECIFIED): Call {
  return { case: "open", value: { path, disposition: Disposition.CREATE, want } };
}

function idOf(reply: Reply): bigint {
  if (reply.result.case !== "open") {
    throw new Error(`expected an OpenResult, got ${JSON.stringify(reply.result.value)}`);
  }
  return reply.result.value.entry?.id ?? 0n;
}

/** Logs `count` more changes, to the times of file `id`. */
function logged(stub: Stub, id: bigint, count: number): Promise<void> {
  return runInDurableObject(stub, (_, { storage: { sql } }) => {
    sql.exec(
      `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
       INSERT INTO changes (ino, parent, kind, at_ns) SELECT ?, 1, ?, 1 FROM n`,
      count,
      Number(id),
      ChangeKind.INFO,
    );
  });
}

/** What the object did, in order: each slice of changes it read, by its length, and each `other` call. */
async function watched(stub: Stub): Promise<(number | "other")[]> {
  const did: (number | "other")[] = [];
  await runInDurableObject(stub, (_, { storage: { sql } }) => {
    const exec = sql.exec.bind(sql);
    vi.spyOn(sql, "exec").mockImplementation((query: string, ...bindings: unknown[]) => {
      if (query.includes("FROM changes WHERE seq > ? AND seq <= ?")) {
        did.push(Number(bindings[1]) - Number(bindings[0]));
      }
      return exec(query, ...bindings);
    });
  });
  return did;
}

describe("a Hello with since_seq", () => {
  it("is sent the changes made since, its own among them, before its answer", async () => {
    const stub = volume();
    const a = await start(stub);
    const b = await start(stub);
    expect(a.result.seq).toBe(0n);
    const own = idOf(await a.client.call(creating(["own.txt"])));
    a.client.drop();
    const folder = idOf(await b.client.call(creating(["Docs"], Want.FOLDER)));
    const file = idOf(await b.client.call(creating(["Docs", "f.txt"])));

    const again = await start(stub, since(a.result));
    expect(again.result.cachesStale).toBe(false);
    expect(again.caught.map(({ id, kind }) => ({ id, kind }))).toEqual([
      { id: own, kind: ChangeKind.CREATED },
      { id: folder, kind: ChangeKind.CREATED },
      { id: file, kind: ChangeKind.CREATED },
    ]);
    expect(again.caught[2]).toMatchObject({ entry: { id: file, parent: folder, name: "f.txt" }, folder: { id: folder, name: "Docs" } });
    expect(again.result.seq).toBe(again.caught.at(-1)?.seq);
    again.client.close();
    b.client.close();
  });

  it("is sent nothing when nothing has changed, even once trimming has emptied the log", async () => {
    const stub = volume();
    const a = await start(stub);
    await a.client.call(creating(["f.txt"]));
    const from = since((await start(stub)).result);
    await runInDurableObject(stub, (_, { storage }) => storage.sql.exec("DELETE FROM changes").toArray());
    const again = await start(stub, from);
    expect(again.result).toMatchObject({ cachesStale: false, seq: from.sinceSeq });
    expect(again.caught).toEqual([]);
  });

  it("is sent nothing without since_seq, and told where the log is", async () => {
    const stub = volume();
    const a = await start(stub);
    await a.client.call(creating(["f.txt"]));
    const b = await start(stub);
    expect(b.result).toMatchObject({ cachesStale: false, seq: 1n });
    expect(b.caught).toEqual([]);
  });

  it("is sent what resuming its Session removed", async () => {
    const stub = volume();
    const a = await start(stub);
    const opened = await a.client.call({
      case: "open",
      value: { path: ["f.txt"], disposition: Disposition.CREATE, access: { read: true, delete: true }, share: { read: true, delete: true } },
    });
    if (opened.result.case !== "open") {
      throw new Error("the open was refused");
    }
    const { handle } = opened.result.value;
    const id = idOf(opened);
    await a.client.call({ case: "setDelete", value: { id, handle, deletePending: true } });
    a.client.drop();
    const again = await start(stub, { ...since(a.result), resume: { session: a.result.session, secret: a.result.resumeSecret, handles: [] } });
    expect(again.result).toMatchObject({ resumed: true, cachesStale: false });
    expect(again.caught.at(-1)).toMatchObject({ id, kind: ChangeKind.UNLINKED, seq: again.result.seq });
  });

  it("is sent up to the most changes in slices, letting other calls in between", async () => {
    const stub = volume();
    const a = await start(stub);
    const id = idOf(await a.client.call(creating(["f.txt"])));
    await logged(stub, id, MAX_HELLO_CATCH_UP - 1);
    const did = await watched(stub);

    const client = await open(stub);
    const starting = greet(client, since(a.result));
    // Another Session's calls, one after another, for as long as it takes.
    const until = new AbortController();
    const others = (async (): Promise<void> => {
      while (!until.signal.aborted) {
        await a.client.call({ case: "lookup", value: { path: [] } });
        did.push("other");
      }
    })();
    const { result, caught } = await starting;
    until.abort();
    await others;
    expect(result).toMatchObject({ cachesStale: false, seq: BigInt(MAX_HELLO_CATCH_UP) });
    expect(caught.map((c) => c.seq)).toEqual(Array.from({ length: MAX_HELLO_CATCH_UP }, (_, i) => BigInt(i + 1)));
    const slices = did.filter((d) => d !== "other");
    expect(slices).toEqual(Array.from({ length: MAX_HELLO_CATCH_UP / CATCH_UP_SLICE }, () => CATCH_UP_SLICE));
    expect(did.slice(did.indexOf(CATCH_UP_SLICE), did.lastIndexOf(CATCH_UP_SLICE))).toContain("other");
  });

  /** Has the object wait between slices until each of the returned functions is called, which it adds as it waits. */
  async function stepped(stub: Stub): Promise<(() => void)[]> {
    const waiting: (() => void)[] = [];
    await runInDurableObject(stub, (instance: VolumeObject) => {
      instance.letOthersIn = () => new Promise<void>((resolve) => waiting.push(resolve));
    });
    return waiting;
  }

  /** Waits for the object to pause between slices, runs `during`, then has it go on. */
  async function atPause(stub: Stub, waiting: (() => void)[], during: () => Promise<unknown>): Promise<void> {
    await vi.waitFor(() => {
      expect(waiting).toHaveLength(1);
    });
    await during();
    await runInDurableObject(stub, () => {
      waiting.shift()?.();
    });
  }

  it("handles at most a slice of changes before it lets other calls in", async () => {
    const stub = volume();
    const a = await start(stub);
    const id = idOf(await a.client.call(creating(["f.txt"])));
    await logged(stub, id, 5 * CATCH_UP_SLICE);
    const did = await watched(stub);
    const waiting = await stepped(stub);
    const starting = start(stub, since(a.result));
    for (let slices = 1; slices <= 5; slices++) {
      await atPause(stub, waiting, async () => {
        expect(did).toEqual(Array.from({ length: slices }, () => CATCH_UP_SLICE));
        expect((await a.client.call({ case: "lookup", value: { path: [] } })).result.case).toBe("lookup");
      });
    }
    expect((await starting).caught).toHaveLength(5 * CATCH_UP_SLICE + 1);
    expect(did).toEqual([...Array.from({ length: 5 }, () => CATCH_UP_SLICE), 1]);
  });

  it("is sent a change made between slices, once", async () => {
    const stub = volume();
    const a = await start(stub);
    const id = idOf(await a.client.call(creating(["f.txt"])));
    await logged(stub, id, 2 * CATCH_UP_SLICE);
    const waiting = await stepped(stub);
    const starting = start(stub, since(a.result));
    let meanwhile = 0n;
    await atPause(stub, waiting, async () => {
      meanwhile = idOf(await a.client.call(creating(["meanwhile.txt"])));
    });
    await atPause(stub, waiting, () => Promise.resolve());
    const { client, result, caught } = await starting;
    const later = idOf(await a.client.call(creating(["later.txt"])));
    await vi.waitFor(() => {
      expect(client.pushed.at(-1)?.id).toBe(later);
    });
    expect(client.pushed.filter((c) => c.id === meanwhile)).toHaveLength(1);
    expect(client.pushed.map((c) => c.seq)).toEqual(client.pushed.map((_, i) => BigInt(i + 1)));
    expect(result.seq).toBe(caught.at(-1)?.seq);
  });

  it.each([true, false])("is closed, and sent nothing more, if its token expires between slices (renews: %s)", async (renewsSignIn) => {
    vi.useFakeTimers({ toFake: ["Date"], now: Date.now() });
    const stub = volume();
    const a = await start(stub);
    const id = idOf(await a.client.call(creating(["f.txt"])));
    await logged(stub, id, 2 * CATCH_UP_SLICE);
    const waiting = await stepped(stub);
    const expires = Date.now() + 60_000;
    const client = await open(stub, expires);
    const greeted = vi.fn();
    void greet(client, { ...since(a.result), renewsSignIn }).then(greeted, () => undefined);
    await atPause(stub, waiting, async () => {
      vi.setSystemTime(expires);
      await a.client.call(creating(["secret.txt"]));
    });
    expect(await client.closed).toBe(EXPIRED_CLOSE);
    expect(client.pushed).toHaveLength(CATCH_UP_SLICE);
    expect(greeted).not.toHaveBeenCalled();
  });

  it("has stale caches if the log is trimmed past the next slice partway", async () => {
    const stub = volume();
    const a = await start(stub);
    const id = idOf(await a.client.call(creating(["f.txt"])));
    await logged(stub, id, 3 * CATCH_UP_SLICE);
    const waiting = await stepped(stub);
    const starting = start(stub, since(a.result));
    await atPause(stub, waiting, () =>
      runInDurableObject(stub, (_, { storage }) => storage.sql.exec("DELETE FROM changes WHERE seq <= ?", CATCH_UP_SLICE + 1).toArray()),
    );
    const { result, caught } = await starting;
    expect(result).toMatchObject({ cachesStale: true, seq: BigInt(3 * CATCH_UP_SLICE + 1) });
    expect(caught).toHaveLength(CATCH_UP_SLICE);
  });

  it.each<{ why: string; change: (stub: Stub, from: From, id: bigint) => Promise<From> | From }>([
    {
      why: "too many changes were made",
      change: async (stub, from, id) => {
        await logged(stub, id, MAX_HELLO_CATCH_UP);
        return from;
      },
    },
    {
      why: "the log was trimmed past it",
      change: async (stub, from) => {
        await runInDurableObject(stub, (_, { storage }) => storage.sql.exec("DELETE FROM changes").toArray());
        return from;
      },
    },
    { why: "it's ahead of the log", change: (_, from) => ({ ...from, sinceSeq: 2n }) },
    { why: "it's beyond a safe integer", change: (_, from) => ({ ...from, sinceSeq: 2n ** 64n - 1n }) },
    { why: "it's of another Incarnation", change: (_, from) => ({ ...from, incarnation: new Uint8Array(16) }) },
    { why: "it gives no Incarnation", change: (_, { sinceSeq }) => ({ ...(sinceSeq === undefined ? {} : { sinceSeq }) }) },
  ])("has stale caches, and is sent nothing, when $why", async ({ change }) => {
    const stub = volume();
    const a = await start(stub);
    const id = idOf(await a.client.call(creating(["f.txt"])));
    const from = await change(stub, since(a.result), id);
    const { client, result, caught } = await start(stub, from);
    expect(result.cachesStale).toBe(true);
    expect(caught).toEqual([]);
    // The Session has started all the same, from where the log is now.
    const later = idOf(await a.client.call(creating(["later.txt"])));
    await vi.waitFor(() => {
      expect(client.pushed.map((c) => ({ id: c.id, seq: c.seq }))).toEqual([{ id: later, seq: (result.seq ?? 0n) + 1n }]);
    });
  });

  it.each([
    // An office's save: five changes to one file, all in one folder.
    {
      name: "five changes a file, in one folder",
      kinds: [ChangeKind.CREATED, ChangeKind.CONTENT, ChangeKind.RENAMED_FROM, ChangeKind.RENAMED_TO, ChangeKind.INFO],
      folders: false,
      rows: 1.8,
    },
    { name: "another file in another folder for each change", kinds: [ChangeKind.CREATED], folders: true, rows: 9 },
  ])("reads what the README's cost table has for $name", async ({ kinds, folders, rows }) => {
    const stub = volume();
    const a = await start(stub);
    const files = 200;
    await runInDurableObject(stub, (_, { storage: { sql } }) => {
      const add = (type: number, parent: number, name: string) => {
        const { ino } = sql.exec<{ ino: number }>("INSERT INTO inodes (type, btime_ns, mtime_ns, ctime_ns) VALUES (?, 1, 1, 1) RETURNING ino", type).one();
        sql.exec("INSERT INTO dirents (parent, name_key, name, ino) VALUES (?1, ?2, ?2, ?3)", parent, name, ino);
        return ino;
      };
      for (let i = 0; i < files; i++) {
        const parent = folders ? add(2, 1, `d${String(i)}`) : 1;
        const ino = add(1, parent, `f${String(i)}`);
        for (const kind of kinds) {
          sql.exec("INSERT INTO changes (ino, parent, kind, at_ns) VALUES (?, ?, ?, 1)", ino, parent, kind);
        }
      }
    });
    const cursors: SqlStorageCursor<Record<string, SqlStorageValue>>[] = [];
    await runInDurableObject(stub, (_, { storage: { sql } }) => {
      const exec = sql.exec.bind(sql);
      vi.spyOn(sql, "exec").mockImplementation((query: string, ...bindings: unknown[]) => {
        const cursor = exec(query, ...bindings);
        cursors.push(cursor);
        return cursor;
      });
    });
    const { caught } = await start(stub, since(a.result));
    const changes = kinds.length * files;
    expect(caught).toHaveLength(changes);
    // The Hello itself reads a few more.
    const read = cursors.reduce((n, c) => n + c.rowsRead, 0) - rows * changes;
    expect(read).toBeGreaterThanOrEqual(0);
    expect(read).toBeLessThan(50);
  });
});
