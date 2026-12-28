import { AsyncLocalStorage } from "node:async_hooks";
import { BinaryReader } from "@bufbuild/protobuf/wire";
import { ClientMessageSchema } from "../src/gen/flarefs/v1/flarefs_pb";

/** The rows some statements read and wrote, as Cloudflare bills them. */
export interface Rows {
  readonly read: number;
  readonly written: number;
}

/** The rows a Volume's object has read and written, by what it was doing. */
export interface RowTotals {
  /** By kind of call, `other` being whatever {@link RowCounter} wasn't told of. */
  readonly calls: Readonly<Record<string, Rows>>;
  /** Outside a call, such as in an alarm. */
  readonly apart: Readonly<Record<string, Rows>>;
}

/** What the object is doing. */
interface Doing {
  readonly kind: string;
  readonly apart: boolean;
}

/** Work that nothing named, such as a new RPC method's. */
const OTHER: Doing = { kind: "other", apart: false };

/** The object's constructor, and what it has the object wait for. */
const START: Doing = { kind: "start", apart: true };

/** Counts the rows of every SQL statement a Volume's object runs. */
export class RowCounter {
  private readonly doing = new AsyncLocalStorage<Doing>();
  /** What work that nothing named is. */
  private unnamed = OTHER;
  private readonly calls = new Map<string, Rows>();
  private readonly outside = new Map<string, Rows>();
  /** The statements whose rows aren't added yet: a cursor counts its rows as they're read. */
  private pending: { readonly cursor: Pick<SqlStorageCursor<never>, "rowsRead" | "rowsWritten">; readonly doing: Doing }[] = [];

  /** Runs `fn`, whatever it awaits included, as a call of `kind`. */
  during<T>(kind: string, fn: () => T): T {
    return this.doing.run({ kind, apart: false }, fn);
  }

  /** Runs `fn`, whatever it awaits included, as work of `kind` outside a call. */
  apart<T>(kind: string, fn: () => T): T {
    return this.doing.run({ kind, apart: true }, fn);
  }

  /**
   * Counts every statement run on the storage of `ctx` from now on, as the
   * object starting until {@link started}. The object's constructor needs
   * this, as `super()` can't be called in a function {@link apart} runs.
   */
  starting(ctx: DurableObjectState): void {
    const block = ctx.blockConcurrencyWhile.bind(ctx);
    ctx.blockConcurrencyWhile = (fn) => block(() => this.apart(START.kind, fn));
    this.unnamed = START;
    this.watch(ctx.storage.sql);
  }

  /** Says the object's constructor is done. */
  started(): void {
    this.unnamed = OTHER;
  }

  private watch(sql: SqlStorage): void {
    const exec = sql.exec.bind(sql);
    sql.exec = <T extends Record<string, SqlStorageValue>>(query: string, ...bindings: unknown[]): SqlStorageCursor<T> => {
      const cursor = exec<T>(query, ...bindings);
      if (this.pending.length === 0) {
        // Once the code running now is done, and so with its cursors.
        queueMicrotask(() => {
          this.settle();
        });
      }
      this.pending.push({ cursor, doing: this.doing.getStore() ?? this.unnamed });
      return cursor;
    };
  }

  totals(): RowTotals {
    this.settle();
    return { calls: Object.fromEntries(this.calls), apart: Object.fromEntries(this.outside) };
  }

  private settle(): void {
    for (const { cursor, doing } of this.pending) {
      const totals = doing.apart ? this.outside : this.calls;
      const { read, written } = totals.get(doing.kind) ?? { read: 0, written: 0 };
      totals.set(doing.kind, { read: read + cursor.rowsRead, written: written + cursor.rowsWritten });
    }
    this.pending = [];
  }
}

/** The calls' names in proto/, which the client's metrics use too, by field number. */
const CALLS = new Map(ClientMessageSchema.oneofs.flatMap(({ fields }) => fields.map((f) => [f.number, f.name])));

/** The kind of call `message` makes, or `other` if it makes none. */
export function callOf(message: string | ArrayBuffer): string {
  if (typeof message === "string") {
    return OTHER.kind;
  }
  try {
    // Only the tags, as decoding a large Commit twice would take time.
    const reader = new BinaryReader(new Uint8Array(message));
    while (reader.pos < reader.len) {
      const [field, wire] = reader.tag();
      const name = CALLS.get(field);
      if (name !== undefined) {
        return name;
      }
      reader.skip(wire, field);
    }
  } catch {
    // The object refuses it.
  }
  return OTHER.kind;
}
