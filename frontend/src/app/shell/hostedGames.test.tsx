// @vitest-environment jsdom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { HostedPort } from '../commissioner/hostedRoom';
import { useHostedGames } from './hostedGames';

const reply = (data: unknown) => ({ data, football: '', writable: false, label: 'Server' });
const state = { possession: '12', down: 2, distance: 7, yardLine: 57, toEndzone: 57 };
const play = { id: 'p1', sequence: 1, text: 'Pass short right', clock: '8:42', period: 2,
  at: '2026-11-15T18:00:00Z', homeScore: 7, awayScore: 3, start: state, end: state, participants: [] };
const game = (id: string, away: string, home: string, status: 'in' | 'pre' = 'in') => ({
  season: 2026, week: 11, seasonType: 2, id, kickoff: '2026-11-15T18:00:00Z',
  home: { id: `${id}-h`, abbreviation: home, score: 7, record: '8-2' },
  away: { id: `${id}-a`, abbreviation: away, score: 3 },
  status, clock: '8:42', period: 2, state, last: play, plays: [play], box: [],
});

let root: Root | undefined;
let host: HTMLDivElement | undefined;
afterEach(async () => {
  if (root) await act(async () => root!.unmount());
  host?.remove(); root = undefined; host = undefined;
});

describe('useHostedGames', () => {
  it('fetches game detail without re-calling nfl.games.read when follow() changes', async () => {
    const g1 = game('101', 'BUF', 'KC');
    const g2 = game('102', 'DET', 'CHI');
    const games = [g1, g2];
    const port = vi.fn<HostedPort>(async request => {
      if (request.command === 'nfl.games.read') {
        return reply({ league: 'lg', board: { stale: false, source: 'ESPN',
          at: '2026-11-15T18:00:00Z', failure: '', games } });
      }
      if (request.command === 'nfl.game.read') {
        const found = games.find(g => g.id === request.arguments?.game)!;
        return reply({ league: 'lg', game: found, at: '2026-11-15T18:00:00Z',
          stale: false, words: '' });
      }
      throw new Error(`Unexpected read ${request.command}`);
    });
    const onChange = () => () => {};
    let current: ReturnType<typeof useHostedGames> | undefined;
    function Probe() {
      current = useHostedGames('lg', port, onChange);
      return <div>{current.view?.followed?.id ?? 'none'}</div>;
    }

    Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
    host = document.createElement('div'); document.body.append(host); root = createRoot(host);
    await act(async () => root!.render(<Probe />));
    await vi.waitFor(() => expect(host!.textContent).toBe('101'));

    const boardCalls = () => port.mock.calls.filter(([r]) => r.command === 'nfl.games.read').length;
    const detailCalls = () => port.mock.calls.filter(([r]) => r.command === 'nfl.game.read').length;
    expect(boardCalls()).toBe(1);
    expect(detailCalls()).toBe(1);

    await act(async () => { current!.follow('DET-CHI'); });
    await vi.waitFor(() => expect(host!.textContent).toBe('102'));
    expect(boardCalls()).toBe(1);
    expect(detailCalls()).toBe(2);
  });

  it('drops stale detail replies when switching games rapidly', async () => {
    const g1 = game('101', 'BUF', 'KC');
    const g2 = game('102', 'DET', 'CHI');
    const games = [g1, g2];
    let resolveSlow: ((value: ReturnType<typeof reply>) => void) | undefined;
    const port = vi.fn<HostedPort>(async request => {
      if (request.command === 'nfl.games.read') {
        return reply({ league: 'lg', board: { stale: false, source: 'ESPN',
          at: '2026-11-15T18:00:00Z', failure: '', games } });
      }
      if (request.command === 'nfl.game.read') {
        if (request.arguments?.game === '101') {
          return new Promise(resolve => { resolveSlow = resolve; });
        }
        return reply({ league: 'lg', game: g2, at: '2026-11-15T18:00:00Z',
          stale: false, words: '' });
      }
      throw new Error(`Unexpected read ${request.command}`);
    });
    const onChange = () => () => {};
    let current: ReturnType<typeof useHostedGames> | undefined;
    function Probe() {
      current = useHostedGames('lg', port, onChange);
      return <div>{current.view?.followed?.id ?? 'none'}</div>;
    }

    Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
    host = document.createElement('div'); document.body.append(host); root = createRoot(host);
    await act(async () => root!.render(<Probe />));
    await vi.waitFor(() => expect(resolveSlow).toBeDefined());

    await act(async () => { current!.follow('DET-CHI'); });
    await vi.waitFor(() => expect(host!.textContent).toBe('102'));

    // Late reply for g1 must NOT overwrite g2.
    await act(async () => {
      resolveSlow!(reply({ league: 'lg', game: g1, at: '2026-11-15T18:00:00Z',
        stale: false, words: '' }));
      await new Promise(r => setTimeout(r, 0));
    });
    expect(host!.textContent).toBe('102');
  });
});
