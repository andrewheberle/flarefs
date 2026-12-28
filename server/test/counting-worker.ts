/**
 * The Worker as the scenario suite runs it (client/internal/integration,
 * #881): the real one, with the rows each Volume's object reads and writes
 * counted, and a route that gives the totals. Nothing in `src/` knows of it,
 * and a deployment is built from `src/worker.ts`, so it has none of this.
 */
import worker, { VolumeObject as RealVolumeObject } from "../src/worker";
import { callOf, RowCounter } from "./rows";

/** Where the totals are: `/test/rows/<volume ID>`. */
const ROWS_PATH = /^\/test\/rows\/([^/]+)$/;

/**
 * Each Volume's counter. It's kept here, not in the object, so that the
 * totals outlive an object that's unloaded, and reading them doesn't start
 * it: `wrangler dev` runs the Worker and its objects in one isolate.
 */
const counters = new Map<string, RowCounter>();

function counterOf(volume: string): RowCounter {
  let counter = counters.get(volume);
  if (counter === undefined) {
    counter = new RowCounter();
    counters.set(volume, counter);
  }
  return counter;
}

/**
 * A Volume's object that counts its rows. A new way into it is counted under
 * `other` until it's named here.
 */
export class VolumeObject extends RealVolumeObject {
  private readonly rows: RowCounter;

  constructor(ctx: DurableObjectState, env: Env) {
    const rows = counterOf(ctx.id.name ?? "");
    rows.starting(ctx);
    super(ctx, env);
    rows.started();
    this.rows = rows;
  }

  override fetch(request: Request): Response {
    return this.rows.during("connect", () => super.fetch(request));
  }

  override webSocketMessage(ws: WebSocket, message: string | ArrayBuffer): Promise<void> {
    return this.rows.during(callOf(message), () => super.webSocketMessage(ws, message));
  }

  /** Its rows include those of a held Commit that the chunk lands. */
  override storeSealedChunk(...args: Parameters<RealVolumeObject["storeSealedChunk"]>): ReturnType<RealVolumeObject["storeSealedChunk"]> {
    return this.rows.during("upload", () => super.storeSealedChunk(...args));
  }

  override alarm(): Promise<void> {
    return this.rows.apart("alarm", () => super.alarm());
  }

  override webSocketClose(ws: WebSocket, code: number): void {
    this.rows.apart("close", () => {
      super.webSocketClose(ws, code);
    });
  }

  override webSocketError(ws: WebSocket): void {
    this.rows.apart("close", () => {
      super.webSocketError(ws);
    });
  }
}

export default {
  async fetch(request, env, ctx): Promise<Response> {
    const volume = ROWS_PATH.exec(new URL(request.url).pathname)?.[1];
    return volume === undefined ? worker.fetch(request, env, ctx) : Response.json(counterOf(volume).totals());
  },
} satisfies ExportedHandler<Env>;
