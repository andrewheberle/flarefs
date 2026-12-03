import type { Code } from "../gen/flarefs/v1/flarefs_pb";

/** A call refused by the Volume's rules, with the {@link Code} the client acts on. */
export class Refusal extends Error {
  override readonly name = "Refusal";

  constructor(
    readonly code: Code,
    message: string,
  ) {
    super(message);
  }
}
