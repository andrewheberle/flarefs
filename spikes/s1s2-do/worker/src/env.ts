import type { SpikeObject } from "./object";

/** The Worker's bindings. SPIKE_TOKEN is a secret, so `wrangler types` doesn't see it. */
export interface SpikeEnv {
	SPIKE: DurableObjectNamespace<SpikeObject>;
	SPIKE_TOKEN?: string;
}
