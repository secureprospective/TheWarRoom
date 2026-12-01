import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { boardRows, madePicks, myPicks, playerOf, queueDrop, stagedPick, boardPositions,
  takenBy, upcomingPicks, DraftStrip } from './WarDraftV3';
import { parseDraft, type Draft } from '../draftroom/draft';
import { DraftBoardTable, orderForPosition, sortBoard, statColsFor,
  type BoardOrder } from './DraftBoardTable';
import { withDraftPlayer } from './DraftScoutCard';
import type { NativeHQ } from '../commissioner/hqReading';

const pick = (round: number, slot: number, player: string) => ({ round, slot, original: `f${slot}`,
  owner: `f${slot}`, extra: 0, player, skipped: false, forfeited: false, madeAt: '', contract: null,
  how: 'owner' as const, changed: false });

describe('madePicks', () => {
  it('lists picks made newest first with the team and player', () => {
    const draft = { owners: [{ id: 'f1', name: 'One' }, { id: 'f2', name: 'Two' }],
      picks: [pick(1, 1, 'p1'), pick(1, 2, 'p2'), pick(2, 1, '')],
      players: { p1: { id: 'p1', name: 'Ace', position: 'RB', team: 'ARI' },
        p2: { id: 'p2', name: 'Bo', position: 'WR', team: 'BUF' } } } as unknown as Draft;
    expect(madePicks(draft).map(p => `${p.no} ${p.team} ${p.player}`))
      .toEqual(['1.02 Two Bo', '1.01 One Ace']);
  });
});

const pool = [
  { id: 'a', name: 'Ace', position: 'QB', team: 'ARI' }, { id: 'b', name: 'Bo', position: 'RB', team: 'BUF' },
  { id: 'c', name: 'Cy', position: 'LB', team: 'CHI' }, { id: 'd', name: 'Dee', position: 'RB', team: 'DAL' },
];

describe('boardRows', () => {
  const ranks = { season: ['b', 'a', 'c'], dynasty: ['a', 'c', 'b'] };
  const draft = { available: pool, ranks } as unknown as Draft;
  it('orders by the computer ranking, unranked last, and filters by position', () => {
    expect(boardRows(draft, 'All', 'season').map(p => p.id)).toEqual(['b', 'a', 'c', 'd']);
    expect(boardRows(draft, 'All', 'dynasty').map(p => p.id)).toEqual(['a', 'c', 'b', 'd']);
    expect(boardRows(draft, 'RB', 'season').map(p => p.id)).toEqual(['b', 'd']);
    expect(boardRows(draft, 'LB', 'name').map(p => p.id)).toEqual(['c']);
  });
  const shuffled = { available: [pool[3], pool[1], pool[0], pool[2]], ranks } as unknown as Draft;
  it('sorts by name when Name is chosen, whatever order the server sent', () => {
    expect(boardRows(shuffled, 'All', 'name').map(p => p.id)).toEqual(['a', 'b', 'c', 'd']);
  });
  it('falls back to name when the server sent no ranks', () => {
    const plain = { available: shuffled.available } as unknown as Draft;
    expect(boardRows(plain, 'All', 'season').map(p => p.id)).toEqual(['a', 'b', 'c', 'd']);
  });
  it('shows each row its rank in the chosen ranking', () => {
    expect(boardRows(draft, 'All', 'dynasty').map(p => p.rank)).toEqual([1, 2, 3, undefined]);
    expect(boardRows(draft, 'All', 'name').every(p => p.rank === undefined)).toBe(true);
  });
  it('searches by name or exact team', () => {
    expect(boardRows(draft, 'All', 'name', 'de').map(p => p.id)).toEqual(['d']);
    expect(boardRows(draft, 'All', 'name', 'buf').map(p => p.id)).toEqual(['b']);
  });
});

describe('myPicks', () => {
  it('lists only this franchise\'s picks with the player once made', () => {
    const draft = { owners: [{ id: 'f1', name: 'One' }, { id: 'f2', name: 'Two' }],
      order: [{ round: 1, words: '', picks: [
        { round: 1, original: 'f1', owner: 'f1', slot: 1 },
        { round: 1, original: 'f2', owner: 'f1', slot: 2 }] },
      { round: 2, words: '', picks: [{ round: 2, original: 'f2', owner: 'f2', slot: 1 }] }],
      picks: [pick(1, 1, 'p1')], players: { p1: { id: 'p1', name: 'Ace', position: 'RB', team: 'ARI' } },
    } as unknown as Draft;
    expect(myPicks(draft, 'f1').map(p => `${p.no} ${p.player || p.from}`))
      .toEqual(['1.01 Ace · RB', '1.02 from Two']);
  });
});

describe('parseDraft ranks', () => {
  it('reads ranks when sent', () => {
    const wire = { league: 'native.x', season: 2026, revision: 1, rules: [], owners: [], order: [], words: '',
      draft: { start: '0001-01-01T00:00:00Z', started: true, exhausted: false, picks: [], onClock: null },
      nextOwnedPick: null, closed: null, players: {}, available: [], checkpoints: [],
      ranks: { season: ['a'], dynasty: ['b'] } };
    expect(parseDraft(wire).ranks).toEqual({ season: ['a'], dynasty: ['b'] });
    expect(parseDraft({ ...wire, ranks: undefined }).ranks).toBeUndefined();
  });
});

describe('queue helpers', () => {
  it('finds queued players in the available pool, not only among drafted players', () => {
    const draft = { players: {}, available: pool } as unknown as Draft;
    expect(playerOf(draft, 'c')?.name).toBe('Cy');
    expect(playerOf(draft, 'zz')).toBeUndefined();
  });
  it('drops a new player at the place it lands and moves a queued one', () => {
    expect(queueDrop(['a', 'b'], 'c', 1)).toEqual(['a', 'c', 'b']);
    expect(queueDrop(['a', 'b'], 'c', 2)).toEqual(['a', 'b', 'c']);
    expect(queueDrop(['a', 'b', 'c'], 'a', 3)).toEqual(['b', 'c', 'a']);
    expect(queueDrop(['a', 'b', 'c'], 'c', 0)).toEqual(['c', 'a', 'b']);
    expect(queueDrop(['a', 'b', 'c'], 'a', 2)).toEqual(['b', 'a', 'c']);
  });
});

describe('stagedPick', () => {
  const draft = { available: pool } as unknown as Draft;
  it('stages the board choice while it is available, else the first available queued player', () => {
    expect(stagedPick(draft, ['zz', 'c', 'a'], 'b')).toEqual({ id: 'b', from: 'board' });
    expect(stagedPick(draft, ['zz', 'c', 'a'], 'gone')).toEqual({ id: 'c', from: 'queue' });
    expect(stagedPick(draft, ['zz'], undefined)).toBeUndefined();
    expect(stagedPick(draft, undefined, undefined)).toBeUndefined();
  });
});

describe('boardPositions', () => {
  it('uses the league lineup positions in football order, leaving out positions set to zero', () => {
    const league = [{ code: 'LB', max: 3 }, { code: 'QB', max: 2 }, { code: 'K', max: 1 },
      { code: 'OL', max: 0 }, { code: 'CB', max: 3 }, { code: 'WR', max: 3 }];
    expect(boardPositions(league, pool)).toEqual(['All', 'QB', 'WR', 'K', 'LB', 'CB']);
  });
  it('falls back to the positions in the draft pool when the league setting is not read', () => {
    expect(boardPositions(undefined, pool)).toEqual(['All', 'QB', 'RB', 'LB']);
  });
  it('treats K and PK as the same chip', () => {
    const draft = { available: [{ id: 'k', name: 'Kay', position: 'PK', team: 'NE' }] } as unknown as Draft;
    expect(boardRows(draft, 'K', 'name').map(p => p.id)).toEqual(['k']);
  });
});

describe('withDraftPlayer', () => {
  it('adds a pool player to the card reading so the card shows his name, not his id', () => {
    const reading = { snapshot: { players: { value: [], provenance: {} } } } as unknown as NativeHQ;
    const held = withDraftPlayer(reading, { id: '13589', name: 'Allen, Josh', position: 'QB', team: 'BUF' });
    expect(held.snapshot.players.value[0]?.name).toBe('Allen, Josh');
    expect(withDraftPlayer(held, { id: '13589', name: 'x', position: 'QB', team: 'BUF' })).toBe(held);
  });
});

describe('sortBoard', () => {
  const values = { a: { season: 9, dynasty: 30, scouting: 80, games: 30 },
    b: { season: 20, dynasty: 5, scouting: 95, games: 10 },
    c: { season: 15, dynasty: 12, scouting: 60, games: 0 } };
  const draft = { values } as unknown as Draft;
  const ids = (key: BoardOrder['key'], asc: boolean) => sortBoard(pool, draft, { key, asc }).map(p => p.id);
  it('sorts by any engine column either way, unscored players last both ways', () => {
    expect(ids('dynasty', false)).toEqual(['a', 'c', 'b', 'd']);
    expect(ids('dynasty', true)).toEqual(['b', 'c', 'a', 'd']);
    expect(ids('scouting', false)).toEqual(['b', 'a', 'c', 'd']);
    expect(ids('season', false)).toEqual(['b', 'c', 'a', 'd']);
  });
  it('sorts by name and team', () => {
    expect(ids('name', true)).toEqual(['a', 'b', 'c', 'd']);
    expect(ids('team', false)).toEqual(['d', 'c', 'b', 'a']);
  });
  it('falls back to the server ranking when no engine values came', () => {
    const ranked = { ranks: { season: ['c', 'a'], dynasty: ['b'] } } as unknown as Draft;
    expect(sortBoard(pool, ranked, { key: 'season', asc: false }).map(p => p.id))
      .toEqual(['c', 'a', 'b', 'd']);
  });
  it('parses engine values', () => {
    const wire = { league: 'native.x', season: 2026, revision: 1, rules: [], owners: [], order: [], words: '',
      draft: { start: '0001-01-01T00:00:00Z', started: true, exhausted: false, picks: [], onClock: null },
      nextOwnedPick: null, closed: null, players: {}, available: [], checkpoints: [],
      values: { a: { season: 9.1, dynasty: 30, scouting: 87, games: 34 } } };
    expect(parseDraft(wire).values).toEqual({ a: { season: 9.1, dynasty: 30, scouting: 87, games: 34 } });
  });
});

describe('draft depth and prior-season stats', () => {
  const baseWire = { league: 'native.x', season: 2026, revision: 1, rules: [], owners: [], order: [],
    words: '', draft: { start: '0001-01-01T00:00:00Z', started: true, exhausted: false, picks: [],
      onClock: null }, nextOwnedPick: null, closed: null, players: {}, available: [], checkpoints: [] };

  it('strictly parses depth, statsSeason and stats including negative yards', () => {
    const parsed = parseDraft({
      ...baseWire,
      depth: { a: { pos: 'QB', rank: 1 }, b: { pos: 'RB', rank: 2 } },
      statsSeason: 2025,
      stats: {
        a: { games: 17, cmpPct: 64.2, passYds: 3920, passTD: 29, intThrown: 9, rushYds: -2, rushTD: 0,
          ptsPerGame: 24.1 },
        k: { games: 17, fgMade: 29, fgAtt: 33, fgLong: 56, xpMade: 41, xpAtt: 41, ptsPerGame: 9.1 },
      },
    });
    expect(parsed.depth).toEqual({ a: { pos: 'QB', rank: 1 }, b: { pos: 'RB', rank: 2 } });
    expect(parsed.statsSeason).toBe(2025);
    expect(parsed.stats?.a).toEqual({ games: 17, cmpPct: 64.2, passYds: 3920, passTD: 29, intThrown: 9,
      rushYds: -2, rushTD: 0, ptsPerGame: 24.1 });
    expect(parsed.stats?.a?.targets).toBeUndefined();
    expect(() => parseDraft({ ...baseWire, depth: { a: { pos: 'QB', rank: 0 } } })).toThrow();
    expect(() => parseDraft({ ...baseWire, stats: { a: { games: 1, bogus: 5 } } })).toThrow();
  });

  it('sorts by depth and stat columns with missing players always last both ways', () => {
    const draft = {
      depth: { a: { pos: 'QB', rank: 2 }, b: { pos: 'RB', rank: 1 }, c: { pos: 'LB', rank: 3 } },
      stats: {
        a: { games: 17, passYds: 3920, ptsPerGame: 24.1 },
        b: { games: 15, rushYds: 1456, ptsPerGame: 21.6 },
        c: { games: 16, tackles: 101, sacks: 14.0, ptsPerGame: 18.2 },
      },
    } as unknown as Draft;
    const ids = (key: BoardOrder['key'], asc: boolean) => sortBoard(pool, draft, { key, asc }).map(p => p.id);
    expect(ids('depth', true)).toEqual(['b', 'a', 'c', 'd']);
    expect(ids('depth', false)).toEqual(['c', 'a', 'b', 'd']);
    expect(ids('ptsPerGame', false)).toEqual(['a', 'b', 'c', 'd']);
    expect(ids('ptsPerGame', true)).toEqual(['c', 'b', 'a', 'd']);
    expect(ids('statGames', false)).toEqual(['a', 'c', 'b', 'd']);
    expect(ids('statGames', true)).toEqual(['b', 'c', 'a', 'd']);
  });

  it('picks position-specific columns and resets hidden stat sorts on chip change', () => {
    expect(statColsFor('All').map(c => c.label)).toEqual(['G', 'Pts/G']);
    expect(statColsFor('QB').map(c => c.label))
      .toEqual(['G', 'Cmp%', 'Pass yds', 'Pass TD', 'INT', 'Rush yds', 'Rush TD', 'Pts/G']);
    expect(statColsFor('RB').map(c => c.label))
      .toEqual(['G', 'Att', 'Rush yds', 'Y/C', 'Rec', 'Rec yds', 'TD', 'Pts/G']);
    expect(statColsFor('WR').map(c => c.label)).toEqual(['G', 'Tgt', 'Rec', 'Yds', 'Y/R', 'TD', 'Pts/G']);
    expect(statColsFor('TE').map(c => c.label)).toEqual(statColsFor('WR').map(c => c.label));
    expect(statColsFor('LB').map(c => c.label)).toEqual(['G', 'Tkl', 'Sacks', 'INT', 'FF', 'PD', 'Pts/G']);
    expect(statColsFor('K').map(c => c.label)).toEqual(['G', 'FG', 'Long', 'XP', 'Pts/G']);
    expect(orderForPosition({ key: 'passYds', asc: false }, 'RB')).toEqual({ key: 'dynasty', asc: false });
    expect(orderForPosition({ key: 'recYds', asc: false }, 'TE')).toEqual({ key: 'recYds', asc: false });
    expect(orderForPosition({ key: 'depth', asc: true }, 'K')).toEqual({ key: 'depth', asc: true });
  });

  it('renders one aligned table with depth badges, formatted stats and missing dashes', () => {
    const rows = [
      { id: 'q1', name: 'Allen, Josh', position: 'QB', team: 'BUF' },
      { id: 'q2', name: 'Rookie, QB', position: 'QB', team: 'NYJ' },
    ];
    const draft = {
      available: rows,
      depth: { q1: { pos: 'QB', rank: 1 } },
      statsSeason: 2025,
      stats: {
        q1: { games: 17, cmpPct: 64.2, passYds: 3920, passTD: 29, intThrown: 9, rushYds: 531, rushTD: 12,
          ptsPerGame: 24.1 },
      },
      values: { q1: { season: 25.8, dynasty: 23.9, scouting: 88, games: 34 } },
    } as unknown as Draft;
    const html = renderToStaticMarkup(createElement(DraftBoardTable, {
      rows, draft, pos: 'QB', order: { key: 'passYds', asc: false }, setOrder: () => {},
      owner: false, queueOne: () => {}, stage: () => {}, card: () => {}, drag: () => {},
    }));
    expect(html.match(/<table\b/g)?.length).toBe(1);
    expect(html).toContain('2025 stats · QB');
    expect(html).toContain('QB1');
    expect(html).toContain('64.2');
    expect(html).toContain('3,920');
    expect(html).toContain('24.1');
    expect(html).toContain('—');
  });
});

describe('takenBy', () => {
  it('names the pick and franchise that took a queued player, and nothing while he is available', () => {
    const draft = ({ owners: [{ id: 'f32', name: 'Franchise 32' }],
      picks: [pick(1, 3, 'allen')] }) as unknown as Draft;
    draft.picks[0].owner = 'f32';
    expect(takenBy(draft, 'allen')).toBe('1.03 · Franchise 32');
    expect(takenBy(draft, 'nix')).toBeUndefined();
  });
});

describe('upcomingPicks', () => {
  it('lists the next picks still to make and counts the picks before mine', () => {
    const slot = (round: number, s: number) => ({ round, slot: s, original: `f${s}`, owner: `f${s}` });
    const draft = { owners: [{ id: 'f1', name: 'One' }, { id: 'f2', name: 'Two' },
      { id: 'f3', name: 'Three' }],
      order: [{ round: 1, words: '', picks: [slot(1, 1), slot(1, 2), slot(1, 3)] },
        { round: 2, words: '', picks: [slot(2, 1), slot(2, 2), slot(2, 3)] }],
      picks: [pick(1, 1, 'p1'), { ...pick(1, 2, ''), skipped: true }] } as unknown as Draft;
    const soon = upcomingPicks(draft, 'f2', 3);
    expect(soon.next.map(p => `${p.no} ${p.team}${p.mine ? ' me' : ''}`))
      .toEqual(['1.03 Three', '2.01 One', '2.02 Two me']);
    expect(soon.until).toBe(2);
    expect(upcomingPicks(draft, 'f9').until).toBe(-1);
  });
});

describe('DraftStrip', () => {
  it('tags the team on the clock when its owner turned autodraft on', () => {
    const slot = (s: number) => ({ round: 1, slot: s, original: `f${s}`, owner: `f${s}` });
    const draft = { owners: [{ id: 'f1', name: 'One' }, { id: 'f2', name: 'Two' }], closed: null,
      order: [{ round: 1, words: '', picks: [slot(1), slot(2)] }], picks: [], autodraft: ['f1'],
      onClock: { ...slot(1), deadline: '2026-12-12T23:00:00Z', paused: false } } as unknown as Draft;
    const html = (d: Draft) => renderToStaticMarkup(createElement(DraftStrip, { draft: d, mine: 'f2',
      myTurn: false }));
    expect(html(draft)).toContain('AUTO');
    expect(html({ ...draft, autodraft: undefined })).not.toContain('AUTO');
  });
});
