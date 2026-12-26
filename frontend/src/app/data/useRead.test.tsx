// @vitest-environment jsdom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, expect, it, vi } from 'vitest';
import { useRead, type ReadContext, type ReadResult } from './useRead';

const identityState = vi.hoisted(() => ({
  snapshot: { key: 'id-1', blocked: false, view: undefined as unknown },
  listeners: new Set<() => void>(),
}));
vi.mock('./hostedReads', () => ({
  hostedSnapshot: () => identityState.snapshot,
  onHostedChange: (fn: () => void) => {
    identityState.listeners.add(fn);
    return () => { identityState.listeners.delete(fn); };
  },
}));

let root: Root | undefined;
let host: HTMLDivElement | undefined;
const flush = () => act(async () => { await Promise.resolve(); await Promise.resolve(); });
const emitIdentity = (key: string, blocked: boolean) => {
  identityState.snapshot = { key, blocked, view: undefined };
  for (const fn of [...identityState.listeners]) fn();
};

afterEach(async () => {
  if (root) await act(async () => root!.unmount());
  host?.remove();
  identityState.snapshot = { key: 'id-1', blocked: false, view: undefined };
  identityState.listeners.clear();
});

function deferred<T>() {
  let resolve!: (v: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}

it('aborts on unmount and discards late resolution', async () => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  const flight = deferred<string>();
  let signal!: AbortSignal;
  let seen: ReadResult<string> | undefined;
  function Probe() {
    seen = useRead('k1', ctx => { signal = ctx.signal; return flight.promise; });
    return <span>{seen.reading ?? (seen.pending ? 'loading' : 'idle')}</span>;
  }
  await act(async () => root!.render(<Probe />));
  expect(signal.aborted).toBe(false);
  expect(host.textContent).toBe('loading');
  await act(async () => root!.unmount());
  root = undefined;
  expect(signal.aborted).toBe(true);
  await act(async () => { flight.resolve('late'); await Promise.resolve(); });
  expect(seen?.reading).toBeUndefined();
});

it('discards stale responses on key switch and preserves fresh data', async () => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  const first = deferred<string>();
  const second = deferred<string>();
  const signals: AbortSignal[] = [];
  function Probe({ k }: { k: string }) {
    const r = useRead<string>(k, ctx => {
      signals.push(ctx.signal);
      return k === 'a' ? first.promise : second.promise;
    });
    return <span>{r.reading ?? 'wait'}</span>;
  }
  await act(async () => root!.render(<Probe k="a" />));
  await act(async () => root!.render(<Probe k="b" />));
  expect(signals[0].aborted).toBe(true);
  await act(async () => { second.resolve('fresh'); });
  await flush();
  expect(host.textContent).toBe('fresh');
  await act(async () => { first.resolve('stale'); });
  await flush();
  expect(host.textContent).toBe('fresh');
});

it('recovers from synchronous throws and async rejections on refresh', async () => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  let attempt = 0;
  let api!: ReadResult<string>;
  function Probe() {
    api = useRead('crash', () => {
      attempt++;
      if (attempt === 1) throw new Error('sync boom');
      if (attempt === 2) return Promise.reject(new Error('async boom'));
      return Promise.resolve('recovered');
    });
    return <span>{api.error ?? api.reading ?? 'wait'}</span>;
  }
  await act(async () => root!.render(<Probe />));
  await flush();
  expect(host.textContent).toBe('sync boom');
  expect(api.pending).toBe(false);
  await act(async () => api.refresh());
  await flush();
  expect(host.textContent).toBe('async boom');
  await act(async () => api.refresh());
  await flush();
  expect(host.textContent).toBe('recovered');
});

it('coalesces subscribe bursts into one trailing re-read', async () => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  let fire!: () => void;
  const subscribe = (reload: () => void) => { fire = reload; return () => undefined; };
  const flights = [deferred<string>(), deferred<string>()];
  let calls = 0;
  function Probe() {
    const r = useRead('burst', () => flights[calls++].promise, { subscribe });
    return <span>{r.reading ?? 'wait'}:{r.pending ? 'p' : 'd'}</span>;
  }
  await act(async () => root!.render(<Probe />));
  expect(calls).toBe(1);
  act(() => { fire(); fire(); fire(); });
  await act(async () => { flights[0].resolve('v1'); });
  await flush();
  expect(calls).toBe(2);
  expect(host.textContent).toBe('v1:p');
  await act(async () => { flights[1].resolve('v2'); });
  await flush();
  expect(host.textContent).toBe('v2:d');
});

it('publishes progressive updates before first completion only', async () => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  const f1 = deferred<string>();
  const f2 = deferred<string>();
  let ctx1!: ReadContext<string>;
  let ctx2!: ReadContext<string>;
  let calls = 0;
  let api!: ReadResult<string>;
  function Probe() {
    api = useRead('prog', ctx => {
      if (calls++ === 0) { ctx1 = ctx; return f1.promise; }
      ctx2 = ctx; return f2.promise;
    });
    return <span>{api.reading ?? 'none'}:{api.pending ? 'p' : 'd'}</span>;
  }
  await act(async () => root!.render(<Probe />));
  act(() => ctx1.publish('partial-1'));
  expect(host.textContent).toBe('partial-1:p');
  await act(async () => { f1.resolve('full-1'); });
  await flush();
  expect(host.textContent).toBe('full-1:d');
  await act(async () => api.refresh());
  act(() => ctx2.publish('partial-2'));
  expect(host.textContent).toBe('full-1:p');
  await act(async () => { f2.resolve('full-2'); });
  await flush();
  expect(host.textContent).toBe('full-2:d');
});

it('fences and suspends reads on hosted identity changes', async () => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  const flights = [deferred<string>(), deferred<string>()];
  const signals: AbortSignal[] = [];
  let calls = 0;
  function Probe() {
    const r = useRead<string>('id-test', ctx => {
      signals.push(ctx.signal);
      return flights[calls++].promise;
    }, { hostedIdentity: true });
    return <span>{r.reading ?? (r.pending ? 'wait' : 'blocked')}</span>;
  }
  await act(async () => root!.render(<Probe />));
  expect(calls).toBe(1);
  await act(async () => emitIdentity('id-1', true));
  expect(signals[0].aborted).toBe(true);
  expect(host.textContent).toBe('blocked');
  await act(async () => { flights[0].resolve('leaked'); });
  await flush();
  expect(host.textContent).toBe('blocked');
  await act(async () => emitIdentity('id-2', false));
  expect(calls).toBe(2);
  await act(async () => { flights[1].resolve('id-2-data'); });
  await flush();
  expect(host.textContent).toBe('id-2-data');
});
