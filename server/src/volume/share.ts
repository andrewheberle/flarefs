import { Code, Disposition, type Access } from "../gen/flarefs/v1/flarefs_pb";
import { Refusal } from "./refusal";

/**
 * Windows' Share mode rule (design review §4.4), as the kernel's
 * `IoCheckShareAccess` applies it. Access and Share modes are bitmasks of
 * {@link READ}, {@link WRITE} and {@link DELETE}.
 */

/** Read access, or a Share mode that lets others read. */
export const READ = 1;
/** Write access, or a Share mode that lets others write. */
export const WRITE = 2;
/** Delete access, or a Share mode that lets others delete or rename. */
export const DELETE = 4;
/** All three: a Share mode that denies nothing. */
export const ALL = READ | WRITE | DELETE;

/** Converts an {@link Access} to a bitmask. Unset is none. */
export function toBits(access: Access | undefined): number {
  return (access?.read === true ? READ : 0) | (access?.write === true ? WRITE : 0) | (access?.delete === true ? DELETE : 0);
}

/** An open's access and Share mode. */
export interface ShareAccess {
  readonly access: number;
  readonly share: number;
}

/**
 * Reports whether a new open conflicts with an existing one on the same file:
 * whether either asks for access the other's Share mode doesn't allow. An open
 * asking for none of read, write and delete takes no part, either way.
 */
export function conflicts(existing: ShareAccess, wanted: ShareAccess): boolean {
  if ((existing.access & ALL) === 0 || (wanted.access & ALL) === 0) {
    return false;
  }
  return (wanted.access & ALL & ~existing.share) !== 0 || (existing.access & ALL & ~wanted.share) !== 0;
}

/**
 * The access an open asks for, counting what its disposition implies, as the
 * kernel does: overwriting writes the file, and superseding deletes it.
 *
 * @throws {@link Refusal} if the disposition isn't one this server knows. The
 * decoder keeps such a value, so one can come from a newer client.
 */
export function effectiveAccess(access: number, disposition: Disposition): number {
  switch (disposition) {
    case Disposition.OVERWRITE:
    case Disposition.OVERWRITE_IF:
      return (access & ALL) | WRITE;
    case Disposition.SUPERSEDE:
      return (access & ALL) | DELETE;
    case Disposition.UNSPECIFIED:
    case Disposition.OPEN:
    case Disposition.CREATE:
    case Disposition.OPEN_IF:
      return access & ALL;
    default: {
      const unhandled: never = disposition;
      throw new Refusal(Code.INVALID_ARGUMENT, `unknown disposition ${String(unhandled)}`);
    }
  }
}

/**
 * Reports whether an open registers a Handle (ADR 0006). One that asks for
 * none of read, write and delete can't conflict with anything, and one that
 * only reads and shares everything is let through unchecked, so the client
 * can skip the call for it.
 */
export function registers(open: ShareAccess): boolean {
  const access = open.access & ALL;
  return access !== 0 && !(access === READ && (open.share & ALL) === ALL);
}
