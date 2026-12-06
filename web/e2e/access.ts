// A stand-in for a Cloudflare Access team, for the end-to-end tests only. It
// publishes a key at /cdn-cgi/access/certs, as Access does, which the Worker
// under `wrangler dev` fetches to check JWTs, and signs JWTs for the tests at
// /sign?email=<email>, which they put in Access's cookie.
//
// Node runs it as TypeScript, stripping the types.
import { createServer } from "node:http";

const PORT = 8790;
const ISSUER = `http://127.0.0.1:${String(PORT)}`;
const AUDIENCE = "flarefs-e2e";
const KID = "e2e";

const { publicKey, privateKey } = await crypto.subtle.generateKey(
  { name: "RSASSA-PKCS1-v1_5", modulusLength: 2048, publicExponent: new Uint8Array([1, 0, 1]), hash: "SHA-256" },
  true,
  ["sign", "verify"],
);
const jwk = { ...(await crypto.subtle.exportKey("jwk", publicKey)), kid: KID, alg: "RS256", use: "sig" };

/** Where the tests ask for keys and JWTs. */

function base64url(value: string | Uint8Array): string {
  const bytes = typeof value === "string" ? new TextEncoder().encode(value) : value;
  return Buffer.from(bytes).toString("base64url");
}

async function sign(email: string): Promise<string> {
  const now = Math.floor(Date.now() / 1000);
  const header = base64url(JSON.stringify({ alg: "RS256", kid: KID, typ: "JWT" }));
  const payload = base64url(JSON.stringify({ iss: ISSUER, aud: [AUDIENCE], email, iat: now, exp: now + 3600 }));
  const signature = await crypto.subtle.sign("RSASSA-PKCS1-v1_5", privateKey, new TextEncoder().encode(`${header}.${payload}`));
  return `${header}.${payload}.${base64url(new Uint8Array(signature))}`;
}

createServer((request, response) => {
  const url = new URL(request.url ?? "/", ISSUER);
  if (url.pathname === "/cdn-cgi/access/certs") {
    response.writeHead(200, { "Content-Type": "application/json" });
    response.end(JSON.stringify({ keys: [jwk] }));
    return;
  }
  const email = url.searchParams.get("email");
  if (url.pathname === "/sign" && email !== null) {
    void sign(email).then((jwt) => {
      response.writeHead(200, { "Content-Type": "text/plain" });
      response.end(jwt);
    });
    return;
  }
  response.writeHead(404);
  response.end();
}).listen(PORT, "127.0.0.1");
