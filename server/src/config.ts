/** A Volume this Worker serves, as configured in `FLAREFS_VOLUMES`. */
export interface VolumeConfig {
  /** Names the Volume's Durable Object, so it must never change. */
  readonly id: string;
  /** Shown to users, for example as the Windows volume label. */
  readonly label: string;
  /** Where to create the Volume's object instead of near its first request (ADR 0003). */
  readonly locationHint?: DurableObjectLocationHint;
}

/** Thrown when `FLAREFS_VOLUMES` or `FLAREFS_TOKEN` is missing or malformed. */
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

/**
 * Validates the `FLAREFS_VOLUMES` setting: a non-empty array of Volumes with
 * unique IDs.
 *
 * @throws {@link ConfigError} if the value isn't a valid Volume list.
 */
export function parseVolumes(value: unknown): readonly VolumeConfig[] {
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
  if (typeof id !== "string" || !VOLUME_ID.test(id)) {
    throw new ConfigError(
      `FLAREFS_VOLUMES[${String(i)}].id must be 1–63 lower-case letters, digits or dashes`,
    );
  }
  if (typeof label !== "string" || label.length === 0 || label.length > MAX_LABEL_LENGTH) {
    throw new ConfigError(
      `FLAREFS_VOLUMES[${String(i)}].label must be 1–${String(MAX_LABEL_LENGTH)} characters`,
    );
  }
  if (locationHint === undefined) {
    return { id, label };
  }
  const hint = LOCATION_HINTS.find((h) => h === locationHint);
  if (hint === undefined) {
    throw new ConfigError(
      `FLAREFS_VOLUMES[${String(i)}].locationHint must be one of ${LOCATION_HINTS.join(", ")}`,
    );
  }
  return { id, label, locationHint: hint };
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
