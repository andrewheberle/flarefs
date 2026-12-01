// Deterministic test data for S2 (#30 decision 6), computed from the inode
// number alone, so the Durable Object can pick valid targets without reading
// the database and every run sees the same tree.
//
// Shape for N inodes:
//   - folders are inodes 1..D (1 is the root), D ≈ 5% of N; folder d's parent
//     is ⌊(d−2)/B⌋+1, a B-ary tree with B chosen to keep it about 8 deep;
//   - files are inodes D+1..N. The first K·bigSize of them fill K "big"
//     folders (2..K+1, about 5,000 entries each); the rest are spread round-
//     robin, about 20 entries per folder;
//   - names are 10–40 characters from office-like words, some non-ASCII, with
//     a base-36 suffix that keeps them unique within a folder.

export interface Shape {
	total: number; // N, including the root
	dirs: number; // D
	branching: number; // B
	bigDirs: number; // K
	bigSize: number; // files per big folder
}

export function shapeFor(total: number): Shape {
	if (!Number.isInteger(total) || total < 10) throw new Error("total must be an integer of at least 10");
	const dirs = Math.max(2, Math.round(total * 0.05));
	const branching = Math.max(2, Math.ceil(Math.pow(dirs, 1 / 7)));
	const files = total - dirs;
	const bigSize = Math.max(1, Math.min(5000, Math.floor(files / 20)));
	const bigDirs = Math.min(3, dirs - 1);
	return { total, dirs, branching, bigDirs, bigSize };
}

export const TYPE_FILE = 1;
export const TYPE_DIR = 2;

export function isDir(shape: Shape, ino: number): boolean {
	return ino <= shape.dirs;
}

/** The folder an inode lives in; 0 for the root. */
export function parentOf(shape: Shape, ino: number): number {
	if (ino === 1) return 0;
	if (ino <= shape.dirs) return Math.floor((ino - 2) / shape.branching) + 1;
	const f = ino - shape.dirs - 1;
	const big = shape.bigDirs * shape.bigSize;
	if (f < big) return 2 + Math.floor(f / shape.bigSize);
	return ((f - big) % shape.dirs) + 1;
}

/** The big folders, which hold about 5,000 entries each at full size. */
export function bigDirInos(shape: Shape): number[] {
	return Array.from({ length: shape.bigDirs }, (_, i) => i + 2);
}

// mulberry32-style hash: fast, deterministic, good enough for test data.
export function hash32(n: number): number {
	let t = (n + 0x6d2b79f5) | 0;
	t = Math.imul(t ^ (t >>> 15), t | 1);
	t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
	return (t ^ (t >>> 14)) >>> 0;
}

const WORDS = [
	"Budget", "Board", "minutes", "Q3", "forecast", "Project", "plan", "Client", "list", "Staff",
	"roster", "Sales", "report", "Meeting", "notes", "Proposal", "Risk", "register", "Price", "Training",
	"Asset", "Invoice", "summary", "Strategy", "deck", "draft", "FINAL", "v2", "review", "old",
	"Résumé", "Übersicht", "Café", "naïve", "Señor", "Øresund", "Größe", "Ångström", "façade", "crème",
];
const EXTENSIONS = [".docx", ".xlsx", ".pptx", ".pdf", ".txt", ".msg", ".jpg", ".csv"];

/** The name of an inode, as typed. Unique within its folder. */
export function nameOf(ino: number): string {
	if (ino === 1) return "";
	let h = hash32(ino);
	const suffix = " " + ino.toString(36);
	const target = 10 + (h % 31); // 10–40 characters in all
	let name = "";
	while (name.length + suffix.length < target) {
		h = hash32(h);
		const w = WORDS[h % WORDS.length];
		name = name ? name + (h & 1 ? " " : "-") + w : w;
	}
	// The last word can overshoot: trim back to 40 characters in all.
	name = name.slice(0, Math.max(1, 40 - suffix.length)).replace(/[ -]+$/, "");
	return name + suffix;
}

export function fileNameOf(ino: number): string {
	return nameOf(ino) + EXTENSIONS[hash32(ino ^ 0x5bd1e995) % EXTENSIONS.length];
}

/** The display name of any inode: folders have no extension. */
export function displayNameOf(shape: Shape, ino: number): string {
	return isDir(shape, ino) ? nameOf(ino) : fileNameOf(ino);
}

/** The case-insensitive key names are unique by (NFC, then case-folded). */
export function nameKey(name: string): string {
	return name.normalize("NFC").toUpperCase();
}

/** File size in bytes: mostly small office documents, some large. */
export function sizeOf(shape: Shape, ino: number): number {
	if (isDir(shape, ino)) return 0;
	const h = hash32(ino ^ 0x27d4eb2d);
	return h % 10 === 0 ? 1_000_000 + (h % 20_000_000) : 4_000 + (h % 900_000);
}

export const CHUNK = 1 << 20; // ~1 MiB content-defined chunks (design review §4)

export function extentCount(size: number): number {
	return size === 0 ? 0 : Math.ceil(size / CHUNK);
}

/** A stable 32-byte stand-in for a chunk's SHA-256. */
export function chunkHash(ino: number, generation: number, seq: number): Uint8Array {
	const out = new Uint8Array(32);
	let h = hash32(ino * 31 + generation * 7 + seq);
	for (let i = 0; i < 32; i += 4) {
		h = hash32(h);
		out[i] = h & 0xff;
		out[i + 1] = (h >>> 8) & 0xff;
		out[i + 2] = (h >>> 16) & 0xff;
		out[i + 3] = (h >>> 24) & 0xff;
	}
	return out;
}
