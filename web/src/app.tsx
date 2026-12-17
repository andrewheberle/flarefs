import { useEffect, useMemo, useState } from "preact/hooks";
import { Fragment, type JSX } from "preact";
import { SignedOut, fetchAccount, renewSession, signIn, type Account } from "./api";
import { Folder, type FolderState } from "./folder";
import { formatSize, formatTime } from "./format";
import { Kind, type Entry } from "./gen/flarefs/v1/flarefs_pb";
import { isHidden, loadShowHidden, saveShowHidden } from "./hidden";
import { fileHref, folderHref, routeOf, sessionUrl, type Route } from "./routes";
import { browserPage, keepRenewed } from "./renew";
import { WebSocketSession, machineName } from "./session";
import { sortEntries, type Sort, type SortKey } from "./sort";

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
  useEffect(() => {
    const onPop = (): void => {
      setRoute(routeOf(location.pathname));
    };
    addEventListener("popstate", onPop);
    return () => {
      removeEventListener("popstate", onPop);
    };
  }, []);
  const navigate: Navigate = (href) => {
    history.pushState(null, "", href);
    setRoute(routeOf(location.pathname));
  };

  switch (route.page) {
    case "start":
      return <StartPage navigate={navigate} />;
    case "folder":
      return <VolumePage volume={route.volume} path={route.path} navigate={navigate} hiddenFiles={hiddenFiles} />;
    case "unknown":
      return (
        <main>
          <p>There's nothing here.</p>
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

/** The Volumes the user may use. */
function StartPage({ navigate }: { readonly navigate: Navigate }): JSX.Element {
  const [account, setAccount] = useState<Account | null>(null);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    document.title = "FlareFS";
    fetchAccount().then(setAccount, (err: unknown) => {
      if (err instanceof SignedOut) {
        signIn();
        return;
      }
      setError(err instanceof Error ? err.message : String(err));
    });
  }, []);

  if (error !== null) {
    return (
      <main>
        <p role="alert">Couldn't load your Volumes: {error}</p>
      </main>
    );
  }
  if (account === null) {
    return (
      <main>
        <p>Loading…</p>
      </main>
    );
  }
  return (
    <main>
      <header class="bar">
        <h1>Your Volumes</h1>
        <span class="who">{account.email}</span>
        <form method="post" action="/logout" class="signout">
          <button type="submit">Sign out</button>
        </form>
      </header>
      {account.volumes.length === 0 ? (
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

/** How long to wait before each reconnect, in turn, then the last again. */
const RECONNECT_DELAYS_MS = [1_000, 2_000, 5_000, 10_000, 30_000];

/** A connection to a Volume's Session, as the page shows it. */
type Connection =
  /** The Volume isn't one the user may use from the web. */
  | { readonly status: "unavailable" }
  | { readonly status: "connecting" }
  | { readonly status: "connected"; readonly session: WebSocketSession }
  | { readonly status: "waiting"; readonly reason: string };

/** A Volume's folder, over a Session that reconnects when it drops. */
function VolumePage({
  volume,
  path,
  navigate,
  hiddenFiles,
}: {
  readonly volume: string;
  readonly path: readonly string[];
  readonly navigate: Navigate;
  readonly hiddenFiles: HiddenFiles;
}): JSX.Element {
  const [connection, setConnection] = useState<Connection>({ status: "connecting" });
  // Counts renewals that said the folder may have missed changes, each of
  // which loads it again.
  const [reloads, setReloads] = useState(0);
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
    const stop = (): void => {
      stopped = true;
      clearTimeout(timer);
      stopRenewing();
      current?.close();
      socket?.close();
    };
    const connect = (): void => {
      setConnection({ status: "connecting" });
      // The WebSocket can't say why it was refused, so check first that the
      // browser is signed in and the Volume is one the user may use, rather
      // than retry one that never will. The check also renews the sign-in,
      // which the WebSocket upgrade doesn't, so it's made before each attempt.
      fetchAccount().then(
        (account) => {
          if (stopped) {
            return;
          }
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
          retry(err instanceof Error ? err.message : String(err));
        },
      );
    };
    const open = (): void => {
      const ws = new WebSocket(sessionUrl(location, volume));
      socket = ws;
      WebSocketSession.open(ws, machineName(navigator.userAgent), (id) => renewSession(volume, id)).then(
        (s) => {
          if (stopped) {
            s.close();
            return;
          }
          attempt = 0;
          current = s;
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
          setConnection({ status: "connected", session: s });
          s.onClose(() => {
            if (!stopped) {
              retry("The connection dropped.");
            }
          });
        },
        (err: unknown) => {
          if (!stopped) {
            retry(err instanceof Error ? err.message : String(err));
          }
        },
      );
    };
    const retry = (reason: string): void => {
      setConnection({ status: "waiting", reason });
      timer = setTimeout(connect, RECONNECT_DELAYS_MS[Math.min(attempt, RECONNECT_DELAYS_MS.length - 1)]);
      attempt++;
    };
    connect();
    return stop;
  }, [volume]);

  const label = connection.status === "connected" ? connection.session.label : volume;
  useEffect(() => {
    document.title = path.length === 0 ? `${label} · FlareFS` : `${path[path.length - 1] ?? ""} · ${label} · FlareFS`;
  }, [label, path]);

  return (
    <main>
      <nav class="crumbs" aria-label="Folders">
        <Link href="/" navigate={navigate}>
          Volumes
        </Link>
        <span aria-hidden="true">›</span>
        {path.length === 0 ? (
          <span aria-current="page">{label}</span>
        ) : (
          <Link href={folderHref(volume, [])} navigate={navigate}>
            {label}
          </Link>
        )}
        {path.map((name, i) => (
          <Fragment key={i}>
            <span aria-hidden="true">›</span>
            {i === path.length - 1 ? (
              <span aria-current="page">{name}</span>
            ) : (
              <Link href={folderHref(volume, path.slice(0, i + 1))} navigate={navigate}>
                {name}
              </Link>
            )}
          </Fragment>
        ))}
      </nav>
      {connection.status === "connected" ? (
        <FolderView key={reloads} session={connection.session} volume={volume} path={path} navigate={navigate} hiddenFiles={hiddenFiles} />
      ) : connection.status === "unavailable" ? (
        <p role="alert">This Volume doesn't exist, or isn't on the web for you.</p>
      ) : connection.status === "connecting" ? (
        <p>Connecting…</p>
      ) : (
        <p role="status">{connection.reason} Reconnecting…</p>
      )}
    </main>
  );
}

/**
 * A folder's listing, sorted as the user picks and kept up to date, without
 * its hidden files unless the user asks for them.
 */
function FolderView({
  session,
  volume,
  path,
  navigate,
  hiddenFiles,
}: {
  readonly session: WebSocketSession;
  readonly volume: string;
  readonly path: readonly string[];
  readonly navigate: Navigate;
  readonly hiddenFiles: HiddenFiles;
}): JSX.Element {
  const [state, setState] = useState<FolderState>({ status: "loading" });
  const [sort, setSort] = useState<Sort>({ key: "name", descending: false });
  const key = path.join("/");
  useEffect(() => {
    const folder = new Folder(session, path, setState);
    setState(folder.current);
    void folder.start();
    return () => {
      folder.stop();
    };
    // The path's joined form stands for the path, which is a new array on
    // each render.
  }, [session, key]);
  const { shown, show } = hiddenFiles;
  const entries = useMemo(
    () => (state.status === "ready" ? sortEntries(shown ? state.entries : state.entries.filter((e) => !isHidden(e)), sort) : []),
    [state, sort, shown],
  );

  switch (state.status) {
    case "loading":
      return <p>Loading…</p>;
    case "missing":
      return <p role="alert">This folder doesn't exist, or has been moved or deleted.</p>;
    case "failed":
      return <p role="alert">Couldn't list this folder: {state.error}</p>;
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
  return (
    <>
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
      <table class="listing">
        <thead>
          <tr>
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
              <td colSpan={4} class="empty">
                {state.entries.length === 0 ? "This folder is empty." : "This folder has only hidden items."}
              </td>
            </tr>
          ) : (
            entries.map((e) => <Row key={e.id.toString()} entry={e} volume={volume} path={path} navigate={navigate} />)
          )}
        </tbody>
      </table>
    </>
  );
}

/** One file or folder in a listing. */
function Row({
  entry,
  volume,
  path,
  navigate,
}: {
  readonly entry: Entry;
  readonly volume: string;
  readonly path: readonly string[];
  readonly navigate: Navigate;
}): JSX.Element {
  const folder = entry.kind === Kind.FOLDER;
  const href = folder ? folderHref(volume, [...path, entry.name]) : fileHref(volume, entry.id);
  const modified = formatTime(entry.writtenNs);
  const size = folder ? "" : formatSize(entry.size);
  return (
    <tr class={folder ? "folder" : "file"}>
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
