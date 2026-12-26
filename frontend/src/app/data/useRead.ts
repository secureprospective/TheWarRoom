import { useCallback, useEffect, useRef, useState } from 'react';
import { errorCodeFor, errorMessage } from './errorCodes';

// Infer T from the returned promise, not from the progress callback.
export type ReadPublish<T> = (reading: [T][T extends unknown ? 0 : never]) => void;
export type ReadContext<T> = { signal: AbortSignal; publish: ReadPublish<T> };
export type ReadResult<T> = {
  reading?: T;
  error?: string;
  errorCode?: string;
  pending: boolean;
  refresh: () => void;
};
export type UseReadOptions<T> = {
  enabled?: boolean;
  subscribe?: (reload: () => void) => () => void;
  keepPrevious?: boolean;
  formatError?: (cause: unknown) => string;
  deps?: readonly unknown[];
  // Prevent React effect re-runs when callers pass inline options objects.
  _tag?: never;
};

type State<T> = { key: string; reading?: T; error?: string; errorCode?: string; pending: boolean };

/** useRead unifies async React reads with abort, generation fencing, trailing coalesced reloads,
 *  and optional progressive publish. */
export function useRead<T>(
  key: string,
  read: (ctx: ReadContext<T>) => Promise<T>,
  options?: Omit<UseReadOptions<T>, '_tag'>,
): ReadResult<T> {
  const enabled = options?.enabled ?? true;
  const subscribe = options?.subscribe;
  const keepPrevious = options?.keepPrevious ?? false;
  const deps = options?.deps;
  const readRef = useRef(read);
  readRef.current = read;
  const formatErrorRef = useRef(options?.formatError);
  formatErrorRef.current = options?.formatError;
  const keepPreviousRef = useRef(keepPrevious);
  keepPreviousRef.current = keepPrevious;
  const refreshRef = useRef<() => void>(() => undefined);
  const refresh = useCallback(() => refreshRef.current(), []);
  const [result, setResult] = useState<State<T>>({ key, pending: enabled });

  useEffect(() => {
    if (!enabled) {
      refreshRef.current = () => undefined;
      return undefined;
    }
    let active = true;
    let running = false;
    let again = false;
    let filled = false;
    let generation = 0;
    let controller: AbortController | undefined;
    const isCurrent = (turn: number, signal: AbortSignal) =>
      active && turn === generation && !signal.aborted;
    const stopFlight = () => {
      generation++;
      controller?.abort();
      controller = undefined;
      running = false;
      again = false;
    };
    const run = () => {
      if (!active) return;
      if (running) { again = true; return; }
      running = true;
      const turn = ++generation;
      const ctrl = new AbortController();
      controller = ctrl;
      // Keep the last error until this read answers: clearing it here reads as a recovery to callers
      // that pace their retries on it.
      setResult(prev => prev.key === key || keepPreviousRef.current
        ? { ...prev, key, pending: true }
        : { key, pending: true });
      const publish: ReadPublish<T> = reading => {
        if (isCurrent(turn, ctrl.signal) && !filled) {
          setResult({ key, reading, pending: true });
        }
      };
      let task: Promise<T>;
      try {
        task = readRef.current({ signal: ctrl.signal, publish });
      } catch (cause) {
        task = Promise.reject(cause);
      }
      void task.then(
        reading => {
          if (!isCurrent(turn, ctrl.signal)) return;
          running = false;
          controller = undefined;
          filled = true;
          if (again) {
            again = false;
            setResult({ key, reading, pending: true });
            run();
            return;
          }
          setResult({ key, reading, pending: false });
        },
        cause => {
          if (!isCurrent(turn, ctrl.signal)) return;
          running = false;
          controller = undefined;
          if (again) {
            again = false;
            run();
            return;
          }
          filled = false;
          const format = formatErrorRef.current;
          setResult({
            key,
            error: format ? format(cause) : errorMessage(cause),
            errorCode: errorCodeFor(cause),
            pending: false,
          });
        },
      );
    };
    refreshRef.current = run;
    run();
    const unsub = subscribe?.(run);
    return () => {
      active = false;
      refreshRef.current = () => undefined;
      stopFlight();
      unsub?.();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, enabled, subscribe, ...(deps ?? [])]);

  if (!enabled) return { pending: false, refresh };
  if (result.key === key) {
    return {
      reading: result.reading,
      error: result.error,
      errorCode: result.errorCode,
      pending: result.pending,
      refresh,
    };
  }
  return keepPrevious
    ? { reading: result.reading, pending: true, refresh }
    : { pending: true, refresh };
}
