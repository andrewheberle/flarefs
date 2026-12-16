import { create } from "@bufbuild/protobuf";
import {
  ChangeSchema,
  Code,
  EntrySchema,
  Kind,
  type Change,
  type ChangeKind,
  type Entry,
  type LookupResult,
} from "../src/gen/flarefs/v1/flarefs_pb";
import { Refused, type VolumeSession } from "../src/session";

/** An entry, with the fields a listing uses. */
export function entry(
  id: number,
  parent: number,
  name: string,
  kind: Kind = Kind.FILE,
  more: { readonly size?: bigint; readonly writtenNs?: bigint; readonly deletePending?: boolean; readonly attributes?: number } = {},
): Entry {
  return create(EntrySchema, { id: BigInt(id), parent: BigInt(parent), name, kind, ...more });
}

/** A change, as the server pushes it. */
export function change(kind: ChangeKind, id: number, parent: number, e?: Entry): Change {
  return create(ChangeSchema, { id: BigInt(id), parent: BigInt(parent), kind, entry: e });
}

/**
 * A fake **Session** over a tree of entries: Lookup resolves names, ReadDir
 * lists a folder, and {@link FakeSession.push} pushes changes as the server
 * would. A call can be held until the test releases it.
 */
export class FakeSession implements VolumeSession {
  /** Every entry, by ID. The root is 1. */
  readonly entries = new Map<bigint, Entry>([[1n, entry(1, 0, "", Kind.FOLDER)]]);
  readonly calls: string[] = [];
  private readonly listeners = new Set<(changes: readonly Change[]) => void>();
  private held: Promise<void> | null = null;

  constructor(entries: readonly Entry[] = []) {
    for (const e of entries) {
      this.entries.set(e.id, e);
    }
  }

  /** Holds every call until the returned function is called. */
  hold(): () => void {
    let release = (): void => undefined;
    this.held = new Promise((resolve) => {
      release = resolve;
    });
    return () => {
      this.held = null;
      release();
    };
  }

  async lookup(path: readonly string[]): Promise<LookupResult> {
    this.calls.push(`lookup ${path.join("/")}`);
    await this.held;
    let at = this.entries.get(1n);
    const folders: bigint[] = [];
    for (const name of path) {
      if (at?.kind !== Kind.FOLDER) {
        throw new Refused(Code.PATH_NOT_FOUND, "");
      }
      folders.push(at.id);
      const parent: bigint = at.id;
      at = [...this.entries.values()].find((e) => e.parent === parent && e.name.toLowerCase() === name.toLowerCase());
    }
    if (at === undefined) {
      throw new Refused(Code.NOT_FOUND, "");
    }
    return { $typeName: "flarefs.v1.LookupResult", entry: at, folders };
  }

  async readDir(folder: bigint): Promise<Entry[]> {
    this.calls.push(`readDir ${folder.toString()}`);
    await this.held;
    return [...this.entries.values()].filter((e) => e.parent === folder && e.id !== 1n);
  }

  subscribe(listener: (changes: readonly Change[]) => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  /** How many listeners are subscribed. */
  get subscribers(): number {
    return this.listeners.size;
  }

  /** Pushes `changes` to every listener, as the server pushes another Session's changes. */
  push(...changes: Change[]): void {
    for (const listener of this.listeners) {
      listener(changes);
    }
  }
}
