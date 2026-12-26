// @vitest-environment jsdom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, expect, it, vi } from 'vitest';
import type { HostedPort } from '../commissioner/hostedRoom';
import { useWallGames } from './useWallGames';

let root: Root | undefined;
let host: HTMLDivElement | undefined;
afterEach(async () => {
  if (root) await act(async () => root!.unmount());
  host?.remove();
  vi.useRealTimers();
});

it('never overlaps slow wall reads and coalesces change bursts into one trailing run', async () => {
  vi.useFakeTimers();
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  host = document.createElement('div');
  document.body.append(host);
  root = createRoot(host);
  let fire!: () => void;
  const onChange = (load: () => void) => { fire = load; return () => undefined; };
  let active = 0;
  let maxActive = 0;
  const resolvers: (() => void)[] = [];
  const port = vi.fn<HostedPort>(req => new Promise(resolve => {
    if (req.command !== 'nfl.games.read') {
      resolve({ label: 'Live', writable: false, football: 'pin', data: { league: 'lg', games: [] } });
      return;
    }
    active++;
    maxActive = Math.max(maxActive, active);
    resolvers.push(() => {
      active--;
      resolve({
        label: 'Live', writable: false, football: 'pin',
        data: { league: 'lg', board: { stale: false, source: 'ESPN',
          at: '2026-11-15T18:00:00Z', failure: '', games: [] } },
      });
    });
  }));
  function Probe() {
    useWallGames('lg', port, 4, onChange, 1000);
    return null;
  }
  await act(async () => root!.render(<Probe />));
  expect(resolvers).toHaveLength(1);
  act(() => { fire(); fire(); fire(); });
  await act(async () => { await vi.advanceTimersByTimeAsync(5000); });
  expect(maxActive).toBe(1);
  expect(resolvers).toHaveLength(1);
  await act(async () => { resolvers[0](); await Promise.resolve(); });
  expect(resolvers).toHaveLength(2);
  await act(async () => { resolvers[1](); await Promise.resolve(); });
  expect(maxActive).toBe(1);
  expect(resolvers).toHaveLength(2);
});
