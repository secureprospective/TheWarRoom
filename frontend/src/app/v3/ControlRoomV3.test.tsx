// @vitest-environment jsdom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { NativeRequest } from '../commands/native';
import * as hostedReads from '../data/hostedReads';
import { hostedReads as hostedReadsStore, observeView } from '../data/hostedReads';
import type { ReadTopic } from '../data/session';
import { createHostedLeagueRoom, type HostedPort } from '../commissioner/hostedRoom';
import type { HostedControlRoomState } from '../commissioner/useHostedControlRoom';
import type { People } from '../commissioner/people';
import ControlRoomV3 from './ControlRoomV3';
import { CtrlLeagueV3 } from './CtrlLeagueV3';
import { CtrlPeopleV3 } from './CtrlPeopleV3';
import { CtrlSeasonV3 } from './CtrlSeasonV3';
import { CtrlServerV3 } from './CtrlServerV3';
import { CtrlFeedbackV3 } from './CtrlFeedbackV3';

const league = 'native.test';

const peopleFixture = (ownerTeam = 'Arizona Cardinals'): People => ({
  league,
  name: 'Test League',
  revision: 7,
  seats: [
    { franchise: 'f2', name: 'Detroit Lions', abbreviation: 'DET', owner: '', caretaker: 'acct.az' },
    { franchise: 'f1', name: ownerTeam, abbreviation: 'ARI', owner: 'acct.az' },
  ],
  roles: [{ person: 'acct.az', role: 'Commissioner' }],
  invites: [],
  dotCount: 0,
  dotStatus: 'No DOT seats',
  votes: [],
  succession: 'Commissioner active',
  actors: [{ person: 'acct.az', effectivePermissions: ['edit-lineups'] }],
  yourPermissions: ['edit-lineups'],
  yourRole: 'Commissioner',
  yourFranchise: 'f1',
  mayChangeRules: true,
  mayGrantRoles: true,
  mayPostNotices: true,
});

const bracketFixture = {
  league, name: 'Test League', season: 2026, revision: 7, status: 'Projected',
  words: 'Playoff bracket is not set.', preset: '', presets: [], started: false, startKnown: true,
  fields: [], projected: [], rounds: [], champion: null, title: {}, history: [], changes: [],
  rules: { words: '', perConference: 2, divisionWinners: 0, wildCards: 0, byeSeeds: 0,
    seeding: 'rules', reseed: false, startWeek: 15, finalWeek: 17, homeBonus: '0', shape: [] },
};

let host: HTMLDivElement;
let root: Root;
let authGeneration = 0;

beforeEach(() => {
  hostedReadsStore.endSession();
  authGeneration++;
  observeView({
    authGeneration: String(authGeneration), server: 'https://league.test', league,
    message: '', name: 'Commissioner', role: 'Commissioner',
    franchise: 'f1', franchiseName: 'Arizona Cardinals',
    seed: '', connection: '', helperId: '', confirmation: '', seats: [],
  });
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  host = document.createElement('div');
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  vi.restoreAllMocks();
});

function stubRoomState(port: HostedPort): HostedControlRoomState {
  const room = createHostedLeagueRoom(league, port);
  return {
    room,
    roomState: room.use(),
    jobsState: { pending: false, error: '' },
    fixState: { pending: false, error: '' },
    tab: 'people',
    definition: undefined,
    openedTab: undefined,
    initialValues: undefined,
    job: undefined,
    routeWords: '',
    feedbackRefreshVersion: 0,
    jobSnoozes: {},
    snoozeError: '',
    snoozePending: '',
    jobNow: vi.fn(),
    snoozeJob: vi.fn(),
    wakeJob: vi.fn(),
    openTool: vi.fn(),
    openSeasonTool: vi.fn(),
    showRoute: vi.fn(),
    navigateTo: vi.fn(),
    jobCount: 0,
    refreshAll: vi.fn(),
  } as unknown as HostedControlRoomState;
}

describe('ControlRoomV3 rendered tabs', () => {
  // 12-01 Lab soak: a refused read showed its error, but the footer still said "Reading…", so the
  // screen looked stuck forever.
  it('a refused Server or Feedback read stops saying Reading', async () => {
    const port = vi.fn<HostedPort>(async () => {
      throw new Error('Your commissioner access needs a fresh code.');
    });
    for (const Tab of [CtrlServerV3, CtrlFeedbackV3]) {
      const Wrapper = () => <Tab c={stubRoomState(port)} league={league} port={port}
        badge={null} people={peopleFixture()} />;
      await act(async () => root.render(<Wrapper />));
      await vi.waitFor(() => expect(host.textContent).toContain('fresh code'));
      expect(host.textContent).not.toContain('Reading');
      expect(host.textContent).toContain('could not be read');
    }
  });

  it('renders member names in People deputies/roles, plain copy, refresh via shell', async () => {
    const port = vi.fn<HostedPort>(async (request: NativeRequest) => {
      throw new Error(`Unexpected read ${request.command}`);
    });
    const refreshPeople = vi.fn();
    const Wrapper = () => (
      <CtrlPeopleV3
        c={stubRoomState(port)}
        league={league}
        port={port}
        badge={null}
        people={peopleFixture()}
        peoplePending={false}
        peopleError=""
        refreshPeople={refreshPeople}
      />
    );
    await act(async () => root.render(<Wrapper />));
    expect(host.textContent).toContain('Arizona Cardinals');
    expect(host.textContent).toContain('Quiet / last-seen and staff filters aren’t available yet.');
    expect(host.textContent).not.toContain('commish.people.read');
    expect(port).not.toHaveBeenCalled();

    const refreshBtn = [...host.querySelectorAll('button')]
      .find(btn => btn.textContent?.trim() === 'Refresh people');
    expect(refreshBtn).toBeDefined();
    await act(async () => refreshBtn!.click());
    expect(refreshPeople).toHaveBeenCalledTimes(1);
  });

  it('renders member names in the League ledger and notices, with plain newsletter copy', async () => {
    const port = vi.fn<HostedPort>(async (request: NativeRequest) => {
      if (request.command === 'commish.ledger.read' || request.command === 'commish.ledger.filtered.read') {
        return {
          data: {
            league, name: 'Test League', revision: 7,
            entries: [{
              id: 'e1', who: 'acct.az', what: 'Scoring updated', why: 'Owner vote',
              when: '2026-11-17T12:00:00Z', gravity: 'G1', undo: '', replacedAt: '',
            }],
          },
          label: 'League server', writable: true, football: 'held-pin',
        };
      }
      if (request.command === 'commish.notices.read') {
        return {
          data: {
            league, revision: 7,
            notices: [{
              id: 'n1', kind: 'notice', text: 'Draft moved', pinned: false,
              who: 'acct.az', when: '2026-11-17T12:00:00Z', withdrawn: false, change: '',
            }],
            notes: [], releases: [], mail: { words: '', recorded: [] },
          },
          label: 'League server', writable: true, football: 'held-pin',
        };
      }
      throw new Error(`Unexpected read ${request.command}`);
    });

    const Wrapper = () => (
      <CtrlLeagueV3
        c={stubRoomState(port)}
        league={league}
        port={port}
        badge={null}
        people={peopleFixture()}
      />
    );
    await act(async () => root.render(<Wrapper />));
    await vi.waitFor(() => expect(host.textContent).toContain('Scoring updated'));
    expect(host.textContent).toContain('Arizona Cardinals · Owner vote');
    expect(host.textContent).not.toContain('acct.az');
    expect(host.textContent).not.toContain('not on the server app yet');

    const newsletterBtn = [...host.querySelectorAll('button')]
      .find(btn => btn.textContent?.trim() === 'NEWSLETTER');
    expect(newsletterBtn).toBeDefined();
    await act(async () => newsletterBtn!.click());
    expect(host.textContent).toContain('Publishing the newsletter isn’t available yet.');
    expect(host.textContent).not.toContain('hosted command');
  });

  it('renders Contracts as the first Season calendar window row when opens is empty', async () => {
    const port = vi.fn<HostedPort>(async (request: NativeRequest) => {
      if (request.command === 'native.directory.read') {
        return {
          data: {
            league, name: 'Test League', revision: 7, rosterSeason: 2026, source: 'held',
            franchises: [{ franchise: 'f1', name: 'Arizona Cardinals', abbreviation: 'ARI' }],
          },
          label: 'Server', writable: true, football: 'held',
        };
      }
      if (request.command === 'commish.schedule.read') {
        return {
          data: { league, revision: 7, draft: [], published: [] },
          label: 'Server', writable: true, football: 'held',
        };
      }
      if (request.command === 'bracket.read') {
        return { data: bracketFixture, label: 'Server', writable: true, football: 'held' };
      }
      if (request.command === 'calendar.read') {
        return {
          data: {
            league, revision: 7, decision: {},
            clock: {
              windows: [
                { id: 'contracts', opens: [], start: '2026-03-01T00:00:00Z', live: true },
                { id: 'lineups', opens: ['lineup'], start: '2026-09-01T00:00:00Z', live: false },
              ],
              exceptions: [], tradeDeadline: null, secondsToTradeDeadline: null,
            },
          },
          label: 'Server', writable: true, football: 'held',
        };
      }
      throw new Error(`Unexpected read ${request.command}`);
    });

    const Wrapper = () => (
      <CtrlSeasonV3 c={stubRoomState(port)} league={league} port={port} badge={null} />
    );
    await act(async () => root.render(<Wrapper />));
    await vi.waitFor(() => expect(host.textContent).toContain('ACTION WINDOWS · 2'));
    const firstWindowRow = host.querySelector('.row b');
    expect(firstWindowRow?.textContent).toBe('Contracts');
  });

  it('uses one shared people query and propagates Refresh people to other tabs', async () => {
    let teamName = 'Arizona Cardinals';
    const port = vi.fn<HostedPort>(async (request: NativeRequest) => {
      if (request.command === 'commish.rules.read') {
        return {
          data: { league, name: 'Test League', revision: 7, rollover: '', sections: [] },
          label: 'Server', writable: true, football: 'held-pin',
        };
      }
      if (request.command === 'commish.jobs.read') {
        return {
          data: { league, name: 'Test League', revision: 7, jobs: [] },
          label: 'Server', writable: true, football: 'held-pin',
        };
      }
      if (request.command === 'commish.people.read') {
        return { data: peopleFixture(teamName), label: 'Server', writable: true, football: 'held-pin' };
      }
      if (request.command === 'commish.ledger.read' || request.command === 'commish.ledger.filtered.read') {
        return {
          data: {
            league, name: 'Test League', revision: 7,
            entries: [{
              id: 'e1', who: 'acct.az', what: 'Scoring updated', why: '',
              when: '2026-11-17T12:00:00Z', gravity: 'G1', undo: '', replacedAt: '',
            }],
          },
          label: 'Server', writable: true, football: 'held-pin',
        };
      }
      if (request.command === 'commish.notices.read') {
        return {
          data: {
            league, revision: 7, notices: [], notes: [], releases: [],
            mail: { words: '', recorded: [] },
          },
          label: 'Server', writable: true, football: 'held-pin',
        };
      }
      throw new Error(`Unexpected read ${request.command}`);
    });

    const setTab = vi.fn();
    await act(async () => root.render(
      <ControlRoomV3 league={league} port={port} tab="people" setTab={setTab} badge={null} />,
    ));
    await vi.waitFor(() => expect(host.textContent).toContain('Arizona Cardinals'));
    const peopleCalls = () => port.mock.calls.filter(([req]) => req.command === 'commish.people.read').length;
    expect(peopleCalls()).toBe(1);

    teamName = 'Desert Birds';
    const refreshBtn = [...host.querySelectorAll('button')]
      .find(btn => btn.textContent?.trim() === 'Refresh people');
    await act(async () => refreshBtn!.click());
    await vi.waitFor(() => expect(host.textContent).toContain('Desert Birds'));
    expect(peopleCalls()).toBe(2);

    await act(async () => root.render(
      <ControlRoomV3 league={league} port={port} tab="league" setTab={setTab} badge={null} />,
    ));
    await vi.waitFor(() => expect(host.textContent).toContain('Scoring updated'));
    expect(host.textContent).toContain('Desert Birds');
  });

  it('ignores non-league topics (such as scores) when refreshing people', async () => {
    const listeners: ((topics: ReadTopic[]) => void)[] = [];
    vi.spyOn(hostedReads, 'onHostedTopics').mockImplementation(listener => {
      listeners.push(listener);
      return () => { const i = listeners.indexOf(listener); if (i >= 0) listeners.splice(i, 1); };
    });
    const emit = (topics: ReadTopic[]) => { for (const fn of [...listeners]) fn(topics); };
    const port = vi.fn<HostedPort>(async (request: NativeRequest) => {
      if (request.command === 'commish.rules.read') {
        return { data: { league, name: 'Test League', revision: 7, rollover: '', sections: [] },
          label: 'Server', writable: true, football: 'held-pin' };
      }
      if (request.command === 'commish.jobs.read') {
        return { data: { league, name: 'Test League', revision: 7, jobs: [] },
          label: 'Server', writable: true, football: 'held-pin' };
      }
      if (request.command === 'commish.people.read') {
        return { data: peopleFixture(), label: 'Server', writable: true, football: 'held-pin' };
      }
      throw new Error(`Unexpected read ${request.command}`);
    });
    const peopleCalls = () => port.mock.calls.filter(([req]) => req.command === 'commish.people.read').length;

    await act(async () => root.render(
      <ControlRoomV3 league={league} port={port} tab="people" setTab={vi.fn()} badge={null} />,
    ));
    await vi.waitFor(() => expect(peopleCalls()).toBe(1));

    await act(async () => { emit([{ league, kind: 'scores', version: '2' }]); });
    await act(async () => { await new Promise(r => setTimeout(r, 0)); });
    expect(peopleCalls()).toBe(1);

    await act(async () => { emit([{ league, kind: 'league', version: '3' }]); });
    await vi.waitFor(() => expect(peopleCalls()).toBe(2));
  });

  it('loads only jobs and snoozes when opened on Jobs, and zero reads on Situations', async () => {
    const seen: string[] = [];
    const port = vi.fn<HostedPort>(async (request: NativeRequest) => {
      seen.push(request.command);
      if (request.command === 'commish.jobs.read') {
        return { data: { league, name: 'Test League', revision: 7, jobs: [] },
          label: 'Server', writable: true, football: 'held-pin' };
      }
      if (request.command === 'job.snoozes.read') {
        return { data: { snoozes: [] }, label: 'Server', writable: true, football: 'held-pin' };
      }
      throw new Error(`Unexpected eager read ${request.command}`);
    });
    await act(async () => root.render(
      <ControlRoomV3 league={league} port={port} tab="jobs" setTab={vi.fn()} badge={null} />,
    ));
    await vi.waitFor(() => expect(seen).toContain('commish.jobs.read'));
    await vi.waitFor(() => expect(seen).toContain('job.snoozes.read'));
    expect([...new Set(seen)].sort()).toEqual(['commish.jobs.read', 'job.snoozes.read']);

    seen.length = 0;
    await act(async () => root.unmount());
    root = createRoot(host);
    await act(async () => root.render(
      <ControlRoomV3 league={league} port={port} tab="situations" setTab={vi.fn()} badge={null} />,
    ));
    await act(async () => { await new Promise(r => setTimeout(r, 10)); });
    expect(seen).toEqual([]);
  });

  it('ignores scores topics for jobs refresh and discards stale league snooze writes', async () => {
    const listeners: ((topics: ReadTopic[]) => void)[] = [];
    vi.spyOn(hostedReads, 'onHostedTopics').mockImplementation(listener => {
      listeners.push(listener);
      return () => { const i = listeners.indexOf(listener); if (i >= 0) listeners.splice(i, 1); };
    });
    const emit = (topics: ReadTopic[]) => { for (const fn of [...listeners]) fn(topics); };
    const snoozeRequests: string[] = [];
    const resolvers = new Map<string, (value: { data: unknown; label: string; writable: boolean;
      football: string }) => void>();
    const job = { id: 'j1', name: 'Job 1', state: 'live', words: 'Do it',
      opens: '', closes: '', controls: [] };
    const port = vi.fn<HostedPort>(async (request: NativeRequest) => {
      if (request.command === 'commish.jobs.read') {
        const lg = String((request.arguments as { league: string }).league);
        return { data: { league: lg, name: 'Test League', revision: 7, jobs: [job] },
          label: 'Server', writable: true, football: 'held-pin' };
      }
      if (request.command === 'job.snoozes.read') {
        return { data: { snoozes: [] }, label: 'Server', writable: true, football: 'held-pin' };
      }
      if (request.command === 'job.snooze.set') {
        const lg = String((request.arguments as { league: string }).league);
        snoozeRequests.push(lg);
        return new Promise(resolve => { resolvers.set(lg, resolve); });
      }
      throw new Error(`Unexpected read ${request.command}`);
    });
    const jobsCalls = () => port.mock.calls.filter(([req]) => req.command === 'commish.jobs.read').length;
    await act(async () => root.render(
      <ControlRoomV3 league={league} port={port} tab="jobs" setTab={vi.fn()} badge={null} />,
    ));
    await vi.waitFor(() => expect(jobsCalls()).toBe(1));
    await act(async () => { emit([{ league, kind: 'scores', version: '2' }]); });
    await act(async () => { await new Promise(r => setTimeout(r, 10)); });
    expect(jobsCalls()).toBe(1);

    const clickSnooze = async () => {
      const summary = host.querySelector<HTMLElement>('summary[aria-label="Snooze Job 1"]');
      expect(summary).not.toBeNull();
      await act(async () => { summary!.click(); });
      const snoozeBtn = host.querySelector<HTMLButtonElement>('details.hosted-job-snooze button');
      expect(snoozeBtn).not.toBeNull();
      await act(async () => { snoozeBtn!.click(); });
    };
    await clickSnooze();
    await vi.waitFor(() => expect(resolvers.has(league)).toBe(true));
    await act(async () => root.render(
      <ControlRoomV3 league="native.other" port={port} tab="jobs" setTab={vi.fn()} badge={null} />,
    ));
    await vi.waitFor(() => expect(jobsCalls()).toBe(2));
    // Switching leagues mid-write clears snoozePending so the new league can snooze immediately.
    await clickSnooze();
    await vi.waitFor(() => expect(resolvers.has('native.other')).toBe(true));
    expect(snoozeRequests).toEqual([league, 'native.other']);
    await act(async () => {
      await new Promise(r => setTimeout(r, 15));
      resolvers.get(league)!({
        data: { snoozes: [{ league, jobId: 'j1', until: '2099-01-01T00:00:00Z' }] },
        label: 'Server', writable: true, football: 'held-pin',
      });
    });
    await act(async () => { await new Promise(r => setTimeout(r, 10)); });
    expect(host.textContent).not.toContain('2099');
    await act(async () => {
      resolvers.get('native.other')!({ data: { snoozes: [] },
        label: 'Server', writable: true, football: 'held-pin' });
    });
  });

  it('reads the rules again on a league topic after the first rules read failed', async () => {
    const listeners: ((topics: ReadTopic[]) => void)[] = [];
    vi.spyOn(hostedReads, 'onHostedTopics').mockImplementation(listener => {
      listeners.push(listener);
      return () => { const i = listeners.indexOf(listener); if (i >= 0) listeners.splice(i, 1); };
    });
    let reads = 0;
    const port = vi.fn<HostedPort>(async (request: NativeRequest) => {
      if (request.command !== 'commish.rules.read') throw new Error(`Unexpected read ${request.command}`);
      if (++reads === 1) throw new Error('blip');
      return { data: { league, name: 'Test League', revision: 7, rollover: '', sections: [] },
        label: 'Server', writable: true, football: 'held-pin' };
    });
    await act(async () => root.render(
      <ControlRoomV3 league={league} port={port} tab="rules" setTab={vi.fn()} badge={null} />,
    ));
    await vi.waitFor(() => expect(host.textContent).toContain('Could not refresh your league'));
    await act(async () => {
      for (const fn of [...listeners]) fn([{ league, kind: 'league', version: '9' }]);
    });
    await vi.waitFor(() => expect(host.textContent).not.toContain('Could not refresh your league'));
    expect(reads).toBe(2);
  });

  it('supports standalone mode with all 10 tabs, on-demand People, switching, and Refresh', async () => {
    const port = vi.fn<HostedPort>(async (request: NativeRequest) => {
      if (request.command === 'commish.jobs.read') {
        return { data: { league, name: 'Test League', revision: 7, jobs: [
          { id: 'j1', name: 'Rollover', state: 'upcoming', words: 'Open tool.',
            opens: '', closes: '', controls: ['CM-027'] },
        ] }, label: 'Server', writable: true, football: 'held-pin' };
      }
      if (request.command === 'job.snoozes.read') {
        return { data: { snoozes: [] }, label: 'Server', writable: true, football: 'held-pin' };
      }
      if (request.command === 'commish.rules.read') {
        return { data: { league, name: 'Test League', revision: 7, rollover: '', sections: [] },
          label: 'Server', writable: true, football: 'held-pin' };
      }
      if (request.command === 'commish.people.read') {
        return { data: peopleFixture(), label: 'Server', writable: true, football: 'held-pin' };
      }
      throw new Error(`Unexpected read ${request.command}`);
    });
    const peopleCalls = () => port.mock.calls.filter(([r]) => r.command === 'commish.people.read').length;
    await act(async () => root.render(<ControlRoomV3 league={league} port={port} />));
    await vi.waitFor(() => {
      expect(host.querySelector('[data-testid="hosted-control-room"]')).not.toBeNull();
    });
    const tabs = [...host.querySelectorAll('[role="tab"]')].map(btn =>
      btn.textContent?.replace(/\s+\d+$/, '').trim());
    expect(tabs).toEqual([
      'Jobs', 'Situations', 'Rules', 'Season', 'Fix', 'Picks', 'People', 'Feedback', 'League', 'Server',
    ]);
    await vi.waitFor(() => expect(host.querySelector('.cr-st')?.textContent).toBe('1'));
    expect(peopleCalls()).toBe(0);
    const rulesTab = [...host.querySelectorAll<HTMLButtonElement>('[role="tab"]')]
      .find(btn => btn.getAttribute('aria-label') === 'Rules')!;
    await act(async () => rulesTab.click());
    await vi.waitFor(() => expect(port.mock.calls.some(([r]) => r.command === 'commish.rules.read'))
      .toBe(true));
    expect(rulesTab.getAttribute('aria-selected')).toBe('true');
    expect(peopleCalls()).toBe(0);
    const peopleTab = [...host.querySelectorAll<HTMLButtonElement>('[role="tab"]')]
      .find(btn => btn.getAttribute('aria-label') === 'People')!;
    await act(async () => peopleTab.click());
    await vi.waitFor(() => expect(peopleCalls()).toBe(1));
    expect(peopleTab.getAttribute('aria-selected')).toBe('true');
    const jobsBefore = port.mock.calls.filter(([r]) => r.command === 'commish.jobs.read').length;
    const refreshBtn = host.querySelector<HTMLButtonElement>('.hosted-control-refresh')!;
    await act(async () => refreshBtn.click());
    await vi.waitFor(() =>
      expect(port.mock.calls.filter(([r]) => r.command === 'commish.jobs.read').length)
        .toBeGreaterThan(jobsBefore));
  });
});
