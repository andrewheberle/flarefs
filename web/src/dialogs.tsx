import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import type { ComponentChildren, JSX } from "preact";
import { reasonFor } from "./fault";
import { useFocusLost } from "./focus";
import { Folder, type FolderState } from "./folder";
import { Kind, type Entry } from "./gen/flarefs/v1/flarefs_pb";
import { isHidden } from "./hidden";
import { changeProblem, checkProblem, createProblem, failuresTitle, moveItems, planDelete, runDelete, unanswered, type DeletePlan, type Failure, type Item } from "./operations";
import { Patience, type VolumeSession } from "./session";
import { sortEntries } from "./sort";
import { CONNECTED, useBack } from "./status";

/** The **Session** a dialog makes its change through, or `why` it can't be made now, such as while the connection is `down`. */
export type Through = { readonly session: VolumeSession } | { readonly session: null; readonly down: boolean; readonly why: string };

/** How many names or failures a dialog lists before it only counts the rest. */
const LISTED = 10;

/**
 * A signal that aborts once the component is no longer rendered, for work
 * that outlives its dialog: it starts nothing more, and doesn't call
 * `onClose`, which would close whatever dialog is open by then.
 */
function useClosedSignal(): AbortSignal {
  const abort = useMemo(() => new AbortController(), []);
  // A layout effect, as Preact runs the cleanup of others only after the next
  // paint, by when a move could have started another item.
  useLayoutEffect(
    () => () => {
      abort.abort();
    },
    [],
  );
  return abort.signal;
}

/**
 * A modal dialog, open for as long as it's rendered. Escape closes it.
 * However it closes, focus goes back to what had it before, if that's still
 * there.
 */
function Dialog({
  title,
  onClose,
  children,
}: {
  readonly title: string;
  readonly onClose: () => void;
  readonly children: ComponentChildren;
}): JSX.Element {
  const ref = useRef<HTMLDialogElement>(null);
  const removed = useRef(false);
  // As it's rendered, not after the next paint, so that keys typed straight
  // after the click that opened it reach it.
  useLayoutEffect(() => {
    const dialog = ref.current;
    dialog?.showModal();
    return () => {
      // Closed before it's removed, as only closing gives focus back. Its
      // close event comes later, and isn't the user closing it.
      removed.current = true;
      dialog?.close();
    };
  }, []);
  return (
    <dialog
      ref={ref}
      aria-label={title}
      onClose={() => {
        if (!removed.current) {
          onClose();
        }
      }}
    >
      <h2>{title}</h2>
      {children}
    </dialog>
  );
}

/**
 * What a dialog can do: **Cancel**, and the button that makes its change, last.
 * While `off` that button does nothing, but keeps the focus, which a disabled
 * one loses. While there's no Session to change anything `through`, they say why.
 */
function Choices({
  cancel,
  onCancel,
  through,
  off,
  children: label,
  danger = false,
  onAct,
}: {
  readonly cancel: string;
  readonly onCancel: () => void;
  readonly through: Through;
  /** Whether it's off for a reason of the dialog's own. */
  readonly off: boolean;
  readonly children: string;
  readonly danger?: boolean;
  /** Makes the change. Without it the button submits the form it's in, which checks for itself. */
  readonly onAct?: () => void;
}): JSX.Element {
  const back = useBack(through.session === null && through.down);
  return (
    <>
      {/* Here from the start, as some screen readers miss a message that comes
          along with its element. They don't hear the page's own, behind the
          dialog. */}
      <div role="status">
        {through.session === null ? <p>{through.why}</p> : back ? <p class="hidden">{CONNECTED}</p> : null}
      </div>
      <div class="choices">
        <button type="button" onClick={onCancel}>
          {cancel}
        </button>
        <button
          type={onAct === undefined ? "submit" : "button"}
          class={danger ? "danger" : undefined}
          aria-disabled={through.session === null || off}
          onClick={() => {
            if (through.session !== null && !off) {
              onAct?.();
            }
          }}
        >
          {label}
        </button>
      </div>
    </>
  );
}

/** A dialog that asks for a name, and stays open with the reason if it's refused. */
function NameDialog({
  through,
  title,
  initial,
  submitLabel,
  submit,
  onClose,
}: {
  readonly through: Through;
  readonly title: string;
  readonly initial: string;
  readonly submitLabel: string;
  /** Uses the name, and returns why it couldn't, or `null` once it's done. */
  readonly submit: (session: VolumeSession, name: string) => Promise<string | null>;
  readonly onClose: () => void;
}): JSX.Element {
  const { session } = through;
  const input = useRef<HTMLInputElement>(null);
  const [name, setName] = useState(initial);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const closed = useClosedSignal();
  // After the dialog's own, which opens it.
  useLayoutEffect(() => {
    // The name without its extension, which a rename usually keeps.
    const dot = initial.lastIndexOf(".");
    input.current?.focus();
    input.current?.setSelectionRange(0, dot > 0 ? dot : initial.length);
  }, [initial]);
  // Never valid at the end of a name (ADR 0011), and phone keyboards add them.
  const wanted = name.trimEnd();
  return (
    <Dialog title={title} onClose={onClose}>
      <form
        onSubmit={(event) => {
          event.preventDefault();
          if (session === null || busy || wanted === "") {
            return;
          }
          setBusy(true);
          setProblem(null);
          void submit(session, wanted).then((why) => {
            if (closed.aborted) {
              return;
            }
            if (why === null) {
              onClose();
              return;
            }
            setBusy(false);
            setProblem(why);
          });
        }}
      >
        <label>
          Name
          <input
            ref={input}
            type="text"
            value={name}
            autocomplete="off"
            spellcheck={false}
            onInput={(event) => {
              setName(event.currentTarget.value);
            }}
          />
        </label>
        {problem === null ? null : <p role="alert">{problem}</p>}
        <Choices cancel="Cancel" onCancel={onClose} through={through} off={busy || wanted === ""}>
          {submitLabel}
        </Choices>
      </form>
    </Dialog>
  );
}

/** Asks for a new folder's name, and creates it in the folder `path`. */
export function NewFolderDialog({
  through,
  path,
  onClose,
}: {
  readonly through: Through;
  readonly path: readonly string[];
  readonly onClose: () => void;
}): JSX.Element {
  return (
    <NameDialog
      through={through}
      title="New folder"
      initial=""
      submitLabel="Create"
      submit={(session, name) =>
        session.createFolder([...path, name]).then(
          () => null,
          (err: unknown) => createProblem(name, err),
        )
      }
      onClose={onClose}
    />
  );
}

/**
 * Asks for a new name for `item`, and renames it. If the answer to a rename
 * was lost and `listed` shows that it was made, trying again carries on from
 * the name the item has now.
 */
export function RenameDialog({
  through,
  item,
  listed,
  onClose,
}: {
  readonly through: Through;
  readonly item: Item;
  /** What the item's folder holds now. */
  readonly listed: readonly Entry[];
  readonly onClose: () => void;
}): JSX.Element {
  const { path, entry } = item;
  // The names asked for whose answers were lost, any of which it may have now.
  const unsure = useRef(new Set<string>());
  return (
    <NameDialog
      through={through}
      title={`Rename "${entry.name}"`}
      initial={entry.name}
      submitLabel="Rename"
      submit={async (session, name) => {
        const folder = path.slice(0, -1);
        // Under any other name, someone else has renamed it.
        const now = listed.find((e) => e.id === entry.id && unsure.current.has(e.name)) ?? entry;
        if (name === now.name) {
          return null;
        }
        try {
          await session.rename([...folder, now.name], now, [...folder, name]);
          return null;
        } catch (err) {
          if (unanswered(err)) {
            unsure.current.add(name);
          }
          return changeProblem("renamed", now, err, name);
        }
      }}
      onClose={onClose}
    />
  );
}

const UNREAD = { state: { status: "loading" }, readOn: null } as const;

/**
 * Asks which folder to move `items` to, from the folder `from` that holds
 * them, and moves them. Closing it stops the move before the next item.
 */
export function MoveDialog({
  through,
  label,
  from,
  items,
  showHidden,
  onClose,
}: {
  readonly through: Through;
  /** The Volume's label, for its top folder. */
  readonly label: string;
  readonly from: readonly string[];
  readonly items: readonly Item[];
  readonly showHidden: boolean;
  readonly onClose: () => void;
}): JSX.Element {
  const { session } = through;
  const [to, setTo] = useState(from);
  // The folder shown, and the Session it was read on.
  const [{ state, readOn }, setListing] = useState<{ readonly state: FolderState; readonly readOn: VolumeSession | null }>(UNREAD);
  const [busy, setBusy] = useState(false);
  const [failures, setFailures] = useState<readonly Failure[] | null>(null);
  const closed = useClosedSignal();
  // Afresh for each folder stepped into.
  const patience = useMemo(() => new Patience(), [to]);
  useEffect(() => {
    if (session === null) {
      return;
    }
    const folder = new Folder(
      session,
      to,
      (state) => {
        setListing({ state, readOn: session });
      },
      patience,
    );
    void folder.start();
    return () => {
      folder.stop();
    };
  }, [session, to]);
  // The name of the folder shown, which takes the focus when what had it goes:
  // on stepping into another, or as someone else removes one from the list.
  const here = useRef<HTMLSpanElement>(null);
  const stepped = useRef(to);
  useLayoutEffect(() => {
    if (stepped.current !== to) {
      stepped.current = to;
      here.current?.focus();
    }
  }, [to]);
  useFocusLost(".folders", () => {
    here.current?.focus();
  });
  const go = (path: readonly string[]): void => {
    setTo(path);
    setListing(UNREAD);
  };
  const folders = useMemo(() => {
    // A folder can't move inside itself.
    const moving = new Set(items.map((item) => item.entry.id));
    const offered = (e: Entry): boolean => e.kind === Kind.FOLDER && !moving.has(e.id) && (showHidden || !isHidden(e));
    return state.status === "ready" ? sortEntries(state.entries.filter(offered), { key: "name", descending: false }) : [];
  }, [state, items, showHidden]);

  if (failures !== null) {
    return <FailuresDialog title={failuresTitle("moved", failures)} failures={failures} onClose={onClose} />;
  }
  const crumb = (name: string, path: readonly string[], shown: boolean): JSX.Element =>
    shown ? (
      <span ref={here} tabIndex={-1} aria-current="true">{name}</span>
    ) : (
      <button
        type="button"
        disabled={busy}
        onClick={() => {
          go(path);
        }}
      >
        {name}
      </button>
    );
  return (
    <Dialog title={`Move ${named(items)}`} onClose={onClose}>
      <nav class="crumbs" aria-label="Move to">
        {crumb(label, [], to.length === 0)}
        {to.map((name, i) => (
          <span key={i}>
            <span aria-hidden="true">› </span>
            {crumb(name, to.slice(0, i + 1), i === to.length - 1)}
          </span>
        ))}
      </nav>
      <ul class="folders" aria-label="Folders here">
        {folders.map((e) => (
          <li key={e.id.toString()}>
            <button
              type="button"
              disabled={busy}
              onClick={() => {
                go([...to, e.name]);
              }}
            >
              <span aria-hidden="true">📁 </span>
              {e.name}
            </button>
          </li>
        ))}
        {folders.length === 0 ? <li class="note">{pickerNote(state)}</li> : null}
      </ul>
      <Choices
        cancel={busy ? "Stop" : "Cancel"}
        onCancel={onClose}
        through={through}
        off={busy || state.status !== "ready" || readOn !== session || to.join("/") === from.join("/")}
        onAct={() => {
          if (session === null) {
            return;
          }
          setBusy(true);
          void moveItems(session, items, to, closed).then((left) => {
            if (closed.aborted) {
              return;
            }
            if (left.length === 0) {
              onClose();
            } else {
              setFailures(left);
            }
          });
        }}
      >
        {busy ? "Moving…" : "Move here"}
      </Choices>
    </Dialog>
  );
}

/** What the picker says of a folder with no folders to offer. */
function pickerNote(state: FolderState): string {
  switch (state.status) {
    case "loading":
      return "Loading…";
    case "ready":
      return "No folders in here.";
    case "missing":
      return "This folder has been moved or deleted.";
    case "failed":
      return `This folder couldn't be listed. ${reasonFor(state.fault, "listing a folder")}.`;
    default: {
      const unhandled: never = state;
      throw new Error(`unhandled state ${JSON.stringify(unhandled)}`);
    }
  }
}

/** How far a deletion has got. */
type DeleteStep =
  | { readonly step: "checking" }
  | { readonly step: "uncheckable"; readonly problem: string }
  | { readonly step: "asking"; readonly plan: DeletePlan }
  | { readonly step: "deleting"; readonly plan: DeletePlan; readonly done: number }
  | { readonly step: "failed"; readonly failures: readonly Failure[] };

/**
 * Asks to confirm deleting `items`, saying how much the folders among them
 * hold, hidden files included, and deletes them. Closing it stops the
 * deletion before the next item.
 */
export function DeleteDialog({
  through,
  items,
  onClose,
}: {
  readonly through: Through;
  readonly items: readonly Item[];
  readonly onClose: () => void;
}): JSX.Element {
  const { session } = through;
  const [state, setState] = useState<DeleteStep>({ step: "checking" });
  const closed = useClosedSignal();
  const planned = state.step !== "checking";
  const patience = useMemo(() => new Patience(), []);
  useEffect(() => {
    if (session === null || planned) {
      return;
    }
    planDelete(session, items, closed).then(
      (plan) => {
        setState({ step: "asking", plan });
      },
      (err: unknown) => {
        patience.note(session, err);
        // The next Session checks again, unless two in turn got no answer.
        if (session.ended && !patience.spent) {
          return;
        }
        setState({ step: "uncheckable", problem: checkProblem(err) });
      },
    );
    // Once it has a plan, it keeps it: the dialog is opened afresh for each
    // deletion.
  }, [session]);

  if (state.step === "failed") {
    return <FailuresDialog title={failuresTitle("deleted", state.failures)} failures={state.failures} onClose={onClose} />;
  }
  const confirm = (session: VolumeSession, plan: DeletePlan): void => {
    setState({ step: "deleting", plan, done: 0 });
    void runDelete(session, plan, closed, (done) => {
      setState({ step: "deleting", plan, done });
    }).then((failures) => {
      if (closed.aborted) {
        return;
      }
      if (failures.length === 0) {
        onClose();
      } else {
        setState({ step: "failed", failures });
      }
    });
  };
  return (
    <Dialog title={`Delete ${named(items)}?`} onClose={onClose}>
      {items.length === 1 ? null : <Some items={items.map((item) => item.entry.name)} />}
      <DeleteDetails state={state} />
      <Choices
        cancel={state.step === "deleting" ? "Stop" : "Cancel"}
        onCancel={onClose}
        through={through}
        off={state.step !== "asking"}
        danger
        onAct={() => {
          if (session !== null && state.step === "asking") {
            confirm(session, state.plan);
          }
        }}
      >
        Delete
      </Choices>
    </Dialog>
  );
}

function DeleteDetails({ state }: { readonly state: Exclude<DeleteStep, { step: "failed" }> }): JSX.Element {
  switch (state.step) {
    case "checking":
      return <p role="status">Checking what's inside…</p>;
    case "uncheckable":
      return <p role="alert">{state.problem}</p>;
    case "asking":
      return (
        <>
          {state.plan.inside === 0 ? null : <p>{insideText(state.plan)}</p>}
          <p>There's no trash here. For 30 days, the FlareFS client can restore deleted files that had content.</p>
        </>
      );
    case "deleting":
      return (
        <p role="status">
          Deleting: {state.done} of {state.plan.items.length} done.
        </p>
      );
    default: {
      const unhandled: never = state;
      throw new Error(`unhandled step ${JSON.stringify(unhandled)}`);
    }
  }
}

/** Says what's inside the folders a deletion takes with it. */
function insideText({ inside, hidden }: DeletePlan): string {
  const also = `This also deletes ${count(inside, "item")} inside`;
  if (hidden === 0) {
    return `${also}.`;
  }
  return hidden === inside ? `${also}, all hidden.` : `${also}, ${String(hidden)} of them hidden.`;
}

/** Says what a move or a deletion of several items left as it was, and why. */
function FailuresDialog({
  title,
  failures,
  onClose,
}: {
  readonly title: string;
  readonly failures: readonly Failure[];
  readonly onClose: () => void;
}): JSX.Element {
  return (
    <Dialog title={title} onClose={onClose}>
      <div role="alert">
        <Some items={failures.map((f) => f.message)} />
      </div>
      <div class="choices">
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
    </Dialog>
  );
}

/** A list of the first few of `items`, and how many more there are. */
function Some({ items }: { readonly items: readonly string[] }): JSX.Element {
  return (
    <ul>
      {items.slice(0, LISTED).map((text, i) => (
        <li key={i}>{text}</li>
      ))}
      {items.length > LISTED ? <li>and {items.length - LISTED} more</li> : null}
    </ul>
  );
}

/** The one item's name, or how many there are. */
function named(items: readonly Item[]): string {
  const [first] = items;
  return items.length === 1 && first !== undefined ? `"${first.entry.name}"` : count(items.length, "item");
}

function count(n: number, what: string): string {
  return `${String(n)} ${what}${n === 1 ? "" : "s"}`;
}
