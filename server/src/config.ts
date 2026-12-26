import { ACCOUNT_NAME, SERVICE_PREFIX } from "./service";

/** A Volume this Worker serves, as configured in `FLAREFS_VOLUMES`. */
export interface VolumeConfig {
  /** Names the Volume's Durable Object, so it must never change. */
  readonly id: string;
  /** Shown to users, for example as the Windows volume label. */
  readonly label: string;
  /** Where to create the Volume's object instead of near its first request (ADR 0003). */
  readonly locationHint?: DurableObjectLocationHint;
  /**
   * Who may use the Volume (ADR 0034): lower-cased emails, service
   * accounts' Principals (`svc:<name>`, ADR 0036), or {@link EVERYONE} for
   * everyone who signs in, which doesn't include service accounts. It applies to every client
   * and to browsers (ADR 0026). Everyone on it is an Editor (ADR 0053).
   */
  readonly users?: readonly string[];
  /**
   * Who may only read the Volume's current content (ADR 0053), as entries of
   * the same form as {@link users}. Without either list, no one may use the
   * Volume. {@link roleOf} says which list decides for whom.
   */
  readonly viewers?: readonly string[];
  /**
   * The Volume size in bytes (ADR 0037), which caps its Used space. Without
   * one, the Volume is unlimited.
   */
  readonly size?: number;
}

/**
 * What a Principal may do on a Volume (ADR 0053): an Editor reads and changes
 * everything, and a Viewer reads the current content and changes nothing.
 */
export type Role = "editor" | "viewer";

/** In a Volume's `users` or `viewers` list, names everyone who signs in, but no service account (ADR 0036). */
export const EVERYONE = "*";

/**
 * The web hostname's settings, from `FLAREFS_WEB` (ADR 0026). Without them the
 * web routes are off. Browsers sign in through the Worker's OAuth server
 * (ADR 0034), so they need {@link OAuthConfig} too.
 */
export interface WebConfig {
  /** The hostname browsers use, bound to the Worker beside the API hostname. */
  readonly hostname: string;
}

/** Thrown when a setting, such as `FLAREFS_VOLUMES` or `FLAREFS_WEB`, is missing or malformed. */
export class ConfigError extends Error {
  override readonly name = "ConfigError";
}

const LOCATION_HINTS: readonly DurableObjectLocationHint[] = [
  "wnam",
  "enam",
  "sam",
  "weur",
  "eeur",
  "apac",
  "apac-ne",
  "apac-se",
  "oc",
  "afr",
  "me",
];

/** A Volume size: a whole number of bytes, or of KiB, MiB, GiB or TiB, perhaps with a space before the unit. */
const SIZE = /^([0-9]+) ?(KiB|MiB|GiB|TiB)?$/;

const SIZE_UNITS: Readonly<Record<string, number>> = { KiB: 2 ** 10, MiB: 2 ** 20, GiB: 2 ** 30, TiB: 2 ** 40 };

/** Lower-case letters, digits and dashes, starting with a letter or digit. */
const VOLUME_ID = /^[a-z0-9][a-z0-9-]{0,62}$/;

/** Windows allows volume labels of up to 32 characters. */
const MAX_LABEL_LENGTH = 32;

/** The shortest token the Worker accepts, so a placeholder can't slip into use. */
const MIN_TOKEN_LENGTH = 32;

/** The longest email address SMTP allows. */
const MAX_EMAIL_LENGTH = 254;

/** Something with an `@` and no spaces: the identity provider has already checked it's an email. */
const EMAIL = /^[^\s@]+@[^\s@]+$/;

/** A hostname: letters, digits, dashes and dots, without a port. */
const HOSTNAME = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$/;

/**
 * Validates the `FLAREFS_VOLUMES` setting: a non-empty array of Volumes with
 * unique IDs. It may also be that array as JSON text, as `wrangler dev --var`
 * gives it.
 *
 * @throws {@link ConfigError} if the value isn't a valid Volume list.
 */
export function parseVolumes(setting: unknown): readonly VolumeConfig[] {
  const value = fromJSON(setting, "FLAREFS_VOLUMES");
  if (!Array.isArray(value) || value.length === 0) {
    throw new ConfigError("FLAREFS_VOLUMES must be a non-empty array");
  }
  const volumes = value.map((entry: unknown, i): VolumeConfig => parseVolume(entry, i));
  const ids = new Set<string>();
  for (const volume of volumes) {
    if (ids.has(volume.id)) {
      throw new ConfigError(`FLAREFS_VOLUMES lists the Volume "${volume.id}" twice`);
    }
    ids.add(volume.id);
  }
  return volumes;
}

function parseVolume(entry: unknown, i: number): VolumeConfig {
  if (typeof entry !== "object" || entry === null) {
    throw new ConfigError(`FLAREFS_VOLUMES[${String(i)}] must be an object`);
  }
  const id: unknown = Reflect.get(entry, "id");
  const label: unknown = Reflect.get(entry, "label");
  const locationHint: unknown = Reflect.get(entry, "locationHint");
  const users = parseUsers(entry, i);
  const viewers = parseViewers(entry, i, users ?? []);
  if (typeof id !== "string" || !VOLUME_ID.test(id)) {
    throw new ConfigError(
      `FLAREFS_VOLUMES[${String(i)}].id must be 1-63 lower-case letters, digits or dashes`,
    );
  }
  if (typeof label !== "string" || label.length === 0 || label.length > MAX_LABEL_LENGTH) {
    throw new ConfigError(
      `FLAREFS_VOLUMES[${String(i)}].label must be 1-${String(MAX_LABEL_LENGTH)} characters`,
    );
  }
  const size = parseSize(Reflect.get(entry, "size"), `FLAREFS_VOLUMES[${String(i)}].size`);
  const volume: VolumeConfig = {
    id,
    label,
    ...(users === undefined ? {} : { users }),
    ...(viewers === undefined ? {} : { viewers }),
    ...(size === undefined ? {} : { size }),
  };
  if (locationHint === undefined) {
    return volume;
  }
  const hint = LOCATION_HINTS.find((h) => h === locationHint);
  if (hint === undefined) {
    throw new ConfigError(
      `FLAREFS_VOLUMES[${String(i)}].locationHint must be one of ${LOCATION_HINTS.join(", ")}`,
    );
  }
  return { ...volume, locationHint: hint };
}

/**
 * Validates a Volume size (ADR 0037): a whole number of bytes, or text
 * giving one, or a whole number of KiB, MiB, GiB or TiB, such as "500 GiB".
 * It must be at least 1 byte, and no more than JavaScript counts exactly,
 * about 8 PiB.
 *
 * @returns the size in bytes, or `undefined` if there's none.
 */
function parseSize(value: unknown, where: string): number | undefined {
  if (value === undefined) {
    return undefined;
  }
  let bytes = Number.NaN;
  if (typeof value === "number") {
    bytes = value;
  } else if (typeof value === "string") {
    const match = SIZE.exec(value);
    if (match?.[1] !== undefined) {
      bytes = Number(match[1]) * (match[2] === undefined ? 1 : (SIZE_UNITS[match[2]] ?? Number.NaN));
    }
  }
  if (!Number.isSafeInteger(bytes) || bytes < 1) {
    throw new ConfigError(`${where} must be a whole number of bytes, or of KiB, MiB, GiB or TiB such as "500 GiB", up to about 8 PiB`);
  }
  return bytes;
}

/**
 * Validates a Volume's `users` list, lower-casing its emails as a
 * provider's may differ in case. A `web` list, its earlier name, is refused
 * rather than ignored, as ignoring it would shut out everyone it named.
 */
function parseUsers(entry: object, i: number): readonly string[] | undefined {
  const users: unknown = Reflect.get(entry, "users");
  if (Reflect.get(entry, "web") !== undefined) {
    throw new ConfigError(`FLAREFS_VOLUMES[${String(i)}] gives a "web" list, which is now called "users"`);
  }
  return users === undefined ? undefined : parseEmailList(users, `FLAREFS_VOLUMES[${String(i)}].users`);
}

/**
 * Validates a Volume's `viewers` list (ADR 0053), as {@link parseUsers} does
 * its `users`. An entry that's in both is refused, as it would leave the
 * reader of the config to guess which role it gives.
 */
function parseViewers(entry: object, i: number, users: readonly string[]): readonly string[] | undefined {
  const value: unknown = Reflect.get(entry, "viewers");
  if (value === undefined) {
    return undefined;
  }
  const where = `FLAREFS_VOLUMES[${String(i)}]`;
  const viewers = parseEmailList(value, `${where}.viewers`);
  for (const [j, name] of viewers.entries()) {
    const other = users.indexOf(name);
    if (other !== -1) {
      throw new ConfigError(`${where}.viewers[${String(j)}], "${name}", is also ${where}.users[${String(other)}]: put it in only one of them`);
    }
  }
  return viewers;
}

/** Validates a list of emails, service accounts' Principals, or {@link EVERYONE}, lower-casing the emails. */
function parseEmailList(value: unknown, where: string): readonly string[] {
  if (!Array.isArray(value)) {
    throw new ConfigError(`${where} must be an array of emails, service accounts (${SERVICE_PREFIX}<name>), or "${EVERYONE}"`);
  }
  return value.map((entry: unknown, j): string => {
    if (entry === EVERYONE) {
      return EVERYONE;
    }
    if (typeof entry === "string" && entry.startsWith(SERVICE_PREFIX)) {
      if (!ACCOUNT_NAME.test(entry.slice(SERVICE_PREFIX.length))) {
        throw new ConfigError(`${where}[${String(j)}] must name a service account in 1-32 lower-case letters, digits or dashes`);
      }
      return entry;
    }
    if (typeof entry !== "string" || entry.length > MAX_EMAIL_LENGTH || !EMAIL.test(entry)) {
      throw new ConfigError(`${where}[${String(j)}] must be an email, a service account (${SERVICE_PREFIX}<name>), or "${EVERYONE}"`);
    }
    return entry.toLowerCase();
  });
}

/**
 * The role `principal`, an email as a provider signed it in or a service
 * account's `svc:<name>`, has on `volume` (ADR 0053), or `null` if it may not
 * use it. Everyone on its `users` list is an Editor, and everyone on its
 * `viewers` a Viewer. A name in either beats {@link EVERYONE} in the other.
 * {@link EVERYONE} doesn't cover service accounts, so a new account reaches
 * only the Volumes that name it (ADR 0036).
 */
export function roleOf(volume: Pick<VolumeConfig, "users" | "viewers">, principal: string): Role | null {
  const { users = [], viewers = [] } = volume;
  const name = principal.toLowerCase();
  for (const entry of name.startsWith(SERVICE_PREFIX) ? [name] : [name, EVERYONE]) {
    if (users.includes(entry)) {
      return "editor";
    }
    if (viewers.includes(entry)) {
      return "viewer";
    }
  }
  return null;
}

/**
 * Validates the optional `FLAREFS_WEB` setting: an object, or the same as
 * JSON text, giving the web hostname. The `teamDomain` and `audience` that
 * Cloudflare Access needed (ADR 0026) are ignored, as browsers now sign in
 * through the Worker (ADR 0034).
 *
 * @returns the settings, or `null` if they're absent and the web is off.
 * @throws {@link ConfigError} if they're present but malformed.
 */
export function parseWeb(setting: unknown): WebConfig | null {
  if (setting === undefined || setting === "") {
    return null;
  }
  const value = fromJSON(setting, "FLAREFS_WEB");
  if (typeof value !== "object" || value === null) {
    throw new ConfigError("FLAREFS_WEB must be an object");
  }
  const hostname: unknown = Reflect.get(value, "hostname");
  if (typeof hostname !== "string" || !HOSTNAME.test(hostname)) {
    throw new ConfigError("FLAREFS_WEB.hostname must be a lower-case hostname, without a port");
  }
  return { hostname };
}

/**
 * The web hostname's origin: its hostname, with the API hostname's scheme
 * and port, as one Worker serves both.
 */
export function webOriginOf(oauth: OAuthConfig, web: WebConfig): string {
  const api = new URL(oauth.origin);
  return `${api.protocol}//${web.hostname}${api.port === "" ? "" : `:${api.port}`}`;
}

const LOOPBACK = new Set(["localhost", "127.0.0.1", "[::1]"]);

/** Whether `url` is `https`, or `http` on a loopback address for local testing. */
function isSecure(url: URL): boolean {
  return url.protocol === "https:" || (url.protocol === "http:" && LOOPBACK.has(url.hostname));
}

/** Validates an origin, `https` or `http` on a loopback address, with nothing after it but a slash. */
function parseOrigin(value: unknown, message: string): string {
  if (typeof value !== "string" || !URL.canParse(value)) {
    throw new ConfigError(message);
  }
  const url = new URL(value);
  if (!isSecure(url) || value.replace(/\/$/, "") !== url.origin) {
    throw new ConfigError(message);
  }
  return url.origin;
}

/** The identity provider every user signs in through (ADR 0034). */
export interface ProviderConfig {
  /** The provider's OIDC issuer, which an ID token's `iss` must equal exactly. */
  readonly issuer: string;
  /** The Worker's client ID at the provider. */
  readonly clientId: string;
  /** The Worker's client secret at the provider, from the `FLAREFS_OIDC_CLIENT_SECRET` secret. */
  readonly clientSecret: string;
}

/** The Worker's own OAuth server's settings, from `FLAREFS_OIDC` (ADR 0034). */
export interface OAuthConfig {
  /**
   * The API hostname's origin, such as `https://flarefs.example.com`: the
   * OAuth server's issuer, and the origin of the resources it issues tokens for.
   */
  readonly origin: string;
  readonly provider: ProviderConfig;
  /**
   * The web hostname's origin ({@link webOriginOf}), when the web app is on:
   * the resource its tokens are for, and where its sign-ins return.
   */
  readonly web?: string;
  /**
   * How long an access token lasts, in seconds, from `FLAREFS_ACCESS_TOKEN_TTL`
   * ({@link parseAccessTokenTtl}), when it's set to shorten the hour.
   */
  readonly accessTokenTtl?: number;
}

/**
 * Entra ID's issuers for more than one tenant. A user of any tenant can sign
 * in through them, and another tenant can give its users any email ("nOAuth"),
 * so an email from them proves nothing (ADR 0034).
 */
const ENTRA_SHARED_TENANTS = new Set(["common", "organizations", "consumers", "{tenantid}"]);

/** Entra ID's sign-in host. */
const ENTRA_HOST = "login.microsoftonline.com";

/**
 * Validates the optional `FLAREFS_OIDC` setting: an object, or the same as
 * JSON text, giving the API hostname's origin and the identity provider's
 * issuer and client ID; and the `FLAREFS_OIDC_CLIENT_SECRET` secret beside it.
 * The origin and the issuer are `https`, or `http` on a loopback address
 * for local testing.
 *
 * @returns the settings, or `null` if they're absent and signing in is off.
 * @throws {@link ConfigError} if they're present but malformed, the secret
 * is missing, or the issuer is one of Entra ID's for more than one tenant.
 */
export function parseOAuth(setting: unknown, secret: unknown): OAuthConfig | null {
  if (setting === undefined || setting === "") {
    return null;
  }
  const value = fromJSON(setting, "FLAREFS_OIDC");
  if (typeof value !== "object" || value === null) {
    throw new ConfigError("FLAREFS_OIDC must be an object");
  }
  const origin = parseOrigin(Reflect.get(value, "origin"), "FLAREFS_OIDC.origin must be an origin such as https://flarefs.example.com");
  const provider: unknown = Reflect.get(value, "provider");
  if (typeof provider !== "object" || provider === null) {
    throw new ConfigError("FLAREFS_OIDC.provider must be an object");
  }
  const issuer = parseIssuer(Reflect.get(provider, "issuer"));
  const clientId: unknown = Reflect.get(provider, "clientId");
  if (typeof clientId !== "string" || clientId.length === 0) {
    throw new ConfigError("FLAREFS_OIDC.provider.clientId must be the Worker's client ID at the provider");
  }
  if (typeof secret !== "string" || secret.length === 0) {
    throw new ConfigError("FLAREFS_OIDC_CLIENT_SECRET must be set when FLAREFS_OIDC is");
  }
  return { origin, provider: { issuer, clientId, clientSecret: secret } };
}

/** The shortest and longest {@link parseAccessTokenTtl} takes, in seconds. */
export const ACCESS_TOKEN_TTL_RANGE = { min: 60, max: 60 * 60 } as const;

/**
 * Validates the optional `FLAREFS_ACCESS_TOKEN_TTL` setting: how long an
 * access token lasts, in whole seconds, from 60 to 3600. It's for tests, which
 * need a Session's sign-in to expire and renew (ADR 0041) within minutes, and
 * can only shorten the hour: a shorter lifetime costs more refreshes, and
 * weakens nothing.
 *
 * @returns the lifetime, or `undefined` if it isn't set.
 * @throws {@link ConfigError} if it's set to anything else.
 */
export function parseAccessTokenTtl(setting: unknown): number | undefined {
  if (setting === undefined || setting === "") {
    return undefined;
  }
  const ttl = typeof setting === "string" && /^[0-9]+$/.test(setting) ? Number(setting) : setting;
  if (typeof ttl !== "number" || !Number.isSafeInteger(ttl) || ttl < ACCESS_TOKEN_TTL_RANGE.min || ttl > ACCESS_TOKEN_TTL_RANGE.max) {
    throw new ConfigError(
      `FLAREFS_ACCESS_TOKEN_TTL must be a whole number of seconds from ${String(ACCESS_TOKEN_TTL_RANGE.min)} to ${String(ACCESS_TOKEN_TTL_RANGE.max)}`,
    );
  }
  return ttl;
}

/** The shortest and longest {@link parseSessionGrace} takes, in seconds. */
export const SESSION_GRACE_RANGE = { min: 1, max: 90 } as const;

/**
 * Validates the optional `FLAREFS_SESSION_GRACE` setting: how long a
 * dropped **Session** keeps its Handles (ADR 0040), in whole seconds, from 1
 * to 90. It's for tests, which need a grace to end within seconds, and can
 * only shorten the 90 s.
 *
 * @returns the grace, or `undefined` if it isn't set.
 * @throws {@link ConfigError} if it's set to anything else.
 */
export function parseSessionGrace(setting: unknown): number | undefined {
  if (setting === undefined || setting === "") {
    return undefined;
  }
  const grace = typeof setting === "string" && /^[0-9]+$/.test(setting) ? Number(setting) : setting;
  if (typeof grace !== "number" || !Number.isSafeInteger(grace) || grace < SESSION_GRACE_RANGE.min || grace > SESSION_GRACE_RANGE.max) {
    throw new ConfigError(
      `FLAREFS_SESSION_GRACE must be a whole number of seconds from ${String(SESSION_GRACE_RANGE.min)} to ${String(SESSION_GRACE_RANGE.max)}`,
    );
  }
  return grace;
}

/**
 * Reads the OAuth server's settings (ADR 0034) from the Worker's
 * environment, through `setting`: `FLAREFS_OIDC` and its secret, the web
 * hostname's origin from `FLAREFS_WEB`, and `FLAREFS_ACCESS_TOKEN_TTL`.
 * The Worker reads them for every request, and a **Volume**'s object to
 * check a Renew's token (ADR 0041).
 *
 * @returns the settings, or `null` if signing in is off.
 * @throws {@link ConfigError} if any is malformed.
 */
export function oauthSettings(setting: (name: string) => unknown): OAuthConfig | null {
  const oauth = parseOAuth(setting("FLAREFS_OIDC"), setting("FLAREFS_OIDC_CLIENT_SECRET"));
  if (oauth === null) {
    return null;
  }
  const web = parseWeb(setting("FLAREFS_WEB"));
  const accessTokenTtl = parseAccessTokenTtl(setting("FLAREFS_ACCESS_TOKEN_TTL"));
  return {
    ...oauth,
    ...(web === null ? {} : { web: webOriginOf(oauth, web) }),
    ...(accessTokenTtl === undefined ? {} : { accessTokenTtl }),
  };
}

/** Validates an OIDC issuer: an `https` URL, or `http` on a loopback address, that isn't one shared by Entra's tenants. */
function parseIssuer(value: unknown): string {
  const message = "FLAREFS_OIDC.provider.issuer must be the provider's issuer, an https URL";
  if (typeof value !== "string" || !URL.canParse(value)) {
    throw new ConfigError(message);
  }
  const url = new URL(value);
  if (!isSecure(url) || url.search !== "" || url.hash !== "" || url.username !== "" || url.password !== "") {
    throw new ConfigError(message);
  }
  // URL percent-encodes the braces of Entra's {tenantid} placeholder.
  const tenant = (url.pathname.split("/")[1] ?? "").replace(/%7b/gi, "{").replace(/%7d/gi, "}").toLowerCase();
  if (url.hostname === ENTRA_HOST && ENTRA_SHARED_TENANTS.has(tenant)) {
    throw new ConfigError(
      "FLAREFS_OIDC.provider.issuer must name one Entra ID tenant: its common, organizations and consumers issuers let other tenants sign in with any email",
    );
  }
  return value;
}


/** Parses `setting` as JSON if it's text, as variables given on the command line are. */
function fromJSON(setting: unknown, name: string): unknown {
  if (typeof setting !== "string") {
    return setting;
  }
  try {
    const parsed: unknown = JSON.parse(setting);
    return parsed;
  } catch {
    throw new ConfigError(`${name} isn't valid JSON`);
  }
}

/**
 * Validates the optional `FLAREFS_ADMIN_TOKEN` secret: the bearer token the
 * operator's routes take (ADR 0027), which no client's credential can stand
 * in for.
 *
 * @param retired - `FLAREFS_TOKEN`, the clients' shared token, if a
 *   deployment still has it (#338). Machines that held it may still have it,
 *   so the admin token mustn't be the same.
 * @returns the token, or `null` if it isn't set, which turns those routes off.
 * @throws {@link ConfigError} if it's shorter than 32 characters, or the same as `retired`.
 */
export function parseAdminToken(value: unknown, retired?: unknown): string | null {
  if (value === undefined) {
    return null;
  }
  if (typeof value !== "string" || value.length < MIN_TOKEN_LENGTH) {
    throw new ConfigError(`FLAREFS_ADMIN_TOKEN must be at least ${String(MIN_TOKEN_LENGTH)} characters, if set`);
  }
  if (value === retired) {
    throw new ConfigError("FLAREFS_ADMIN_TOKEN must differ from FLAREFS_TOKEN, the clients' retired shared token");
  }
  return value;
}

/** The leftover `FLAREFS_TOKEN` this isolate last warned of, so a request's config doesn't log each time. */
let warnedToken: unknown = undefined;

/**
 * Warns, once an isolate for each value, if the clients' shared token,
 * which the Worker no longer takes (#338), is still set, so the operator
 * deletes the secret.
 */
export function warnRetiredToken(value: unknown): void {
  if (value !== undefined && value !== warnedToken) {
    warnedToken = value;
    console.warn({ message: "FLAREFS_TOKEN is set, but clients' shared token is no longer accepted: delete it with wrangler secret delete FLAREFS_TOKEN" });
  }
}
