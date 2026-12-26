import { createReadQuery } from '../data/query';
import { errorCodeFor } from '../data/errorCodes';
import { hostedWorkflow, type HostedResponse } from './api';
import type { NativeRequest } from '../commands/native';
import { parseDraft, type Draft } from '../draftroom/draft';
import { parseRules, type Rules } from './rules';
import { parsePreview, type Preview } from './preview';
import { parseReceipt } from './proxy';
import {
  parseHostedLineup,
  parseHostedReserves,
  parseHostedRoster,
  type HostedLineup,
  type HostedReserves,
  type HostedRoster,
} from './hostedReadings';

import {
  parseHostedMarket,
  parseHostedBids,
  parseHostedWaivers,
  parseHostedTrades,
  parseHostedResults,
  parseHostedStandings,
  type HostedMarkets,
} from './hostedMarkets';

export type HostedReading = {
  markets: HostedMarkets;
  lineup: HostedLineup;
  roster: HostedRoster;
  reserves: HostedReserves;
  draft: Draft;
  rules: Rules;
  label: string;
  writable: boolean;
  football: string;
  readAt: number;
};
type Review = {
  request: NativeRequest;
  preview: Preview | null;
  summary: string;
};
export type HostedRoomBase = {
  label: string;
  writable: boolean;
  football: string;
  readAt: number;
};
export type HostedLeagueReading = Pick<HostedReading, 'rules' | 'label' | 'writable' | 'football' | 'readAt'>;
export type HostedLineupReading = Pick<HostedReading,
  'lineup' | 'roster' | 'label' | 'writable' | 'football' | 'readAt'>;
class MixedRevisionError extends Error {}
type State<R> = {
  reading?: R;
  stale: boolean;
  pending: boolean;
  error: string;
  errorCode?: string;
  message: string;
  review?: Review;
  market?: ReturnType<typeof parseHostedMarket>;
};
export type HostedPort = (request: NativeRequest, football?: string) => Promise<HostedResponse>;

// One signed-in franchise, held only in memory. No local store, queue or authoritative fallback.
export function createHostedRoom(
  league: string,
  franchise: string,
  port: HostedPort = hostedWorkflow,
) {
  return createRoom(league, franchise, port, (week, isCurrent) =>
    readBundle(league, franchise, port, week, isCurrent), r => r.rules.revision);
}

export function createHostedLineupRoom(
  league: string,
  franchise: string,
  port: HostedPort = hostedWorkflow,
) {
  return createRoom(league, franchise, port, week => readLineupBundle(league, franchise, port, week),
    r => r.roster.revision);
}

export function createHostedLeagueRoom(league: string, port: HostedPort = hostedWorkflow) {
  return createRoom(league, '', port, async () => {
    const response = await port({ command: 'commish.rules.read', mode: 'read', arguments: { league } });
    const rules = parseRules(response.data);
    if (rules.league !== league) throw new Error('Wrong league rules');
    return { rules, label: response.label, writable: response.writable,
      football: response.football, readAt: Date.now() };
  }, r => r.rules.revision);
}

function createRoom<R extends HostedRoomBase>(
  league: string,
  franchise: string,
  port: HostedPort,
  readBundle: (week: number, isCurrent: () => boolean) => Promise<R>,
  revisionOf: (reading: R) => number,
) {
  let activeTurn = 0;
  let pendingMinRevision: number | undefined;
  const readConsistent = async (week: number): Promise<R> => {
    const turn = activeTurn;
    const minRevision = pendingMinRevision;
    const isCurrent = () => turn === activeTurn;
    const readOnce = async () => {
      const next = await readBundle(week, isCurrent);
      if (minRevision !== undefined && revisionOf(next) < minRevision) {
        throw new MixedRevisionError('League readings changed. Refresh again.');
      }
      return next;
    };
    try {
      return await readOnce();
    } catch (cause) {
      if (!(cause instanceof MixedRevisionError) || !isCurrent()) throw cause;
      return await readOnce();
    }
  };
  const query = createReadQuery('commissioner.TargetNativeLineup', {
    initial: (): State<R> => ({ stale: true, pending: false, error: '', message: '' }),
    retainErrorWhilePending: true,
    read: (_league: string, _franchise: string, week: number, _at: string) => readConsistent(week),
    accept: reading => ({ reading, stale: false }),
    failure: cause => {
      query.set({ stale: true, message: '' });
      const said = cause instanceof Error ? cause.message : '';
      if (said.includes('fresh authenticator code')) return said;
      return 'Could not refresh your league. Saved readings are read-only. ' +
        'Check your connection, seat and authenticator, then refresh.';
    },
  });
  const store = query.store;
  let generation = 0;
  let reviewing = false;
  let activeWeek = 1;
  async function refresh(week = activeWeek, minRevision?: number): Promise<boolean> {
    if (store.getState().pending) return false;
    activeWeek = week;
    const turn = ++generation;
    activeTurn = turn;
    pendingMinRevision = minRevision;
    query.invalidate();
    store.setState({ review: undefined, market: undefined });
    await query.load([league, franchise, week, '']);
    if (turn !== generation) return false;
    pendingMinRevision = undefined;
    return !store.getState().error;
  }
  const canChange = () => {
    const s = store.getState();
    return !s.pending && !s.stale && Boolean(s.reading?.writable && s.reading.football);
  };
  async function review(request: NativeRequest, summary: string) {
    if (!canChange()) return;
    if (request.mode !== 'preview' && request.command !== 'draft.pick') return;
    const turn = generation;
    reviewing = true;
    store.setState({
      pending: true,
      error: '',
      errorCode: undefined,
      message: '',
      review: undefined,
    });
    try {
      const preview =
        request.mode === 'preview'
          ? parsePreview((await port(request, store.getState().reading?.football)).data)
          : null;
      if (turn !== generation) return;
      const next = { request, preview, summary };
      store.setState({ review: next });
    } catch (cause) {
      if (turn !== generation) return;
      const why = cause instanceof Error && cause.message ? ` The server said: ${cause.message.trim()}.` : '';
      store.setState({
        stale: true,
        error:
          `Could not check this change.${why} Nothing is queued. Refresh your league before trying again.`,
        errorCode: errorCodeFor(cause),
      });
    } finally {
      if (turn === generation) {
        reviewing = false;
        store.setState({ pending: false });
      }
    }
  }
  async function market(command: string) {
    if (!canChange()) return;
    const turn = generation;
    store.setState({ pending: true, review: undefined, market: undefined, errorCode: undefined });
    try {
      const response = await port({
        command: 'commish.market.read',
        mode: 'read',
        arguments: { league, command },
      });
      const market = parseHostedMarket(response.data);
      if (turn !== generation) return;
      if (
        market.league !== league ||
        market.revision !== revisionOf(store.getState().reading!) ||
        response.football !== store.getState().reading?.football ||
        !response.writable
      )
        throw new Error('League changed');
      store.setState({ market });
    } catch (cause) {
      if (turn === generation)
        store.setState({
          stale: true,
          message: '',
          error: 'Could not read commissioner choices. Refresh before choosing another action.',
          errorCode: errorCodeFor(cause),
        });
    } finally {
      if (turn === generation) store.setState({ pending: false });
    }
  }
  async function confirm() {
    const s = store.getState();
    if (!canChange() || !s.review || s.review.preview?.blockers.length) return;
    const review = s.review;
    const turn = generation;
    let recordedRevision: number | undefined;
    store.setState({ pending: true, review: undefined, error: '', errorCode: undefined });
    try {
      const request = { ...review.request, mode: 'execute' } as NativeRequest;
      const receipt = parseReceipt((await port(request, s.reading?.football)).data);
      if (turn !== generation) return;
      if (receipt.league !== league) throw new Error('Wrong league receipt');
      recordedRevision = receipt.revision;
      store.setState({
        message: 'The server recorded your change. Refreshing the league.',
      });
    } catch (cause) {
      if (turn !== generation) return;
      store.setState({
        stale: true,
        error: cause instanceof Error ? cause.message :
          'The change was not confirmed. It may have reached the server. ' +
          'Refresh before trying again; nothing will be sent automatically.',
        errorCode: errorCodeFor(cause),
      });
      return;
    } finally {
      if (turn === generation) store.setState({ pending: false });
    }
    const refreshed = await refresh(activeWeek, recordedRevision);
    if (!refreshed && store.getState().error) {
      store.setState({
        stale: true,
        message: 'The server recorded your change, but refreshing the league failed. ' +
          'Refresh before making another change.',
      });
    }
  }
  const cancel = () => {
    // A refresh, market read or submitted change must finish even if the editor closes.
    if (store.getState().pending && !reviewing) {
      store.setState({ review: undefined });
      return;
    }
    generation++;
    activeTurn = generation;
    pendingMinRevision = undefined;
    reviewing = false;
    store.setState({ pending: false, review: undefined });
  };
  const dispose = () => {
    generation++;
    activeTurn = generation;
    pendingMinRevision = undefined;
    reviewing = false;
    query.invalidate();
    store.setState({
      reading: undefined,
      stale: true,
      pending: false,
      review: undefined,
      market: undefined,
    });
  };
  return {
    refresh,
    review,
    confirm,
    market,
    cancel,
    dispose,
    canChange,
    peek: store.getState,
    use: query.use,
  };
}
export type HostedRoom = ReturnType<typeof createHostedRoom>;
export type HostedLineupRoom = ReturnType<typeof createHostedLineupRoom>;

function unavailableLineup(league: string, franchise: string, season: number, week: number,
  revision: number): HostedLineup {
  return {
    available: false,
    league,
    franchise,
    season,
    week,
    revision,
    words: 'The lineup could not be read. Ask the server operator to check football evidence ' +
      'for this season, then refresh.',
    verdict: 'Lineup changes are unavailable.',
    starters: [],
    bench: [],
  };
}

async function readLineupBundle(league: string, franchise: string, port: HostedPort,
  week: number): Promise<HostedLineupReading> {
  const [assets, lineup] = await Promise.all([
    port({ command: 'native.assets.read', mode: 'read', arguments: { league } }),
    port({ command: 'lineup.read', mode: 'read', arguments: { league, franchise, week, at: '' } })
      .catch(() => null),
  ]);
  const roster = parseHostedRoster(assets.data);
  const parsedLineup = lineup === null
    ? unavailableLineup(league, franchise, roster.season, week, roster.revision)
    : parseHostedLineup(lineup.data);
  const football = lineup?.football ?? assets.football;
  if (
    parsedLineup.league !== league ||
    parsedLineup.franchise !== franchise ||
    roster.league !== league ||
    parsedLineup.revision !== roster.revision ||
    assets.football !== football
  ) {
    throw new MixedRevisionError('League readings changed. Refresh again.');
  }
  return {
    roster,
    lineup: parsedLineup,
    label: lineup?.label ?? assets.label,
    writable: assets.writable && (lineup?.writable ?? true),
    football,
    readAt: Date.now(),
  };
}

async function readBundle(league: string, franchise: string, port: HostedPort, week: number,
  isCurrent: () => boolean = () => true) {
  const round1: NativeRequest[] = [
    { command: 'native.assets.read', mode: 'read', arguments: { league } },
    { command: 'lineup.read', mode: 'read', arguments: { league, franchise, week, at: '' } },
    { command: 'native.reserve.check', mode: 'read', arguments: { league } },
    { command: 'draft.read', mode: 'read', arguments: {
      league, franchise, season: 0, at: '0001-01-01T00:00:00Z',
    } },
    { command: 'commish.rules.read', mode: 'read', arguments: { league } },
    { command: 'bids.read', mode: 'read', arguments: { league, franchise } },
    { command: 'waivers.read', mode: 'read', arguments: { league, franchise, at: new Date().toISOString() } },
    { command: 'trades.read', mode: 'read', arguments: { league, viewer: franchise } },
  ];
  const [assets, lineupReply, reserves, draft, rules, bids, waivers, trades] = await Promise.all(
    round1.map(request => request.command === 'lineup.read'
      ? port(request).catch(() => null)
      : port(request)),
  );
  if (!assets || !reserves || !draft || !rules || !bids || !waivers || !trades) {
    throw new Error('Could not read league bundle.');
  }
  const lineup = lineupReply ?? { ...assets, data: null };
  if (!isCurrent()) throw new Error('Read superseded.');
  const roster = parseHostedRoster(assets.data);
  const season = roster.season;
  const [games, standings] = await Promise.all([
    port({ command: 'results.read', mode: 'read', arguments: { league, season, week } }),
    port({ command: 'standings.read', mode: 'read', arguments: { league, season } }),
  ]);
  const allReplies = [lineup, reserves, draft, rules, bids, waivers, trades, games, standings];
  const reading: HostedReading = {
    markets: {
      bids: parseHostedBids(bids.data),
      waivers: parseHostedWaivers(waivers.data),
      trades: parseHostedTrades(trades.data),
      results: parseHostedResults(games.data),
      standings: parseHostedStandings(standings.data),
    },
    lineup: lineup.data === null
      ? unavailableLineup(league, franchise, season, week, roster.revision)
      : parseHostedLineup(lineup.data),
    roster,
    reserves: parseHostedReserves(reserves.data),
    draft: parseDraft(draft.data),
    rules: parseRules(rules.data),
    label: lineup.label,
    writable: allReplies.every(r => r.writable),
    football: lineup.football,
    readAt: Date.now(),
  };
  if (
    reading.lineup.league !== league ||
    reading.lineup.franchise !== franchise ||
    reading.draft.league !== league ||
    reading.rules.league !== league ||
    reading.roster.league !== league ||
    [reading.lineup, reading.draft, reading.rules, ...Object.values(reading.markets)].some(
      r => r.revision !== roster.revision,
    ) ||
    Object.values(reading.markets).some(r => r.league !== league) ||
    [reading.markets.bids, reading.markets.waivers, reading.markets.trades].some(
      r => r.franchise !== franchise,
    ) ||
    assets.football !== reading.football ||
    allReplies.some(r => r.football !== reading.football)
  ) {
    throw new MixedRevisionError('League readings changed. Refresh again.');
  }
  return reading;
}

export type HostedLeagueRoom = ReturnType<typeof createHostedLeagueRoom>;
