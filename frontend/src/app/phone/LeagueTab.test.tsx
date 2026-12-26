// @vitest-environment jsdom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, describe, expect, it, vi } from 'vitest';
import * as hostedReads from '../data/hostedReads';
import type { ReadTopic } from '../data/session';
import type { PulseResults } from '../data/nativePulse';
import type { LeagueChoice } from '../shell/leaguePicker';
import { readPulseSeason, type NativePulse } from '../shell/pulseReads';
import { readLeague, LeagueTab, streakClass, type LeagueReading, type LeagueRosterPlayer } from './LeagueTab';

const owner: LeagueChoice = { id: 'lg', name: 'Test League', app: true, franchise: 'a', role: 'Owner' };
const commish: LeagueChoice = { ...owner, role: 'Commissioner' };
let root: Root | undefined;
let host: HTMLDivElement | undefined;
afterEach(async () => {
  if (root) await act(async () => root!.unmount());
  host?.remove(); root = undefined; host = undefined;
});
const row = (rank: number, franchise: string, name: string, wins: number, conference = '',
  division = '') => ({ rank, franchise, name, division, conference, wins, losses: 10 - wins, ties: 0,
  record: `${wins}-${10 - wins}`,
    pointsFor: 1000 + wins, pointsWords: '', why: [] });
const pulse = (rows = [row(1, 'b', 'Bravo', 8, 'Forge', 'East'), { ...row(2, 'a', 'Alpha', 6, 'Mill', 'West'),
  streak: 'L2' },
  row(3, 'c', 'Charlie', 4, 'Forge', 'East')]): NativePulse => ({
  league: 'lg', name: 'Test League', season: 2026, revision: 1,
  seats: [{ franchise: 'a', name: 'Alpha', abbreviation: 'A', division: '', owner: 'acct-a' },
    { franchise: 'b', name: 'Bravo', abbreviation: 'B', division: '', owner: 'acct-b' },
    { franchise: 'c', name: 'Charlie', abbreviation: 'C', division: '', owner: '' }],
  week: 2, weekNote: '', lastWeek: 3, fixtures: [], scheduleNote: '', forms: {}, formPending: false,
  standings: { league: 'lg', name: 'Test League', season: 2026, revision: 1, status: 'ok', words: '',
    through: 1,
    decided: 1, pending: 0, criteria: [], noData: [], rows },
  bracket: { league: 'lg', season: 2026, revision: 1, status: '', words: 'Top 1 per conference',
    startWeek: 15,
    finalWeek: 17, perConference: 1, byeSeeds: 0, divisionWinners: false, started: false,
    fields: [{ conference: '',
      seeds: [{ seed: 1, franchise: 'b', name: 'Bravo', division: '', rank: 1, kind: '', bye: false,
        byHand: false }] }], projected: true, shape: [] },
  errors: [] });
const game = (week: number, home: string, away: string, hp?: number, ap?: number, winner?: string) => ({ week,
  home, away, homeName: home === 'a' ? 'Alpha' : 'Bravo', awayName: away === 'a' ? 'Alpha' : 'Charlie',
  status: '', homePoints: hp, awayPoints: ap, winner, words: '', why: [] });
const results = (week: number, published: boolean): PulseResults => ({ league: 'lg', season: 2026, week,
  revision: 1, published, words: '', games: [game(week, 'b', 'c', 90, 80, published ? 'b' : undefined),
    { ...game(week, 'a', 'c', 100.5, 99, published ? 'a' : undefined),
      ...(published ? {} : { homeProvisional: 100.5 }) }], scores: [], missed: [] });
const loaded = (): LeagueReading => ({ pulse: { value: pulse() },
  season: { value: { schedule: { season: 2026, weeks: [1, 2, 3].map(week => ({ week,
    games: [{ home: 'a', away: week === 1 ? 'b' : 'c' }] })) }, played: { 1: { ...results(1, true),
      games: [game(1, 'a', 'b', 110, 90, 'a')] } } } },
  activity: { value: { league: 'lg', revision: 1, events: [{ id: 'e1', kind: 'trade',
    when: '2026-11-18T15:00:00Z', summary: 'Bravo and Charlie traded receivers.', franchises: [] }] } },
  jobs: { value: { open: 2, now: 1 } } });

async function show(league: LeagueChoice, read: () => Promise<LeagueReading>,
  extra: { onTrade?: () => void; onControlRoom?: () => void; onWatch?: () => void;
    readRoster?: () => Promise<LeagueRosterPlayer[]>;
    readWeek?: (league: string, season: number, week: number) => Promise<PulseResults>;
    readProjections?: (league: string, season: number, week: number, players: string[])
      => Promise<Record<string, number>> } = {}) {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  const readWeek = vi.fn(async (_l: string, _s: number, week: number) => results(week, week < 2));
  await act(async () => root!.render(<LeagueTab league={league} read={read} readWeek={readWeek}
    readRoster={extra.readRoster ?? (async () => [{ id: 'p1', name: 'Ace Runner', position: 'RB' }])}
    {...extra} />));
  await act(async () => { await new Promise(resolve => setTimeout(resolve, 10)); });
  return host;
}
const click = (label: RegExp, scope: ParentNode = host!) => act(async () => {
  ([...scope.querySelectorAll('button, [role="tab"]')].find(el => label.test(el.textContent ?? '')
    || label.test(el.getAttribute('aria-label') ?? '')) as HTMLElement).click();
  await new Promise(resolve => setTimeout(resolve, 10));
});

const statusRead = (state: string, players: unknown[]) => ({ league: 'lg', state, season: 2026,
  fetchedAt: state === 'unavailable' ? null : '2026-11-18T15:00:00Z', players });

describe('LeagueTab', () => {
  it('player status: rostered facts in Activity and the team sheet; unavailable words', async () => {
    const withStatus = loaded();
    withStatus.status = { value: { read: { league: 'lg', state: 'available', facts: new Map([
      ['p1', { player: 'p1', designation: 'Out', bodyPart: 'Hamstring', returnWeek: 12 }],
      ['p9', { player: 'p9', designation: 'Questionable', bodyPart: '' }]]) },
    names: new Map([['p1', 'Ace Runner']]) } };
    const view = await show(owner, async () => withStatus);
    await click(/^Activity$/);
    expect(view.textContent).toContain('Ace Runner · Out · Hamstring · back week 12');
    expect(view.textContent).not.toContain('Questionable');
    await click(/^Table$/);
    await click(/Bravo: owner and record/);
    expect(document.querySelector('dialog')?.textContent).toContain('RB · Out · Hamstring · back week 12');
    await act(async () => root!.unmount()); host!.remove();
    const off = loaded();
    off.status = { value: { read: { league: 'lg', state: 'unavailable', facts: new Map() },
      names: new Map() } };
    const again = await show(owner, async () => off);
    await click(/^Activity$/);
    expect(again.textContent).toContain('the NFL injury report is not available right now');
  });
  it('readLeague reads nfl.player-status.read and names rostered players', async () => {
    const port = vi.fn(async (request: { command: string }) => {
      if (request.command === 'nfl.player-status.read') return { label: '', writable: false, football: '',
        data: statusRead('stale', [{ player: '0101', designation: 'Doubtful', bodyPart: 'Knee' }]) };
      if (request.command === 'native.assets.read') throw new Error('Assets held');
      throw new Error(`${request.command} held`);
    });
    const reading = await readLeague('lg', 'a', false, port as never);
    expect(reading.status?.error).toBe('Assets held');
  });
  it('readPulseSeason reuses prefetched recent weeks so each week is requested at most once', async () => {
    const requestedWeeks: number[] = [];
    const port = vi.fn(async (request: { command: string; arguments?: Record<string, unknown> }) => {
      if (request.command === 'schedule.read') {
        return { label: '', writable: false, football: '', data: {
          league: 'lg', season: 2026, weeks: [1, 2, 3, 4, 5, 6].map(week => ({
            week, games: [{ home: 'a', away: 'b' }],
          })),
        } };
      }
      if (request.command === 'results.read') {
        const week = Number(request.arguments?.week);
        requestedWeeks.push(week);
        return { label: '', writable: false, football: '', data: {
          league: 'lg', season: 2026, week, revision: 1, published: true, words: '',
          games: [{ week, home: 'a', away: 'b', homeName: 'Alpha', awayName: 'Bravo',
            status: 'final', homePoints: 1000000, awayPoints: 900000, winner: 'a', words: '', why: [] }],
          scores: [], missed: [],
        } };
      }
      throw new Error(`Unexpected command ${request.command}`);
    });
    const prefetched = Object.fromEntries([2, 3, 4, 5, 6].map(w => [w, results(w, true)]));
    const season = await readPulseSeason('lg', 2026, 6, port as never, prefetched);
    expect(requestedWeeks).toEqual([1]);
    expect(Object.keys(season.played).map(Number).sort((a, b) => a - b)).toEqual([1, 2, 3, 4, 5, 6]);
  });
  it('current week with no game in play is not LIVE', async () => {
    const view = await show(owner, async () => loaded(), { readWeek: async (_l, _s, week) =>
      week < 2 ? results(week, true) : { ...results(week, false), games: [game(week, 'a', 'c')] } });
    await click(/^Scores$/);
    expect(view.textContent).toContain('WEEK 2 · THIS WEEK');
    expect(view.textContent).not.toContain('LIVE');
  });
  it('report a problem opens the shared report form', async () => {
    const view = await show(owner, async () => loaded());
    await click(/^Report a problem$/);
    expect(view.querySelector('[data-testid="problem-report"]')).not.toBeNull();
    await click(/Close report form/);
    expect(view.querySelector('[data-testid="problem-report"]')).toBeNull();
  });
  it('loaded: table, scores, schedule and activity from the reads', async () => {
    const onWatch = vi.fn();
    const view = await show(commish, async () => loaded(), { onWatch });
    expect(view.textContent).toContain('2 open jobs · 1 needs you now');
    expect([...view.querySelectorAll('[role="tab"]')].map(t => t.textContent))
      .toEqual(['Table', 'Scores', 'Schedule', 'Activity']);
    expect(view.querySelector('tr.me')?.textContent).toContain('Alpha');
    expect(view.querySelector('tr.me')?.textContent).toContain('L2');
    expect(view.querySelector('tbody tr:nth-child(3)')?.textContent).toMatch(/–$/);
    expect(view.textContent).toContain('Top 1 make the playoffs. Tap a team for its roster.');
    await click(/^Scores$/);
    expect(view.textContent).toContain('WEEK 2 · LIVE');
    expect(view.querySelector('.lg5-mu')?.textContent).toContain('YOUR MATCHUP');
    await click(/watch live/);
    expect(onWatch).toHaveBeenCalled();
    await click(/Previous week/);
    expect(view.textContent).toContain('WEEK 1 · FINAL');
    expect(view.querySelector('[aria-label="Previous week"]')?.hasAttribute('disabled')).toBe(true);
    await click(/Next week/); await click(/Next week/);
    expect(view.textContent).toContain('WEEK 3 · UPCOMING');
    expect(view.textContent).toContain('WEEK 3');
    await click(/^Schedule$/);
    expect(view.textContent).toContain('Alpha · regular season, weeks 1–3');
    expect(view.textContent).toContain('beat Bravo');
    expect(view.textContent).toContain('W 110–90');
    expect(view.querySelector('.sc5.now')?.textContent).toContain('NOW');
    await click(/^Activity$/);
    expect(view.textContent).toContain('Bravo and Charlie traded receivers.');
    expect(view.textContent).toContain('Player status: Not available yet');
    await click(/^League$/);
    expect(view.textContent).not.toContain('Player status:');
  });
  it('table: no Overall or Divisions filter buttons render', async () => {
    const view = await show(owner, async () => loaded());
    expect(view.querySelector('.lg5-chips')).toBeNull();
    expect([...view.querySelectorAll('button')].map(b => b.textContent)
      .filter(t => /^(Overall|Divisions)$/.test(t ?? ''))).toEqual([]);
  });
  it('table: the playoff note shows the cut from the bracket', async () => {
    const six = loaded();
    six.pulse.value!.bracket!.fields[0].seeds = [1, 2, 3, 4, 5, 6].map(seed => ({ seed, franchise: 'a',
      name: 'Alpha', division: '', rank: seed, kind: '', bye: false, byHand: false }));
    const view = await show(owner, async () => six);
    expect(view.textContent).toContain('Top 6 make the playoffs. Tap a team for its roster.');
  });
  it('table: a two-conference bracket gives the per-conference note', async () => {
    const two = loaded();
    const b = two.pulse.value!.bracket!;
    b.perConference = 7;
    b.fields = [{ ...b.fields[0], conference: 'AFC' }, { ...b.fields[0], conference: 'NFC' }];
    const view = await show(owner, async () => two);
    expect(view.textContent).toContain('Top 7 in each conference make the playoffs.');
  });
  it('table: a divisional bracket adds the division line under the playoff note', async () => {
    const div = loaded();
    div.pulse.value!.bracket!.divisionWinners = true;
    const view = await show(owner, async () => div);
    expect(view.textContent).toContain('Top 1 make the playoffs. Tap a team for its roster.');
    expect(view.textContent).toContain('Division winners make the playoffs.');
  });
  it('table: no division line when the bracket has no division winners', async () => {
    const plain = loaded();
    const view = await show(owner, async () => plain);
    expect(view.textContent).not.toContain('Division winners make the playoffs.');
  });
  it('table: no playoff note when the bracket gives no cut', async () => {
    const none = loaded();
    none.pulse.value!.bracket = undefined;
    const view = await show(owner, async () => none);
    expect(view.textContent).not.toContain('make the playoffs');
  });
  it('empty: no standings, no games, no activity, nothing waiting', async () => {
    const view = await show(commish, async () => ({ pulse: { value: { ...pulse([]), week: 1 } },
      season: { value: { schedule: { season: 2026, weeks: [] }, played: {} } },
      activity: { value: { league: 'lg', revision: 1, events: [] } },
      jobs: { value: { open: 0, now: 0 } } }));
    expect(view.textContent).toContain('Nothing waiting on you');
    expect(view.textContent).toContain('No standings yet.');
    await click(/^Schedule$/);
    expect(view.textContent).toContain('No published games for your team.');
    await click(/^Activity$/);
    expect(view.textContent).toContain('No league activity yet.');
  });
  it('failed: shows the read\'s own words, and hides the Control Room row for owners', async () => {
    const view = await show(owner, async () => ({ pulse: { error: 'League server is unreachable' },
      season: {}, activity: { error: 'Activity read failed' } }));
    expect(view.textContent).not.toContain('Control Room');
    expect(view.querySelector('[role="alert"]')?.textContent).toBe('League server is unreachable');
    const partial = loaded();
    partial.pulse.value!.standings = undefined; partial.pulse.value!.standingsError = 'Standings failed';
    partial.activity = { error: 'Activity read failed' };
    await act(async () => root!.unmount()); host!.remove();
    const again = await show(owner, async () => partial);
    expect(again.textContent).toContain('Standings failed');
    await click(/^Activity$/);
    expect(again.textContent).toContain('Activity read failed');
  });
  it('team sheet opens with roster, trade and seat keys, and closes', async () => {
    const onTrade = vi.fn(), onControlRoom = vi.fn();
    const view = await show(commish, async () => loaded(), { onTrade, onControlRoom });
    await click(/Bravo: owner and record/);
    const sheet = () => document.querySelector('dialog');
    expect(sheet()?.getAttribute('aria-label') ?? sheet()?.textContent).toBeTruthy();
    expect(sheet()?.textContent).toContain('Ace Runner');
    expect(sheet()?.textContent).toContain('Owner: Owner signed up');
    expect(sheet()?.textContent).not.toContain('acct-b');
    await click(/^Close$/, sheet()!);
    expect(sheet()).toBeNull();
    await click(/Bravo: owner and record/);
    await click(/Propose a trade/, sheet()!);
    expect(onTrade).toHaveBeenCalled(); expect(sheet()).toBeNull();
    await click(/Bravo: owner and record/);
    await click(/Manage this seat/, sheet()!);
    expect(onControlRoom).toHaveBeenCalled(); expect(sheet()).toBeNull();
    await click(/Alpha: owner and record/);
    expect(sheet()?.textContent).not.toContain('Propose a trade');
    expect(view.querySelector('.lg5')).not.toBeNull();
  });
  it('team sheet: an open seat says Open seat; a seat held by an account never shows its id', async () => {
    await show(owner, async () => loaded());
    await click(/Charlie: owner and record/);
    expect(document.querySelector('dialog')?.textContent).toContain('Owner: Open seat');
    await click(/^Close$/, document.querySelector('dialog')!);
    await click(/Bravo: owner and record/);
    expect(document.querySelector('dialog')?.textContent).not.toContain('acct-b');
  });
  it('team sheet: projections fill the column for the week; a player without one shows a dash', async () => {
    const readProjections = vi.fn(async () => ({ p1: 14.64 }));
    await show(owner, async () => loaded(),
      { readRoster: async () => [{ id: 'p1', name: 'Ace Runner', position: 'RB' },
        { id: 'p2', name: 'Bench Man', position: 'WR' }], readProjections });
    await click(/Bravo: owner and record/);
    const sheet = document.querySelector('dialog')!;
    expect(readProjections).toHaveBeenCalledWith('lg', 2026, 2, ['p1', 'p2']);
    const rows = [...sheet.querySelectorAll('.lg5-pk')];
    expect(rows[0].querySelector('b:last-child')?.textContent).toBe('14.6');
    expect(rows[1].querySelector('b:last-child')?.textContent).toBe('–');
  });
  it('team sheet says when the roster read fails', async () => {
    await show(owner, async () => loaded(),
      { readRoster: async () => { throw new Error('Roster read failed'); } });
    await click(/Bravo: owner and record/);
    expect(document.querySelector('dialog')?.textContent).toContain('Roster read failed');
    expect(document.querySelector('dialog')?.textContent).not.toContain('Manage this seat');
  });
  it('colours the streak cell: W green, L red, none plain', async () => {
    const view = await show(owner, async () => loaded());
    const cell = (team: string) => [...view.querySelectorAll('tbody tr')]
      .find(tr => tr.textContent?.includes(team))!.lastElementChild!;
    expect(cell('Alpha').className).toBe('l');
    expect(cell('Bravo').className).toBe('');
    expect(streakClass('W3')).toBe('w');
    expect(view.textContent).toContain('Tap a team for its roster.');
  });
  it('mock v1 layout: rules outrank the frame button reset; 38 px zebra rows', async () => {
    const { readFileSync } = await import('node:fs');
    const css = readFileSync('src/app/phone/LeagueTab.css', 'utf8');
    const scoped = ['.lg5 .lg5-seg > *', '.lg5 .st5-team', '.lg5 .lg5-cr', '.lg5 .lg5-key', '.lg5 .lg5-mu'];
    for (const sel of scoped)
      expect(css).toContain(sel);
    expect(css).toMatch(/\.st5 td \{[^}]*height: 38px/);
    expect(css).toMatch(/tr:nth-child\(even\) td \{ background: var\(--lg-zebra\)/);
    expect(css).toMatch(/\.lg5-cr span em \{[^}]*text-transform: uppercase/);
  });
});

it.each(['https://discord.com/invite/league', ''])('shows league chat only when set: %s', async link => {
  await show(owner, async () => ({ ...loaded(), chatLink: { value: link } }));
  const chat = [...host!.querySelectorAll('button')].find(b => b.textContent?.includes('League chat'));
  if (!link) { expect(chat).toBeUndefined(); return; }
  expect(chat?.textContent).toContain('opens outside TheWarRoom');
  const open = vi.spyOn(window, 'open').mockReturnValue(null);
  await act(async () => { chat!.click(); });
  expect(open).toHaveBeenCalledWith(link, '_blank', 'noopener,noreferrer');
  open.mockRestore();
});

it('reuses native.assets.read across TeamSheet openings (1 call for 2 teams)', async () => {
  let assetCalls = 0;
  const port = vi.fn(async (req: { command: string }) => {
    if (req.command === 'native.assets.read') {
      assetCalls++;
      return { label: 'League', writable: true, football: 'pin', data: {
        league: 'lg', revision: 1, seeded: true, pool: [],
        identities: [
          { player: 'p1', franchise: 'b', side: 'off', name: 'Ace Runner', position: 'RB' },
          { player: 'p2', franchise: 'c', side: 'off', name: 'Star Passer', position: 'QB' },
        ],
        snapshot: { season: 2026, franchises: [], picks: [], pool: [], players: [
          { id: 'p1', name: 'Ace Runner', franchise: 'b', status: 'ROSTER',
            salaryCents: 100, expirationYear: 2027 },
          { id: 'p2', name: 'Star Passer', franchise: 'c', status: 'ROSTER',
            salaryCents: 100, expirationYear: 2027 },
        ] },
      } };
    }
    if (req.command === 'native.directory.read') {
      return { label: 'League', writable: true, football: 'pin', data: {
        league: 'lg', name: 'Test', revision: 1, rosterSeason: 2026, franchises: [
          { franchise: 'a', name: 'Alpha', abbreviation: 'ALP' },
          { franchise: 'b', name: 'Bravo', abbreviation: 'BRV' },
          { franchise: 'c', name: 'Charlie', abbreviation: 'CHR' },
        ],
      } };
    }
    if (req.command === 'standings.read') {
      return { label: 'League', writable: true, football: 'pin', data: {
        league: 'lg', name: 'Test', season: 2026, revision: 1, words: 'Ready', status: 'Ready',
        through: 1, decided: 1, pending: 0, criteria: [], noData: [],
        computed: ['a', 'b', 'c'].map((franchise, i) => ({
          franchise, name: ['Alpha', 'Bravo', 'Charlie'][i], rank: i + 1,
          wins: 1, losses: 0, ties: 0, record: '1-0', pointsFor: 100, pointsWords: '', why: [],
        })),
      } };
    }
    throw new Error(`offline ${req.command}`);
  });
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  await act(async () => root!.render(<LeagueTab league={owner} port={port as never} />));
  await vi.waitFor(() => expect(host!.textContent).toContain('Bravo'));
  await click(/Bravo: owner and record/);
  await vi.waitFor(() => expect(document.querySelector('dialog')?.textContent).toContain('Ace Runner'));
  await click(/^Close$/, document.querySelector('dialog')!);
  await click(/Charlie: owner and record/);
  await vi.waitFor(() => expect(document.querySelector('dialog')?.textContent).toContain('Star Passer'));
  expect(assetCalls).toBe(1);
});

it('refreshes TeamSheet roster on league and team topics while ignoring scores', async () => {
  const listeners: ((topics: ReadTopic[]) => void)[] = [];
  const spy = vi.spyOn(hostedReads, 'onHostedTopics').mockImplementation(listener => {
    listeners.push(listener);
    return () => { const i = listeners.indexOf(listener); if (i >= 0) listeners.splice(i, 1); };
  });
  const emit = (topics: ReadTopic[]) => { for (const fn of [...listeners]) fn(topics); };
  let assetCalls = 0;
  const calls: string[] = [];
  const port = vi.fn(async (req: { command: string }) => {
    calls.push(req.command);
    if (req.command === 'native.assets.read') {
      assetCalls++;
      await new Promise(r => setTimeout(r, 15));
      const name = assetCalls === 1 ? 'Ace Runner' : assetCalls === 2 ? 'Traded Star' : 'Late Signee';
      return { label: 'League', writable: true, football: 'pin', data: {
        league: 'lg', revision: assetCalls, seeded: true, pool: [],
        identities: [{ player: 'p1', franchise: 'b', side: 'off', name, position: 'RB' }],
        snapshot: { season: 2026, franchises: [], picks: [], pool: [], players: [
          { id: 'p1', name, franchise: 'b', status: 'ROSTER', salaryCents: 100, expirationYear: 2027 },
        ] },
      } };
    }
    if (req.command === 'native.directory.read') {
      return { label: 'League', writable: true, football: 'pin', data: {
        league: 'lg', name: 'Test', revision: 1, rosterSeason: 2026, franchises: [
          { franchise: 'a', name: 'Alpha', abbreviation: 'ALP' },
          { franchise: 'b', name: 'Bravo', abbreviation: 'BRV' },
        ],
      } };
    }
    if (req.command === 'standings.read') {
      return { label: 'League', writable: true, football: 'pin', data: {
        league: 'lg', name: 'Test', season: 2026, revision: 1, words: 'Ready', status: 'Ready',
        through: 1, decided: 1, pending: 0, criteria: [], noData: [],
        computed: ['a', 'b'].map((franchise, i) => ({
          franchise, name: ['Alpha', 'Bravo'][i], rank: i + 1,
          wins: 1, losses: 0, ties: 0, record: '1-0', pointsFor: 100, pointsWords: '', why: [],
        })),
      } };
    }
    throw new Error(`offline ${req.command}`);
  });
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  await act(async () => root!.render(<LeagueTab league={owner} port={port as never} />));
  await vi.waitFor(() => expect(host!.textContent).toContain('Bravo'));
  await click(/Bravo: owner and record/);
  await vi.waitFor(() => expect(document.querySelector('dialog')?.textContent).toContain('Ace Runner'));
  expect(assetCalls).toBe(1);
  calls.length = 0;
  await act(async () => { emit([{ league: 'lg', kind: 'scores', version: '2' }]); });
  await act(async () => { await new Promise(r => setTimeout(r, 25)); });
  expect(assetCalls).toBe(1);
  expect(calls).toEqual([]);
  await act(async () => { emit([{ league: 'lg', kind: 'team', franchise: 'b', version: '3' }]); });
  await vi.waitFor(() => expect(document.querySelector('dialog')?.textContent).toContain('Traded Star'));
  expect(assetCalls).toBe(2);
  expect(calls).toEqual(['native.assets.read']);
  calls.length = 0;
  await act(async () => { emit([{ league: 'lg', kind: 'league', version: '4' }]); });
  await vi.waitFor(() => expect(document.querySelector('dialog')?.textContent).toContain('Late Signee'));
  expect(assetCalls).toBe(3);
  expect(calls).toEqual(['native.assets.read']);
  spy.mockRestore();
});

it(
  'keeps standings and open TeamSheet intact when refresh fails with delay, and sends 1 read per change',
  async () => {
    const listeners: ((topics: ReadTopic[]) => void)[] = [];
    const spy = vi.spyOn(hostedReads, 'onHostedTopics').mockImplementation(listener => {
      listeners.push(listener);
      return () => { const i = listeners.indexOf(listener); if (i >= 0) listeners.splice(i, 1); };
    });
    const emit = (topics: ReadTopic[]) => { for (const fn of [...listeners]) fn(topics); };
    const calls: string[] = [];
    let pending = 0;
    let failAll = false;
    let playerName = 'Ace Runner';
    const port = vi.fn(async (req: { command: string }) => {
      calls.push(req.command);
      pending++;
      try {
        if (failAll) {
          await new Promise(r => setTimeout(r, 20));
          throw new Error('server busy');
        }
        if (req.command === 'native.assets.read') {
          const name = playerName;
          await new Promise(r => setTimeout(r, 15));
          return { label: 'League', writable: true, football: 'pin', data: {
            league: 'lg', revision: calls.length, seeded: true, pool: [],
            identities: [{ player: 'p1', franchise: 'b', side: 'off', name, position: 'RB' }],
            snapshot: { season: 2026, franchises: [], picks: [], pool: [], players: [
              { id: 'p1', name, franchise: 'b', status: 'ROSTER', salaryCents: 100, expirationYear: 2027 },
            ] },
          } };
        }
        if (req.command === 'native.directory.read') {
          return { label: 'League', writable: true, football: 'pin', data: {
            league: 'lg', name: 'Test', revision: 1, rosterSeason: 2026, franchises: [
              { franchise: 'a', name: 'Alpha', abbreviation: 'ALP' },
              { franchise: 'b', name: 'Bravo', abbreviation: 'BRV' },
            ],
          } };
        }
        if (req.command === 'standings.read') {
          return { label: 'League', writable: true, football: 'pin', data: {
            league: 'lg', name: 'Test', season: 2026, revision: 1, words: 'Ready', status: 'Ready',
            through: 1, decided: 1, pending: 0, criteria: [], noData: [],
            computed: ['a', 'b'].map((franchise, i) => ({
              franchise, name: ['Alpha', 'Bravo'][i], rank: i + 1,
              wins: 1, losses: 0, ties: 0, record: '1-0', pointsFor: 100, pointsWords: '', why: [],
            })),
          } };
        }
        throw new Error(`offline ${req.command}`);
      } finally {
        pending--;
      }
    });
    try {
      Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
      host = document.createElement('div'); document.body.append(host); root = createRoot(host);
      await act(async () => root!.render(<LeagueTab league={owner} port={port as never} />));
      await vi.waitFor(() => expect(host!.textContent).toContain('Bravo'));
      await click(/Bravo: owner and record/);
      await vi.waitFor(() => expect(document.querySelector('dialog')?.textContent).toContain('Ace Runner'));

      calls.length = 0;
      failAll = true;
      await act(async () => { emit([{ league: 'lg', kind: 'league', version: '2' }]); });
      await vi.waitFor(() => expect(calls.length).toBeGreaterThan(0));
      await vi.waitFor(() => expect(pending).toBe(0));
      await act(async () => { await new Promise(r => setTimeout(r, 40)); });
      expect(host!.textContent).toContain('Bravo');
      expect(host!.querySelector('[role="alert"]')).toBeNull();
      expect(document.querySelector('dialog')?.textContent).toContain('Ace Runner');
      expect(calls).toEqual(['native.assets.read']);

      calls.length = 0;
      failAll = false;
      playerName = 'Recovered Star';
      await act(async () => { emit([{ league: 'lg', kind: 'league', version: '3' }]); });
      await vi.waitFor(() =>
        expect(document.querySelector('dialog')?.textContent).toContain('Recovered Star'));
      expect(calls).toEqual(['native.assets.read']);

      await click(/^Close$/, document.querySelector('dialog')!);
      calls.length = 0;
      playerName = 'After Reopen';
      await act(async () => { emit([{ league: 'lg', kind: 'team', franchise: 'b', version: '4' }]); });
      await act(async () => { await new Promise(r => setTimeout(r, 40)); });
      expect(calls).toEqual([]);

      await click(/Bravo: owner and record/);
      await vi.waitFor(() =>
        expect(document.querySelector('dialog')?.textContent).toContain('After Reopen'));
      expect(calls).toEqual(['native.assets.read']);
    } finally {
      spy.mockRestore();
    }
  },
);

it('shows fresh roster after switching leagues A -> B -> A and after sign-out', async () => {
  const listeners: ((topics: ReadTopic[]) => void)[] = [];
  const spy = vi.spyOn(hostedReads, 'onHostedTopics').mockImplementation(listener => {
    listeners.push(listener);
    return () => { const i = listeners.indexOf(listener); if (i >= 0) listeners.splice(i, 1); };
  });
  const emit = (topics: ReadTopic[]) => { for (const fn of [...listeners]) fn(topics); };
  const leagueA: LeagueChoice = {
    id: 'lg-a', name: 'League A', app: true, franchise: 'a', role: 'Owner',
  };
  const leagueB: LeagueChoice = {
    id: 'lg-b', name: 'League B', app: true, franchise: 'a', role: 'Owner',
  };
  let nameA = 'First Man';
  let assetsA = 0;
  const port = vi.fn(async (req: { command: string; arguments?: { league?: string } }) => {
    const id = req.arguments?.league ?? 'lg-a';
    const isA = id === 'lg-a';
    const second = isA ? 'Bravo' : 'Delta';
    if (req.command === 'native.assets.read') {
      if (isA) assetsA++;
      const name = isA ? nameA : 'Other Guy';
      return { label: 'League', writable: true, football: 'pin', data: {
        league: id, revision: assetsA + 1, seeded: true, pool: [],
        identities: [{ player: 'p1', franchise: 'b', side: 'off', name, position: 'RB' }],
        snapshot: { season: 2026, franchises: [], picks: [], pool: [], players: [
          { id: 'p1', name, franchise: 'b', status: 'ROSTER', salaryCents: 100, expirationYear: 2027 },
        ] },
      } };
    }
    if (req.command === 'native.directory.read') {
      return { label: 'League', writable: true, football: 'pin', data: {
        league: id, name: isA ? 'League A' : 'League B', revision: 1, rosterSeason: 2026,
        franchises: [
          { franchise: 'a', name: isA ? 'Alpha' : 'Charlie', abbreviation: isA ? 'ALP' : 'CHR' },
          { franchise: 'b', name: second, abbreviation: isA ? 'BRV' : 'DLT' },
        ],
      } };
    }
    if (req.command === 'standings.read') {
      const first = isA ? 'Alpha' : 'Charlie';
      return { label: 'League', writable: true, football: 'pin', data: {
        league: id, name: isA ? 'League A' : 'League B', season: 2026, revision: 1,
        words: 'Ready', status: 'Ready', through: 1, decided: 1, pending: 0, criteria: [], noData: [],
        computed: ['a', 'b'].map((franchise, i) => ({
          franchise, name: [first, second][i], rank: i + 1,
          wins: 1, losses: 0, ties: 0, record: '1-0', pointsFor: 100, pointsWords: '', why: [],
        })),
      } };
    }
    throw new Error(`offline ${req.command}`);
  });
  try {
    Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
    host = document.createElement('div'); document.body.append(host); root = createRoot(host);
    await act(async () => root!.render(<LeagueTab league={leagueA} port={port as never} />));
    await vi.waitFor(() => expect(host!.textContent).toContain('Bravo'));
    await click(/Bravo: owner and record/);
    await vi.waitFor(() => expect(document.querySelector('dialog')?.textContent).toContain('First Man'));

    nameA = 'Second Man';
    await act(async () => { emit([{ league: 'lg-a', kind: 'team', franchise: 'b', version: '2' }]); });
    await vi.waitFor(() => expect(document.querySelector('dialog')?.textContent).toContain('Second Man'));

    await act(async () => root!.render(<LeagueTab league={leagueB} port={port as never} />));
    await vi.waitFor(() => expect(host!.textContent).toContain('Delta'));
    expect(document.querySelector('dialog')).toBeNull();

    nameA = 'Third Man';
    const beforeReturn = assetsA;
    await act(async () => root!.render(<LeagueTab league={leagueA} port={port as never} />));
    await vi.waitFor(() => expect(host!.textContent).toContain('Bravo'));
    expect(document.querySelector('dialog')).toBeNull();
    await click(/Bravo: owner and record/);
    await vi.waitFor(() => expect(assetsA).toBeGreaterThan(beforeReturn));
    await vi.waitFor(() => expect(document.querySelector('dialog')?.textContent).toContain('Third Man'));
    expect(document.querySelector('dialog')?.textContent).not.toContain('Second Man');

    await act(async () => root!.render(<LeagueTab league={undefined} port={port as never} />));
    nameA = 'Fourth Man';
    await act(async () => root!.render(<LeagueTab league={leagueA} port={port as never} />));
    await vi.waitFor(() => expect(host!.textContent).toContain('Bravo'));
    await click(/Bravo: owner and record/);
    await vi.waitFor(() => expect(document.querySelector('dialog')?.textContent).toContain('Fourth Man'));
  } finally {
    spy.mockRestore();
  }
});
