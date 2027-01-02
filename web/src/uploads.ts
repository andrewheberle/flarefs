import type { ChunkStore } from "./chunkstore";
import { Disconnected, Patience, type VolumeSession } from "./session";
import { Content, TooLarge, Unconfirmed, settle, upload, uploadProblem, type Asked, type Conflict, type UploadAs, type UploadProgress } from "./upload";

/** How many files upload at once. */
const FILES_IN_FLIGHT = 2;

/** How an upload stands. */
export type UploadState =
  /** For others to finish, or for the connection. */
  | { readonly status: "waiting" }
  | { readonly status: "running"; readonly phase: UploadProgress["phase"]; readonly percent: number }
  /** For the next **Session** to find out whether it was uploaded, as the connection dropped before the Volume said. */
  | { readonly status: "checking" }
  /** For the user to say what to do. */
  | { readonly status: "asking"; readonly conflict: Conflict }
  /** The name it went in under, which a copy's differs from. */
  | { readonly status: "done"; readonly name: string }
  | {
      readonly status: "failed";
      readonly message: string;
      /** Set if trying again can't work, as the file is too large. */
      readonly final?: true;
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
  /** While it's to be checked: what may have been uploaded. */
  unconfirmed: Unconfirmed | null;
  /** Keeps it from being checked without end, if that gets no answer. */
  readonly patience: Patience;
  /** Stops it while it runs, or is checked. */
  abort: AbortController | null;
}

/**
 * The page's uploads to a **Volume**, a few at a time. They outlive a move to
 * another folder of the Volume, and a **Session** whose connection drops:
 * those under way then fail, for the user to try again, and those waiting
 * start on the next Session, unless it's another user's. One the Volume was
 * asked to save, and hadn't answered, is checked on the next Session, and
 * then is done, or fails.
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
        return { item, content: new Content(file), as: "new", asked: null, unconfirmed: null, patience: new Patience(), abort: null };
      }),
    ];
    this.publish();
    this.start();
  }

  /** Tries upload `id` again, as before or, once it has asked, as the user chose. */
  retry(id: number, as?: UploadAs): void {
    const job = this.jobs.find((j) => j.item.id === id);
    if (job === undefined || (job.item.state.status !== "asking" && !retryable(job.item.state))) {
      return;
    }
    job.as = as ?? job.as;
    this.set(job, { status: "waiting" });
    this.start();
  }

  /**
   * Fails every upload that isn't done and could yet work, as the browser is now signed in as
   * `email`, who didn't choose the files. Trying one again uploads it as
   * them, as a new file, so that it asks them about a name that's taken.
   */
  changeAccount(email: string): void {
    this.jobs = this.jobs.map((job): Job => {
      const { item, content, unconfirmed, abort } = job;
      if (item.state.status === "done" || (item.state.status === "failed" && !retryable(item.state))) {
        return job;
      }
      abort?.abort(new Error("the browser signed in as someone else"));
      let message = `"${item.name}" wasn't uploaded.`;
      if (item.state.status === "failed") {
        ({ message } = item.state);
      } else if (unconfirmed !== null) {
        message = uploadProblem(item.name, unconfirmed);
      }
      // A job of its own, so that one still stopping doesn't change it.
      return { item: { ...item, state: { status: "failed", message, nowAs: email } }, content, as: "new", asked: null, unconfirmed: null, patience: new Patience(), abort: null };
    });
    this.publish();
  }

  /**
   * Takes upload `id` off the list, stopping it if it's under way. One the
   * Volume has been asked to save stays, as it can't be called back.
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
    const free = FILES_IN_FLIGHT - this.jobs.filter((job) => job.abort !== null).length;
    const idle = this.jobs.filter((job) => job.abort === null);
    // Checks go first, as they're quick.
    const next = [...idle.filter((job) => job.unconfirmed !== null), ...idle.filter((job) => job.item.state.status === "waiting")];
    for (const job of next.slice(0, Math.max(free, 0))) {
      void (job.unconfirmed === null ? this.run(job, session) : this.check(job, job.unconfirmed, session));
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
      if (err instanceof Unconfirmed) {
        job.unconfirmed = err;
        job.patience.renew();
        state = { status: "checking" };
      } else {
        state = { status: "failed", message: uploadProblem(name, err), ...(err instanceof TooLarge ? { final: true } : {}) };
      }
    }
    job.abort = null;
    this.set(job, state);
    this.start();
  }

  /**
   * Finds out through `session` whether the Volume saved `job`'s file before
   * the connection dropped. If this connection drops too, the next Session
   * checks again, unless two in turn have now ended with no answer.
   */
  private async check(job: Job, unconfirmed: Unconfirmed, session: VolumeSession): Promise<void> {
    job.abort = new AbortController();
    const { name } = job.item;
    let state: UploadState = { status: "failed", message: uploadProblem(name, unconfirmed) };
    try {
      const settled = await settle(session, unconfirmed.sent);
      switch (settled.kind) {
        case "done":
          state = { status: "done", name: settled.entry.name };
          break;
        case "not-uploaded":
          state = { status: "failed", message: uploadProblem(name, new Disconnected("the connection dropped")) };
          break;
        case "unknown":
          break;
        default: {
          const unhandled: never = settled;
          throw new Error(`unhandled check ${JSON.stringify(unhandled)}`);
        }
      }
    } catch (err) {
      job.patience.note(session, err);
      // Not while the Session goes on, as it would only fail again.
      if (err instanceof Disconnected && this.session !== session && !job.patience.spent) {
        state = { status: "checking" };
      }
    }
    job.unconfirmed = state.status === "checking" ? unconfirmed : null;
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

/** Whether an upload can still be stopped, or taken off the list: not while the Volume is saving it. */
export function stoppable(state: UploadState): boolean {
  return state.status !== "running" || state.phase !== "saving";
}

/** Whether an upload has failed in a way that trying again could put right. */
export function retryable(state: UploadState): boolean {
  return state.status === "failed" && state.final !== true;
}

/** Whether any of `items` would be lost by leaving the page. */
export function unfinished(items: readonly UploadItem[]): boolean {
  return items.some(({ state }) => state.status === "waiting" || state.status === "running" || state.status === "checking" || state.status === "asking");
}
