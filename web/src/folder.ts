import { faultOf, type Fault } from "./fault";
import { ChangeKind, Code, Kind, type Change, type Entry } from "./gen/flarefs/v1/flarefs_pb";
import { Patience, Refused, type VolumeSession } from "./session";

/** What a folder's page shows. */
export type FolderState =
  | { readonly status: "loading" }
  | { readonly status: "ready"; readonly id: bigint; readonly entries: readonly Entry[] }
  /** The path names nothing, names a file, or the folder has gone. */
  | { readonly status: "missing" }
  | { readonly status: "failed"; readonly fault: Fault };

/**
 * One folder's listing, kept up to date from the changes pushed to the
 * **Session**. It reads the folder once, then applies each change to it:
 * entries created in it, changed, moved in or out, or removed, and the new
 * times of a folder in it whose own names changed. A
 * **Delete pending** file shows as gone. A folder that's removed, renamed
 * or moved, or whose path changes with a folder above it, shows as missing,
 * as the path the page was opened on no longer leads to it. If the connection
 * drops before the folder is read it reports nothing, so that the page keeps
 * what it shows until a Folder over the next Session reads it. Those share
 * `patience`, which stops them asking once two Sessions in turn ended with no
 * answer: the next then says that it failed, and the one after asks afresh.
 */
export class Folder {
  private state: FolderState = { status: "loading" };
  private readonly entries = new Map<bigint, Entry>();
  /** The folders on the path above this one, whose renames change its path. */
  private ancestors = new Set<bigint>();
  private unsubscribe: (() => void) | null = null;
  private stopped = false;

  constructor(
    private readonly session: VolumeSession,
    private readonly path: readonly string[],
    private readonly onChange: (state: FolderState) => void,
    private readonly patience = new Patience(),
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
    if (this.patience.spent) {
      this.end({ status: "failed", fault: { kind: "no-answer" } });
      return;
    }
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
      const { entry, folders } = await this.session.lookup(this.path);
      if (entry?.kind !== Kind.FOLDER || entry.deletePending) {
        this.end({ status: "missing" });
        return;
      }
      this.ancestors = new Set(folders);
      for (const e of await this.session.readDir(entry.id)) {
        if (!e.deletePending) {
          this.entries.set(e.id, e);
        }
      }
      this.patience.renew();
      id = entry.id;
      this.publish(id);
      this.apply(id, pending);
    } catch (err) {
      this.patience.note(this.session, err);
      if (this.session.ended) {
        this.stop();
        return;
      }
      if (err instanceof Refused && (err.code === Code.PATH_NOT_FOUND || err.code === Code.NOT_FOUND || err.code === Code.NOT_A_FOLDER)) {
        this.end({ status: "missing" });
        return;
      }
      this.end({ status: "failed", fault: faultOf(err) });
    }
  }

  /** Shows `state` for good, and stops following changes, which can't change it. */
  private end(state: FolderState): void {
    this.patience.renew();
    this.unsubscribe?.();
    this.unsubscribe = null;
    this.set(state);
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
      if (change.id === folder || this.ancestors.has(change.id)) {
        // The folder has gone, or its path has changed. Other changes to it
        // or the folders above it, such as their times, change nothing here;
        // changes to the root come without an entry.
        const moved =
          change.kind === ChangeKind.UNLINKED ||
          change.kind === ChangeKind.RENAMED_FROM ||
          change.kind === ChangeKind.RENAMED_TO ||
          change.entry?.deletePending === true;
        if (moved) {
          this.end({ status: "missing" });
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
      // A folder's times move when a name in it does (#406), and the change
      // comes with the folder as it is now. Only one listed here is updated.
      const touched = change.folder;
      if (touched?.parent === folder && this.entries.has(touched.id)) {
        this.entries.set(touched.id, touched);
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
