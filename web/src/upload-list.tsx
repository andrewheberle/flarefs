import type { JSX } from "preact";
import { useRef } from "preact/hooks";
import { useBarHeight } from "./focus";
import type { Conflict, UploadAs } from "./upload";
import { stoppable, type UploadItem, type UploadState, type Uploads } from "./uploads";

/** The page's uploads, each with its progress, or what the user can do about it. */
export function UploadList({ uploads, items }: { readonly uploads: Uploads; readonly items: readonly UploadItem[] }): JSX.Element | null {
  return items.length === 0 ? null : <List uploads={uploads} items={items} />;
}

/** The list, while there's anything in it. */
function List({ uploads, items }: { readonly uploads: Uploads; readonly items: readonly UploadItem[] }): JSX.Element {
  const list = useRef<HTMLElement>(null);
  useBarHeight(list, "--uploads-height");
  const finished = items.filter(({ state }) => state.status === "done");
  return (
    <section ref={list} class="uploads" aria-label="Uploads">
      <div class="bar">
        <h2>Uploads</h2>
        {finished.length === 0 ? null : (
          <button
            type="button"
            onClick={() => {
              for (const { id } of finished) {
                uploads.remove(id);
              }
            }}
          >
            Clear finished
          </button>
        )}
      </div>
      <ul>
        {items.map((item) => (
          <Item key={item.id} uploads={uploads} item={item} />
        ))}
      </ul>
    </section>
  );
}

/** One upload. */
function Item({ uploads, item }: { readonly uploads: Uploads; readonly item: UploadItem }): JSX.Element {
  const { id, name, state } = item;
  return (
    <li aria-label={name}>
      <span class="name">{name}</span>
      <StateText name={name} state={state} />
      <span class="choices">
        {choicesFor(state).map(({ label, as }) => (
          <button
            key={label}
            type="button"
            onClick={() => {
              uploads.retry(id, as);
            }}
          >
            {label}
          </button>
        ))}
        {stoppable(state) ? (
          <button
            type="button"
            onClick={() => {
              uploads.remove(id);
            }}
          >
            {state.status === "done" || state.status === "failed" || state.status === "checking" ? "Dismiss" : "Cancel"}
          </button>
        ) : null}
      </span>
    </li>
  );
}

/** Says how an upload stands. */
function StateText({ name, state }: { readonly name: string; readonly state: UploadState }): JSX.Element {
  switch (state.status) {
    case "waiting":
      return <span class="state">Waiting…</span>;
    case "running":
      if (state.phase === "saving") {
        return <span class="state">Saving…</span>;
      }
      return (
        <span class="state">
          {state.phase === "reading" ? "Checking" : "Uploading"}… {state.percent}%
          <progress max={100} value={state.percent} aria-label={`${state.phase === "reading" ? "Checking" : "Uploading"} ${name}`} />
        </span>
      );
    case "checking":
      return (
        <span class="state" role="status">
          Checking whether it was uploaded…
        </span>
      );
    case "asking":
      return (
        <span class="state" role="alert">
          {conflictText(name, state.conflict)}
        </span>
      );
    case "done":
      return (
        <span class="state" role="status">
          {state.name === name ? "Uploaded" : `Uploaded as "${state.name}"`}
        </span>
      );
    case "failed":
      return (
        <span class="state" role="alert">
          {state.message}
          {state.nowAs === undefined ? "" : ` This browser is now signed in as ${state.nowAs}, so trying again uploads it as them.`}
        </span>
      );
    default: {
      const unhandled: never = state;
      throw new Error(`unhandled state ${JSON.stringify(unhandled)}`);
    }
  }
}

/** Says why an upload stopped to ask. */
function conflictText(name: string, conflict: Conflict): string {
  switch (conflict) {
    case "exists":
      return `"${name}" already exists there.`;
    case "changed":
      return `"${name}" has changed there since you chose to replace it.`;
    case "folder":
      return `A folder named "${name}" already exists there.`;
    case "locked":
      return `Locked: "${name}" can't be replaced, as it's open elsewhere.`;
    case "read-only":
      return `"${name}" can't be replaced, as it's read-only.`;
    default: {
      const unhandled: never = conflict;
      throw new Error(`unhandled conflict ${JSON.stringify(unhandled)}`);
    }
  }
}

/** A way to go on with an upload: as another kind, or as before. */
interface Choice {
  readonly label: string;
  readonly as?: UploadAs;
}

/** What the user can do about an upload that has stopped. */
function choicesFor(state: UploadState): readonly Choice[] {
  switch (state.status) {
    case "asking":
      switch (state.conflict) {
        case "exists":
        case "changed":
          return [
            { label: "Replace", as: "replace" },
            { label: "Keep both", as: "copy" },
          ];
        case "folder":
          return [{ label: "Keep both", as: "copy" }];
        case "locked":
          return [{ label: "Try again" }, { label: "Upload as a copy", as: "copy" }];
        case "read-only":
          return [{ label: "Upload as a copy", as: "copy" }];
        default: {
          const unhandled: never = state.conflict;
          throw new Error(`unhandled conflict ${JSON.stringify(unhandled)}`);
        }
      }
    case "failed":
      return [{ label: "Try again" }];
    case "waiting":
    case "running":
    case "checking":
    case "done":
      return [];
    default: {
      const unhandled: never = state;
      throw new Error(`unhandled state ${JSON.stringify(unhandled)}`);
    }
  }
}
