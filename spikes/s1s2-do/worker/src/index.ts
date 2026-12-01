// The spike Worker for S1 and S2 (#30). Routes, all needing
// `Authorization: Bearer <SPIKE_TOKEN>`:
//
//   GET  /ping                         the Worker alone (S1)
//   GET  /s1/ping?hint=H               Worker plus a Durable Object over RPC (S1)
//   GET  /s1/where?hint=H              where that Durable Object runs
//   GET  /s1/ws?hint=H                 WebSocket echo through that Durable Object
//   POST /s2/seed?vol=V&hint=H&total=N&from=F&count=C
//   POST /s2/op/OP?vol=V&hint=H        one operation (see OPS)
//   GET  /s2/stats?vol=V&hint=H[&counts=1]
//   POST /s2/reset?vol=V&hint=H
//
// H is a location hint (none, oc, apac, ...); it only matters the first time a
// Durable Object is used. S1 objects are named "s1:H", S2 objects "s2:V".

import type { SpikeEnv } from "./env";
import { OPS, type Op, SpikeObject } from "./object";

export { SpikeObject };

const HINTS = ["none", "wnam", "enam", "sam", "weur", "eeur", "apac", "apac-ne", "apac-se", "oc", "afr", "me"] as const;

class HttpError extends Error {
	constructor(
		readonly status: number,
		message: string,
	) {
		super(message);
	}
}

function json(body: unknown, status = 200): Response {
	return new Response(JSON.stringify(body), { status, headers: { "content-type": "application/json" } });
}

function stub(env: SpikeEnv, name: string, hint: string): DurableObjectStub<SpikeObject> {
	if (!(HINTS as readonly string[]).includes(hint)) throw new HttpError(400, `unknown hint ${hint}; use one of ${HINTS.join(", ")}`);
	const id = env.SPIKE.idFromName(name);
	return hint === "none" ? env.SPIKE.get(id) : env.SPIKE.get(id, { locationHint: hint as DurableObjectLocationHint });
}

function intParam(url: URL, key: string, fallback?: number): number {
	const raw = url.searchParams.get(key);
	if (raw === null) {
		if (fallback === undefined) throw new HttpError(400, `${key} is required`);
		return fallback;
	}
	const n = Number(raw);
	if (!Number.isInteger(n) || n < 0) throw new HttpError(400, `${key} must be a non-negative integer`);
	return n;
}

function authorised(request: Request, env: SpikeEnv): boolean {
	const token = env.SPIKE_TOKEN;
	if (!token) return false; // fail closed if the secret was never set
	const got = request.headers.get("Authorization") ?? "";
	const want = `Bearer ${token}`;
	if (got.length !== want.length) return false;
	let diff = 0;
	for (let i = 0; i < want.length; i++) diff |= got.charCodeAt(i) ^ want.charCodeAt(i);
	return diff === 0;
}

async function route(request: Request, env: SpikeEnv): Promise<Response> {
	const url = new URL(request.url);
	const hint = url.searchParams.get("hint") ?? "none";
	const colo = (request.cf?.colo as string | undefined) ?? "local";
	const path = url.pathname;

	if (path === "/ping" && request.method === "GET") return json({ colo, t: Date.now() });

	if (path.startsWith("/s1/")) {
		const s = stub(env, `s1:${hint}`, hint);
		switch (path) {
			case "/s1/ping":
				return json({ colo, ...(await s.ping()) });
			case "/s1/where":
				return json({ colo, hint, durableObject: await s.locate() });
			case "/s1/ws":
				return s.fetch(request);
		}
		throw new HttpError(404, "not found");
	}

	if (path.startsWith("/s2/")) {
		const vol = url.searchParams.get("vol");
		if (!vol) throw new HttpError(400, "vol is required");
		const s = stub(env, `s2:${vol}`, hint);
		if (path === "/s2/seed" && request.method === "POST") {
			const total = intParam(url, "total");
			const from = intParam(url, "from", 1);
			const count = intParam(url, "count", 5000);
			if (from < 1 || count < 1 || count > 50_000) throw new HttpError(400, "from must be ≥ 1 and count 1–50000");
			return json(await s.seed(total, from, count));
		}
		if (path.startsWith("/s2/op/") && request.method === "POST") {
			const op = path.slice("/s2/op/".length) as Op;
			if (!(OPS as readonly string[]).includes(op)) throw new HttpError(404, `unknown operation ${op}; use one of ${OPS.join(", ")}`);
			return json(await s.op(op));
		}
		if (path === "/s2/stats" && request.method === "GET") return json(await s.statistics(url.searchParams.get("counts") === "1"));
		if (path === "/s2/reset" && request.method === "POST") return json(await s.reset());
	}
	throw new HttpError(404, "not found");
}

export default {
	async fetch(request, env): Promise<Response> {
		if (!authorised(request, env)) return json({ error: "unauthorised" }, 401);
		try {
			return await route(request, env);
		} catch (e) {
			if (e instanceof HttpError) return json({ error: e.message }, e.status);
			const err = e as { overloaded?: boolean; retryable?: boolean; message?: string };
			// The S2 load generator counts these to find the overload point.
			if (err.overloaded) return json({ error: err.message, overloaded: true }, 503);
			return json({ error: err.message ?? String(e), retryable: err.retryable ?? false }, 500);
		}
	},
} satisfies ExportedHandler<SpikeEnv>;
