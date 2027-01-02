import { SignedOut } from "./api";
import { faultOf, reasonFor, type Doing } from "./fault";
import { Code, Kind, type Entry } from "./gen/flarefs/v1/flarefs_pb";
import { isHidden } from "./hidden";
import { nameProblem } from "./names";
import { Disconnected, NotRenewed, Refused, Replaced, type VolumeSession } from "./session";

/**
 * How many calls a deletion keeps in flight. The **Volume**'s object answers
 * one at a time, so this only hides the round trips.
 */
const IN_FLIGHT = 8;

/** A file or folder to change, and where it is. */
export interface Item {
  readonly path: readonly string[];
  readonly entry: Entry;
}

/** What's being done to an item, as a refusal says it. */
export type Action = "renamed" | "moved" | "deleted";

/** An item that wasn't changed. */
export interface Failure {
  readonly path: readonly string[];
  /** Why, in a sentence for the user. */
  readonly message: string;
  /** Whether it may have been changed after all, as the connection dropped before the **Volume** answered. */
  readonly unsure: boolean;
}

/** Says how many items weren't changed, and how many may not have been. */
export function failuresTitle(action: Action, failures: readonly Failure[]): string {
  const items = (n: number): string => `${String(n)} item${n === 1 ? "" : "s"}`;
  const unsure = failures.filter((f) => f.unsure).length;
  const refused = failures.length - unsure;
  if (unsure === 0) {
    return `${items(refused)} not ${action}`;
  }
  return refused === 0 ? `${items(unsure)} may not have been ${action}` : `${items(refused)} not ${action}, and ${String(unsure)} more may not have been`;
}

/** The items a user picked in folder `path`. */
export function itemsIn(path: readonly string[], entries: readonly Entry[]): Item[] {
  return entries.map((entry) => ({ path: [...path, entry.name], entry }));
}

/** Whether the connection dropped before the **Volume** answered a call, which it may have carried out. */
export function unanswered(err: unknown): boolean {
  return err instanceof Disconnected && !(err instanceof NotRenewed);
}

/** What a failure's technical reason says was being done. */
const DOING = { renamed: "renaming an item", moved: "moving an item", deleted: "deleting an item" } as const satisfies Record<Action, Doing>;

/**
 * Finishes the sentence `what`, which says that something wasn't done, with
 * why: in the app's own words, and never an error's own text, which can hold
 * anything.
 *
 * @param names - The names it was asked to use, of which a refusal can be about any.
 */
export function because(what: string, err: unknown, doing: Doing, names: readonly string[] = []): string {
  if (err instanceof SignedOut) {
    return `${what}, as your sign-in has ended.`;
  }
  if (err instanceof Replaced) {
    return `${what}: another file or folder has taken its name since it was listed.`;
  }
  if (err instanceof Refused && err.code === Code.INVALID_NAME) {
    const why = names.map(nameProblem).find((problem) => problem !== null);
    if (why !== undefined) {
      return `${what}, as ${why}.`;
    }
  }
  return `${what}. ${reasonFor(faultOf(err), doing)}.`;
}

/** Why a change was refused with CODE_ACCESS_DENIED for no reason of the item's own: the user is a **Viewer**, or the server couldn't tell. */
export const NOT_ALLOWED = "as you may not be allowed to change this Volume";

/** Says why creating folder `name` failed. */
export function createProblem(name: string, err: unknown): string {
  if (unanswered(err)) {
    return `"${name}" may not have been created, as the connection dropped.`;
  }
  const known: Partial<Record<Code, string>> = {
    [Code.EXISTS]: `"${name}" already exists here.`,
    [Code.DELETE_PENDING]: `"${name}" can't be created, as something of that name, or this folder, is being deleted.`,
    [Code.PATH_NOT_FOUND]: "This folder has been moved or deleted.",
    [Code.ACCESS_DENIED]: `"${name}" can't be created, ${NOT_ALLOWED}.`,
  };
  return (err instanceof Refused ? known[err.code] : undefined) ?? because(`"${name}" can't be created`, err, "creating a folder", [name]);
}

/**
 * Says why `entry` couldn't be renamed, moved or deleted. A **Sharing
 * violation** shows as **Locked**.
 *
 * @param target - The name it would have had, for a rename or a move.
 */
export function changeProblem(action: Action, entry: Entry, err: unknown, target = entry.name): string {
  if (unanswered(err)) {
    return `"${entry.name}" may not have been ${action}, as the connection dropped.`;
  }
  const what = `"${entry.name}" can't be ${action}`;
  const known: Partial<Record<Code, string>> = {
    [Code.SHARING_VIOLATION]: `Locked: ${what}, as it's open elsewhere.`,
    // For an Editor's folder this is the only reason, as a rename replaces
    // nothing. A Viewer gets the same code, which the app can't tell apart.
    [Code.ACCESS_DENIED]:
      action !== "deleted" && entry.kind === Kind.FOLDER ? `Locked: ${what}, as something in it is open elsewhere.` : `${what}, ${NOT_ALLOWED}.`,
    [Code.EXISTS]: `${what}, as "${target}" already exists there.`,
    [Code.NOT_FOUND]: `${what}, as it's no longer there: someone else has moved, renamed or deleted it.`,
    [Code.PATH_NOT_FOUND]: `${what}, as a folder on the way has been moved or deleted.`,
    [Code.DELETE_PENDING]: `${what}, as it or its folder is being deleted.`,
    [Code.CANNOT_DELETE]: `${what}, as it's read-only.`,
    [Code.NOT_EMPTY]: `${what}, as something is still in it: added since, or open elsewhere until it's closed.`,
  };
  return (err instanceof Refused ? known[err.code] : undefined) ?? because(what, err, DOING[action], [target, entry.name]);
}

/** Says why what's inside the folders to delete couldn't be checked. */
export function checkProblem(err: unknown): string {
  return because("Couldn't check what's inside", err, "checking what to delete");
}

/**
 * Moves each of `items` into the folder `to`, keeping its name, and returns
 * those refused. It starts no more once `signal` aborts.
 */
export async function moveItems(session: VolumeSession, items: readonly Item[], to: readonly string[], signal: AbortSignal): Promise<Failure[]> {
  const failures: Failure[] = [];
  for (const { path, entry } of items) {
    if (signal.aborted) {
      break;
    }
    try {
      await session.rename(path, entry, [...to, entry.name]);
    } catch (err) {
      failures.push({ path, message: changeProblem("moved", entry, err), unsure: unanswered(err) });
    }
  }
  return failures;
}

/** Everything a deletion will remove, as the user is asked to confirm it. */
export interface DeletePlan {
  /** What the user picked, then everything inside, each folder before what's in it. */
  readonly items: readonly Item[];
  /** How many items are inside the folders picked, at any depth. */
  readonly inside: number;
  /** How many of those are hidden, whether or not listings show them. */
  readonly hidden: number;
}

/**
 * Reads everything inside the folders among `picked`, so that the user
 * confirms what's really there: a folder that looks empty can hold hidden
 * files. A **Delete pending** file is left out, as it's going already.
 */
export async function planDelete(session: VolumeSession, picked: readonly Item[], signal: AbortSignal): Promise<DeletePlan> {
  const items = [...picked];
  let hidden = 0;
  let level = picked;
  while (level.length > 0) {
    const folders = level.filter((item) => item.entry.kind === Kind.FOLDER);
    const listings: Item[][] = folders.map(() => []);
    await inParallel([...folders.entries()], signal, async ([i, folder]) => {
      listings[i] = itemsIn(folder.path, (await listed(session, folder.entry.id)).filter((e) => !e.deletePending));
    });
    level = listings.flat();
    hidden += level.filter((item) => isHidden(item.entry)).length;
    for (const item of level) {
      items.push(item);
    }
  }
  return { items, inside: items.length - picked.length, hidden };
}

/** Lists a folder, or nothing if it has gone since. */
async function listed(session: VolumeSession, folder: bigint): Promise<Entry[]> {
  try {
    return await session.readDir(folder);
  } catch (err) {
    if (err instanceof Refused && err.code === Code.NOT_FOUND) {
      return [];
    }
    throw err;
  }
}

/**
 * Deletes what `plan` holds and nothing else: the files, then the folders
 * from the deepest up. Anything added since the user confirmed stays, and
 * its folder with it. A folder left holding something refused stays without
 * a failure of its own, as the refusal inside says why. An item that has gone
 * from its path is a failure, as it may live on under another.
 *
 * @param onProgress - Called with how many items have been dealt with.
 * @returns What wasn't deleted, and why. It ends early if `signal` aborts.
 */
export async function runDelete(
  session: VolumeSession,
  plan: DeletePlan,
  signal: AbortSignal,
  onProgress: (done: number) => void = () => undefined,
): Promise<Failure[]> {
  const failures: Failure[] = [];
  // The IDs of folders with something left inside.
  const kept = new Set<bigint>();
  // What the user picked is all in one folder, and the rest is deeper.
  const depth = plan.items[0]?.path.length ?? 0;
  let done = 0;
  const remove = async ({ path, entry }: Item): Promise<void> => {
    if (kept.has(entry.id)) {
      kept.add(entry.parent);
    } else {
      try {
        await session.delete(path, entry);
      } catch (err) {
        const code = err instanceof Refused ? err.code : null;
        // Going already, or a folder above it in the plan has moved, which
        // that folder's own failure says once for everything in it.
        const covered = code === Code.DELETE_PENDING || (code === Code.PATH_NOT_FOUND && path.length > depth);
        if (!covered) {
          failures.push({ path, message: changeProblem("deleted", entry, err), unsure: unanswered(err) });
          // One no longer there doesn't keep its folder.
          if (code !== Code.NOT_FOUND) {
            kept.add(entry.parent);
          }
        }
      }
    }
    onProgress(++done);
  };
  await inParallel(plan.items.filter((item) => item.entry.kind !== Kind.FOLDER), signal, remove);
  for (const folder of plan.items.filter((item) => item.entry.kind === Kind.FOLDER).reverse()) {
    if (signal.aborted) {
      break;
    }
    await remove(folder);
  }
  return failures;
}

/** Calls `work` on each of `items`, at most `limit` at a time, starting no more once `signal` aborts. */
export async function inParallel<T>(
  items: readonly T[],
  signal: AbortSignal,
  work: (item: T) => Promise<void>,
  limit = IN_FLIGHT,
): Promise<void> {
  const queue = items.values();
  const worker = async (): Promise<void> => {
    // The workers share the iterator, so each item goes to one of them.
    for (const item of queue) {
      if (signal.aborted) {
        return;
      }
      await work(item);
    }
  };
  await Promise.all(Array.from({ length: Math.min(limit, items.length) }, worker));
}
