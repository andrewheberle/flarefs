import { ChangeKind, Code, Kind, type Change, type Entry } from "./gen/flarefs/v1/flarefs_pb";
import { Refused, type VolumeSession } from "./session";

/** What a folder's page shows. */
export type FolderState =
  | { readonly status: "loading" }
  | { readonly status: "ready"; readonly id: bigint; readonly entries: readonly Entry[] }
  /** The path names nothing, names a file, or the folder has gone. */
  | { readonly status: "missing" }
  | { readonly status: "failed"; readonly error: string };

/**
 * One folder's listing, kept up to date from the changes pushed to the
 * **Session**. It reads the folder once, then applies each change to it:
 * entries created in it, changed, moved in or out, or removed. A
 * **Delete pending** file shows as gone.
 */
export class Folder {
  private state: FolderState = { status: "loading" };
  private readonly entries = new Map<bigint, Entry>();
  private unsubscribe: (() => void) | null = null;
  private stopped = false;

  constructor(
    private readonly session: VolumeSession,
    private readonly path: readonly string[],
    private readonly onChange: (state: FolderState) => void,
  ) {}

  /** What the folder's page shows now. */
  get current(): FolderState {
    return this.state;
  }

  /**
   * Resolves the folder's path and reads its listing. Changes pushed while
   * the listing is read are applied after it, so none is missed.
   */
  async start(): Promise<void> {
    const pending: Change[] = [];
    let id: bigint | null = null;
    this.unsubscribe = this.session.subscribe((changes) => {
      if (id === null) {
        pending.push(...changes);
      } else {
        this.apply(id, changes);
      }
    });
    try {
      const { entry } = await this.session.lookup(this.path);
      if (entry?.kind !== Kind.FOLDER) {
        this.set({ status: "missing" });
        return;
      }
      for (const e of await this.session.readDir(entry.id)) {
        if (!e.deletePending) {
          this.entries.set(e.id, e);
        }
      }
      id = entry.id;
      this.publish(id);
      this.apply(id, pending);
    } catch (err) {
      if (err instanceof Refused && (err.code === Code.PATH_NOT_FOUND || err.code === Code.NOT_FOUND || err.code === Code.NOT_A_FOLDER)) {
        this.set({ status: "missing" });
        return;
      }
      this.set({ status: "failed", error: err instanceof Error ? err.message : String(err) });
    }
  }

  /** Stops following the folder's changes. */
  stop(): void {
    this.stopped = true;
    this.unsubscribe?.();
    this.unsubscribe = null;
  }

  private apply(folder: bigint, changes: readonly Change[]): void {
    if (changes.length === 0 || this.state.status !== "ready") {
      return;
    }
    for (const change of changes) {
      if (change.id === folder) {
        // The folder itself has gone. A rename leaves its listing as it is,
        // and changes to the root come without an entry.
        if (change.kind === ChangeKind.UNLINKED || change.entry?.deletePending === true) {
          this.set({ status: "missing" });
          return;
        }
        continue;
      }
      const { entry } = change;
      if (entry?.parent === folder && !entry.deletePending) {
        // The entry as it is now, in this folder.
        this.entries.set(entry.id, entry);
      } else {
        // Elsewhere now, Delete pending, or without a name: a removal, or a
        // move whose RENAMED_TO puts it back if it's still here.
        this.entries.delete(change.id);
      }
    }
    this.publish(folder);
  }

  private publish(id: bigint): void {
    this.set({ status: "ready", id, entries: [...this.entries.values()] });
  }

  private set(state: FolderState): void {
    if (this.stopped) {
      return;
    }
    this.state = state;
    this.onChange(state);
  }
}
