import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { create, fromBinary, toBinary } from "@bufbuild/protobuf";
import { beforeAll, describe, expect, it } from "vitest";
import { ClientMessageSchema, ServerMessageSchema, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { TEST_TOKEN } from "./token";
import { WEB_ORIGIN, jwt, send, standInForAccess, web, webEnv, type Access } from "./web";

let access: Access;

beforeAll(async () => {
  access = await standInForAccess();
});

const UPGRADE = { Upgrade: "websocket", Origin: WEB_ORIGIN };

/** Sends a Hello over a web Session's WebSocket, and returns its Reply. */
async function helloOver(ws: WebSocket): Promise<Reply> {
  ws.accept();
  const reply = new Promise<Reply>((resolve) => {
    ws.addEventListener("message", (event) => {
      const data: unknown = event.data;
      // Binary messages arrive here as Blobs.
      if (data instanceof Blob) {
        void data.arrayBuffer().then((bytes) => {
          const message = fromBinary(ServerMessageSchema, new Uint8Array(bytes));
          if (message.kind.case === "reply") {
            resolve(message.kind.value);
          }
        });
      }
    });
  });
  ws.send(
    toBinary(
      ClientMessageSchema,
      create(ClientMessageSchema, { id: 1n, call: { case: "hello", value: { protocolVersion: 1, machine: "Firefox on Linux" } } }),
    ),
  );
  return reply;
}

describe("the web hostname's Access check", () => {
  it("accepts a valid JWT in Access's header, naming the user by its email", async () => {
    const response = await web("/api/volumes", await jwt(access.key, { email: "Alice@Example.com" }));
    expect(response.status).toBe(200);
    expect(response.headers.get("Cache-Control")).toBe("no-store");
    expect(await response.json()).toMatchObject({ email: "alice@example.com" });
  });

  it("accepts a valid JWT in Access's cookie", async () => {
    const token = await jwt(access.key);
    const response = await web("/api/volumes", null, { headers: { Cookie: `theme=dark; CF_Authorization=${token}` } });
    expect(response.status).toBe(200);
  });

  it("fetches the team's keys once, and keeps them", async () => {
    await web("/api/volumes", await jwt(access.key));
    const before = access.fetches();
    await web("/api/volumes", await jwt(access.key));
    await web("/api/volumes", await jwt(access.key));
    expect(access.fetches() - before).toBe(0);
  });

  it.each([
    { name: "no JWT", claims: null },
    { name: "the wrong audience", claims: { audience: "another-app" } },
    { name: "the wrong issuer", claims: { issuer: "https://other.cloudflareaccess.com" } },
    { name: "an expired JWT", claims: { expires: Math.floor(Date.now() / 1000) - 60 } },
    { name: "no email, as a service token's", claims: { email: null } },
  ])("refuses $name", async ({ claims }) => {
    const token = claims === null ? null : await jwt(access.key, claims);
    const response = await web("/api/volumes", token);
    expect(response.status).toBe(403);
  });

  it("refuses a JWT signed by a key Access didn't publish", async () => {
    const response = await web("/api/volumes", await jwt(access.forged));
    expect(response.status).toBe(403);
  });

  it("refuses a JWT that isn't one", async () => {
    const response = await web("/api/volumes", "not.a.jwt");
    expect(response.status).toBe(403);
  });

  it("checks the JWT before serving the app", async () => {
    const assets = webEnv({ ASSETS: { fetch: () => new Response("the app") } });
    const refused = await web("/", null, {}, assets);
    const served = await web("/v/dev/Docs", await jwt(access.key), {}, assets);
    expect(refused.status).toBe(403);
    expect(await served.text()).toBe("the app");
  });

  it("serves the app with headers that keep it to its own origin", async () => {
    const assets = webEnv({ ASSETS: { fetch: () => new Response("the app", { headers: { "Content-Type": "text/html" } }) } });
    const response = await web("/", await jwt(access.key), {}, assets);
    expect(Object.fromEntries(response.headers)).toMatchObject({
      "content-type": "text/html",
      "content-security-policy":
        "default-src 'self'; connect-src 'self' wss://web.flarefs.test; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'",
      "x-content-type-options": "nosniff",
      "referrer-policy": "no-referrer",
    });
  });
});

describe("per-Volume web lists", () => {
  it.each([
    { email: "alice@example.com", want: ["dev", "listed"] },
    { email: "bob@example.com", want: ["dev"] },
  ])("lists the Volumes $email may use", async ({ email, want }) => {
    const response = await web("/api/volumes", await jwt(access.key, { email }));
    const body: unknown = await response.json();
    expect(body).toEqual({
      email,
      volumes: want.map((id) => ({ id, label: id === "dev" ? "FlareFS dev" : "Listed" })),
    });
  });

  it.each([
    { name: "a Volume off the web", email: "alice@example.com", volume: "native" },
    { name: "a Volume whose list leaves the user out", email: "bob@example.com", volume: "listed" },
    { name: "a Volume that doesn't exist", email: "alice@example.com", volume: "nope" },
  ])("answers 404 for $name", async ({ email, volume }) => {
    const token = await jwt(access.key, { email });
    const session = await web(`/v1/volumes/${volume}/session`, token, { headers: UPGRADE });
    const file = await web(`/v1/volumes/${volume}/files/1`, token);
    expect([session.status, file.status]).toEqual([404, 404]);
    expect(session.webSocket).toBeNull();
  });

  it("opens a Session on a listed Volume, with the email as its principal", async () => {
    const response = await web("/v1/volumes/listed/session", await jwt(access.key), { headers: UPGRADE });
    expect(response.status).toBe(101);
    const ws = response.webSocket;
    if (ws === null) {
      throw new Error("no WebSocket");
    }
    const reply = await helloOver(ws);
    if (reply.result.case !== "hello") {
      throw new Error(`expected a HelloResult, got ${JSON.stringify(reply.result)}`);
    }
    const session = reply.result.value.session;
    const principal = await runInDurableObject(env.VOLUMES.get(env.VOLUMES.idFromName("listed")), (_, state) =>
      state.storage.sql.exec<{ principal: string }>("SELECT principal FROM sessions WHERE session = ?", session).one(),
    );
    ws.close();
    expect(principal.principal).toBe("alice@example.com");
  });
});

describe("the web hostname's Origin check", () => {
  const cases: { name: string; init: RequestInit; status: number }[] = [
    { name: "a WebSocket upgrade without an Origin", init: { headers: { Upgrade: "websocket" } }, status: 403 },
    {
      name: "a WebSocket upgrade from another site",
      init: { headers: { Upgrade: "websocket", Origin: "https://evil.example" } },
      status: 403,
    },
    { name: "a WebSocket upgrade from the app", init: { headers: UPGRADE }, status: 101 },
    { name: "a POST without an Origin", init: { method: "POST" }, status: 403 },
    { name: "a POST from another site", init: { method: "POST", headers: { Origin: "https://evil.example" } }, status: 403 },
    { name: "a POST from the app", init: { method: "POST", headers: { Origin: WEB_ORIGIN } }, status: 404 },
    { name: "a GET without an Origin", init: {}, status: 404 },
  ];

  it.each(cases)("answers $status to $name", async ({ init, status }) => {
    const upgrade = new Headers(init.headers).has("Upgrade");
    const response = await web(upgrade ? "/v1/volumes/dev/session" : "/v1/volumes/dev/nothing", await jwt(access.key), init);
    expect(response.status).toBe(status);
    response.webSocket?.accept();
    response.webSocket?.close();
  });
});

describe("hostnames", () => {
  it("keeps the web routes off without FLAREFS_WEB", async () => {
    const response = await web("/api/volumes", await jwt(access.key), {}, webEnv({ FLAREFS_WEB: undefined }));
    expect(response.status).toBe(401);
  });

  it("refuses a bad FLAREFS_WEB", async () => {
    const response = await web("/api/volumes", await jwt(access.key), {}, webEnv({ FLAREFS_WEB: { hostname: "x" } }));
    expect(response.status).toBe(500);
  });

  it("serves neither the app nor downloads to native clients", async () => {
    const auth = { Authorization: `Bearer ${TEST_TOKEN}` };
    const assets = webEnv({ ASSETS: { fetch: () => new Response("the app") } });
    const app = await send(new Request("https://flarefs.test/", { headers: auth }), assets);
    const file = await send(new Request("https://flarefs.test/v1/volumes/dev/files/1", { headers: auth }), assets);
    expect([app.status, file.status]).toEqual([404, 404]);
  });

  it("takes no bearer token on the web hostname", async () => {
    const response = await web("/api/volumes", null, { headers: { Authorization: `Bearer ${TEST_TOKEN}` } });
    expect(response.status).toBe(403);
  });

  it("takes no Access JWT on the native hostname", async () => {
    const token = await jwt(access.key);
    const response = await send(new Request("https://flarefs.test/v1/volumes/dev/files/1", { headers: { "Cf-Access-Jwt-Assertion": token } }));
    expect(response.status).toBe(401);
  });

  it("answers 404 for an unknown API path on the web hostname", async () => {
    const response = await web("/api/nothing", await jwt(access.key));
    expect(response.status).toBe(404);
  });

  it("refuses uploads on the web hostname until they're built", async () => {
    const response = await web(`/v1/volumes/dev/chunks/${"0".repeat(64)}`, await jwt(access.key), {
      method: "PUT",
      headers: { Origin: WEB_ORIGIN },
      body: "x",
    });
    expect(response.status).toBe(404);
  });
});
