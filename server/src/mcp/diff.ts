/**
 * A line-level diff for the `diff_generations` MCP tool (ADR 0035): Myers'
 * O(ND) algorithm, in its linear-space form, bounded by how many lines may
 * change, and the unified diff format's hunks.
 */

/** A run of changed lines: `aLength` lines from `a` replaced by `bLength` from `b`, both 0-based. */
export interface Change {
  readonly a: number;
  readonly aLength: number;
  readonly b: number;
  readonly bLength: number;
}

/**
 * Splits `text` into lines, each with its line ending, so lines that
 * differ only in their endings compare as different. The last line has no
 * ending if the text doesn't end with one.
 */
export function splitLines(text: string): string[] {
  return text.match(/[^\n]*\n|[^\n]+$/g) ?? [];
}

/**
 * Compares `a` with `b`, line by line and exactly.
 *
 * @returns the runs of changed lines, in order, or `null` if more than
 * `maxChanges` lines, deleted and inserted, would have to change.
 */
export function diffLines(a: readonly string[], b: readonly string[], maxChanges: number): Change[] | null {
  // Lines as numbers, so comparing two is one integer compare.
  const ids = new Map<string, number>();
  const idOf = (line: string): number => {
    let id = ids.get(line);
    if (id === undefined) {
      id = ids.size;
      ids.set(line, id);
    }
    return id;
  };
  const x = Int32Array.from(a, idOf);
  const y = Int32Array.from(b, idOf);
  const deleted = new Uint8Array(x.length);
  const inserted = new Uint8Array(y.length);
  // Diagonals reach at most maxChanges + 1 either side of the centre.
  const size = 2 * (maxChanges + 2) + 1;
  const search: Search = { x, y, forward: new Int32Array(size), backward: new Int32Array(size), centre: maxChanges + 2 };
  if (!compare(search, 0, x.length, 0, y.length, maxChanges, deleted, inserted)) {
    return null;
  }
  return changes(deleted, inserted);
}

/** What one comparison's searches share: both sides, and the furthest x reached on each diagonal, either way. */
interface Search {
  readonly x: Int32Array;
  readonly y: Int32Array;
  readonly forward: Int32Array;
  readonly backward: Int32Array;
  /** The index of diagonal 0 in `forward` and `backward`. */
  readonly centre: number;
}

/**
 * Marks the lines of `x[xLo:xHi]` to delete and `y[yLo:yHi]` to insert to
 * turn one into the other, splitting at the middle snake of a shortest
 * edit script, as in Myers' paper, section 4b.
 *
 * @returns `false` if more than `limit` lines would change.
 */
function compare(
  s: Search,
  xLo: number,
  xHi: number,
  yLo: number,
  yHi: number,
  limit: number,
  deleted: Uint8Array,
  inserted: Uint8Array,
): boolean {
  while (xLo < xHi && yLo < yHi && s.x[xLo] === s.y[yLo]) {
    xLo++;
    yLo++;
  }
  while (xLo < xHi && yLo < yHi && s.x[xHi - 1] === s.y[yHi - 1]) {
    xHi--;
    yHi--;
  }
  if (xLo === xHi || yLo === yHi) {
    if (xHi - xLo + (yHi - yLo) > limit) {
      return false;
    }
    deleted.fill(1, xLo, xHi);
    inserted.fill(1, yLo, yHi);
    return true;
  }
  const snake = middleSnake(s, xLo, xHi, yLo, yHi, limit);
  if (snake === null) {
    return false;
  }
  // Each half of the script holds at least one change, so each part is
  // smaller than the whole, and their changes add up to the snake's.
  return (
    compare(s, xLo, snake.x, yLo, snake.y, snake.changes, deleted, inserted) &&
    compare(s, snake.u, xHi, snake.v, yHi, snake.changes, deleted, inserted)
  );
}

/** The middle snake of an edit script, from (x, y) to (u, v), and how many lines the whole script changes. */
interface Snake {
  readonly x: number;
  readonly y: number;
  readonly u: number;
  readonly v: number;
  readonly changes: number;
}

/**
 * Finds the middle snake of a shortest edit script turning `x[xLo:xHi]`
 * into `y[yLo:yHi]`, searching from both ends at once until the searches
 * meet.
 *
 * @returns the snake, or `null` if the script changes more than `limit` lines.
 */
function middleSnake(s: Search, xLo: number, xHi: number, yLo: number, yHi: number, limit: number): Snake | null {
  const n = xHi - xLo;
  const m = yHi - yLo;
  const delta = n - m;
  const odd = (delta & 1) !== 0;
  const { forward, backward, centre: c } = s;
  forward[c + 1] = 0;
  backward[c + 1] = 0;
  for (let d = 0; 2 * d - 1 <= limit; d++) {
    // Forward, from (xLo, yLo): forward[c + k] is the furthest x on diagonal k = x - y.
    for (let k = -d; k <= d; k += 2) {
      let x = k === -d || (k !== d && (forward[c + k - 1] ?? 0) < (forward[c + k + 1] ?? 0)) ? (forward[c + k + 1] ?? 0) : (forward[c + k - 1] ?? 0) + 1;
      let y = x - k;
      const x0 = x;
      const y0 = y;
      while (x < n && y < m && s.x[xLo + x] === s.y[yLo + y]) {
        x++;
        y++;
      }
      forward[c + k] = x;
      // The backward search's diagonal through this point, as it numbers them.
      const back = delta - k;
      if (odd && back >= -(d - 1) && back <= d - 1 && x + (backward[c + back] ?? 0) >= n) {
        if (2 * d - 1 > limit) {
          return null;
        }
        return { x: xLo + x0, y: yLo + y0, u: xLo + x, v: yLo + y, changes: 2 * d - 1 };
      }
    }
    // Backward, from (xHi, yHi): backward[c + k] is the furthest it's gone back on its diagonal k.
    for (let k = -d; k <= d; k += 2) {
      let x = k === -d || (k !== d && (backward[c + k - 1] ?? 0) < (backward[c + k + 1] ?? 0)) ? (backward[c + k + 1] ?? 0) : (backward[c + k - 1] ?? 0) + 1;
      let y = x - k;
      const x0 = x;
      const y0 = y;
      while (x < n && y < m && s.x[xHi - 1 - x] === s.y[yHi - 1 - y]) {
        x++;
        y++;
      }
      backward[c + k] = x;
      const ahead = delta - k;
      if (!odd && ahead >= -d && ahead <= d && x + (forward[c + ahead] ?? 0) >= n) {
        if (2 * d > limit) {
          return null;
        }
        return { x: xHi - x, y: yHi - y, u: xHi - x0, v: yHi - y0, changes: 2 * d };
      }
    }
  }
  return null;
}

/** The runs of lines marked deleted and inserted, pairing the unmarked lines on each side in order. */
function changes(deleted: Uint8Array, inserted: Uint8Array): Change[] {
  const out: Change[] = [];
  let i = 0;
  let j = 0;
  while (i < deleted.length || j < inserted.length) {
    if (i < deleted.length && j < inserted.length && deleted[i] === 0 && inserted[j] === 0) {
      i++;
      j++;
      continue;
    }
    const a = i;
    const b = j;
    while (i < deleted.length && deleted[i] === 1) {
      i++;
    }
    while (j < inserted.length && inserted[j] === 1) {
      j++;
    }
    out.push({ a, aLength: i - a, b, bLength: j - b });
  }
  return out;
}

/** How many changed lines a list of changes holds, deleted and inserted. */
export function changedLines(list: readonly Change[]): number {
  return list.reduce((sum, c) => sum + c.aLength + c.bLength, 0);
}

/**
 * Formats the changes as the hunks of a unified diff, each with up to
 * `context` unchanged lines around its changes. Changes closer than twice
 * that share a hunk.
 *
 * @returns each hunk's text, its `@@` line first, every line ending in a newline.
 */
export function hunks(a: readonly string[], b: readonly string[], list: readonly Change[], context: number): string[] {
  const out: string[] = [];
  let at = 0;
  while (at < list.length) {
    let end = at;
    while (end + 1 < list.length) {
      const here = list[end];
      const next = list[end + 1];
      if (here === undefined || next === undefined || next.a - (here.a + here.aLength) > 2 * context) {
        break;
      }
      end++;
    }
    const first = list[at];
    const last = list[end];
    if (first === undefined || last === undefined) {
      break;
    }
    const aStart = Math.max(0, first.a - context);
    const bStart = first.b - (first.a - aStart);
    const aEnd = Math.min(a.length, last.a + last.aLength + context);
    const bEnd = last.b + last.bLength + (aEnd - (last.a + last.aLength));
    const lines = [`@@ -${range(aStart, aEnd - aStart)} +${range(bStart, bEnd - bStart)} @@\n`];
    let i = aStart;
    for (let c = at; c <= end; c++) {
      const change = list[c];
      if (change === undefined) {
        continue;
      }
      for (; i < change.a; i++) {
        lines.push(line(" ", a[i] ?? ""));
      }
      for (let k = 0; k < change.aLength; k++) {
        lines.push(line("-", a[change.a + k] ?? ""));
      }
      for (let k = 0; k < change.bLength; k++) {
        lines.push(line("+", b[change.b + k] ?? ""));
      }
      i = change.a + change.aLength;
    }
    for (; i < aEnd; i++) {
      lines.push(line(" ", a[i] ?? ""));
    }
    out.push(lines.join(""));
    at = end + 1;
  }
  return out;
}

/** A hunk's range of lines, 1-based, as the unified format writes it: an empty range names the line before it. */
function range(start: number, length: number): string {
  if (length === 1) {
    return String(start + 1);
  }
  return `${String(length === 0 ? start : start + 1)},${String(length)}`;
}

/** One line of a hunk: its mark, its text, and a note if it has no line ending. */
function line(mark: string, text: string): string {
  return text.endsWith("\n") ? `${mark}${text}` : `${mark}${text}\n\\ No newline at end of file\n`;
}
