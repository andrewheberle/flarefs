import type { ChunkStore } from "./chunkstore";
import { Disconnected, type VolumeSession } from "./session";
import { Content, upload, uploadProblem, type Asked, type Conflict, type UploadAs, type UploadProgress } from "./upload";

/** How many files upload at once. */
const FILES_IN_FLIGHT = 2;

/** How an upload stands. */
export type UploadState =
  /** For others to finish, or for the connection. */
  | { readonly status: "waiting" }
  | { readonly status: "running"; readonly phase: UploadProgress["phase"]; readonly percent: number }
  /** For the user to say what to do. */
  | { readonly status: "asking"; readonly conflict: Conflict }
  /** The name it went in under, which a copy's differs from. */
  | { readonly status: "done"; readonly name: string }
  | {
      readonly status: "failed";
      readonly message: string;
      /** Who the browser has been signed in as since, if that's changed. */
      readonly nowAs?: string;
    };

/** One file's upload, as the page lists it. */
export interface UploadItem {
  readonly id: number;
  /** The path of the folder it goes in. */
  readonly folder: readonly string[];
  readonly name: string;
  readonly state: UploadState;
}

/** An upload, and what it needs to run or be tried again. */
interface Job {
  item: UploadItem;
  readonly content: Content;
  as: UploadAs;
  /** The file the user was last asked about replacing. */
  asked: Asked | null;
  /** Stops it while it runs. */
  abort: AbortController | null;
}

/**
 * The page's uploads to a **Volume**, a few at a time. They outlive a move to
 * another folder of the Volume, and a **Session** whose connection drops:
 * those under way then fail, for the user to try again, and those waiting
 * start on the next Session, unless it's another user's.
 */
export class Uploads {
  private jobs: readonly Job[] = [];
  private session: VolumeSession | null = null;
  private nextId = 1;

  constructor(
    private readonly store: ChunkStore,
    private readonly onChange: (items: readonly UploadItem[]) => void,
  ) {}

  /** Every upload the user hasn't dismissed, oldest first. */
  get items(): readonly UploadItem[] {
    return this.jobs.map((job) => job.item);
  }

  /** Uploads through `session` from now on, or none until there's another. */
  connect(session: VolumeSession | null): void {
    this.session = session;
    if (session === null) {
      for (const { abort } of this.jobs) {
        abort?.abort(new Disconnected("the Session's connection ended"));
      }
    }
    this.start();
  }

  /** Adds `files`, to go in the folder `folder`. */
  add(folder: readonly string[], files: readonly File[]): void {
    this.jobs = [
      ...this.jobs,
      ...files.map((file): Job => {
        const item: UploadItem = { id: this.nextId++, folder, name: file.name, state: { status: "waiting" } };
        return { item, content: new Content(file), as: "new", asked: null, abort: null };
      }),
    ];
    this.publish();
    this.start();
  }

  /** Tries upload `id` again, as before or, once it has asked, as the user chose. */
  retry(id: number, as?: UploadAs): void {
    const job = this.jobs.find((j) => j.item.id === id);
    if (job === undefined || (job.item.state.status !== "asking" && job.item.state.status !== "failed")) {
      return;
    }
    job.as = as ?? job.as;
    this.set(job, { status: "waiting" });
    this.start();
  }

  /**
   * Fails every upload that isn't done, as the browser is now signed in as
   * `email`, who didn't choose the files. Trying one again uploads it as
   * them, as a new file, so that it asks them about a name that's taken.
   */
  changeAccount(email: string): void {
    this.jobs = this.jobs.map((job): Job => {
      const { item, content, abort } = job;
      if (item.state.status === "done") {
        return job;
      }
      abort?.abort(new Error("the browser signed in as someone else"));
      const message = item.state.status === "failed" ? item.state.message : `"${item.name}" wasn't uploaded.`;
      // A job of its own, so that one still stopping doesn't change it.
      return { item: { ...item, state: { status: "failed", message, nowAs: email } }, content, as: "new", asked: null, abort: null };
    });
    this.publish();
  }

  /**
   * Takes upload `id` off the list, stopping it if it's under way. One whose
   * Commit has been sent stays, as it can't be called back.
   */
  remove(id: number): void {
    const job = this.jobs.find((j) => j.item.id === id);
    if (job !== undefined && !stoppable(job.item.state)) {
      return;
    }
    this.jobs = this.jobs.filter((j) => j !== job);
    job?.abort?.abort(new Error("the upload was cancelled"));
    this.publish();
    this.start();
  }

  /** Stops them all, as when the user leaves the Volume. */
  stop(): void {
    const { jobs } = this;
    this.jobs = [];
    this.session = null;
    for (const { abort } of jobs) {
      abort?.abort(new Error("the upload was cancelled"));
    }
  }

  /** Starts as many of those waiting as may run. */
  private start(): void {
    const { session } = this;
    if (session === null) {
      return;
    }
    let free = FILES_IN_FLIGHT - this.jobs.filter((job) => job.abort !== null).length;
    for (const job of this.jobs) {
      if (free <= 0) {
        return;
      }
      if (job.abort === null && job.item.state.status === "waiting") {
        free--;
        void this.run(job, session);
      }
    }
  }

  private async run(job: Job, session: VolumeSession): Promise<void> {
    const abort = new AbortController();
    job.abort = abort;
    this.set(job, { status: "running", phase: "reading", percent: 0 });
    const { folder, name } = job.item;
    let state: UploadState;
    try {
      const { content, as, asked } = job;
      const outcome = await upload({ session, store: this.store, folder, name, content, as, asked }, abort.signal, ({ phase, done }) => {
        const { size } = job.content.file;
        const percent = size === 0 ? 100 : Math.floor((100 * done) / size);
        const now = job.item.state;
        // Only what the page would show differently, not each chunk.
        if (!abort.signal.aborted && now.status === "running" && (now.phase !== phase || now.percent !== percent)) {
          this.set(job, { status: "running", phase, percent });
        }
      });
      if (outcome.kind === "done") {
        state = { status: "done", name: outcome.entry.name };
      } else {
        // One found Locked or read-only is still the file last asked about.
        job.asked = outcome.asked ?? job.asked;
        state = { status: "asking", conflict: outcome.conflict };
      }
    } catch (err) {
      state = { status: "failed", message: uploadProblem(name, err) };
    }
    job.abort = null;
    this.set(job, state);
    this.start();
  }

  /** Sets how `job` stands, unless it's been taken off the list, such as by {@link stop}. */
  private set(job: Job, state: UploadState): void {
    if (!this.jobs.includes(job)) {
      return;
    }
    job.item = { ...job.item, state };
    this.publish();
  }

  private publish(): void {
    this.onChange(this.items);
  }
}

/** Whether an upload can still be stopped, or taken off the list: not while the Volume has its Commit. */
export function stoppable(state: UploadState): boolean {
  return state.status !== "running" || state.phase !== "saving";
}

/** Whether any of `items` would be lost by leaving the page. */
export function unfinished(items: readonly UploadItem[]): boolean {
  return items.some(({ state }) => state.status === "waiting" || state.status === "running" || state.status === "asking");
}
