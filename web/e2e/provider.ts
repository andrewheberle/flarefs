// A stand-in for the identity provider (ADR 0034), for the end-to-end tests
// only. It answers OIDC discovery, publishes its key, and signs whoever the
// tests chose in at once: /authorize sends the browser back with a code, by way
// of another origin, as a provider that signs people in elsewhere does, and /token exchanges it for an ID token for that email, and renews
// refresh tokens. The tests choose who signs in next with /as?email=<email>.
// It also stands in for an app that signs in, whose /app sends the browser on to
// another origin.
//
// Node runs it as TypeScript, stripping the types.
import { createHash, randomUUID } from "node:crypto";
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";

const PORT = 8790;
const ISSUER = `http://127.0.0.1:${String(PORT)}`;
/** Another origin, which this server answers too. */
const ELSEWHERE = `http://localhost:${String(PORT)}`;
/** The Worker's client at the provider, as playwright.config.ts gives it. */
const CLIENT_ID = "flarefs-e2e";
const CLIENT_SECRET = "e2e-provider-secret";
const KID = "e2e";
/** Where the Worker, on each of playwright.config.ts's two ports, takes a sign-in's answer. */
const CALLBACKS = ["http://127.0.0.1:8788/oauth/callback", "http://127.0.0.1:8789/oauth/callback"];

const { publicKey, privateKey } = await crypto.subtle.generateKey(
  { name: "RSASSA-PKCS1-v1_5", modulusLength: 2048, publicExponent: new Uint8Array([1, 0, 1]), hash: "SHA-256" },
  true,
  ["sign", "verify"],
);
const jwk = { ...(await crypto.subtle.exportKey("jwk", publicKey)), kid: KID, alg: "RS256", use: "sig" };

/** Who /authorize signs in next. */
let user = "alice@example.com";

/** Codes issued, with what the token request must match. */
const codes = new Map<string, { email: string; nonce: string; challenge: string; redirect: string }>();

/** Refresh tokens issued, for their users. */
const refreshTokens = new Map<string, string>();

function base64url(value: string | Uint8Array): string {
  return Buffer.from(typeof value === "string" ? new TextEncoder().encode(value) : value).toString("base64url");
}

async function idToken(email: string, nonce: string): Promise<string> {
  const now = Math.floor(Date.now() / 1000);
  const header = base64url(JSON.stringify({ alg: "RS256", kid: KID, typ: "JWT" }));
  const payload = base64url(
    JSON.stringify({ iss: ISSUER, aud: CLIENT_ID, sub: `sub-${email}`, email, email_verified: true, nonce, iat: now, exp: now + 300 }),
  );
  const signature = await crypto.subtle.sign("RSASSA-PKCS1-v1_5", privateKey, new TextEncoder().encode(`${header}.${payload}`));
  return `${header}.${payload}.${base64url(new Uint8Array(signature))}`;
}

function json(response: ServerResponse, status: number, body: unknown): void {
  response.writeHead(status, { "Content-Type": "application/json" });
  response.end(JSON.stringify(body));
}

async function form(request: IncomingMessage): Promise<URLSearchParams> {
  let body = "";
  for await (const part of request) {
    body += String(part);
  }
  return new URLSearchParams(body);
}

async function token(request: IncomingMessage, response: ServerResponse): Promise<void> {
  const params = await form(request);
  if (params.get("client_id") !== CLIENT_ID || params.get("client_secret") !== CLIENT_SECRET) {
    json(response, 401, { error: "invalid_client" });
    return;
  }
  const refresh = randomUUID();
  if (params.get("grant_type") === "refresh_token") {
    const email = refreshTokens.get(params.get("refresh_token") ?? "");
    if (email === undefined) {
      json(response, 400, { error: "invalid_grant" });
      return;
    }
    refreshTokens.delete(params.get("refresh_token") ?? "");
    refreshTokens.set(refresh, email);
    json(response, 200, { access_token: randomUUID(), token_type: "Bearer", expires_in: 3600, refresh_token: refresh });
    return;
  }
  const code = codes.get(params.get("code") ?? "");
  codes.delete(params.get("code") ?? "");
  const challenge = createHash("sha256")
    .update(params.get("code_verifier") ?? "")
    .digest("base64url");
  if (code === undefined) {
    json(response, 400, { error: "invalid_grant" });
    return;
  }
  if (code.redirect !== params.get("redirect_uri") || code.challenge !== challenge) {
    json(response, 400, { error: "invalid_grant" });
    return;
  }
  refreshTokens.set(refresh, code.email);
  json(response, 200, {
    access_token: randomUUID(),
    token_type: "Bearer",
    expires_in: 3600,
    refresh_token: refresh,
    id_token: await idToken(code.email, code.nonce),
  });
}

createServer((request, response) => {
  const url = new URL(request.url ?? "/", ISSUER);
  switch (url.pathname) {
    case "/.well-known/openid-configuration":
      json(response, 200, {
        issuer: ISSUER,
        authorization_endpoint: `${ISSUER}/authorize`,
        token_endpoint: `${ISSUER}/token`,
        jwks_uri: `${ISSUER}/jwks`,
        scopes_supported: ["openid", "email", "offline_access"],
        response_types_supported: ["code"],
        subject_types_supported: ["public"],
        id_token_signing_alg_values_supported: ["RS256"],
        token_endpoint_auth_methods_supported: ["client_secret_post"],
        code_challenge_methods_supported: ["S256"],
      });
      return;
    case "/jwks":
      json(response, 200, { keys: [jwk] });
      return;
    case "/as":
      user = url.searchParams.get("email") ?? user;
      json(response, 200, { user });
      return;
    case "/authorize": {
      const params = url.searchParams;
      const redirect = CALLBACKS.find((callback) => callback === params.get("redirect_uri"));
      if (redirect === undefined || params.get("client_id") !== CLIENT_ID || params.get("code_challenge_method") !== "S256" || params.get("nonce") === null) {
        json(response, 400, { error: "invalid_request" });
        return;
      }
      const code = randomUUID();
      codes.set(code, { email: user, nonce: params.get("nonce") ?? "", challenge: params.get("code_challenge") ?? "", redirect });
      response.writeHead(302, { Location: `${ELSEWHERE}/elsewhere?${new URLSearchParams({ code, state: params.get("state") ?? "" }).toString()}` });
      response.end();
      return;
    }
    case "/elsewhere": {
      const signedIn = codes.get(url.searchParams.get("code") ?? "");
      if (signedIn === undefined) {
        json(response, 400, { error: "invalid_request" });
        return;
      }
      response.writeHead(302, { Location: `${signedIn.redirect}${url.search}` });
      response.end();
      return;
    }
    case "/app":
      response.writeHead(302, { Location: `${ELSEWHERE}/app-home${url.search}` });
      response.end();
      return;
    case "/app-home":
      response.writeHead(200, { "Content-Type": "text/html" });
      response.end("<h1>The app's own page</h1>");
      return;
    case "/token":
      if (request.method === "POST") {
        void token(request, response);
        return;
      }
      break;
    default:
      break;
  }
  response.writeHead(404);
  response.end();
}).listen(PORT, "127.0.0.1");
