/** A Volume this Worker serves, as configured in `FLAREFS_VOLUMES`. */
export interface VolumeConfig {
  /** Names the Volume's Durable Object, so it must never change. */
  readonly id: string;
  /** Shown to users, for example as the Windows volume label. */
  readonly label: string;
  /** Where to create the Volume's object instead of near its first request (ADR 0003). */
  readonly locationHint?: DurableObjectLocationHint;
  /**
   * Who may use the Volume (ADR 0034): lower-cased emails, or
   * {@link EVERYONE} for everyone who signs in. It applies to every client
   * that signs in, and to browsers (ADR 0026), but not to the clients'
   * shared token, which reaches every Volume until it goes (#338). Without
   * a list, no one who signs in may use the Volume. Configured as `users`,
   * or as `web`, its earlier name, until #338.
   */
  readonly users?: readonly string[];
}

/** In a Volume's `users` list, allows everyone who signs in. */
export const EVERYONE = "*";

/**
 * The web hostname's settings, from `FLAREFS_WEB` (ADR 0026). Without them the
 * web routes are off.
 */
export interface WebConfig {
  /** The hostname browsers use, bound to the Worker and covered by an Access application. */
  readonly hostname: string;
  /**
   * The Access team domain, as an origin such as
   * `https://<team>.cloudflareaccess.com`: the JWT's issuer, and where its
   * signing keys are published.
   */
  readonly teamDomain: string;
  /** The Access application's audience tag: the JWT's `aud`. */
  readonly audience: string;
}

/** Thrown when `FLAREFS_VOLUMES`, `FLAREFS_TOKEN` or `FLAREFS_WEB` is missing or malformed. */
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
  const volume: VolumeConfig = users === undefined ? { id, label } : { id, label, users };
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
 * Validates a Volume's `users` list, or its `web` list, the same list under
 * its earlier name, lower-casing its emails as a provider's may differ in case.
 */
function parseUsers(entry: object, i: number): readonly string[] | undefined {
  const users: unknown = Reflect.get(entry, "users");
  const web: unknown = Reflect.get(entry, "web");
  if (users !== undefined && web !== undefined) {
    throw new ConfigError(`FLAREFS_VOLUMES[${String(i)}] must give "users" or "web", not both`);
  }
  if (web !== undefined) {
    warnWebOnce();
    return parseEmailList(web, `FLAREFS_VOLUMES[${String(i)}].web`);
  }
  return users === undefined ? undefined : parseEmailList(users, `FLAREFS_VOLUMES[${String(i)}].users`);
}

/** Whether this isolate has warned of a `web` list, so a request's config doesn't log each time. */
let warnedWeb = false;

function warnWebOnce(): void {
  if (!warnedWeb) {
    warnedWeb = true;
    console.warn({ message: 'a Volume\'s "web" list is now called "users", and applies to every client that signs in' });
  }
}

/** Validates a list of emails, or {@link EVERYONE}, lower-casing the emails. */
function parseEmailList(value: unknown, where: string): readonly string[] {
  if (!Array.isArray(value)) {
    throw new ConfigError(`${where} must be an array of emails, or "${EVERYONE}"`);
  }
  return value.map((entry: unknown, j): string => {
    if (entry === EVERYONE) {
      return EVERYONE;
    }
    if (typeof entry !== "string" || entry.length > MAX_EMAIL_LENGTH || !EMAIL.test(entry)) {
      throw new ConfigError(`${where}[${String(j)}] must be an email, or "${EVERYONE}"`);
    }
    return entry.toLowerCase();
  });
}

/**
 * Reports whether `email`, as a provider or Access signed it in, may use
 * `volume`: the Volume has a `users` list, and it holds {@link EVERYONE} or
 * the email.
 */
export function allowed(volume: VolumeConfig, email: string): boolean {
  const list = volume.users;
  return list !== undefined && (list.includes(EVERYONE) || list.includes(email.toLowerCase()));
}

/**
 * Validates the optional `FLAREFS_WEB` setting: an object, or the same as
 * JSON text, giving the web hostname, the Access team domain and the
 * application's audience tag. The team domain is an `https` origin, or an
 * `http` one on a loopback address for local testing.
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
  const teamDomain: unknown = Reflect.get(value, "teamDomain");
  const audience: unknown = Reflect.get(value, "audience");
  if (typeof hostname !== "string" || !HOSTNAME.test(hostname)) {
    throw new ConfigError("FLAREFS_WEB.hostname must be a lower-case hostname, without a port");
  }
  if (typeof audience !== "string" || audience.length === 0) {
    throw new ConfigError("FLAREFS_WEB.audience must be the Access application's audience tag");
  }
  return { hostname, teamDomain: parseTeamDomain(teamDomain), audience };
}

const LOOPBACK = new Set(["localhost", "127.0.0.1", "[::1]"]);

function parseTeamDomain(value: unknown): string {
  return parseOrigin(value, "FLAREFS_WEB.teamDomain must be an origin such as https://<team>.cloudflareaccess.com");
}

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

/** The Worker's own OAuth server's settings, from `FLAREFS_OAUTH` (ADR 0034). */
export interface OAuthConfig {
  /**
   * The API hostname's origin, such as `https://flarefs.example.com`: the
   * OAuth server's issuer, and the origin of the resources it issues tokens for.
   */
  readonly origin: string;
  readonly provider: ProviderConfig;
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
 * Validates the optional `FLAREFS_OAUTH` setting: an object, or the same as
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
  const value = fromJSON(setting, "FLAREFS_OAUTH");
  if (typeof value !== "object" || value === null) {
    throw new ConfigError("FLAREFS_OAUTH must be an object");
  }
  const origin = parseOrigin(Reflect.get(value, "origin"), "FLAREFS_OAUTH.origin must be an origin such as https://flarefs.example.com");
  const provider: unknown = Reflect.get(value, "provider");
  if (typeof provider !== "object" || provider === null) {
    throw new ConfigError("FLAREFS_OAUTH.provider must be an object");
  }
  const issuer = parseIssuer(Reflect.get(provider, "issuer"));
  const clientId: unknown = Reflect.get(provider, "clientId");
  if (typeof clientId !== "string" || clientId.length === 0) {
    throw new ConfigError("FLAREFS_OAUTH.provider.clientId must be the Worker's client ID at the provider");
  }
  if (typeof secret !== "string" || secret.length === 0) {
    throw new ConfigError("FLAREFS_OIDC_CLIENT_SECRET must be set when FLAREFS_OAUTH is");
  }
  return { origin, provider: { issuer, clientId, clientSecret: secret } };
}

/** Validates an OIDC issuer: an `https` URL, or `http` on a loopback address, that isn't one shared by Entra's tenants. */
function parseIssuer(value: unknown): string {
  const message = "FLAREFS_OAUTH.provider.issuer must be the provider's issuer, an https URL";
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
      "FLAREFS_OAUTH.provider.issuer must name one Entra ID tenant: its common, organizations and consumers issuers let other tenants sign in with any email",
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
 * Validates the `FLAREFS_TOKEN` secret: the bearer token clients send until
 * Cloudflare Access replaces it in Phase 3.
 *
 * @throws {@link ConfigError} if the token is missing or shorter than 32 characters.
 */
export function parseToken(value: unknown): string {
  if (typeof value !== "string" || value.length < MIN_TOKEN_LENGTH) {
    throw new ConfigError(
      `FLAREFS_TOKEN must be set to at least ${String(MIN_TOKEN_LENGTH)} characters`,
    );
  }
  return value;
}

/**
 * Validates the optional `FLAREFS_ADMIN_TOKEN` secret: the bearer token the
 * operator's routes take (ADR 0027), which clients' token can't stand in for.
 *
 * @returns the token, or `null` if it isn't set, which turns those routes off.
 * @throws {@link ConfigError} if it's shorter than 32 characters, or the same
 * as clients' token.
 */
export function parseAdminToken(value: unknown, clientToken: string): string | null {
  if (value === undefined) {
    return null;
  }
  if (typeof value !== "string" || value.length < MIN_TOKEN_LENGTH) {
    throw new ConfigError(`FLAREFS_ADMIN_TOKEN must be at least ${String(MIN_TOKEN_LENGTH)} characters, if set`);
  }
  if (value === clientToken) {
    throw new ConfigError("FLAREFS_ADMIN_TOKEN must differ from FLAREFS_TOKEN");
  }
  return value;
}
