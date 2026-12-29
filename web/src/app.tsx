import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import { Fragment, type ComponentChildren, type JSX } from "preact";
import { SignedOut, fetchAccount, renewSession, signIn, type Account } from "./api";
import { chunkStore } from "./chunkstore";
import { DeleteDialog, MoveDialog, NewFolderDialog, RenameDialog, type Through } from "./dialogs";
import { bringsFiles, droppedFiles } from "./drop";
import { faultOf, reasonFor, type Fault } from "./fault";
import { focusHeading, useFocusClear, useFocusLost } from "./focus";
import { Folder, type FolderState } from "./folder";
import { formatSize, formatTime } from "./format";
import { Kind, type Entry } from "./gen/flarefs/v1/flarefs_pb";
import { isHidden, loadShowHidden, saveShowHidden } from "./hidden";
import { itemsIn, type Item } from "./operations";
import { fileHref, folderHref, routeOf, sessionUrl, type Route } from "./routes";
import { browserPage, keepRenewed } from "./renew";
import { WebSocketSession, machineName, type Resumable } from "./session";
import { sortEntries, type Sort, type SortKey } from "./sort";
import { CONNECTED, useBack, useLasting } from "./status";
import { UploadList } from "./upload-list";
import { Uploads, unfinished, type UploadItem } from "./uploads";

/** Moves to `href` within the app, without loading the page again. */
type Navigate = (href: string) => void;

/** Whether listings show hidden files, and how to change it. */
interface HiddenFiles {
  readonly shown: boolean;
  readonly show: (shown: boolean) => void;
}

/** The web app: the start page, or a folder of a Volume. */
export function App(): JSX.Element {
  const [route, setRoute] = useState<Route>(() => routeOf(location.pathname));
  // Held here, so it lasts from one Volume to the next even where the
  // browser blocks storage.
  const [shown, setShown] = useState(() => loadShowHidden(() => localStorage));
  const hiddenFiles: HiddenFiles = {
    shown,
    show: (next) => {
      setShown(next);
      saveShowHidden(() => localStorage, next);
    },
  };
  // Whether the Volume shown has uploads under way, which its page sets, as
  // leaving the Volume stops them.
  const uploading = useRef(false);
  /** Whether to show `next`: asks first, if that would stop uploads. */
  const mayShow = (next: Route): boolean => {
    const stays = route.page === "folder" && next.page === "folder" && next.volume === route.volume;
    return stays || !uploading.current || confirm("Files are still uploading. Leave, and stop them?");
  };
  // Each history entry the app makes has its place among them as its state,
  // so that the app can go back to the one it was on.
  const place = useRef(placeOf(history.state));
  useEffect(() => {
    const onPop = (): void => {
      const next = routeOf(location.pathname);
      const to = placeOf(history.state);
      if (!mayShow(next)) {
        // The browser has moved already, so it's moved back.
        history.go(place.current - to);
        return;
      }
      place.current = to;
      setRoute(next);
    };
    addEventListener("popstate", onPop);
    return () => {
      removeEventListener("popstate", onPop);
    };
  }, [route]);
  // On moving to another page, what had the focus is gone. What counts is the
  // page rather than the route, which is also set afresh on coming back to the
  // same one, as when the user chooses not to leave.
  const at = JSON.stringify(route);
  const focusedFor = useRef(at);
  useLayoutEffect(() => {
    // The first page leaves the focus alone.
    if (focusedFor.current !== at) {
      focusedFor.current = at;
      focusHeading();
    }
  }, [at]);
  const navigate: Navigate = (href) => {
    const next = routeOf(new URL(href, location.href).pathname);
    if (mayShow(next)) {
      place.current++;
      history.pushState(place.current, "", href);
      setRoute(next);
    }
  };

  switch (route.page) {
    case "start":
      return <StartPage navigate={navigate} />;
    case "folder":
      // One page for each Volume, so that nothing of one shows in another.
      return <VolumePage key={route.volume} volume={route.volume} path={route.path} navigate={navigate} hiddenFiles={hiddenFiles} uploading={uploading} />;
    case "unknown":
      return (
        <main>
          <h1 tabIndex={-1}>There's nothing here</h1>
          <Link href="/" navigate={navigate}>
            Back to your Volumes
          </Link>
        </main>
      );
    default: {
      const unhandled: never = route;
      throw new Error(`unhandled route ${JSON.stringify(unhandled)}`);
    }
  }
}

/** A history entry's place among those the app made, from its state. The page's first has none. */
function placeOf(state: unknown): number {
  return typeof state === "number" ? state : 0;
}

/** How the start page stands. */
type Start =
  /** With whether it's because the user chose to try again. */
  | { readonly status: "loading"; readonly retrying: boolean }
  | { readonly status: "failed"; readonly fault: Fault }
  | { readonly status: "ready"; readonly account: Account };

/** The Volumes the user may use. */
function StartPage({ navigate }: { readonly navigate: Navigate }): JSX.Element {
  const [start, setStart] = useState<Start>({ status: "loading", retrying: false });
  const load = (): void => {
    fetchAccount().then(
      (account) => {
        setStart({ status: "ready", account });
      },
      (err: unknown) => {
        if (err instanceof SignedOut) {
          signIn();
          return;
        }
        setStart({ status: "failed", fault: faultOf(err) });
      },
    );
  };
  useEffect(() => {
    document.title = "FlareFS";
    load();
  }, []);
  const account = start.status === "ready" ? start.account : null;
  const loading = start.status === "loading";
  const retrying = loading && start.retrying;
  const lasting = useLasting(loading ? "account" : null);
  // Try again goes once the Volumes are there.
  useFocusLost(".trouble", focusHeading);

  return (
    <main>
      <header class="bar">
        <h1 tabIndex={-1}>Your Volumes</h1>
        {account === null ? null : (
          <>
            <span class="who">{account.email}</span>
            <form method="post" action="/logout" class="signout">
              <button type="submit">Sign out</button>
            </form>
          </>
        )}
      </header>
      <Status waiting={loading ? "Loading…" : null} lasting={lasting} />
      {account === null ? (
        start.status === "failed" || retrying ? (
          <Trouble
            message="Your Volumes couldn't be loaded. Try again in a minute."
            reason={start.status === "failed" ? reasonFor(start.fault, "loading the Volumes") : null}
            off={retrying}
            onRetry={() => {
              setStart({ status: "loading", retrying: true });
              load();
            }}
          />
        ) : null
      ) : account.volumes.length === 0 ? (
        <p>No Volumes are on the web for {account.email}.</p>
      ) : (
        <ul class="volumes">
          {account.volumes.map((v) => (
            <li key={v.id}>
              <Link href={folderHref(v.id, [])} navigate={navigate}>
                {v.label}
              </Link>
            </li>
          ))}
        </ul>
      )}
    </main>
  );
}

/**
 * Says that something couldn't be loaded, and offers to try again. The button
 * stays while it does, so that it keeps the focus if that fails too.
 */
function Trouble({
  message,
  reason,
  off,
  onRetry,
}: {
  readonly message: string;
  /** The technical reason, or `null` while it's being tried again, when the message goes too. */
  readonly reason: string | null;
  /** Whether trying again is off for now, as it's under way or the connection is down. */
  readonly off: boolean;
  readonly onRetry: () => void;
}): JSX.Element {
  return (
    <div class="trouble">
      {/* Goes and comes back with each try, so that it's announced each time. */}
      {reason === null ? null : <p role="alert">{message}</p>}
      <button
        type="button"
        aria-disabled={off}
        onClick={() => {
          if (!off) {
            onRetry();
          }
        }}
      >
        Try again
      </button>
      {reason === null ? null : <p class="support">{reason}</p>}
    </div>
  );
}

/**
 * A page's status messages, in an element that's there from the start: some
 * screen readers miss a message that comes along with its element. `waiting`
 * shows at once, and becomes a message once it's `lasting`, so that what's
 * soon over isn't announced.
 */
function Status({
  waiting,
  lasting,
  children,
}: {
  readonly waiting: string | null;
  readonly lasting: boolean;
  /** The message to give instead, if any. */
  readonly children?: ComponentChildren;
}): JSX.Element {
  return (
    <>
      <div role="status">
        {children}
        {waiting !== null && lasting ? <p>{waiting}</p> : null}
      </div>
      {waiting !== null && !lasting ? <p>{waiting}</p> : null}
    </>
  );
}

/** How long to wait before each reconnect, in turn, then the last again. */
const RECONNECT_DELAYS_MS = [1_000, 2_000, 5_000, 10_000, 30_000];

/** Why the page isn't connected: its connection dropped, or why it couldn't connect. */
type Lost = "dropped" | Fault;

/** A connection to a Volume's Session, as the page shows it. */
type Connection =
  /** The Volume isn't one the user may use from the web. */
  | { readonly status: "unavailable" }
  /** With why the last attempt failed, or the connection before it dropped, if one did. */
  | { readonly status: "connecting"; readonly reason: Lost | null }
  | { readonly status: "connected"; readonly session: WebSocketSession }
  | { readonly status: "waiting"; readonly reason: Lost };

/**
 * A Volume's folder, over a Session that reconnects when it drops. The folder
 * stays on the page meanwhile, unless someone else signs in.
 */
function VolumePage({
  volume,
  path,
  navigate,
  hiddenFiles,
  uploading,
}: {
  readonly volume: string;
  readonly path: readonly string[];
  readonly navigate: Navigate;
  readonly hiddenFiles: HiddenFiles;
  /** Set while uploads are under way. */
  readonly uploading: { current: boolean };
}): JSX.Element {
  const [connection, setConnection] = useState<Connection>({ status: "connecting", reason: null });
  // Known from the check before each connection, and not shown until then.
  const [label, setLabel] = useState<string | null>(null);
  // Who the folder shown is for, once it has been connected to.
  const [shownTo, setShownTo] = useState<string | null>(null);
  // Whether the folder has something of the user's that outlasts a dropped
  // connection, which its view sets.
  const holding = useRef(false);
  // How the folder's view stands, which it says itself.
  const [standing, setStanding] = useState<Standing>("loading");
  // Counts renewals that said the folder may have missed changes, each of
  // which loads it again.
  const [reloads, setReloads] = useState(0);
  // Here rather than in the folder, so that uploads go on as the user moves
  // between the Volume's folders.
  const [items, setItems] = useState<readonly UploadItem[]>([]);
  const uploads = useMemo(() => new Uploads(chunkStore(volume), setItems), [volume]);
  useEffect(
    () => () => {
      uploads.stop();
      setItems([]);
    },
    [uploads],
  );
  const busy = unfinished(items);
  useEffect(() => {
    if (!busy) {
      return;
    }
    // The app asks whether to leave the Volume, and the browser whether to
    // leave the page.
    uploading.current = true;
    const ask = (event: BeforeUnloadEvent): void => {
      event.preventDefault();
    };
    addEventListener("beforeunload", ask);
    return () => {
      uploading.current = false;
      removeEventListener("beforeunload", ask);
    };
  }, [busy]);
  useEffect(() => {
    // A browser leaves the page to open a file dropped on it. The folder
    // takes those it can, and this stops the rest, such as before the first
    // Session, when there's no folder to take them.
    const refuse = (event: DragEvent): void => {
      if (bringsFiles(event) && !event.defaultPrevented) {
        event.preventDefault();
        if (event.dataTransfer !== null) {
          event.dataTransfer.dropEffect = "none";
        }
      }
    };
    document.addEventListener("dragover", refuse);
    document.addEventListener("drop", refuse);
    return () => {
      document.removeEventListener("dragover", refuse);
      document.removeEventListener("drop", refuse);
    };
  }, []);
  useEffect(() => {
    let stopped = false;
    // The current attempt's WebSocket, closed on leaving the page even while
    // its Hello is pending.
    let socket: WebSocket | null = null;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let attempt = 0;
    let stopRenewing = (): void => undefined;
    // The connected Session, closed with the page: that ends it, and drops
    // its listeners, at once, before the socket's close event arrives.
    let current: WebSocketSession | null = null;
    // The last Session, if it held Handles or was creating a file when its
    // connection dropped, for the next to take over: that releases the
    // Handles, and stops a call still on its way.
    let dropped: Resumable | null = null;
    // Who the last attempt was signed in as. Another tab can sign the browser
    // in as someone else, who didn't choose the files waiting to upload, nor
    // what's selected or typed.
    let email: string | null = null;
    const signedInAs = (account: Account): void => {
      const now = account.email;
      if (email !== null && email !== now) {
        uploads.changeAccount(now);
        setShownTo((before) => (before === null ? null : now));
      }
      email = now;
      setLabel(account.volumes.find((v) => v.id === volume)?.label ?? null);
    };
    // A page that goes with a Handle open would leave its file Locked for the
    // Session's grace (ADR 0040), as a browser closes its WebSocket with
    // another code. A page brought back reconnects.
    const onPageHide = (): void => {
      if (current?.resumable != null) {
        current.close();
      }
    };
    addEventListener("pagehide", onPageHide);
    const stop = (): void => {
      stopped = true;
      removeEventListener("pagehide", onPageHide);
      clearTimeout(timer);
      stopRenewing();
      current?.close();
      socket?.close();
    };
    // Why the page isn't connected, once it has tried.
    let reason: Lost | null = null;
    const connect = (): void => {
      setConnection({ status: "connecting", reason });
      // The WebSocket can't say why it was refused, so check first that the
      // browser is signed in and the Volume is one the user may use, rather
      // than retry one that never will. The check also renews the sign-in,
      // which the WebSocket upgrade doesn't, so it's made before each attempt.
      fetchAccount().then(
        (account) => {
          if (stopped) {
            return;
          }
          signedInAs(account);
          if (account.volumes.some((v) => v.id === volume)) {
            open();
          } else {
            stop();
            setConnection({ status: "unavailable" });
          }
        },
        (err: unknown) => {
          if (stopped) {
            return;
          }
          if (err instanceof SignedOut) {
            stop();
            signIn();
            return;
          }
          retry(faultOf(err));
        },
      );
    };
    const open = (): void => {
      const ws = new WebSocket(sessionUrl(location, volume));
      socket = ws;
      WebSocketSession.open(ws, machineName(navigator.userAgent), (id) => renewSession(volume, id), dropped).then(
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
            if (!stopped && socket === ws) {
              stop();
              signIn();
            }
          });
          s.onCachesStale(() => {
            if (!stopped && socket === ws) {
              setReloads((n) => n + 1);
            }
          });
          stopRenewing = keepRenewed(s, browserPage());
          s.onClose(() => {
            current = null;
            dropped = s.resumable;
            uploads.connect(null);
            if (!stopped) {
              retry("dropped");
            }
          });
          const show = (): void => {
            if (stopped || current !== s) {
              return;
            }
            reason = null;
            setShownTo(email);
            setConnection({ status: "connected", session: s });
            uploads.connect(s);
          };
          if (!holding.current && uploads.items.every(({ state }) => state.status === "done")) {
            show();
          } else {
            // The browser can have signed in as someone else since the check
            // before this Session, which may then be either's. So it's asked
            // again before the Session takes what's left from before it:
            // uploads, the selection and an open dialog. If it has, the page
            // reconnects, for a Session that's theirs.
            fetchAccount().then(
              (account) => {
                if (stopped || current !== s) {
                  return;
                }
                const same = account.email === email;
                signedInAs(account);
                if (same) {
                  show();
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
      setConnection({ status: "waiting", reason: why });
      timer = setTimeout(connect, RECONNECT_DELAYS_MS[Math.min(attempt, RECONNECT_DELAYS_MS.length - 1)]);
      attempt++;
    };
    connect();
    return stop;
  }, [volume, uploads]);

  useEffect(() => {
    document.title = [path.at(-1), label, "FlareFS"].filter((part) => part != null).join(" · ");
  }, [label, path]);

  // The folder's view keeps the focus while it's here. It goes when someone
  // else signs in, or the Volume is no longer one the user may use.
  useFocusLost(".toolbar, .listing, .trouble, dialog", focusHeading);
  const page = useRef<HTMLElement>(null);
  useFocusClear(page);

  // Until there's a folder to show, why the page isn't connected, if it has
  // tried. The same between one attempt and the next, so that it's said once.
  const failing = shownTo === null && (connection.status === "waiting" || connection.status === "connecting") ? connection.reason : null;
  const down = failing !== null || (connection.status !== "unavailable" && shownTo !== null && (standing === "down" || standing === "down-listed"));
  const waiting =
    connection.status === "unavailable" || failing !== null ? null : shownTo === null ? "Connecting…" : standing === "loading" ? "Loading…" : null;
  // Each folder loads afresh, but whichever is opened, connecting is one wait.
  const lasting = useLasting(waiting === "Loading…" ? `${waiting} ${path.join("/")}` : waiting);
  const back = useBack(down, lasting) && connection.status === "connected";

  return (
    <main ref={page}>
      <nav class="crumbs" aria-label="Folders">
        <Link href="/" navigate={navigate}>
          Volumes
        </Link>
        {label === null || path.length === 0 ? null : (
          <>
            <span aria-hidden="true">›</span>
            <Link href={folderHref(volume, [])} navigate={navigate}>
              {label}
            </Link>
          </>
        )}
        {path.slice(0, -1).map((name, i) => (
          <Fragment key={i}>
            <span aria-hidden="true">›</span>
            <Link href={folderHref(volume, path.slice(0, i + 1))} navigate={navigate}>
              {name}
            </Link>
          </Fragment>
        ))}
        <span aria-hidden="true">›</span>
        {/* The same element from the start, so that it keeps the focus as the
            label comes. A new one for each folder, so that moving to it is a
            change of focus even from the last one's. */}
        <h1 key={path.join("/")} tabIndex={-1} aria-current="page">
          {path.at(-1) ?? label ?? "Volume"}
        </h1>
      </nav>
      <Status waiting={waiting} lasting={lasting}>
        {failing !== null ? (
          <p>{failing === "dropped" ? "The connection dropped." : "This Volume couldn't be opened."} Reconnecting…</p>
        ) : down ? (
          <p class="notice">
            <strong>The connection dropped.</strong> Reconnecting…
            {/* An element of its own, as one that goes isn't announced, and
                text that changes is. */}
            {standing === "down-listed" ? <span> You can't make changes until it's back, and this list may be out of date.</span> : null}
          </p>
        ) : back ? (
          <p class="hidden">{CONNECTED}</p>
        ) : null}
      </Status>
      {failing === null || failing === "dropped" ? null : <p class="support">{reasonFor(failing, "connecting to a Volume")}</p>}
      {connection.status === "unavailable" ? (
        <p role="alert">This Volume doesn't exist, or isn't on the web for you.</p>
      ) : shownTo !== null ? (
        // Afresh for each person, so that nothing of the last one's is left.
        <FolderView
          key={shownTo}
          session={connection.status === "connected" ? connection.session : null}
          reloads={reloads}
          holding={holding}
          onStanding={setStanding}
          label={label ?? ""}
          volume={volume}
          path={path}
          navigate={navigate}
          hiddenFiles={hiddenFiles}
          upload={(folder, files) => {
            uploads.add(folder, files);
          }}
        />
      ) : null}
      <UploadList uploads={uploads} items={items} />
    </main>
  );
}

/** The dialog open over a listing, with what it changes, as picked when it opened. */
type OpenDialog =
  | { readonly kind: "new-folder" }
  | { readonly kind: "rename"; readonly item: Item }
  | { readonly kind: "move"; readonly items: readonly Item[] }
  | { readonly kind: "delete"; readonly items: readonly Item[] };

/** How a folder's view stands: `down` while the connection is, or until the folder is read again after it, and `down-listed` if it shows a listing meanwhile. */
type Standing = "loading" | "settled" | "down" | "down-listed";

/** What a folder's view shows, and the Session it was read on. */
interface Listing {
  readonly state: FolderState;
  readonly readOn: WebSocketSession | null;
  /** Whether it's being read because the user chose to try again. */
  readonly retrying?: boolean;
}

const UNREAD: Listing = { state: { status: "loading" }, readOn: null };

/**
 * A folder's listing, sorted as the user picks and kept up to date, without
 * its hidden files unless the user asks for them. The user picks items to
 * rename, move or delete, each through a dialog, and chooses files to upload
 * to it, or drags them onto it or a folder in it. While the connection is
 * down everything stays as it was, but nothing can be changed.
 */
function FolderView({
  session,
  reloads,
  holding,
  onStanding,
  label,
  volume,
  path,
  navigate,
  hiddenFiles,
  upload,
}: {
  /** `null` while the connection is down. */
  readonly session: WebSocketSession | null;
  /** Changes when the folder may have missed changes, and is to be read again. */
  readonly reloads: number;
  /** Set while something is selected or a dialog is open. */
  readonly holding: { current: boolean };
  /** Told how the view stands, for the page's status messages. */
  readonly onStanding: (standing: Standing) => void;
  readonly label: string;
  readonly volume: string;
  readonly path: readonly string[];
  readonly navigate: Navigate;
  readonly hiddenFiles: HiddenFiles;
  /** Uploads files to the folder with this path. */
  readonly upload: (folder: readonly string[], files: readonly File[]) => void;
}): JSX.Element {
  // What's shown, and the Session it was read on: `null` until it's read.
  const [{ state, readOn, retrying = false }, setListing] = useState<Listing>(UNREAD);
  // Counts the times the user has tried again to read a folder.
  const [tries, setTries] = useState(0);
  const [sort, setSort] = useState<Sort>({ key: "name", descending: false });
  const [selected, setSelected] = useState<ReadonlySet<bigint>>(new Set());
  const key = path.join("/");
  // The dialog open, and the folder it's for. It goes in the same render as
  // that folder: closed any later, it would take the focus from the heading of
  // the next.
  const [opened, setOpened] = useState<{ readonly dialog: OpenDialog; readonly folder: string } | null>(null);
  const dialog = opened?.folder === key ? opened.dialog : null;
  const picker = useRef<HTMLInputElement>(null);
  // Where files dragged over the page would go: this folder, or one in it.
  const [target, setTarget] = useState<"here" | bigint | null>(null);
  // Why what the user last dropped or chose wasn't all taken for upload.
  const [refused, setRefused] = useState<string | null>(null);
  // Layout effects, this and the next, so that what was in the last folder is
  // gone before a key or a click can reach it: other effects run only after
  // the next paint.
  useLayoutEffect(() => {
    setListing(UNREAD);
    setSelected(new Set());
    setOpened(null);
    setRefused(null);
  }, [key]);
  useLayoutEffect(() => {
    if (session === null) {
      return;
    }
    // What's shown stays until this one has read the folder.
    let read = false;
    const folder = new Folder(session, path, (state) => {
      setListing({ state, readOn: session });
      if (!read && state.status === "ready") {
        // What went meanwhile isn't selected if it comes back.
        const here = new Set(state.entries.map((e) => e.id));
        setSelected((before) => new Set([...before].filter((id) => here.has(id))));
      }
      read = true;
    });
    void folder.start();
    return () => {
      folder.stop();
    };
    // The path's joined form stands for the path, which is a new array on
    // each render.
  }, [session, key, reloads, tries]);
  // The connection is down, or is back and the listing isn't up to date yet.
  const down = session === null || (readOn !== null && readOn !== session);
  const standing: Standing = down ? (state.status === "ready" ? "down-listed" : "down") : state.status === "loading" ? "loading" : "settled";
  // A layout effect, so that the page's message changes before the next paint.
  useLayoutEffect(() => {
    onStanding(standing);
  }, [standing]);
  const through: Through =
    session === null || down
      ? { session: null, down: true, why: "The connection dropped. Reconnecting…" }
      : state.status === "failed"
        ? { session: null, down: false, why: "This folder couldn't be listed, so nothing can be changed in it now." }
        : { session };
  const holds = selected.size > 0 || dialog !== null;
  useLayoutEffect(() => {
    holding.current = holds;
    return () => {
      holding.current = false;
    };
  }, [holds]);
  // Files dropped anywhere on the page go in this folder, as a browser would
  // otherwise leave the page to open them.
  const ready = !down && state.status === "ready" && dialog === null;
  const drop = (event: DragEvent, folder: readonly string[]): void => {
    event.preventDefault();
    setTarget(null);
    if (ready) {
      const { files, folders } = droppedFiles(event.dataTransfer);
      setRefused(folders ? "Folders can't be uploaded, only files." : null);
      if (files.length > 0) {
        upload(folder, files);
      }
    }
  };
  // A layout effect, so the listeners change with the folder: an effect runs
  // only after the next paint, and a file dropped just as the connection goes
  // would be taken for upload (#625).
  useLayoutEffect(() => {
    const onDragOver = (event: DragEvent): void => {
      if (bringsFiles(event)) {
        event.preventDefault();
        if (event.dataTransfer !== null) {
          event.dataTransfer.dropEffect = ready ? "copy" : "none";
        }
        setTarget(ready ? "here" : null);
      }
    };
    const onDragLeave = (event: DragEvent): void => {
      // Only on leaving the page, not one element for another.
      if (event.relatedTarget === null) {
        setTarget(null);
      }
    };
    const onDrop = (event: DragEvent): void => {
      if (bringsFiles(event)) {
        drop(event, path);
      }
    };
    document.addEventListener("dragover", onDragOver);
    document.addEventListener("dragleave", onDragLeave);
    document.addEventListener("drop", onDrop);
    return () => {
      document.removeEventListener("dragover", onDragOver);
      document.removeEventListener("dragleave", onDragLeave);
      document.removeEventListener("drop", onDrop);
    };
  }, [key, ready]);
  const { shown, show } = hiddenFiles;
  const entries = useMemo(
    () => (state.status === "ready" ? sortEntries(shown ? state.entries : state.entries.filter((e) => !isHidden(e)), sort) : []),
    [state, sort, shown],
  );
  // Only what's listed counts as selected, so nothing out of sight is changed.
  const picked = entries.filter((e) => selected.has(e.id));
  const table = useRef<HTMLTableElement>(null);
  // The rows and the selection as last shown with no dialog open. What a
  // dialog changes is gone from the listing by the time it closes.
  const lastShown = useRef<{ readonly entries: readonly Entry[]; readonly picked: readonly Entry[] }>({ entries: [], picked: [] });
  /**
   * Puts the focus on the row that's now where `gone` was, or the last one if
   * it was after them all, or the heading if there's none. On its tick box
   * rather than its link, so that an Enter meant for what was there opens
   * nothing.
   */
  const focusNear = (gone: Entry | undefined): void => {
    const others = entries.filter((e) => e.id !== gone?.id);
    const at = gone === undefined ? -1 : sortEntries([...others, gone], sort).indexOf(gone);
    const near = entries[Math.min(at, entries.length - 1)];
    const box = near === undefined ? null : table.current?.querySelector<HTMLElement>(`tr[data-id="${near.id.toString()}"] input`);
    if (box == null) {
      focusHeading();
    } else {
      box.focus();
    }
  };
  // A row takes the focus with it when it goes, and so do the toolbar's
  // buttons for what's selected. Try again goes once there's a listing.
  useFocusLost(".toolbar, .listing, .trouble", (had) => {
    const id = had.closest<HTMLElement>("tr[data-id]")?.dataset.id;
    focusNear(id === undefined ? lastShown.current.picked.at(-1) : lastShown.current.entries.find((e) => e.id.toString() === id));
  });
  const wasOpen = useRef(false);
  useLayoutEffect(() => {
    // A dialog gives the focus back to the button that opened it, unless that
    // has gone, as after a delete.
    if (wasOpen.current && dialog === null && document.activeElement === document.body) {
      focusNear(lastShown.current.picked.at(-1));
    }
    wasOpen.current = dialog !== null;
    if (dialog === null) {
      lastShown.current = { entries, picked };
    }
  });
  /** Opens a dialog to change something, unless the connection is down. */
  const openDialog = (wanted: OpenDialog): void => {
    if (!down) {
      setOpened({ dialog: wanted, folder: key });
    }
  };
  const close = (): void => {
    setOpened(null);
  };
  const listed = state.status === "ready" ? state.entries : [];
  // Shown whatever the listing's state, so that a dialog outlives a reload.
  const open =
    dialog === null ? null : <Fragment key="dialog">{dialogOver(dialog, { through, label, path, listed, showHidden: shown, onClose: close })}</Fragment>;

  // The same three children whatever the state, so that an open dialog stays
  // where it is in the document: moving it would close it. The first is the
  // toolbar only when there's a listing. Otherwise it holds just the number
  // selected, empty, as a status message has to be there before its text.
  const page = (listing: JSX.Element | null, tools: { readonly buttons: JSX.Element; readonly others: JSX.Element } | null = null): JSX.Element => (
    <>
      <div class={tools === null ? undefined : "toolbar"}>
        {/* Off with aria-disabled while the connection is down, as a button
            that's disabled loses the focus. */}
        <div {...(tools === null ? {} : { role: "toolbar", "aria-label": "Changes", class: "buttons" })}>
          <span role="status" class="count">
            {picked.length === 0 ? null : `${String(picked.length)} selected`}
          </span>
          {tools?.buttons}
        </div>
        {tools?.others}
      </div>
      {listing}
      {open}
    </>
  );

  const trouble = (fault: Fault | null): JSX.Element => (
    <Trouble
      message="This folder couldn't be listed. Try again in a minute."
      reason={fault === null ? null : reasonFor(fault, "listing a folder")}
      // Once the connection is back, the folder is read again anyway.
      off={down || retrying}
      onRetry={() => {
        setListing({ ...UNREAD, retrying: true });
        setTries((n) => n + 1);
      }}
    />
  );

  switch (state.status) {
    case "loading":
      if (retrying) {
        return page(trouble(null));
      }
      // The page says so with its status messages, unless they say that the
      // connection is down.
      return page(down ? <p>Loading…</p> : null);
    case "missing":
      return page(<p role="alert">This folder doesn't exist, or has been moved or deleted.</p>);
    case "failed":
      return page(trouble(state.fault));
    case "ready":
      break;
    default: {
      const unhandled: never = state;
      throw new Error(`unhandled state ${JSON.stringify(unhandled)}`);
    }
  }

  const header = (k: SortKey, title: string, className: string): JSX.Element => (
    <th class={className} aria-sort={sort.key === k ? (sort.descending ? "descending" : "ascending") : "none"}>
      <button
        type="button"
        onClick={() => {
          setSort({ key: k, descending: sort.key === k && !sort.descending });
        }}
      >
        {title}
        {sort.key === k ? (sort.descending ? " ↓" : " ↑") : ""}
      </button>
    </th>
  );
  const buttons = (
    <>
      {/* Keyed, so that one set's buttons never become the other's under
          the focus. */}
      {picked.length === 0 ? (
        <Fragment key="folder">
          <button
            type="button"
            aria-disabled={down}
            onClick={() => {
              openDialog({ kind: "new-folder" });
            }}
          >
            New folder
          </button>
          <button
            type="button"
            aria-disabled={down}
            onClick={() => {
              if (!down) {
                picker.current?.click();
              }
            }}
          >
            Upload
          </button>
        </Fragment>
      ) : (
        <Fragment key="selection">
          {picked.length === 1
            ? itemsIn(path, picked).map((item) => (
                <button
                  key="rename"
                  type="button"
                  aria-disabled={down}
                  onClick={() => {
                    openDialog({ kind: "rename", item });
                  }}
                >
                  Rename
                </button>
              ))
            : null}
          <button
            type="button"
            aria-disabled={down}
            onClick={() => {
              openDialog({ kind: "move", items: itemsIn(path, picked) });
            }}
          >
            Move
          </button>
          <button
            type="button"
            aria-disabled={down}
            class="danger"
            onClick={() => {
              openDialog({ kind: "delete", items: itemsIn(path, picked) });
            }}
          >
            Delete
          </button>
        </Fragment>
      )}
    </>
  );
  const others = (
    <>
      {/* It takes any kind of file, so a phone offers its photo library too. */}
      <input
        ref={picker}
        type="file"
        multiple
        hidden
        aria-label="Files to upload"
        onChange={(event) => {
          if (down) {
            // It was open when the connection dropped.
            setRefused("Those files weren't uploaded, as the connection dropped. Choose them again once it's back.");
          } else {
            setRefused(null);
            upload(path, [...(event.currentTarget.files ?? [])]);
          }
          // So that choosing the same file again is a change.
          event.currentTarget.value = "";
        }}
      />
      <label class="show-hidden">
        <input
          type="checkbox"
          checked={shown}
          onChange={(event) => {
            show(event.currentTarget.checked);
          }}
        />
        Show hidden files
      </label>
    </>
  );
  return page(
    <>
      {refused === null ? null : <p role="alert">{refused}</p>}
      <table ref={table} class={`listing${target === "here" ? " target" : ""}${down ? " stale" : ""}`}>
        <thead>
          <tr>
            <th class="select">
              <input
                type="checkbox"
                aria-label="Select all"
                disabled={entries.length === 0}
                checked={entries.length > 0 && picked.length === entries.length}
                indeterminate={picked.length > 0 && picked.length < entries.length}
                onChange={(event) => {
                  setSelected(new Set(event.currentTarget.checked ? entries.map((e) => e.id) : []));
                }}
              />
            </th>
            {header("name", "Name", "name")}
            {header("date", "Modified", "date")}
            {header("size", "Size", "size")}
            <th class="actions">
              <span class="hidden">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {entries.length === 0 ? (
            <tr>
              <td colSpan={5} class="empty">
                {state.entries.length === 0 ? "This folder is empty." : "This folder has only hidden items."}
              </td>
            </tr>
          ) : (
            entries.map((e) => (
              <Row
                key={e.id.toString()}
                entry={e}
                volume={volume}
                path={path}
                navigate={navigate}
                target={target === e.id}
                onDragOver={(event) => {
                  if (ready && bringsFiles(event)) {
                    event.preventDefault();
                    // Before the page's own, which would take it for this folder.
                    event.stopPropagation();
                    setTarget(e.id);
                  }
                }}
                onDrop={(event) => {
                  if (bringsFiles(event)) {
                    event.stopPropagation();
                    drop(event, [...path, e.name]);
                  }
                }}
                selected={selected.has(e.id)}
                select={(on) => {
                  setSelected((before) => {
                    const next = new Set(before);
                    if (on) {
                      next.add(e.id);
                    } else {
                      next.delete(e.id);
                    }
                    return next;
                  });
                }}
              />
            ))
          )}
        </tbody>
      </table>
    </>,
    { buttons, others },
  );
}

/** The dialog that `dialog` says is open. */
function dialogOver(
  dialog: OpenDialog,
  over: {
    readonly through: Through;
    readonly label: string;
    readonly path: readonly string[];
    /** What the folder holds now, hidden files included. */
    readonly listed: readonly Entry[];
    readonly showHidden: boolean;
    readonly onClose: () => void;
  },
): JSX.Element {
  const { through, label, path, listed, showHidden, onClose } = over;
  switch (dialog.kind) {
    case "new-folder":
      return <NewFolderDialog through={through} path={path} onClose={onClose} />;
    case "rename":
      return <RenameDialog through={through} item={dialog.item} listed={listed} onClose={onClose} />;
    case "move":
      return <MoveDialog through={through} label={label} from={path} items={dialog.items} showHidden={showHidden} onClose={onClose} />;
    case "delete":
      return <DeleteDialog through={through} items={dialog.items} onClose={onClose} />;
    default: {
      const unhandled: never = dialog;
      throw new Error(`unhandled dialog ${JSON.stringify(unhandled)}`);
    }
  }
}

/** One file or folder in a listing. */
function Row({
  entry,
  volume,
  path,
  navigate,
  target,
  onDragOver,
  onDrop,
  selected,
  select,
}: {
  readonly entry: Entry;
  readonly volume: string;
  readonly path: readonly string[];
  readonly navigate: Navigate;
  /** Whether files dragged over the page would go in it. */
  readonly target: boolean;
  /** Called as files are dragged over a folder, and dropped on it. */
  readonly onDragOver: (event: DragEvent) => void;
  readonly onDrop: (event: DragEvent) => void;
  readonly selected: boolean;
  readonly select: (selected: boolean) => void;
}): JSX.Element {
  const folder = entry.kind === Kind.FOLDER;
  const href = folder ? folderHref(volume, [...path, entry.name]) : fileHref(volume, entry.id);
  const modified = formatTime(entry.writtenNs);
  const size = folder ? "" : formatSize(entry.size);
  return (
    <tr data-id={entry.id.toString()} class={`${folder ? "folder" : "file"}${target ? " target" : ""}`} {...(folder ? { onDragOver, onDrop } : {})}>
      <td class="select">
        <input
          type="checkbox"
          aria-label={`Select ${entry.name}`}
          checked={selected}
          onChange={(event) => {
            select(event.currentTarget.checked);
          }}
        />
      </td>
      <td class="name">
        {folder ? (
          <Link href={href} navigate={navigate}>
            <span class="icon" aria-hidden="true">
              📁
            </span>
            {entry.name}
          </Link>
        ) : (
          <a href={href} target="_blank" rel="noopener noreferrer">
            <span class="icon" aria-hidden="true">
              📄
            </span>
            {entry.name}
          </a>
        )}
        <span class="details">{folder ? modified : `${modified} · ${size}`}</span>
      </td>
      <td class="date">{modified}</td>
      <td class="size">{size}</td>
      <td class="actions">
        {folder ? null : (
          <a href={href} download={entry.name} aria-label={`Download ${entry.name}`} title="Download">
            ⬇
          </a>
        )}
      </td>
    </tr>
  );
}

/** A link within the app: a plain click moves without loading the page again. */
function Link({
  href,
  navigate,
  children,
}: {
  readonly href: string;
  readonly navigate: Navigate;
  readonly children: JSX.Element | string | (JSX.Element | string)[];
}): JSX.Element {
  return (
    <a
      href={href}
      onClick={(event) => {
        if (event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey) {
          event.preventDefault();
          navigate(href);
        }
      }}
    >
      {children}
    </a>
  );
}
