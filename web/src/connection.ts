import { SignedOut, fetchAccount, renewSession, signIn, type Account } from "./api";
import { faultOf, type Fault } from "./fault";
import { browserPage, keepRenewed, type Page, type Renewable } from "./renew";
import { sessionUrl } from "./routes";
import { WebSocketSession, machineName, type Resumable, type VolumeSession } from "./session";

/** How long to wait before each reconnect, in turn, then the last again. */
const RECONNECT_DELAYS_MS = [1_000, 2_000, 5_000, 10_000, 30_000];

/** Why the page isn't connected: its connection dropped, or why it couldn't connect. */
export type Lost = "dropped" | Fault;

/** A connection to a Volume's **Session**, as the page shows it. */
export type Connection =
  /** The Volume isn't one the user may use from the web. */
  | { readonly status: "unavailable" }
  /** With why the last attempt failed, or the connection before it dropped, if one did. */
  | { readonly status: "connecting"; readonly reason: Lost | null }
  /** The Session may be used for whatever the page has, even from before a drop. */
  | { readonly status: "connected"; readonly session: VolumeSession }
  | { readonly status: "waiting"; readonly reason: Lost };

/** What a page shows of its connection to a Volume. */
export interface ConnectionView {
  readonly connection: Connection;
  /** The Volume's label, known from the check before each connection, or `null` until then. */
  readonly label: string | null;
  /**
   * Who the Volume is shown to, or `null` until it's first connected. When it
   * changes, nothing of the last person's may stay on the page.
   */
  readonly shownTo: string | null;
  /** Counts renewals that said the page may have missed changes, each of which is to load it again. */
  readonly reloads: number;
}

/** How a page stands before it's first connected. */
export const CONNECTING: ConnectionView = { connection: { status: "connecting", reason: null }, label: null, shownTo: null, reloads: 0 };

/** What {@link keepConnected} needs of a **Session**: {@link WebSocketSession}'s, and a fake's in tests. */
export interface ConnectedSession extends VolumeSession, Renewable {
  /** What the next Session needs to take over this one, or `null` if it needn't. */
  readonly resumable: Resumable | null;
  /** Calls `listener` when a renewal finds the browser's sign-in has ended. */
  onSignedOut(listener: () => void): void;
  /** Calls `listener` when a renewal says what the page shows may have missed changes. */
  onCachesStale(listener: () => void): void;
  /** Ends the Session, which releases its Handles and calls {@link Renewable.onClose}'s listeners, at once. */
  close(): void;
}

/** What {@link keepConnected} needs of the browser. */
export interface Browser {
  /** Asks who is signed in, which also renews the sign-in. Rejects as {@link fetchAccount} does. */
  fetchAccount(): Promise<Account>;
  /** Leaves the page to sign in. */
  signIn(): void;
  /** Opens a Session on the Volume with ID `volume`, which takes over `dropped` if there's one. `close` gives up on it, even while its Hello is pending. */
  open(volume: string, dropped: Resumable | null): { readonly session: Promise<ConnectedSession>; close(): void };
  readonly page: Page;
  /** Calls `listener` as the browser leaves the page, until the returned function is called. */
  onPageHide(listener: () => void): () => void;
}

/** What the user has on the page that outlasts a dropped connection, for the next **Session** to take over. */
export interface Carried {
  /** Whether there's any now: an upload that isn't done, a selection or an open dialog. */
  any(): boolean;
  /** Uploads through `session` from now on, or none until there's another. */
  connect(session: VolumeSession | null): void;
  /** Keeps what's waiting to upload from going on by itself, as the browser is now signed in as `email`. */
  changeAccount(email: string): void;
}

/**
 * Keeps the Volume with ID `volume` connected as whoever the browser is
 * signed in as, and calls `show` with each change to what the page is to
 * show, until the returned function is called. It reconnects when the
 * connection drops. If there's anything in `carried`, the new Session is
 * shown as connected, and given to `carried`, only once a second check finds
 * that the same person is still signed in.
 * Stops by itself if the Volume isn't one they may use, or the sign-in has
 * ended, when it sends the browser to sign in.
 */
export function keepConnected(volume: string, browser: Browser, carried: Carried, show: (view: ConnectionView) => void): () => void {
  let view = CONNECTING;
  const update = (changes: Partial<ConnectionView>): void => {
    view = { ...view, ...changes };
    show(view);
  };
  let stopped = false;
  // The current attempt, closed on leaving the page even while its Hello is
  // pending.
  let latest: { close(): void } | null = null;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let attempt = 0;
  let stopRenewing = (): void => undefined;
  // The connected Session, closed with the page: that ends it, and drops
  // its listeners, at once, before the socket's close event arrives.
  let current: ConnectedSession | null = null;
  // The last Session, if it held Handles or was creating a file when its
  // connection dropped, for the next to take over: that releases the
  // Handles, and stops a call still on its way.
  let dropped: Resumable | null = null;
  // Who the last attempt was signed in as. Another tab can sign the browser
  // in as someone else, who didn't choose the files waiting to upload, nor
  // what's selected or typed.
  let email: string | null = null;
  // Why the page isn't connected, once it has tried.
  let reason: Lost | null = null;
  const signedInAs = (account: Account): void => {
    const now = account.email;
    let { shownTo } = view;
    if (email !== null && email !== now) {
      carried.changeAccount(now);
      shownTo = shownTo === null ? null : now;
    }
    email = now;
    update({ shownTo, label: account.volumes.find((v) => v.id === volume)?.label ?? null });
  };
  // A page that goes with a Handle open would leave its file Locked for the
  // Session's grace (ADR 0040), as a browser closes its WebSocket with
  // another code. A page brought back reconnects.
  const stopWatchingPage = browser.onPageHide(() => {
    if (current?.resumable != null) {
      current.close();
    }
  });
  const stop = (): void => {
    stopped = true;
    stopWatchingPage();
    clearTimeout(timer);
    stopRenewing();
    current?.close();
    latest?.close();
  };
  const connect = (): void => {
    update({ connection: { status: "connecting", reason } });
    // The WebSocket can't say why it was refused, so check first that the
    // browser is signed in and the Volume is one the user may use, rather
    // than retry one that never will. The check also renews the sign-in,
    // which the WebSocket upgrade doesn't, so it's made before each attempt.
    browser.fetchAccount().then(
      (account) => {
        if (stopped) {
          return;
        }
        signedInAs(account);
        if (account.volumes.some((v) => v.id === volume)) {
          open();
        } else {
          stop();
          update({ connection: { status: "unavailable" } });
        }
      },
      (err: unknown) => {
        if (stopped) {
          return;
        }
        if (err instanceof SignedOut) {
          stop();
          browser.signIn();
          return;
        }
        retry(faultOf(err));
      },
    );
  };
  const open = (): void => {
    const opening = browser.open(volume, dropped);
    latest = opening;
    opening.session.then(
      (s) => {
        if (stopped) {
          s.close();
          return;
        }
        attempt = 0;
        current = s;
        dropped = null;
        s.onSignedOut(() => {
          // Only while this is the page's Session.
          if (!stopped && latest === opening) {
            stop();
            browser.signIn();
          }
        });
        s.onCachesStale(() => {
          if (!stopped && latest === opening) {
            update({ reloads: view.reloads + 1 });
          }
        });
        stopRenewing = keepRenewed(s, browser.page);
        s.onClose(() => {
          current = null;
          dropped = s.resumable;
          carried.connect(null);
          if (!stopped) {
            retry("dropped");
          }
        });
        const use = (): void => {
          if (stopped || current !== s) {
            return;
          }
          reason = null;
          update({ shownTo: email, connection: { status: "connected", session: s } });
          carried.connect(s);
        };
        if (!carried.any()) {
          use();
        } else {
          // The browser can have signed in as someone else since the check
          // before this Session, which may then be either's. So it's asked
          // again before the Session takes what's left from before it:
          // uploads, the selection and an open dialog. If it has, the page
          // reconnects, for a Session that's theirs.
          browser.fetchAccount().then(
            (account) => {
              if (stopped || current !== s) {
                return;
              }
              const same = account.email === email;
              signedInAs(account);
              if (same) {
                use();
              } else {
                s.close();
              }
            },
            () => {
              // Reconnects, which checks the sign-in again.
              if (!stopped && current === s) {
                s.close();
              }
            },
          );
        }
      },
      (err: unknown) => {
        if (!stopped) {
          retry(faultOf(err));
        }
      },
    );
  };
  const retry = (why: Lost): void => {
    reason = why;
    update({ connection: { status: "waiting", reason: why } });
    timer = setTimeout(connect, RECONNECT_DELAYS_MS[Math.min(attempt, RECONNECT_DELAYS_MS.length - 1)]);
    attempt++;
  };
  connect();
  return stop;
}

/** The browser the app runs in, as {@link keepConnected} sees it. */
export function thisBrowser(): Browser {
  return {
    fetchAccount: () => fetchAccount(),
    signIn,
    open: (volume, dropped) => {
      const socket = new WebSocket(sessionUrl(location, volume));
      return {
        session: WebSocketSession.open(socket, machineName(navigator.userAgent), (id) => renewSession(volume, id), dropped),
        close: () => {
          socket.close();
        },
      };
    },
    page: browserPage(),
    onPageHide: (listener) => {
      addEventListener("pagehide", listener);
      return () => {
        removeEventListener("pagehide", listener);
      };
    },
  };
}
