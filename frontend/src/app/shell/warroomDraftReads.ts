import { hostedWorkflow } from '../commissioner/api';
import { newKey } from '../commissioner/forms';
import { parseDraft, type Draft } from '../draftroom/draft';
import { provider as reports } from '../draftreports/api';
import { array, object, text } from '../data/parseValues';
import type { Board } from '../reports/contract';
import type { WarRoomNative, WarRoomContext } from './warroomReads';

function parseQueue(value: unknown): string[] {
  const response = object(value, 'Draft queue', ['players']);
  const players = array(response.players, 'Draft queue players', (item, path) => {
    const id = text(item, path);
    if (!/^\d{4,}$/.test(id)) throw new Error(`${path}: invalid player id`);
    return id;
  });
  if (players.length > 500 || new Set(players).size !== players.length)
    throw new Error('Draft queue is too large or has duplicate players');
  return players;
}

export async function readWarRoomDraft(c: WarRoomContext): Promise<{
  draft?: Draft; board?: Board; queue?: string[]; queueError?: string;
}> {
  if (!c.native) return { board: await reports.read() };
  const port = c.native.port ?? hostedWorkflow;
  const [draftResult, queueResult] = await Promise.allSettled([
    port({ command: 'draft.read', mode: 'read', arguments: { league: c.native.league,
      franchise: c.mine, season: 0, at: '0001-01-01T00:00:00Z' } }),
    port({ command: 'draft.queue.read', mode: 'read', arguments: { league: c.native.league } }),
  ]);
  if (draftResult.status === 'rejected') throw draftResult.reason;
  const draft = parseDraft(draftResult.value.data);
  if (draft.league !== c.native.league) throw new Error('Draft belongs to another league');
  if (queueResult.status === 'rejected') return { draft, queueError: 'Queue unavailable' };
  try {
    return { draft, queue: parseQueue(queueResult.value.data) };
  } catch {
    return { draft, queueError: 'Queue unavailable' };
  }
}

export async function saveWarRoomDraftQueue(native: WarRoomNative, players: string[]): Promise<string[]> {
  const { data } = await (native.port ?? hostedWorkflow)({ command: 'draft.queue.set', mode: 'execute',
    arguments: { league: native.league, players } });
  return parseQueue(data);
}

/** Turns autodraft on or off for the owner's franchise in this draft: while on, the server picks the
 * first legal queued player (then the league's ranking) as soon as the franchise is on the clock. */
export async function setWarRoomAutodraft(native: WarRoomNative, draft: Draft, franchise: string,
  on: boolean): Promise<void> {
  await (native.port ?? hostedWorkflow)({ command: 'draft.autodraft', mode: 'execute', arguments: {
    league: native.league, command: 'draft.autodraft',
    args: { draft: { season: draft.season, ...(draft.startup ? { startup: true } : {}),
      ...(draft.side ? { side: draft.side } : {}), act: { franchise, auto: on ? 'on' : 'off' } } },
    expected: draft.revision, request: newKey(), effective: 'now', visibility: 'league',
    reason: on ? 'Autodraft on' : 'Autodraft off' } });
}

/** Puts a player up for auction (nominate, with the opening bid) or bids on the player up, for the owner's
 * franchise. Amount is in cents; the server refuses any bid the auction rules forbid, in plain words. */
export async function sendWarRoomAuction(native: WarRoomNative, draft: Draft,
  step: 'draft.nominate' | 'draft.bid', franchise: string, player: string, amount: number): Promise<void> {
  const port = native.port ?? hostedWorkflow;
  const args = { draft: { season: draft.season, startup: true, ...(draft.side ? { side: draft.side } : {}),
    act: { franchise, player, amount } } };
  const send = { expected: draft.revision, request: newKey(), effective: 'now',
    visibility: 'league' } as const;
  if (step === 'draft.nominate') {
    await port({ command: 'draft.nominate', mode: 'execute', arguments: {
      league: native.league, command: 'draft.nominate', args, ...send, reason: 'Auction nomination' } });
    return;
  }
  await port({ command: 'draft.bid', mode: 'execute', arguments: {
    league: native.league, command: 'draft.bid', args, ...send, reason: 'Auction bid' } });
}
