import { SignedOut } from "./api";

/** What {@link keepRenewed} needs of a Session. */
export interface Renewable {
  /** Milliseconds until the sign-in should be renewed, negative if it's due, or `null` if never. */
  renewalDueIn(): number | null;
  /** Renews the sign-in. */
  renew(): Promise<void>;
  /** Calls `listener` once the Session's connection ends. */
  onClose(listener: () => void): void;
}

/** What {@link keepRenewed} needs of the page: whether it's in view, and word when that changes. */
export interface Page {
  visible(): boolean;
  /** Calls `listener` when the page is shown or hidden, until the returned function is called. */
  onVisibilityChange(listener: () => void): () => void;
}

/** How long to wait before trying again after a renewal failed, in milliseconds. */
export const RENEW_RETRY_MS = 30_000;

/**
 * Keeps `session`'s sign-in renewed while `page` is in view (ADR 0041,
 * #417). The server withholds pushes from a Session whose sign-in has
 * expired, so a folder in view would stop updating without a call. A hidden
 * page renews nothing, and once shown again renews at once if it's due.
 * Stops when the Session's connection ends, or the returned function is
 * called.
 */
export function keepRenewed(session: Renewable, page: Page): () => void {
  let stopped = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const schedule = (delay?: number): void => {
    clearTimeout(timer);
    timer = undefined;
    if (stopped || !page.visible()) {
      return;
    }
    const due = delay ?? session.renewalDueIn();
    if (due === null) {
      return;
    }
    timer = setTimeout(renew, Math.max(0, due));
  };
  const renew = (): void => {
    timer = undefined;
    session.renew().then(
      () => {
        // A renewal that left it due would otherwise come straight back.
        const due = session.renewalDueIn();
        schedule(due !== null && due <= 0 ? RENEW_RETRY_MS : undefined);
      },
      (err: unknown) => {
        if (!(err instanceof SignedOut)) {
          schedule(RENEW_RETRY_MS);
        }
      },
    );
  };
  const stopListening = page.onVisibilityChange(() => {
    schedule();
  });
  const stop = (): void => {
    stopped = true;
    clearTimeout(timer);
    stopListening();
  };
  session.onClose(stop);
  schedule();
  return stop;
}

/** The browser's page, as {@link keepRenewed} sees it. */
export function browserPage(doc: Document = document): Page {
  return {
    visible: () => doc.visibilityState === "visible",
    onVisibilityChange: (listener) => {
      doc.addEventListener("visibilitychange", listener);
      return () => {
        doc.removeEventListener("visibilitychange", listener);
      };
    },
  };
}
