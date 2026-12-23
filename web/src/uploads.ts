import type { ChunkStore } from "./chunkstore";
import { Disconnected, type VolumeSession } from "./session";
import { Content, upload, uploadProblem, type Conflict, type UploadAs, type UploadProgress } from "./upload";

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
  | { readonly status: "failed"; readonly message: string };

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
  /** Stops it while it runs. */
  abort: AbortController | null;
}

/**
 * The page's uploads to a **Volume**, a few at a time. They outlive a move to
 * another folder of the Volume, and a **Session** whose connection drops:
 * those under way then fail, having changed nothing, for the user to try
 * again, and those waiting start on the next Session.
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
        return { item, content: new Content(file), as: "new", abort: null };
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

  /** Takes upload `id` off the list, stopping it if it's under way. */
  remove(id: number): void {
    const job = this.jobs.find((j) => j.item.id === id);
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
      const outcome = await upload({ session, store: this.store, folder, name, content: job.content, as: job.as }, abort.signal, ({ phase, done }) => {
        const { size } = job.content.file;
        const percent = size === 0 ? 100 : Math.floor((100 * done) / size);
        const now = job.item.state;
        // Only what the page would show differently, not each chunk.
        if (!abort.signal.aborted && now.status === "running" && (now.phase !== phase || now.percent !== percent)) {
          this.set(job, { status: "running", phase, percent });
        }
      });
      state = outcome.kind === "done" ? { status: "done", name: outcome.entry.name } : { status: "asking", conflict: outcome.conflict };
    } catch (err) {
      state = { status: "failed", message: uploadProblem(name, err) };
    }
    job.abort = null;
    this.set(job, state);
    this.start();
  }

  private set(job: Job, state: UploadState): void {
    job.item = { ...job.item, state };
    this.publish();
  }

  private publish(): void {
    this.onChange(this.items);
  }
}

/** Whether any of `items` would be lost by leaving the page. */
export function unfinished(items: readonly UploadItem[]): boolean {
  return items.some(({ state }) => state.status === "waiting" || state.status === "running" || state.status === "asking");
}
