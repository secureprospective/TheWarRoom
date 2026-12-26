import { useEffect, useState } from 'react';
import { errorCodeFor, errorMessage } from '../data/errorCodes';
import type { ContractsProvider } from './contract';

type Result<T> = { reading?: T; error?: string; errorCode?: string; pending?: boolean };
// Infer T from the returned promise, not from the progress callback.
export type ReadPublish<T> = (reading: [T][T extends unknown ? 0 : never]) => void;

// Shared read-state helper kept temporarily until Stage 7a replaces all callers with useRead.
export function useContractRead<T>(
  key: string,
  read: (publish: ReadPublish<T>) => Promise<T>,
  provider: Pick<ContractsProvider, 'onChange'>,
): Result<T> {
  const [result, setResult] = useState<Result<T> & { key: string }>({ key, pending: true });
  useEffect(() => {
    let active = true;
    let running = false;
    let again = false;
    let held: T | undefined;
    const keep = (next: Result<T>) => {
      held = next.reading;
      setResult({ key, ...next });
    };
    const refresh = () => {
      if (running) { again = true; return; }
      running = true;
      const filled = held !== undefined;
      setResult(previous => previous.key === key ? { ...previous, pending: true }
        : { key, pending: true });
      const publish = (reading: T) => {
        if (active && !filled) keep({ reading, pending: true });
      };
      void read(publish).then(
        reading => ({ reading, pending: false }) as Result<T>,
        cause => ({
          error: errorMessage(cause), errorCode: errorCodeFor(cause), pending: false,
        }) as Result<T>,
      ).then(next => {
        running = false;
        if (!active) return;
        if (again) {
          again = false;
          if (next.reading !== undefined) keep({ reading: next.reading, pending: true });
          refresh(); return;
        }
        keep(next);
      });
    };
    refresh();
    const unsubscribe = provider.onChange(refresh);
    return () => {
      active = false;
      unsubscribe();
    };
  }, [key, provider]);
  return result.key === key
    ? { reading: result.reading, error: result.error, errorCode: result.errorCode, pending: result.pending }
    : { pending: true };
}
