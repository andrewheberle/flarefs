import type { Role } from "../config";
import { GRANT_IDLE_TTL_S } from "../oauth";
import { SERVICE_PREFIX } from "../service";

/**
 * Reads the Worker's `VOLUME_SIZE_HEADER`: `null` if it's absent, for
 * an unlimited Volume, or `undefined` if it isn't a whole number of bytes.
 */
export function parseSize(header: string | null): number | null | undefined {
  if (header === null) {
    return null;
  }
  const size = /^[0-9]+$/.test(header) ? Number(header) : Number.NaN;
  return Number.isSafeInteger(size) && size > 0 ? size : undefined;
}

/** Reads a {@link Role}, as the Worker's `ROLE_HEADER` or an attachment gives it, or `null` if there's none. */
export function parseRole(value: unknown): Role | null {
  return value === "editor" || value === "viewer" ? value : null;
}

/** Reads the Worker's expiry header: milliseconds since the epoch, or `null` for a token that doesn't expire. */
export function parseExpiry(value: string | null): number | null {
  const n = value === null ? NaN : Number(value);
  return Number.isSafeInteger(n) && n > 0 ? n : null;
}

/** Whose Sessions to close, whether or not a Grant still names them: a Principal's, or a Device's (ADR 0041). */
export type SessionsOf = { readonly kind: "principal"; readonly principal: string } | { readonly kind: "device"; readonly device: string };

/**
 * What the object keeps on each WebSocket. It's kept with the WebSocket, so
 * it survives the object hibernating.
 */
export interface Attachment {
  readonly principal: string;
  readonly volumeLabel: string;
  /**
   * The Volume size in bytes (ADR 0037), as the Worker's config gave it when
   * the WebSocket opened, or `null` for an unlimited Volume. A deploy that
   * changes it reaches each Session as it reconnects.
   */
  readonly size: number | null;
  /**
   * The {@link Role} the Worker let the Principal in with, or `null` if it
   * didn't say. Only the object's `roleNow` reads it, for a Principal
   * the object's own config doesn't list yet.
   */
  readonly admittedAs: Role | null;
  /** Set by a successful Hello. */
  readonly session: string | null;
  /** The Grant's own key, if the Session was opened with an OAuth token, so revoking it closes the Session. */
  readonly grant: string | null;
  /**
   * The Device the Grant or service account is tied to, which the Hello
   * must name, unless {@link tool}, and whose revocation closes the Session.
   */
  readonly device: string | null;
  /** Whether the Worker holds the Session for one MCP tool call, so its Hello names no Device (`TOOL_HEADER`). */
  readonly tool: boolean;
  /**
   * When the OAuth token that opened the WebSocket expires, in milliseconds
   * since the epoch. The first call or push after it closes the WebSocket,
   * so an identity provider's refusal to renew it ends the Session (ADR 0034),
   * unless {@link renews}.
   */
  readonly expires: number | null;
  /**
   * Whether the Session's Hello set `renews_sign_in` (ADR 0041). Once it
   * has expired, its calls are then refused with CODE_SIGN_IN_EXPIRED and
   * pushes to it withheld, until a Renew, rather than the WebSocket closed.
   */
  readonly renews: boolean;
  /**
   * For an expired Session that renews, the change sequence after which
   * pushes were withheld, or `null` if none were. A Renew pushes the
   * changes after it.
   */
  readonly withheldSince: number | null;
  /**
   * Set when the Session was resumed on this WebSocket (ADR 0040), until its
   * first message, which shows its client got the HelloResult and its new
   * secret: the previous secret, kept for a client whose HelloResult was
   * lost, then stops resuming it.
   */
  readonly unconfirmed: boolean;
}

/** Reads a WebSocket's {@link Attachment}, or `null` if it has none or it's malformed. */
export function readAttachment(ws: WebSocket): Attachment | null {
  const value: unknown = ws.deserializeAttachment();
  if (typeof value !== "object" || value === null) {
    return null;
  }
  const principal: unknown = Reflect.get(value, "principal");
  const volumeLabel: unknown = Reflect.get(value, "volumeLabel");
  // WebSockets accepted before Volume sizes existed have none: unlimited.
  const size: unknown = Reflect.get(value, "size") ?? null;
  // WebSockets accepted before roles existed have none, nor does one from an older Worker.
  const admittedAs = parseRole(Reflect.get(value, "admittedAs"));
  const session: unknown = Reflect.get(value, "session");
  // WebSockets accepted before Grants existed have none of these.
  const grant: unknown = Reflect.get(value, "grant") ?? null;
  const device: unknown = Reflect.get(value, "device") ?? null;
  // WebSockets accepted before tool Sessions were marked have none.
  const tool: unknown = Reflect.get(value, "tool") ?? false;
  const expires: unknown = Reflect.get(value, "expires") ?? null;
  // WebSockets accepted before Sessions renewed have neither.
  const renews: unknown = Reflect.get(value, "renews") ?? false;
  const withheldSince: unknown = Reflect.get(value, "withheldSince") ?? null;
  // WebSockets accepted before Sessions resumed have none.
  const unconfirmed: unknown = Reflect.get(value, "unconfirmed") ?? false;
  if (
    typeof principal !== "string" ||
    typeof volumeLabel !== "string" ||
    (size !== null && (typeof size !== "number" || !Number.isSafeInteger(size) || size < 1)) ||
    (session !== null && typeof session !== "string") ||
    (grant !== null && typeof grant !== "string") ||
    (device !== null && typeof device !== "string") ||
    typeof tool !== "boolean" ||
    (expires !== null && typeof expires !== "number") ||
    typeof renews !== "boolean" ||
    (withheldSince !== null && typeof withheldSince !== "number") ||
    typeof unconfirmed !== "boolean"
  ) {
    return null;
  }
  return { principal, volumeLabel, size, admittedAs, session, grant, device, tool, expires, renews, withheldSince, unconfirmed };
}

/** Whether `attachment`'s Session is one of `of`'s. A service account's never is. */
export function isOf(attachment: Attachment, of: SessionsOf): boolean {
  if (attachment.principal.startsWith(SERVICE_PREFIX)) {
    return false;
  }
  switch (of.kind) {
    case "principal":
      return attachment.principal === of.principal;
    case "device":
      return attachment.device === of.device;
    default:
      return of satisfies never;
  }
}

/** Whether the token that opened a WebSocket has expired. */
export function expired(attachment: Attachment): boolean {
  return attachment.expires !== null && Date.now() >= attachment.expires;
}

/**
 * Whether a Session that renews has been expired so long that it can't
 * renew: {@link GRANT_IDLE_TTL_S} past its token's expiry, its Grant has gone
 * unused that long since its last refresh, and has expired. Nothing could
 * revoke it then, as the Grant is gone, so a push ends it (ADR 0041).
 */
export function abandoned(attachment: Attachment): boolean {
  return attachment.expires !== null && Date.now() >= attachment.expires + GRANT_IDLE_TTL_S * 1000;
}
