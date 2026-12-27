import { fromBinary } from "@bufbuild/protobuf";
import type { Page } from "@playwright/test";
import { ClientMessageSchema, ServerMessageSchema } from "../src/gen/flarefs/v1/flarefs_pb";

/** Puts the page's Session through the test, and returns what drops its connection, as a network failure would. */
export async function droppable(page: Page): Promise<() => Promise<void>> {
  let drop = (): Promise<void> => Promise.reject(new Error("there's no connection to drop"));
  await page.routeWebSocket(/\/session$/, (ws) => {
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
 */
export async function dropAt(page: Page, call: "createFile" | "commit" | "rename", when: "before" | "after"): Promise<() => Promise<void>> {
  let dropped = false;
  await page.routeWebSocket(/\/session$/, (ws) => {
    const server = ws.connectToServer();
    let open = true;
    const drop = async (): Promise<void> => {
      dropped = true;
      open = false;
      await page.route(/\/api\/volumes$/, (route) => route.abort());
      // Anything but 1000, as a connection that fails has.
      await server.close({ code: 3001 });
      await ws.close({ code: 3001 });
    };
    ws.onMessage((message) => {
      if (!dropped && when === "before" && typeof message !== "string" && fromBinary(ClientMessageSchema, message).call.case === call) {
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

/** Keeps the page from reconnecting, until the returned function is called. */
export async function stayDown(page: Page): Promise<() => Promise<void>> {
  await page.route(/\/api\/volumes$/, (route) => route.abort());
  return () => page.unroute(/\/api\/volumes$/);
}
