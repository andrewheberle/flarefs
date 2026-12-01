import { DurableObject } from "cloudflare:workers";
import type { SpikeEnv } from "./env";
import {
	type Shape,
	TYPE_DIR,
	TYPE_FILE,
	bigDirInos,
	chunkHash,
	CHUNK,
	displayNameOf,
	extentCount,
	fileNameOf,
	hash32,
	isDir,
	nameKey,
	parentOf,
	shapeFor,
	sizeOf,
} from "./generator";

// The operations S2 runs (#30 decision 5), plus a no-op for the baseline and
// a listing of one of the ~5,000-entry folders, measured separately.
export const OPS = [
	"noop",
	"lookup",
	"getattr",
	"readdir",
	"readdir_big",
	"register",
	"release",
	"create",
	"rename",
	"delete",
	"commit",
] as const;
export type Op = (typeof OPS)[number];

export interface OpResult {
	op: Op;
	rowsRead: number;
	rowsWritten: number;
	entries?: number; // listings: entries returned
	refused?: boolean; // register: a Sharing violation
	missed?: boolean; // lookup: the name wasn't found
}

interface OpStats {
	count: number;
	rowsRead: number;
	rowsWritten: number;
	entries: number;
	refused: number;
	missed: number;
}

interface Created {
	ino: number;
	parent: number;
	name: string;
}

// Base time for generated timestamps: 2025-01-01, in nanoseconds.
const BASE_NS = 1_735_689_600_000_000_000n;

// Office-style Handles: read and write access, sharing read only (§4.4).
const ACCESS_RW = 0b011;
const SHARE_READ = 0b001;
const SESSIONS = 8;

// design review §4.2, the parts S2 exercises.
const SCHEMA = `
CREATE TABLE IF NOT EXISTS inodes (
  ino INTEGER PRIMARY KEY, type INTEGER NOT NULL, mode INTEGER NOT NULL,
  size INTEGER NOT NULL DEFAULT 0, generation INTEGER NOT NULL DEFAULT 0,
  mtime_ns INTEGER NOT NULL, ctime_ns INTEGER NOT NULL, btime_ns INTEGER NOT NULL,
  win_attrs INTEGER NOT NULL DEFAULT 0, author TEXT
);
CREATE TABLE IF NOT EXISTS dirents (
  parent INTEGER NOT NULL, name_key TEXT NOT NULL, name TEXT NOT NULL, ino INTEGER NOT NULL,
  PRIMARY KEY (parent, name_key)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS dirents_by_ino ON dirents (ino);
CREATE TABLE IF NOT EXISTS extents (
  ino INTEGER NOT NULL, generation INTEGER NOT NULL, seq INTEGER NOT NULL,
  off INTEGER NOT NULL, len INTEGER NOT NULL, hash BLOB NOT NULL,
  PRIMARY KEY (ino, generation, seq)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS changes (
  seq INTEGER PRIMARY KEY AUTOINCREMENT, ino INTEGER NOT NULL, parent INTEGER,
  kind INTEGER NOT NULL, at_ns INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS handles (
  session TEXT NOT NULL, handle INTEGER NOT NULL, ino INTEGER NOT NULL,
  access INTEGER NOT NULL, share INTEGER NOT NULL,
  PRIMARY KEY (session, handle)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS handles_by_ino ON handles (ino);
CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
`;

const CHANGE_CREATE = 1;
const CHANGE_RENAME = 2;
const CHANGE_DELETE = 3;
const CHANGE_COMMIT = 4;

/**
 * One Durable Object class for both spikes. S1 objects only ever answer
 * pings, report where they are and echo WebSocket messages; S2 objects hold
 * a generated Volume and run the operation mix. The schema is created on the
 * first S2 call, so S1 objects stay empty.
 */
export class SpikeObject extends DurableObject<SpikeEnv> {
	private readonly started = Date.now();
	private where?: Record<string, string>;
	private schemaReady = false;
	private shape?: Shape;
	private stats = new Map<Op, OpStats>();
	private created: Created[] = [];
	private registered: { session: string; handle: number }[] = [];
	private nextIno = 0;
	private nextHandle = 1;
	private rowsRead = 0;
	private rowsWritten = 0;

	// --- S1 --------------------------------------------------------------------

	ping(): { t: number } {
		return { t: Date.now() };
	}

	/** Where this Durable Object runs, from Cloudflare's trace endpoint. */
	async locate(): Promise<Record<string, string>> {
		if (!this.where) {
			try {
				const text = await (await fetch("https://cloudflare.com/cdn-cgi/trace")).text();
				const fields = Object.fromEntries(text.trim().split("\n").map((l) => l.split("=", 2) as [string, string]));
				this.where = { colo: fields.colo ?? "?", loc: fields.loc ?? "?" };
			} catch (e) {
				return { colo: "?", loc: "?", error: String(e) };
			}
		}
		return this.where;
	}

	/** WebSocket upgrades for S1's ping path; hibernation keeps idle ones cheap. */
	async fetch(request: Request): Promise<Response> {
		if (request.headers.get("Upgrade") !== "websocket") return new Response("expected a WebSocket", { status: 426 });
		const pair = new WebSocketPair();
		this.ctx.acceptWebSocket(pair[1]);
		return new Response(null, { status: 101, webSocket: pair[0] });
	}

	webSocketMessage(ws: WebSocket, message: string | ArrayBuffer): void {
		ws.send(message);
	}

	webSocketClose(ws: WebSocket, code: number, reason: string): void {
		// 1005 ("no status") and 1006 ("abnormal") are reported, never sent.
		const echo = code >= 1000 && code < 5000 && code !== 1005 && code !== 1006 ? code : 1000;
		try {
			ws.close(echo, reason);
		} catch {
			// already closed
		}
	}

	// --- S2: setup -------------------------------------------------------------

	private exec<T extends Record<string, SqlStorageValue>>(query: string, ...bindings: unknown[]): T[] {
		const cursor = this.ctx.storage.sql.exec<T>(query, ...bindings);
		const rows = cursor.toArray();
		this.rowsRead += cursor.rowsRead;
		this.rowsWritten += cursor.rowsWritten;
		return rows;
	}

	private ensureSchema(): void {
		if (this.schemaReady) return;
		this.ctx.storage.sql.exec(SCHEMA);
		const row = this.ctx.storage.sql.exec<{ value: string }>("SELECT value FROM meta WHERE key = 'total'").toArray()[0];
		if (row) this.shape = shapeFor(Number(row.value));
		this.schemaReady = true;
	}

	private requireShape(): Shape {
		this.ensureSchema();
		if (!this.shape) throw new Error("not seeded: call /s2/seed first");
		return this.shape;
	}

	/**
	 * Generates inodes from..from+count−1 of a Volume of `total` inodes, with
	 * their folder entries and extents, in one transaction. Call repeatedly
	 * with the returned `next` until `done`; it's safe to repeat a batch.
	 */
	seed(total: number, from: number, count: number): { from: number; to: number; next: number; done: boolean; rowsWritten: number } {
		this.ensureSchema();
		if (this.shape && this.shape.total !== total) throw new Error(`already seeded with ${this.shape.total} inodes: reset first`);
		const shape = shapeFor(total);
		const to = Math.min(total, from + count - 1);
		const before = this.rowsWritten;
		this.ctx.storage.transactionSync(() => {
			if (!this.shape) {
				this.exec("INSERT OR REPLACE INTO meta (key, value) VALUES ('total', ?)", String(total));
				this.shape = shape;
			}
			for (let ino = from; ino <= to; ino++) this.insertInode(shape, ino);
		});
		return { from, to, next: to + 1, done: to >= total, rowsWritten: this.rowsWritten - before };
	}

	private insertInode(shape: Shape, ino: number): void {
		const dir = isDir(shape, ino);
		const size = sizeOf(shape, ino);
		const h = hash32(ino);
		const t = BASE_NS + BigInt(h) * 1_000_000_000n;
		this.exec(
			"INSERT OR REPLACE INTO inodes (ino, type, mode, size, generation, mtime_ns, ctime_ns, btime_ns, win_attrs, author) VALUES (?, ?, ?, ?, 1, ?, ?, ?, ?, ?)",
			ino, dir ? TYPE_DIR : TYPE_FILE, dir ? 0o755 : 0o644, size, Number(t), Number(t), Number(t), dir ? 0x10 : 0x20, `user${h % 25}`,
		);
		if (ino !== 1) {
			const name = displayNameOf(shape, ino);
			this.exec("INSERT OR REPLACE INTO dirents (parent, name_key, name, ino) VALUES (?, ?, ?, ?)", parentOf(shape, ino), nameKey(name), name, ino);
		}
		const n = extentCount(size);
		for (let seq = 0; seq < n; seq++) {
			const off = seq * CHUNK;
			this.exec(
				"INSERT OR REPLACE INTO extents (ino, generation, seq, off, len, hash) VALUES (?, 1, ?, ?, ?, ?)",
				ino, seq, off, Math.min(CHUNK, size - off), chunkHash(ino, 1, seq),
			);
		}
	}

	/** Deletes everything this Durable Object holds. */
	async reset(): Promise<{ reset: true }> {
		await this.ctx.storage.deleteAll();
		this.schemaReady = false;
		this.shape = undefined;
		this.stats.clear();
		this.created = [];
		this.registered = [];
		this.nextIno = 0;
		return { reset: true };
	}

	/**
	 * Counters since this instance started (they reset if the Durable Object
	 * is evicted: compare `started`), the dataset's shape and size, and, when
	 * asked, row counts per table (a full scan of each).
	 */
	statistics(counts: boolean): Record<string, unknown> {
		this.ensureSchema();
		const out: Record<string, unknown> = {
			started: this.started,
			shape: this.shape ?? null,
			databaseSize: this.ctx.storage.sql.databaseSize,
			ops: Object.fromEntries(this.stats),
		};
		if (counts) {
			const tables: Record<string, number> = {};
			for (const t of ["inodes", "dirents", "extents", "changes", "handles"]) {
				tables[t] = Number(this.ctx.storage.sql.exec<{ n: number }>(`SELECT count(*) AS n FROM ${t}`).one().n);
			}
			out.rows = tables;
		}
		return out;
	}

	// --- S2: operations --------------------------------------------------------

	/** Runs one operation on a target picked at random, and counts its cost. */
	op(op: Op): OpResult {
		const shape = op === "noop" ? this.shape : this.requireShape();
		const read0 = this.rowsRead;
		const written0 = this.rowsWritten;
		const result: Partial<OpResult> = {};
		switch (op) {
			case "noop":
				break;
			case "lookup":
				result.missed = !this.lookup(shape!);
				break;
			case "getattr":
				this.exec("SELECT * FROM inodes WHERE ino = ?", this.randomIno(shape!));
				break;
			case "readdir":
				result.entries = this.readdir(this.randomDir(shape!));
				break;
			case "readdir_big": {
				const bigs = bigDirInos(shape!);
				result.entries = this.readdir(bigs[Math.floor(Math.random() * bigs.length)]);
				break;
			}
			case "register":
				result.refused = !this.register(shape!);
				break;
			case "release":
				if (!this.release()) result.refused = !this.register(shape!); // nothing to release yet
				break;
			case "create":
				this.create(shape!);
				break;
			case "rename":
				if (!this.rename(shape!)) this.create(shape!);
				break;
			case "delete":
				if (!this.remove()) this.create(shape!);
				break;
			case "commit":
				this.commit(shape!);
				break;
			default:
				throw new Error(`unknown operation ${op}`);
		}
		const out: OpResult = { op, rowsRead: this.rowsRead - read0, rowsWritten: this.rowsWritten - written0, ...result };
		const s = this.stats.get(op) ?? { count: 0, rowsRead: 0, rowsWritten: 0, entries: 0, refused: 0, missed: 0 };
		s.count++;
		s.rowsRead += out.rowsRead;
		s.rowsWritten += out.rowsWritten;
		s.entries += out.entries ?? 0;
		if (out.refused) s.refused++;
		if (out.missed) s.missed++;
		this.stats.set(op, s);
		return out;
	}

	private randomFile(shape: Shape): number {
		return shape.dirs + 1 + Math.floor(Math.random() * (shape.total - shape.dirs));
	}

	private randomIno(shape: Shape): number {
		return 1 + Math.floor(Math.random() * shape.total);
	}

	/** A folder other than the big ones. */
	private randomDir(shape: Shape): number {
		const d = 1 + Math.floor(Math.random() * shape.dirs);
		return d >= 2 && d <= shape.bigDirs + 1 ? 1 : d;
	}

	private lookup(shape: Shape): boolean {
		const ino = this.randomFile(shape);
		const hit = this.exec<{ ino: number }>(
			"SELECT ino FROM dirents WHERE parent = ? AND name_key = ?",
			parentOf(shape, ino), nameKey(fileNameOf(ino)),
		)[0];
		if (!hit) return false;
		this.exec("SELECT * FROM inodes WHERE ino = ?", hit.ino);
		return true;
	}

	private readdir(dir: number): number {
		return this.exec(
			"SELECT d.name, i.ino, i.type, i.size, i.mtime_ns, i.win_attrs FROM dirents d JOIN inodes i ON i.ino = d.ino WHERE d.parent = ? ORDER BY d.name_key",
			dir,
		).length;
	}

	/** Registers an Office-style Handle, after the Share mode check of §4.4. */
	private register(shape: Shape): boolean {
		const ino = this.randomFile(shape);
		const session = `s${Math.floor(Math.random() * SESSIONS)}`;
		const others = this.exec<{ access: number; share: number }>("SELECT access, share FROM handles WHERE ino = ? AND session <> ?", ino, session);
		const conflict = others.some((h) => (ACCESS_RW & ~h.share) !== 0 || (h.access & ~SHARE_READ) !== 0);
		if (conflict) return false;
		const handle = this.nextHandle++;
		this.exec("INSERT INTO handles (session, handle, ino, access, share) VALUES (?, ?, ?, ?, ?)", session, handle, ino, ACCESS_RW, SHARE_READ);
		this.registered.push({ session, handle });
		return true;
	}

	private release(): boolean {
		const h = this.registered.shift();
		if (!h) return false;
		this.exec("DELETE FROM handles WHERE session = ? AND handle = ?", h.session, h.handle);
		return true;
	}

	private now(): number {
		return Date.now() * 1_000_000;
	}

	private allocIno(shape: Shape): number {
		if (!this.nextIno) {
			const max = this.exec<{ m: number | null }>("SELECT max(ino) AS m FROM inodes")[0]?.m ?? shape.total;
			this.nextIno = Math.max(shape.total, Number(max)) + 1;
		}
		return this.nextIno++;
	}

	private create(shape: Shape): void {
		const ino = this.allocIno(shape);
		const parent = this.randomDir(shape);
		const name = `New ${ino.toString(36)} ${fileNameOf(ino)}`;
		const t = this.now();
		this.ctx.storage.transactionSync(() => {
			this.exec(
				"INSERT INTO inodes (ino, type, mode, size, generation, mtime_ns, ctime_ns, btime_ns, win_attrs, author) VALUES (?, ?, ?, 0, 1, ?, ?, ?, 32, 'loadgen')",
				ino, TYPE_FILE, 0o644, t, t, t,
			);
			this.exec("INSERT INTO dirents (parent, name_key, name, ino) VALUES (?, ?, ?, ?)", parent, nameKey(name), name, ino);
			this.exec("INSERT INTO changes (ino, parent, kind, at_ns) VALUES (?, ?, ?, ?)", ino, parent, CHANGE_CREATE, t);
		});
		this.created.push({ ino, parent, name });
	}

	private rename(shape: Shape): boolean {
		const c = this.created.shift();
		if (!c) return false;
		const parent = this.randomDir(shape);
		const name = `Renamed ${c.name}`.slice(0, 60);
		this.ctx.storage.transactionSync(() => {
			this.exec(
				"UPDATE dirents SET parent = ?, name_key = ?, name = ? WHERE parent = ? AND name_key = ?",
				parent, nameKey(name), name, c.parent, nameKey(c.name),
			);
			this.exec("INSERT INTO changes (ino, parent, kind, at_ns) VALUES (?, ?, ?, ?)", c.ino, parent, CHANGE_RENAME, this.now());
		});
		this.created.push({ ino: c.ino, parent, name });
		return true;
	}

	private remove(): boolean {
		const c = this.created.shift();
		if (!c) return false;
		this.ctx.storage.transactionSync(() => {
			this.exec("DELETE FROM dirents WHERE parent = ? AND name_key = ?", c.parent, nameKey(c.name));
			this.exec("DELETE FROM extents WHERE ino = ?", c.ino);
			this.exec("DELETE FROM inodes WHERE ino = ?", c.ino);
			this.exec("INSERT INTO changes (ino, parent, kind, at_ns) VALUES (?, ?, ?, ?)", c.ino, c.parent, CHANGE_DELETE, this.now());
		});
		return true;
	}

	/** A close-to-open Commit: new size, next generation, new extents, generation check. */
	private commit(shape: Shape): void {
		const ino = this.randomFile(shape);
		const cur = this.exec<{ generation: number }>("SELECT generation FROM inodes WHERE ino = ?", ino)[0];
		if (!cur) return;
		const gen = Number(cur.generation);
		const size = 4_000 + (hash32(ino + gen) % 3_000_000);
		const t = this.now();
		this.ctx.storage.transactionSync(() => {
			this.exec("UPDATE inodes SET size = ?, generation = ?, mtime_ns = ?, ctime_ns = ? WHERE ino = ? AND generation = ?", size, gen + 1, t, t, ino, gen);
			this.exec("DELETE FROM extents WHERE ino = ? AND generation = ?", ino, gen);
			for (let seq = 0; seq < extentCount(size); seq++) {
				const off = seq * CHUNK;
				this.exec(
					"INSERT INTO extents (ino, generation, seq, off, len, hash) VALUES (?, ?, ?, ?, ?, ?)",
					ino, gen + 1, seq, off, Math.min(CHUNK, size - off), chunkHash(ino, gen + 1, seq),
				);
			}
			this.exec("INSERT INTO changes (ino, parent, kind, at_ns) VALUES (?, ?, ?, ?)", ino, parentOf(shape, ino), CHANGE_COMMIT, t);
		});
	}
}
