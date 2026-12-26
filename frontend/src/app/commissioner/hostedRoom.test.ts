import { expect, it, vi } from 'vitest';
import { createHostedLineupRoom, createHostedRoom, type HostedPort } from './hostedRoom';
import type { HostedResponse } from './api';

const league = 'native.test';
const franchise = 'f1';
const pin = 'football-pin';

const assets = (revision: number, football = pin) => ({
  label: 'League', writable: true, football,
  data: {
    league, revision, seeded: true, pool: [], identities: [],
    snapshot: { season: 2026, franchises: [], players: [], picks: [], pool: [] },
  },
});

const lineup = (revision: number, football = pin) => ({
  label: 'League', writable: true, football,
  data: {
    league, name: 'Test', revision, season: 2026, week: 1, franchise, franchiseName: 'Team 1',
    zone: 'UTC', set: true, corrected: false, words: 'Set', reason: '',
    starters: [], bench: [],
    verdict: { status: 'ok', problems: [], words: 'Valid', penalty: '', flagged: false },
  },
});

it('createHostedLineupRoom sends only 2 parallel requests instead of 10', async () => {
  const seen: string[] = [];
  const port = vi.fn<HostedPort>(async req => {
    seen.push(req.command);
    if (req.command === 'native.assets.read') return assets(3);
    if (req.command === 'lineup.read') return lineup(3);
    throw new Error(`unexpected ${req.command}`);
  });
  const room = createHostedLineupRoom(league, franchise, port);
  await room.refresh(1);
  expect(seen.sort()).toEqual(['lineup.read', 'native.assets.read']);
  expect(room.peek().reading?.roster.revision).toBe(3);
  expect(room.peek().stale).toBe(false);
});

it('retries once on mixed revision mismatch and succeeds on the consistent retry', async () => {
  let assetCalls = 0;
  const port = vi.fn<HostedPort>(async req => {
    if (req.command === 'native.assets.read') {
      assetCalls++;
      return assets(assetCalls === 1 ? 1 : 2);
    }
    if (req.command === 'lineup.read') return lineup(2);
    throw new Error(`unexpected ${req.command}`);
  });
  const room = createHostedLineupRoom(league, franchise, port);
  await room.refresh(1);
  expect(assetCalls).toBe(2);
  expect(room.peek().error).toBe('');
  expect(room.peek().reading?.roster.revision).toBe(2);
});

it('fails cleanly when revision mismatch persists after the single retry', async () => {
  let assetCalls = 0;
  const port = vi.fn<HostedPort>(async req => {
    if (req.command === 'native.assets.read') { assetCalls++; return assets(1); }
    if (req.command === 'lineup.read') return lineup(2);
    throw new Error(`unexpected ${req.command}`);
  });
  const room = createHostedLineupRoom(league, franchise, port);
  await room.refresh(1);
  expect(assetCalls).toBe(2);
  expect(room.peek().stale).toBe(true);
  expect(room.peek().error).toContain('Could not refresh your league');
});

it('confirm enforces receipt minRevision and reports recorded change if refresh fails', async () => {
  let refreshPhase = false;
  let assetCallsAfterConfirm = 0;
  const port = vi.fn<HostedPort>(async req => {
    if (req.command === 'native.assets.read') {
      if (refreshPhase) assetCallsAfterConfirm++;
      return assets(refreshPhase && assetCallsAfterConfirm === 1 ? 3 : 3);
    }
    if (req.command === 'lineup.read') return lineup(3);
    if (req.command === 'commish.lineup.set' && req.mode === 'preview') {
      return { label: 'League', writable: true, football: pin,
        data: { question: 'Save lineup?', target: { league, name: 'Test', version: 3 },
          fields: [], affects: { readings: [], count: 1, words: 'Lineup' },
          blockers: [], safeguard: 'confirm' } };
    }
    if (req.command === 'commish.lineup.set' && req.mode === 'execute') {
      refreshPhase = true;
      return { label: 'League', writable: true, football: pin,
        data: { entry: 'e1', league, revision: 4, recordedAt: '2026-10-01T00:00:00Z',
          message: 'Saved' } };
    }
    throw new Error(`unexpected ${req.command}`);
  });
  const room = createHostedLineupRoom(league, franchise, port);
  await room.refresh(1);
  await room.review({ command: 'commish.lineup.set', mode: 'preview', arguments: {
    league, command: 'commish.lineup.set', args: { lineup: { season: 2026, franchise, week: 1,
      starters: [] } }, reason: '', expected: 3, request: 'k1', effective: 'now', visibility: 'private',
  } }, 'Save');
  await room.confirm();
  expect(assetCallsAfterConfirm).toBe(2);
  expect(room.peek().stale).toBe(true);
  expect(room.peek().message).toContain('recorded your change, but refreshing the league failed');
});

it('discards late responses after cancel/dispose and parallelizes full readBundle in 2 rounds', async () => {
  const waves: string[][] = [];
  const pending: { req: string; resolve: (v: HostedResponse) => void }[] = [];
  const port = vi.fn<HostedPort>(req => new Promise(resolve => {
    pending.push({ req: req.command, resolve });
  }));
  const room = createHostedRoom(league, franchise, port);
  const job = room.refresh(1);
  waves.push(pending.map(p => p.req).sort());
  expect(waves[0]).toEqual([
    'bids.read', 'commish.rules.read', 'draft.read', 'lineup.read',
    'native.assets.read', 'native.reserve.check', 'trades.read', 'waivers.read',
  ]);
  room.dispose();
  for (const p of pending) p.resolve(p.req === 'lineup.read' ? lineup(1) : assets(1));
  await job;
  expect(room.peek().reading).toBeUndefined();
});
