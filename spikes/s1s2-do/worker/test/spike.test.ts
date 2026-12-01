import { env, exports } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { describe, expect, it } from "vitest";
import { bigDirInos, displayNameOf, fileNameOf, isDir, nameKey, parentOf, shapeFor } from "../src/generator";
import type { SpikeEnv } from "../src/env";
import type { SpikeObject } from "../src/object";

const AUTH = { Authorization: "Bearer test-token" };
const spikeEnv = env as unknown as SpikeEnv;

async function call(path: string, method = "GET", headers: Record<string, string> = AUTH): Promise<Response> {
	return exports.default.fetch(new Request(`https://spike.test${path}`, { method, headers }));
}

async function callJson<T = Record<string, unknown>>(path: string, method = "GET"): Promise<T> {
	const res = await call(path, method);
	const body = await res.text();
	expect(res.status, body).toBe(200);
	return JSON.parse(body) as T;
}

async function seed(vol: string, total: number, batch: number): Promise<void> {
	let from = 1;
	for (;;) {
		const r = await callJson<{ next: number; done: boolean }>(`/s2/seed?vol=${vol}&total=${total}&from=${from}&count=${batch}`, "POST");
		if (r.done) return;
		from = r.next;
	}
}

function s2(vol: string): DurableObjectStub<SpikeObject> {
	return spikeEnv.SPIKE.get(spikeEnv.SPIKE.idFromName(`s2:${vol}`));
}

describe("auth", () => {
	it("refuses requests without the token", async () => {
		expect((await call("/ping", "GET", {})).status).toBe(401);
		expect((await call("/ping", "GET", { Authorization: "Bearer wrong-token" })).status).toBe(401);
		expect((await call("/s2/stats?vol=x", "GET", {})).status).toBe(401);
	});
});

describe("S1", () => {
	it("answers from the Worker alone", async () => {
		const r = await callJson<{ colo: string; t: number }>("/ping");
		expect(r.colo).toBeTruthy();
		expect(r.t).toBeGreaterThan(0);
	});

	it("answers through a Durable Object, with or without a hint", async () => {
		for (const hint of ["none", "oc", "apac"]) {
			const r = await callJson<{ t: number }>(`/s1/ping?hint=${hint}`);
			expect(r.t).toBeGreaterThan(0);
		}
		expect((await call("/s1/ping?hint=mars")).status).toBe(400);
	});

	it("echoes WebSocket messages through a Durable Object", async () => {
		const res = await exports.default.fetch(
			new Request("https://spike.test/s1/ws?hint=oc", { headers: { ...AUTH, Upgrade: "websocket" } }),
		);
		expect(res.status).toBe(101);
		const ws = res.webSocket!;
		ws.accept();
		const got = new Promise<string>((resolve) => ws.addEventListener("message", (e) => resolve(String(e.data))));
		ws.send("ping 1");
		expect(await got).toBe("ping 1");
		ws.close();
	});
});

describe("generator", () => {
	it("shapes 100k inodes like a file share", () => {
		const shape = shapeFor(100_000);
		expect(shape.dirs).toBe(5000);
		expect(shape.bigDirs).toBe(3);
		expect(shape.bigSize).toBe(4750);
		let maxDepth = 0;
		for (let d = 2; d <= shape.dirs; d++) {
			let depth = 0;
			for (let p = d; p !== 1; p = parentOf(shape, p)) depth++;
			maxDepth = Math.max(maxDepth, depth);
		}
		expect(maxDepth).toBeLessThanOrEqual(8);
		const perDir = new Map<number, number>();
		for (let ino = 2; ino <= shape.total; ino++) perDir.set(parentOf(shape, ino), (perDir.get(parentOf(shape, ino)) ?? 0) + 1);
		for (const big of bigDirInos(shape)) expect(perDir.get(big)).toBeGreaterThan(4700);
		const ordinary = [...perDir.entries()].filter(([d]) => !bigDirInos(shape).includes(d)).map(([, n]) => n);
		const mean = ordinary.reduce((a, b) => a + b, 0) / ordinary.length;
		expect(mean).toBeGreaterThan(15);
		expect(mean).toBeLessThan(25);
	});

	it("makes names of 10-40 characters, some non-ASCII, unique within a folder", () => {
		const shape = shapeFor(20_000);
		const seen = new Set<string>();
		let nonAscii = 0;
		for (let ino = 2; ino <= shape.total; ino++) {
			const name = displayNameOf(shape, ino);
			const base = isDir(shape, ino) ? name : name.replace(/\.[a-z]+$/, "");
			expect(base.length).toBeGreaterThanOrEqual(10);
			expect(base.length).toBeLessThanOrEqual(40);
			if (/[^\x00-\x7f]/.test(name)) nonAscii++;
			const key = `${parentOf(shape, ino)}/${nameKey(name)}`;
			expect(seen.has(key)).toBe(false);
			seen.add(key);
		}
		expect(nonAscii).toBeGreaterThan(shape.total / 20);
	});
});

describe("S2", () => {
	it("seeds a Volume in batches, matching the generator", async () => {
		await seed("seeded", 2000, 300);
		const stats = await callJson<{ rows: Record<string, number>; databaseSize: number }>("/s2/stats?vol=seeded&counts=1");
		expect(stats.rows.inodes).toBe(2000);
		expect(stats.rows.dirents).toBe(1999);
		expect(stats.rows.extents).toBeGreaterThan(1900 - 100);
		expect(stats.databaseSize).toBeGreaterThan(0);
		const shape = shapeFor(2000);
		await runInDurableObject(s2("seeded"), async (_, state) => {
			const ino = shape.dirs + 7;
			const row = state.storage.sql
				.exec<{ ino: number }>("SELECT ino FROM dirents WHERE parent = ? AND name_key = ?", parentOf(shape, ino), nameKey(fileNameOf(ino)))
				.one();
			expect(row.ino).toBe(ino);
		});
		// Repeating a batch is harmless; a different size is refused.
		await callJson(`/s2/seed?vol=seeded&total=2000&from=1&count=300`, "POST");
		expect((await call("/s2/seed?vol=seeded&total=3000&from=1&count=10", "POST")).status).toBe(500);
	});

	it("runs every operation and counts its rows", async () => {
		await seed("ops", 2000, 1000);
		for (const op of ["noop", "lookup", "getattr", "readdir", "readdir_big", "register", "release", "create", "rename", "delete", "commit"]) {
			for (let i = 0; i < 20; i++) {
				const r = await callJson<{ op: string; rowsRead: number; rowsWritten: number; missed?: boolean; entries?: number }>(`/s2/op/${op}?vol=ops`, "POST");
				expect(r.op).toBe(op);
				if (op === "noop") expect(r.rowsRead + r.rowsWritten).toBe(0);
				if (op === "lookup") {
					expect(r.missed).toBe(false);
					expect(r.rowsRead).toBeGreaterThan(0);
				}
				if (op === "readdir" || op === "readdir_big") expect(r.entries).toBeGreaterThan(0);
				if (["create", "rename", "delete", "commit", "register"].includes(op)) expect(r.rowsWritten).toBeGreaterThan(0);
			}
		}
		expect((await call("/s2/op/format?vol=ops", "POST")).status).toBe(404);
		const stats = await callJson<{ ops: Record<string, { count: number }> }>("/s2/stats?vol=ops");
		expect(stats.ops.lookup.count).toBe(20);
		await runInDurableObject(s2("ops"), async (_, state) => {
			// Every folder entry points at an inode; renames and deletes left none dangling.
			const dangling = state.storage.sql
				.exec<{ n: number }>("SELECT count(*) AS n FROM dirents d LEFT JOIN inodes i ON i.ino = d.ino WHERE i.ino IS NULL")
				.one().n;
			expect(dangling).toBe(0);
			// Commits keep extents for the current generation only.
			const stale = state.storage.sql
				.exec<{ n: number }>("SELECT count(*) AS n FROM extents e JOIN inodes i ON i.ino = e.ino WHERE e.generation <> i.generation")
				.one().n;
			expect(stale).toBe(0);
		});
	});

	it("lists a big folder in full", async () => {
		await seed("big", 2000, 2000);
		const shape = shapeFor(2000);
		const r = await callJson<{ entries: number }>("/s2/op/readdir_big?vol=big", "POST");
		let expected = 0;
		for (let ino = 2; ino <= shape.total; ino++) if (bigDirInos(shape).includes(parentOf(shape, ino))) expected++;
		const perBig = expected / shape.bigDirs;
		expect(r.entries).toBeGreaterThanOrEqual(Math.floor(perBig) - 1);
	});

	it("refuses a Handle that conflicts with another Session's Share mode", async () => {
		await seed("handles", 20, 20);
		let refused = 0;
		for (let i = 0; i < 100; i++) {
			const r = await callJson<{ refused?: boolean }>("/s2/op/register?vol=handles", "POST");
			if (r.refused) refused++;
		}
		expect(refused).toBeGreaterThan(0);
		await runInDurableObject(s2("handles"), async (_, state) => {
			// Office-style Handles deny write: no file has Handles from two Sessions.
			const shared = state.storage.sql
				.exec<{ n: number }>("SELECT count(*) AS n FROM (SELECT ino FROM handles GROUP BY ino HAVING count(DISTINCT session) > 1)")
				.one().n;
			expect(shared).toBe(0);
		});
	});

	it("resets", async () => {
		await seed("gone", 100, 100);
		await callJson("/s2/reset?vol=gone", "POST");
		expect((await call("/s2/op/lookup?vol=gone", "POST")).status).toBe(500);
	});
});
