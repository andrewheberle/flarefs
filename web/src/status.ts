import { useLayoutEffect, useRef, useState } from "preact/hooks";

/** How long something has to take before a status message says so. */
const NOTICEABLE_MS = 1_000;

/** How long the message that the connection is back stays, for a screen reader to come to. */
const BACK_MS = 10_000;

/** What a status message says once the connection is back. */
export const CONNECTED = "Connected.";

/**
 * Whether `wait` has lasted long enough for a status message to say so. It
 * names what's being waited for, or is `null` when nothing is, and a wait for
 * something else starts afresh.
 */
export function useLasting(wait: string | null): boolean {
  const [lasted, setLasted] = useState<string | null>(null);
  useLayoutEffect(() => {
    setLasted(null);
    if (wait === null) {
      return;
    }
    const timer = setTimeout(() => {
      setLasted(wait);
    }, NOTICEABLE_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [wait]);
  return wait !== null && lasted === wait;
}

/**
 * Whether the connection has just come back, for {@link CONNECTED}, given
 * whether it's `down`. Once another message has `replaced` that one it's over,
 * or it would be said again after the other.
 */
export function useBack(down: boolean, replaced = false): boolean {
  const wasDown = useRef(false);
  const [back, setBack] = useState(false);
  useLayoutEffect(() => {
    setBack(!down && wasDown.current);
    if (down || !wasDown.current) {
      wasDown.current = down;
      return;
    }
    wasDown.current = false;
    const timer = setTimeout(() => {
      setBack(false);
    }, BACK_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [down]);
  useLayoutEffect(() => {
    if (replaced) {
      setBack(false);
    }
  }, [replaced]);
  return back && !down && !replaced;
}
