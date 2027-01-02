import { create, fromBinary, toBinary } from "@bufbuild/protobuf";
import { expect, type Page } from "@playwright/test";
import { ClientMessageSchema, Code, ServerMessageSchema, type ClientMessage } from "../src/gen/flarefs/v1/flarefs_pb";

/**
 * Puts the page's Session through the test, and returns what drops its
 * connection, as a network failure would. Calls `opened` for each Session the
 * page opens.
 */
export async function droppable(page: Page, opened?: () => void): Promise<() => Promise<void>> {
  let drop = (): Promise<void> => Promise.reject(new Error("there's no connection to drop"));
  await page.routeWebSocket(/\/session$/, (ws) => {
    opened?.();
    const server = ws.connectToServer();
    drop = async () => {
      // Anything but 1000, as a connection that fails has.
      await server.close({ code: 3001 });
      await ws.close({ code: 3001 });
    };
  });
  return () => drop();
}

/**
 * Drops the connection of the page's Session once, at its first `call`:
 * before the server hears of it, or once it has answered, before the page
 * does. The page then can't reconnect until the returned function is called.
 * Calls `sent` for each such `call` the page sends, on any connection.
 */
export async function dropAt(
  page: Page,
  call: "createFile" | "commit" | "rename",
  when: "before" | "after",
  sent?: () => void,
): Promise<() => Promise<void>> {
  let dropped = false;
  await page.routeWebSocket(/\/session$/, (ws) => {
    const server = ws.connectToServer();
    let open = true;
    const drop = async (): Promise<void> => {
      dropped = true;
      open = false;
      await stayDown(page);
      // Anything but 1000, as a connection that fails has.
      await server.close({ code: 3001 });
      await ws.close({ code: 3001 });
    };
    ws.onMessage((message) => {
      const wanted = typeof message !== "string" && fromBinary(ClientMessageSchema, message).call.case === call;
      if (wanted) {
        sent?.();
      }
      if (!dropped && when === "before" && wanted) {
        void drop();
      } else if (open) {
        server.send(message);
      }
    });
    server.onMessage((message) => {
      const { kind } = typeof message === "string" ? { kind: { case: undefined } } : fromBinary(ServerMessageSchema, message);
      if (!dropped && when === "after" && kind.case === "reply" && kind.value.result.case === call) {
        void drop();
      } else if (open) {
        ws.send(message);
      }
    });
  });
  return () => page.unroute(/\/api\/volumes$/);
}

/**
 * Puts the page's Session through the test, and returns what drops its
 * connection. On the next one, the page's first Lookup of a path that ends in
 * `name` is refused, or held back until the returned function is called.
 */
export async function troubleReading(
  page: Page,
  name: string,
  trouble: "refused" | "held",
): Promise<{ readonly drop: () => Promise<void>; readonly release: () => Promise<void> }> {
  let connections = 0;
  let drop = (): Promise<void> => Promise.reject(new Error("there's no connection to drop"));
  let late: (() => void) | null = null;
  await page.routeWebSocket(/\/session$/, (ws) => {
    const server = ws.connectToServer();
    const reconnected = ++connections === 2;
    let done = false;
    drop = async () => {
      await server.close({ code: 3001 });
      await ws.close({ code: 3001 });
    };
    ws.onMessage((message) => {
      const { id, call } = typeof message === "string" ? { id: 0n, call: { case: undefined } } : fromBinary(ClientMessageSchema, message);
      if (!reconnected || done || call.case !== "lookup" || call.value.path.at(-1) !== name) {
        server.send(message);
        return;
      }
      done = true;
      if (trouble === "held") {
        late = () => {
          server.send(message);
        };
        return;
      }
      const reply = { id, result: { case: "error" as const, value: { code: Code.ACCESS_DENIED, detail: "refused by the test" } } };
      ws.send(Buffer.from(toBinary(ServerMessageSchema, create(ServerMessageSchema, { kind: { case: "reply", value: reply } }))));
    });
  });
  return {
    drop: () => drop(),
    release: async () => {
      await expect.poll(() => late !== null).toBe(true);
      late?.();
    },
  };
}

/**
 * Puts the page's Session through the test, and decides what becomes of its
 * Lookups of a path that ends in `name`, in turn: refused with a code, or held
 * back until the returned function is called. The rest go through.
 */
export async function troubleListing(page: Page, name: string, fates: readonly (Code | "held")[]): Promise<() => Promise<void>> {
  const left = [...fates];
  let late: (() => void) | null = null;
  await page.routeWebSocket(/\/session$/, (ws) => {
    const server = ws.connectToServer();
    ws.onMessage((message) => {
      const { id, call } = typeof message === "string" ? { id: 0n, call: { case: undefined } } : fromBinary(ClientMessageSchema, message);
      const fate = call.case === "lookup" && call.value.path.at(-1) === name ? left.shift() : undefined;
      if (fate === undefined) {
        server.send(message);
      } else if (fate === "held") {
        late = () => {
          server.send(message);
        };
      } else {
        const reply = { id, result: { case: "error" as const, value: { code: fate, detail: "refused by the test" } } };
        ws.send(Buffer.from(toBinary(ServerMessageSchema, create(ServerMessageSchema, { kind: { case: "reply", value: reply } }))));
      }
    });
  });
  return async () => {
    await expect.poll(() => late !== null).toBe(true);
    late?.();
    late = null;
  };
}

/** Keeps the page from reconnecting, until the returned function is called. */
export async function stayDown(page: Page): Promise<() => Promise<void>> {
  await page.route(/\/api\/volumes$/, (route) => route.abort());
  return () => page.unroute(/\/api\/volumes$/);
}

/** Replies to the page's Session, held back between {@link hold} and {@link release}, as on a slow connection, or lost as it drops. */
export async function slowReplies(page: Page): Promise<{ readonly hold: () => void; readonly release: () => Promise<void>; readonly drop: () => Promise<void> }> {
  let held = false;
  let close = (): Promise<void> => Promise.reject(new Error("there's no connection to drop"));
  const late: (() => void)[] = [];
  await page.routeWebSocket(/\/session$/, (ws) => {
    const server = ws.connectToServer();
    close = async () => {
      await server.close({ code: 3001 });
      await ws.close({ code: 3001 });
    };
    server.onMessage((message) => {
      if (held) {
        late.push(() => {
          ws.send(message);
        });
      } else {
        ws.send(message);
      }
    });
  });
  return {
    hold: () => {
      held = true;
    },
    /** Waits for a reply to have been held back, and lets it through. */
    release: async () => {
      await expect.poll(() => late.length).toBeGreaterThan(0);
      held = false;
      for (const send of late.splice(0)) {
        send();
      }
    },
    /** Waits for a reply to have been held back, and drops the connection without it. */
    drop: async () => {
      await expect.poll(() => late.length).toBeGreaterThan(0);
      held = false;
      late.length = 0;
      await close();
    },
  };
}

/** How long the app waits for an answer: its `ANSWER_LIMIT_MS`. */
const ANSWER_LIMIT_MS = 30_000;

/** Calls that the Volume never answers, as on a network that has gone quiet. */
export interface Unanswered {
  /** How many Sessions the page has opened. */
  readonly connections: () => number;
  /** How many calls have been left without an answer. */
  readonly left: () => number;
  /** Waits until `n` calls in all have been left, then moves the page's clock past the limit. */
  readonly waitOut: (n: number) => Promise<void>;
  /** Lets every call through from now on. */
  readonly answer: () => void;
}

/**
 * Puts the page's Session through the test, and keeps the calls that are
 * `wanted` from the server. The test moves the page's clock, rather than wait.
 */
export async function unanswered(page: Page, wanted: (call: ClientMessage["call"]) => boolean): Promise<Unanswered> {
  let connections = 0;
  let left = 0;
  let quiet = true;
  await page.clock.install();
  await page.routeWebSocket(/\/session$/, (ws) => {
    connections++;
    const server = ws.connectToServer();
    ws.onMessage((message) => {
      if (quiet && typeof message !== "string" && wanted(fromBinary(ClientMessageSchema, message).call)) {
        left++;
      } else {
        server.send(message);
      }
    });
  });
  return {
    connections: () => connections,
    left: () => left,
    waitOut: async (n) => {
      await expect.poll(() => left).toBe(n);
      await page.clock.fastForward(ANSWER_LIMIT_MS);
    },
    answer: () => {
      quiet = false;
    },
  };
}
