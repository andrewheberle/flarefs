import type { Principal } from "./auth";

/**
 * Service accounts (ADR 0036): Principals for callers with no person to sign
 * in, such as a scheduled Backup or a CI job, which the operator issues
 * through the admin routes. Each holds one or more scopes, a Device, and up
 * to two live keys, which KV keeps only as hashes, beside the OAuth server's
 * tokens.
 */

/** What a service account's key reaches. */
export type Scope = "client" | "mcp" | "backup";

/** Every scope, in the order listings show them. */
export const SCOPES: readonly Scope[] = ["client", "mcp", "backup"];

/** Starts every service account's Principal, which an email never does. */
export const SERVICE_PREFIX = "svc:";

/**
 * Starts every key, so secret scanners can recognise one. A key is
 * `flarefs_sa_<Device ID>_<secret>`: it names its account's Device, which
 * the client gives in its Hello, and 32 random bytes in base64url.
 */
export const KEY_PREFIX = "flarefs_sa_";

/** A service account's name: 1-32 lower-case letters, digits or dashes, starting and ending with a letter or digit. */
export const ACCOUNT_NAME = /^[a-z0-9](?:[a-z0-9-]{0,30}[a-z0-9])?$/;

/** The furthest away, in days, a key's expiry may be, and its default. */
export const MAX_KEY_DAYS = 365;

/** The most live keys an account holds: the one in use and its replacement. */
export const MAX_LIVE_KEYS = 2;

/** How long a checked key is trusted without asking KV again. */
const KEY_CACHE_MS = 60_000;

/** The most checked keys an isolate keeps, so a flood of them can't grow it without bound. */
const KEY_CACHE_LIMIT = 10_000;

const DAY_MS = 24 * 60 * 60 * 1000;

/** The KV key of an account's record. */
const accountKey = (name: string): string => `flarefs:sa:account:${name}`;
const ACCOUNT_KEY_PREFIX = accountKey("");

/** The prefix of the KV keys recording an account's keys, one each, with the key as metadata. */
const accountKeysPrefix = (name: string): string => `flarefs:sa:account-key:${name}:`;
const accountKeyRecord = (name: string, id: string): string => `${accountKeysPrefix(name)}${id}`;

/** The KV key of a key's entry, by the key's hash. */
const keyEntryKey = (hash: string): string => `flarefs:sa:key:${hash}`;

/** One of an account's keys, as its record's metadata keeps it. */
interface StoredKey {
  readonly id: string;
  /** The hex SHA-256 of the key, which names its entry. */
  readonly hash: string;
  /** Milliseconds since the epoch. */
  readonly created: number;
  readonly expires: number;
  /**
   * The Device of the account the key was issued on, so revoking an account
   * closes the Sessions of every account under its name that a listing
   * finds a key of, even when KV shows a different account record.
   */
  readonly device: string;
}

/** An account's record in KV. */
interface StoredAccount {
  readonly name: string;
  readonly scopes: readonly Scope[];
  readonly device: string;
  readonly created: number;
}

/** What a key's entry in KV holds: all a check needs, in one read. */
interface KeyEntry {
  readonly account: string;
  readonly id: string;
  readonly scopes: readonly Scope[];
  readonly device: string;
  readonly expires: number;
}

/** One key, as the admin routes show it: never the key itself, nor its hash. */
export interface KeyView {
  readonly id: string;
  readonly created: string;
  readonly expires: string;
}

/** One account, as the admin routes show it. */
export interface AccountView {
  readonly name: string;
  readonly principal: string;
  readonly scopes: readonly Scope[];
  readonly device: string;
  readonly created: string;
  readonly keys: readonly KeyView[];
}

/** A key just issued: the only time the key itself is shown. */
export interface IssuedKey extends KeyView {
  readonly key: string;
}

/** Why the store refused a change. */
export type Refused =
  | { readonly kind: "exists" }
  | { readonly kind: "missing" }
  | { readonly kind: "too-many-keys" }
  /** Another change to the account at the same time overtook this one. */
  | { readonly kind: "conflict" };

/** What revoking keys left to do: the Sessions to close first, and the revocation itself. */
export interface Revocation {
  readonly account: string;
  readonly keys: readonly string[];
  /** The keys' Session keys, which each Volume's object records and closes Sessions by. */
  readonly sessionKeys: readonly string[];
  /** Deletes the keys from KV, and the account too if it's the account being revoked. */
  readonly commit: () => Promise<void>;
}

/** The service accounts kept in a KV namespace. */
export interface ServiceAccountStore {
  list(): Promise<AccountView[]>;
  /** Issues an account with one key, expiring in `days`. */
  issue(name: string, scopes: readonly Scope[], days: number): Promise<{ account: AccountView; key: IssuedKey } | Refused>;
  /** Issues another key on an account, expiring in `days`. */
  renew(name: string, days: number): Promise<{ account: AccountView; key: IssuedKey } | Refused>;
  /** Prepares revoking one of an account's keys, or the whole account when `key` is `null`. */
  revoke(name: string, key: string | null): Promise<Revocation | Refused>;
}

/**
 * The Session key a service key's Sessions carry in place of a Grant's, so
 * revoking it closes them (ADR 0034). It can't be mistaken for a Grant's
 * key, which is a UUID.
 */
export function sessionKeyOf(keyId: string): string {
  return `svc-key:${keyId}`;
}

/**
 * The Session key that stands for every key an account holds, by the
 * account's Device, which is new each time an account is issued. Revoking
 * the account records it, so it closes the Sessions of keys a listing
 * missed, and a later account of the same name isn't refused.
 */
export function accountSessionKeyOf(device: string): string {
  return `svc-account:${device}`;
}

/**
 * The Session keys whose revocation ends a Session: its Grant's or key's
 * own, and for a service account's, its account's too.
 */
export function revocationKeysOf(principal: string, grant: string | null, device: string | null): string[] {
  const keys = grant === null ? [] : [grant];
  if (principal.startsWith(SERVICE_PREFIX) && device !== null) {
    keys.push(accountSessionKeyOf(device));
  }
  return keys;
}

/** Whether `token` is a service account's key, rather than an OAuth token. */
export function isServiceKey(token: string): boolean {
  return token.startsWith(KEY_PREFIX);
}

/**
 * Validates scopes as an issue request gives them: one or more known scopes,
 * none twice, with `backup` always alone, so a backup key stays read-only.
 *
 * @returns the scopes in {@link SCOPES}'s order, or a reason they're refused.
 */
export function parseScopes(value: unknown): readonly Scope[] | string {
  if (!Array.isArray(value) || value.length === 0) {
    return `scopes must be a non-empty array of ${SCOPES.join(", ")}`;
  }
  const scopes = SCOPES.filter((s) => value.includes(s));
  if (scopes.length !== value.length) {
    return `scopes must be distinct, each one of ${SCOPES.join(", ")}`;
  }
  if (scopes.includes("backup") && scopes.length > 1) {
    return "the backup scope must be an account's only scope";
  }
  return scopes;
}

/** The {@link ServiceAccountStore} in `kv`. */
export function serviceAccounts(kv: KVNamespace): ServiceAccountStore {
  const read = async (name: string): Promise<StoredAccount | null> => readAccount(await kv.get(accountKey(name), "json"));
  // The live keys recorded under an account's name, from their records,
  // oldest first: with `device`, only those of the account with that Device,
  // as keys of an earlier account under the name no longer work.
  const keysOf = async (name: string, now: number, device: string | null = null): Promise<StoredKey[]> => {
    const prefix = accountKeysPrefix(name);
    const keys: StoredKey[] = [];
    let cursor: string | undefined;
    do {
      const page = await kv.list(cursor === undefined ? { prefix } : { prefix, cursor });
      for (const k of page.keys) {
        const stored = readKey(k.metadata);
        if (stored !== null && stored.expires > now && (device === null || stored.device === device)) {
          keys.push(stored);
        }
      }
      cursor = page.list_complete ? undefined : page.cursor;
    } while (cursor !== undefined);
    return keys.sort(byAge);
  };
  const deleteKey = async (name: string, key: StoredKey): Promise<void> => {
    await Promise.all([kv.delete(keyEntryKey(key.hash)), kv.delete(accountKeyRecord(name, key.id))]);
  };
  // Issues a key on `account`: its entry, which checks read, and its record
  // under the account, which listing and revocation read. Each key has
  // records of its own, so two issued at once can't lose each other's, and
  // both expire with the key.
  const addKey = async (account: StoredAccount, days: number, now: number): Promise<{ stored: StoredKey; key: string }> => {
    const key = `${KEY_PREFIX}${account.device}_${base64url(crypto.getRandomValues(new Uint8Array(32)))}`;
    const stored: StoredKey = { id: hex(crypto.getRandomValues(new Uint8Array(8))), hash: await sha256Hex(key), created: now, expires: now + days * DAY_MS, device: account.device };
    const entry: KeyEntry = { account: account.name, id: stored.id, scopes: account.scopes, device: account.device, expires: stored.expires };
    const expiration = Math.ceil(stored.expires / 1000);
    await kv.put(keyEntryKey(stored.hash), JSON.stringify(entry), { expiration });
    await kv.put(accountKeyRecord(account.name, stored.id), "", { expiration, metadata: stored });
    return { stored, key };
  };
  // KV can't compare and swap, so a change checks afterwards that it wasn't
  // overtaken: that the account is still the one it issued the key on, and
  // that the key is one of the oldest {@link MAX_LIVE_KEYS}, so of two keys
  // issued at once, both agree which stays. A key that lost goes again.
  const settle = async (
    account: StoredAccount,
    issued: { stored: StoredKey; key: string },
  ): Promise<{ account: AccountView; key: IssuedKey } | Refused> => {
    const now = Date.now();
    const [current, live] = await Promise.all([read(account.name), keysOf(account.name, now, account.device)]);
    const keys = live.some((k) => k.id === issued.stored.id) ? live : [...live, issued.stored].sort(byAge);
    const kept = keys.slice(0, MAX_LIVE_KEYS).some((k) => k.id === issued.stored.id);
    if (current?.device !== account.device || !kept) {
      await deleteKey(account.name, issued.stored);
      return { kind: "conflict" };
    }
    return { account: view(current, keys), key: { ...keyView(issued.stored), key: issued.key } };
  };
  return {
    list: async () => {
      const names: string[] = [];
      let cursor: string | undefined;
      do {
        const page = await kv.list(cursor === undefined ? { prefix: ACCOUNT_KEY_PREFIX } : { prefix: ACCOUNT_KEY_PREFIX, cursor });
        names.push(...page.keys.map((k) => k.name.slice(ACCOUNT_KEY_PREFIX.length)));
        cursor = page.list_complete ? undefined : page.cursor;
      } while (cursor !== undefined);
      const now = Date.now();
      const accounts = await Promise.all(
        names.map(async (name) => {
          const account = await read(name);
          return account === null ? null : view(account, await keysOf(name, now, account.device));
        }),
      );
      return accounts.filter((a): a is AccountView => a !== null);
    },
    issue: async (name, scopes, days) => {
      if ((await read(name)) !== null) {
        return { kind: "exists" };
      }
      const now = Date.now();
      const account: StoredAccount = { name, scopes, device: hex(crypto.getRandomValues(new Uint8Array(16))), created: now };
      await kv.put(accountKey(name), JSON.stringify(account));
      return settle(account, await addKey(account, days, now));
    },
    renew: async (name, days) => {
      const now = Date.now();
      const account = await read(name);
      if (account === null) {
        return { kind: "missing" };
      }
      if ((await keysOf(name, now, account.device)).length >= MAX_LIVE_KEYS) {
        return { kind: "too-many-keys" };
      }
      return settle(account, await addKey(account, days, now));
    },
    revoke: async (name, keyId) => {
      // Revoking the account doesn't rely on finding its keys: a listing can
      // miss one issued at the same time, or not yet shown. Its Sessions are
      // closed by the account's Session key, and its checks need the account
      // record, which goes. So revoking an account needs its record: when KV
      // doesn't show one, which it may for a moment after the account is
      // issued elsewhere, the revocation is refused, to be tried again,
      // rather than go ahead without the account's Session key. The Devices
      // of the keys a listing finds are revoked too, in case KV shows an
      // account record other than the one they were issued on.
      const [account, keys] = await Promise.all([read(name), keysOf(name, 0)]);
      const chosen = keys.filter((k) => keyId === null || k.id === keyId);
      if (keyId === null ? account === null : chosen.length === 0) {
        return { kind: "missing" };
      }
      const devices = keyId === null ? new Set([account?.device ?? "", ...chosen.map((k) => k.device)]) : new Set<string>();
      devices.delete("");
      return {
        account: name,
        keys: chosen.map((k) => k.id),
        sessionKeys: [...[...devices].map(accountSessionKeyOf), ...chosen.map((k) => sessionKeyOf(k.id))],
        commit: async () => {
          // The account goes first, which stops every key it holds; a
          // failure after that leaves key records that no longer work, which
          // expire with their keys.
          if (keyId === null) {
            await kv.delete(accountKey(name));
          }
          await Promise.all(chosen.map((k) => deleteKey(name, k)));
        },
      };
    },
  };
}

/** Orders keys oldest first, then by ID, so every reader agrees. */
function byAge(a: StoredKey, b: StoredKey): number {
  return a.created - b.created || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
}

/**
 * A checked key's entry, or `null` if it isn't one or its account has gone,
 * and until when it's trusted without asking KV.
 */
interface Checked {
  readonly entry: KeyEntry | null;
  readonly until: number;
}

/** Checked keys, by their hash, for up to {@link KEY_CACHE_MS}. */
const checked = new Map<string, Checked>();

/**
 * Checks a service account's key for `scope`, as an OAuth token is checked
 * (ADR 0036): KV reads of the key's entry, then its account's record, which
 * must still be the account that issued the key, so revoking the account
 * stops every key it holds, even one its listing missed. The result is
 * trusted for up to a minute, so a mount's chunk requests don't each read
 * KV. A `fresh` check, for opening a Session, which outlives that minute,
 * always reads KV.
 *
 * @returns the account's Principal, with its Device, its key's Session key and expiry, or `null` if the key isn't valid for `scope`.
 */
export async function authenticateServiceKey(token: string, kv: KVNamespace, scope: Scope, fresh = false): Promise<Principal | null> {
  const hash = await sha256Hex(token);
  const now = Date.now();
  let hit = checked.get(hash);
  if (fresh || hit === undefined || hit.until <= now) {
    const found = readEntry(await kv.get(keyEntryKey(hash), "json"));
    const account = found === null ? null : readAccount(await kv.get(accountKey(found.account), "json"));
    const entry = account?.device === found?.device ? found : null;
    hit = { entry, until: Math.min(now + KEY_CACHE_MS, entry?.expires ?? Infinity) };
    if (checked.size >= KEY_CACHE_LIMIT) {
      checked.clear();
    }
    checked.set(hash, hit);
  }
  const { entry } = hit;
  if (entry === null || entry.expires <= now || !entry.scopes.includes(scope)) {
    return null;
  }
  return {
    name: `${SERVICE_PREFIX}${entry.account}`,
    signedIn: true,
    grant: sessionKeyOf(entry.id),
    device: entry.device,
    expires: entry.expires,
  };
}

function view(account: StoredAccount, keys: readonly StoredKey[]): AccountView {
  return {
    name: account.name,
    principal: `${SERVICE_PREFIX}${account.name}`,
    scopes: account.scopes,
    device: account.device,
    created: new Date(account.created).toISOString(),
    keys: keys.map(keyView),
  };
}

function keyView(key: StoredKey): KeyView {
  return { id: key.id, created: new Date(key.created).toISOString(), expires: new Date(key.expires).toISOString() };
}

/** Validates scopes as they come back from KV. */
function readScopes(value: unknown): readonly Scope[] | null {
  const scopes = parseScopes(value);
  return typeof scopes === "string" ? null : scopes;
}

/** Validates an account's record, as it comes back from KV. */
function readAccount(value: unknown): StoredAccount | null {
  if (typeof value !== "object" || value === null) {
    return null;
  }
  const name: unknown = Reflect.get(value, "name");
  const scopes = readScopes(Reflect.get(value, "scopes"));
  const device: unknown = Reflect.get(value, "device");
  const created: unknown = Reflect.get(value, "created");
  if (typeof name !== "string" || scopes === null || typeof device !== "string" || typeof created !== "number") {
    return null;
  }
  return { name, scopes, device, created };
}

function readKey(value: unknown): StoredKey | null {
  if (typeof value !== "object" || value === null) {
    return null;
  }
  const id: unknown = Reflect.get(value, "id");
  const hash: unknown = Reflect.get(value, "hash");
  const created: unknown = Reflect.get(value, "created");
  const expires: unknown = Reflect.get(value, "expires");
  const device: unknown = Reflect.get(value, "device");
  if (typeof id !== "string" || typeof hash !== "string" || typeof created !== "number" || typeof expires !== "number" || typeof device !== "string") {
    return null;
  }
  return { id, hash, created, expires, device };
}

/** Validates a key's entry, as it comes back from KV. */
function readEntry(value: unknown): KeyEntry | null {
  if (typeof value !== "object" || value === null) {
    return null;
  }
  const account: unknown = Reflect.get(value, "account");
  const id: unknown = Reflect.get(value, "id");
  const scopes = readScopes(Reflect.get(value, "scopes"));
  const device: unknown = Reflect.get(value, "device");
  const expires: unknown = Reflect.get(value, "expires");
  if (
    typeof account !== "string" ||
    !ACCOUNT_NAME.test(account) ||
    typeof id !== "string" ||
    scopes === null ||
    typeof device !== "string" ||
    typeof expires !== "number"
  ) {
    return null;
  }
  return { account, id, scopes, device, expires };
}

function hex(bytes: Uint8Array): string {
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

function base64url(bytes: Uint8Array): string {
  return btoa(String.fromCharCode(...bytes)).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");
}

async function sha256Hex(text: string): Promise<string> {
  return hex(new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(text))));
}
