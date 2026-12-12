import type { VolumeConfig } from "./config";
import type { VolumeObject } from "./volume/object";

/**
 * The stub of `volume`'s object. Only configured Volumes reach here, so a
 * typo can't create an object in the wrong place (ADR 0003).
 */
export function volumeObject(env: Env, volume: VolumeConfig): DurableObjectStub<VolumeObject> {
  const id = env.VOLUMES.idFromName(volume.id);
  return volume.locationHint === undefined
    ? env.VOLUMES.get(id)
    : env.VOLUMES.get(id, { locationHint: volume.locationHint });
}
