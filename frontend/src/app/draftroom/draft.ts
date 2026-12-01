import { array, choice, integer, object, text, timestamp } from '../data/parseValues';
import { parseAuction, type Auction } from './auction';

// The rookie draft as Go reads it (TargetNativeDraft). Go orders the rounds, replays every pick and the
// clock, and words every refusal; this only parses what it sent and writes it for a GM.
export type Terms = { salaryCents: number; years: number; rfaAfter: boolean };
const hows = ['', 'owner', 'commissioner', 'inserted', 'expired', 'skipped', 'overrode'] as const;
export type How = (typeof hows)[number];
export type Slot = { round: number; original: string; owner: string; slot: number };
export type Pick = Slot & {
  extra: number; player: string; skipped: boolean; forfeited: boolean; madeAt: string;
  contract: Terms | null; how: How; changed: boolean;
};
// remaining is nanoseconds, as Go counts time.
export type Clock = Slot & {
  openedAt: string; deadline: string; contract: Terms; paused: boolean; remaining: number;
};
export type Player = { id: string; name: string; position: string; team: string };
export type Closed = {
  at: string; automatic: boolean; pool: Player[];
  issued: { season: number; rounds: number; picks: number; tradable: boolean }[];
};
export type Checkpoint = { entry: string; words: string; at: string };
// startup is the league's startup draft, which fills a new league's empty rosters, not a rookie draft.
export type Draft = {
  league: string; season: number; startup: boolean; side?: string; revision: number;
  rules: { label: string; words: string }[];
  owners: { id: string; name: string }[]; order: { round: number; words: string; picks: Slot[] }[];
  words: string; start: string; started: boolean; exhausted: boolean; picks: Pick[]; onClock: Clock | null;
  next: Slot | null; closed: Closed | null; players: Record<string, Player>; available: Player[];
  checkpoints: Checkpoint[];
  // ranks orders the available pool as the computer would pick, best first; absent when the host cannot rank.
  ranks?: { season: string[]; dynasty: string[] };
  // values is the engine's reading of each scored available player, by id; absent when none is scored.
  values?: Record<string, DraftValue>;
  // depth is each available player's latest NFL depth chart spot, by id; absent when not loaded.
  depth?: Record<string, DraftDepth>;
  // statsSeason names the completed NFL season behind stats (for example, 2025).
  statsSeason?: number;
  // stats is each available player's completed-season NFL stat line, by id; absent when not loaded.
  stats?: Record<string, DraftStats>;
  // autodraft lists the franchises whose owners turned autodraft on for this draft.
  autodraft?: string[];
  // auction is the live startup auction, when the startup draft is one.
  auction?: Auction;
};
export type DraftValue = { season: number; dynasty: number; scouting: number; games: number };
export type DraftDepth = { pos: string; rank: number };
export type DraftStats = {
  games: number;
  cmpPct?: number; passYds?: number; passTD?: number; intThrown?: number;
  rushAtt?: number; rushYds?: number; ydsPerCarry?: number; rushTD?: number;
  targets?: number; rec?: number; recYds?: number; ydsPerRec?: number; totalTD?: number;
  tackles?: number; sacks?: number; defInt?: number; forcedFumbles?: number; passesDefended?: number;
  fgMade?: number; fgAtt?: number; fgLong?: number; xpMade?: number; xpAtt?: number;
  ptsPerGame?: number;
};

// liveAuction is the auction the room shows: none once a finished auction has handed over to its picks
// (auction then snake), so the room becomes the pick room with the bought players on their rosters.
export function liveAuction(draft: { auction?: Auction; picks: readonly unknown[] }): Auction | undefined {
  const a = draft.auction;
  return a && !(a.phase === 'done' && draft.picks.length > 0) ? a : undefined;
}

// draftMoving is whether the room can change without this person acting: an auction taking bids or
// nominations, or a pick clock running. The room then looks again every few seconds, so computer picks
// show even when the live stream does not reach this person (Lab 11-30: the snake froze on screen).
export function draftMoving(draft: {
  auction?: Auction; picks: readonly unknown[]; closed: unknown; onClock: { paused: boolean } | null;
}): boolean {
  const auction = liveAuction(draft);
  if (auction) return auction.phase === 'bidding' || auction.phase === 'nominating';
  return !draft.closed && draft.onClock !== null && !draft.onClock.paused;
}

export function oldestOwedPick(draft: Draft, franchise: string): Pick | undefined {
  if (!franchise || draft.closed || draft.onClock?.paused) return undefined;
  return draft.picks.find(p => p.owner === franchise && p.skipped && p.how === 'expired' && p.player === '');
}

const slotKeys = ['round', 'original', 'owner', 'slot'];
const slot = (r: Record<string, unknown>, path: string): Slot => ({
  round: integer(r.round, path, 1), original: text(r.original, path), owner: text(r.owner, path),
  slot: integer(r.slot, path, 1),
});
function terms(value: unknown, path: string): Terms {
  const t = object(value, path, ['salaryCents', 'years', 'rfaAfter']);
  if (typeof t.rfaAfter !== 'boolean') throw new Error(`${path}.rfaAfter: expected true or false`);
  return { salaryCents: integer(t.salaryCents, path), years: integer(t.years, path), rfaAfter: t.rfaAfter };
}
function flag(value: unknown, path: string): boolean {
  if (typeof value !== 'boolean') throw new Error(`${path}: expected true or false`);
  return value;
}
function player(value: unknown, path: string): Player {
  const p = object(value, path, ['id', 'name', 'position', 'team']);
  return { id: text(p.id, path), name: text(p.name, path), position: text(p.position, path),
    team: text(p.team, path) };
}
function parsePick(value: unknown, path: string): Pick {
  const r = object(value, path, [...slotKeys, 'extra', 'player', 'skipped', 'forfeited', 'madeAt',
    'contract', 'how', 'changed']);
  return {
    ...slot(r, path), extra: r.extra === undefined ? 0 : integer(r.extra, `${path}.extra`),
    player: r.player === undefined ? '' : text(r.player, `${path}.player`),
    skipped: flag(r.skipped, `${path}.skipped`), forfeited: flag(r.forfeited, `${path}.forfeited`),
    madeAt: r.madeAt === undefined ? '' : timestamp(r.madeAt, `${path}.madeAt`),
    contract: r.contract === undefined ? null : terms(r.contract, `${path}.contract`),
    how: r.how === undefined ? '' : choice(r.how, `${path}.how`, hows),
    changed: r.changed === undefined ? false : flag(r.changed, `${path}.changed`),
  };
}
function parseClock(value: unknown): Clock | null {
  if (value === null) return null;
  const r = object(value, 'Clock', [...slotKeys, 'openedAt', 'deadline', 'contract', 'paused', 'remaining']);
  return { ...slot(r, 'Clock'), openedAt: timestamp(r.openedAt, 'Clock.openedAt'),
    deadline: timestamp(r.deadline, 'Clock.deadline'), contract: terms(r.contract, 'Clock.contract'),
    paused: flag(r.paused, 'Clock.paused'), remaining: integer(r.remaining, 'Clock.remaining') };
}
function parseClosed(value: unknown): Closed | null {
  if (value === null) return null;
  const r = object(value, 'Closed draft', ['at', 'automatic', 'pool', 'issued']);
  return {
    at: timestamp(r.at, 'Closed.at'), automatic: flag(r.automatic, 'Closed.automatic'),
    pool: array(r.pool, 'Closed.pool', player),
    issued: array(r.issued, 'Closed.issued', (v, p) => {
      const i = object(v, p, ['season', 'rounds', 'picks', 'tradable']);
      return { season: integer(i.season, p, 1), rounds: integer(i.rounds, p), picks: integer(i.picks, p),
        tradable: flag(i.tradable, p) };
    }),
  };
}

function decimal(value: unknown, path: string): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) throw new Error(`${path} must be a number`);
  return value;
}
function valuesOf(value: unknown): Record<string, DraftValue> {
  const r = object(value, 'Values', Object.keys(Object(value) as object));
  return Object.fromEntries(Object.entries(r).map(([id, v]) => {
    const p = `Values.${id}`;
    const o = object(v, p, ['season', 'dynasty', 'scouting', 'games']);
    return [id, { season: decimal(o.season, p), dynasty: decimal(o.dynasty, p),
      scouting: integer(o.scouting, p), games: decimal(o.games, p) }];
  }));
}

function depthOf(value: unknown): Record<string, DraftDepth> {
  const r = object(value, 'Depth', Object.keys(Object(value) as object));
  return Object.fromEntries(Object.entries(r).map(([id, v]) => {
    const p = `Depth.${id}`;
    const o = object(v, p, ['pos', 'rank']);
    return [id, { pos: text(o.pos, `${p}.pos`), rank: integer(o.rank, `${p}.rank`, 1) }];
  }));
}

const STAT_UNSIGNED = ['passTD', 'intThrown', 'rushAtt', 'rushTD', 'targets', 'rec', 'totalTD', 'tackles',
  'defInt', 'forcedFumbles', 'passesDefended', 'fgMade', 'fgAtt', 'fgLong', 'xpMade', 'xpAtt'] as const;
const STAT_SIGNED = ['passYds', 'rushYds', 'recYds'] as const;
const STAT_DECIMALS = ['cmpPct', 'ydsPerCarry', 'ydsPerRec', 'sacks', 'ptsPerGame'] as const;
const STAT_KEYS = ['games', ...STAT_UNSIGNED, ...STAT_SIGNED, ...STAT_DECIMALS];

function statsOf(value: unknown): Record<string, DraftStats> {
  const r = object(value, 'Stats', Object.keys(Object(value) as object));
  return Object.fromEntries(Object.entries(r).map(([id, v]) => {
    const p = `Stats.${id}`;
    const o = object(v, p, STAT_KEYS);
    const out: DraftStats = { games: integer(o.games, `${p}.games`, 1) };
    for (const k of STAT_UNSIGNED) if (o[k] !== undefined) out[k] = integer(o[k], `${p}.${k}`, 0);
    for (const k of STAT_SIGNED) {
      if (o[k] !== undefined) out[k] = integer(o[k], `${p}.${k}`, Number.MIN_SAFE_INTEGER);
    }
    for (const k of STAT_DECIMALS) if (o[k] !== undefined) out[k] = decimal(o[k], `${p}.${k}`);
    return [id, out];
  }));
}

function ranksOf(value: unknown): { season: string[]; dynasty: string[] } {
  const r = object(value, 'Ranks', ['season', 'dynasty']);
  return { season: array(r.season, 'Season ranks', (v, p) => text(v, p)),
    dynasty: array(r.dynasty, 'Dynasty ranks', (v, p) => text(v, p)) };
}

export function parseDraft(value: unknown): Draft {
  const r = object(value, 'Rookie draft', ['league', 'season', 'startup', 'side', 'revision', 'rules',
    'owners', 'order', 'words', 'draft', 'nextOwnedPick', 'closed', 'players', 'available', 'checkpoints',
    'corrections', 'ranks', 'values', 'depth', 'statsSeason', 'stats', 'autodraft',
    'auction']);
  const d = object(r.draft, 'Draft', ['start', 'started', 'exhausted', 'picks', 'onClock']);
  const players = object(r.players, 'Players', Object.keys(Object(r.players) as object));
  return {
    league: text(r.league, 'League'), season: integer(r.season, 'Season', 1),
    startup: r.startup === undefined ? false : flag(r.startup, 'Startup'),
    ...(r.side === undefined ? {} : { side: text(r.side, 'Side') }),
    revision: integer(r.revision, 'League version', 1),
    rules: array(r.rules, 'Rules', (v, p) => {
      const l = object(v, p, ['label', 'words']);
      return { label: text(l.label, p), words: text(l.words, p) };
    }),
    owners: array(r.owners, 'Owners', (v, p) => {
      const o = object(v, p, ['id', 'name']);
      return { id: text(o.id, p), name: text(o.name, p) };
    }),
    order: array(r.order, 'Order', (v, p) => {
      const o = object(v, p, ['round', 'words', 'picks']);
      return { round: integer(o.round, p, 1), words: text(o.words, p),
        picks: array(o.picks, `${p}.picks`, (s, q) => slot(object(s, q, slotKeys), q)) };
    }),
    words: text(r.words, 'Draft words'), start: timestamp(d.start, 'Draft.start'),
    started: flag(d.started, 'Draft.started'), exhausted: flag(d.exhausted, 'Draft.exhausted'),
    picks: array(d.picks, 'Picks', parsePick), onClock: parseClock(d.onClock),
    next: r.nextOwnedPick === null ? null : slot(object(r.nextOwnedPick, 'Next pick', slotKeys), 'Next pick'),
    closed: parseClosed(r.closed),
    players: Object.fromEntries(Object.entries(players).map(([id, v]) => [id, player(v, `Players.${id}`)])),
    available: array(r.available, 'Available rookies', player),
    ...(r.ranks === undefined || r.ranks === null ? {} : { ranks: ranksOf(r.ranks) }),
    ...(r.values === undefined || r.values === null ? {} : { values: valuesOf(r.values) }),
    ...(r.depth === undefined || r.depth === null ? {} : { depth: depthOf(r.depth) }),
    ...(r.statsSeason === undefined || r.statsSeason === null ? {}
      : { statsSeason: integer(r.statsSeason, 'Stats season', 1920) }),
    ...(r.stats === undefined || r.stats === null ? {} : { stats: statsOf(r.stats) }),
    ...(r.autodraft === undefined || r.autodraft === null ? {}
      : { autodraft: array(r.autodraft, 'Autodraft', (v, p) => text(v, p)) }),
    ...(r.auction === undefined || r.auction === null ? {} : { auction: parseAuction(r.auction) }),
    checkpoints: array(r.checkpoints, 'Checkpoints', (v, p) => {
      const c = object(v, p, ['entry', 'words', 'at']);
      return { entry: text(c.entry, p), words: text(c.words, p), at: timestamp(c.at, p) };
    }),
  };
}
