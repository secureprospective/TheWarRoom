import { expect, it } from 'vitest';
import { draftMoving, liveAuction, oldestOwedPick, parseDraft, type Draft } from './draft';

// A league with commissioner draft corrections sends them on the draft read. HQ reads the draft in its one
// refresh, so refusing them left every owner's lineup read-only.
it('reads a draft that carries commissioner corrections', () => {
  const draft = parseDraft({ league: 'l', season: 2026, revision: 3, rules: [], owners: [], order: [],
    words: 'Draft closed', nextOwnedPick: null, closed: null, players: {}, available: [], checkpoints: [],
    draft: { start: '2026-05-01T00:00:00Z', started: true, exhausted: true, picks: [], onClock: null },
    corrections: [{ entry: 'e1', who: 'chris', when: '2026-05-02T00:00:00Z', why: 'MFL import',
      what: 'pick moved' }] });
  expect(draft.season).toBe(2026);
  expect(draft.exhausted).toBe(true);
});

it('finds only the acting franchise’s oldest pick while it remains eligible', () => {
  const owed = (round: number, owner = 'mine') => ({ round, slot: round, owner, original: owner,
    extra: 0, player: '', skipped: true, forfeited: false, madeAt: '', contract: null,
    how: 'expired' as const, changed: false });
  const draft = ({ closed: null, onClock: { paused: false },
    picks: [owed(1), owed(2), owed(1, 'other')] } as unknown as Draft);
  expect(oldestOwedPick(draft, 'mine')?.round).toBe(1);
  expect(oldestOwedPick(draft, 'other')?.owner).toBe('other');
  expect(oldestOwedPick({ ...draft, onClock: { paused: false, owner: 'other' } } as Draft,
    'mine')?.round).toBe(1);
  expect(oldestOwedPick({ ...draft, onClock: { paused: false, owner: 'mine' } } as Draft,
    'mine')?.round).toBe(1);
  expect(oldestOwedPick({ ...draft, onClock: null, exhausted: true } as Draft, 'mine')?.round).toBe(1);
  expect(oldestOwedPick(draft, '')).toBeUndefined();
  expect(oldestOwedPick({ ...draft, onClock: { paused: true } } as Draft, 'mine')).toBeUndefined();
  expect(oldestOwedPick({ ...draft, closed: {} } as Draft, 'mine')).toBeUndefined();
});

// Auction then snake: once the auction is done and the picks begin, the room is the pick room; a pure
// auction that is done stays the auction room, with its sales.
it('shows the auction until a finished auction hands over to picks', () => {
  const auction = (phase: 'bidding' | 'done') => ({ phase, nominator: '', teams: [], sales: [], quota: 1,
    minimumRaise: 1, minimumSalary: 1, bidSeconds: 30 }) as unknown as NonNullable<Draft['auction']>;
  const slot = { round: 1, slot: 1, owner: 'a' } as unknown as Draft['picks'][number];
  expect(liveAuction({ auction: auction('bidding'), picks: [] })?.phase).toBe('bidding');
  expect(liveAuction({ auction: auction('done'), picks: [] })?.phase).toBe('done');
  expect(liveAuction({ auction: auction('done'), picks: [slot] })).toBeUndefined();
  expect(liveAuction({ picks: [slot] })).toBeUndefined();
});

// The room looks again on its own while the draft moves without this person: a running pick clock (computer
// teams pick in seconds) or a live auction. Lab 11-30: the snake froze on screen at 2.03.
it('keeps looking while picks or bids can land without this person', () => {
  const auction = (phase: 'bidding' | 'done') => ({ phase }) as unknown as NonNullable<Draft['auction']>;
  const slot = { round: 1 } as unknown as Draft['picks'][number];
  const running = { paused: false };
  expect(draftMoving({ picks: [slot], closed: null, onClock: running })).toBe(true);
  expect(draftMoving({ picks: [slot], closed: null, onClock: { paused: true } })).toBe(false);
  expect(draftMoving({ picks: [slot], closed: {}, onClock: running })).toBe(false);
  expect(draftMoving({ picks: [], closed: null, onClock: null, auction: auction('bidding') })).toBe(true);
  expect(draftMoving({ picks: [], closed: null, onClock: null, auction: auction('done') })).toBe(false);
  expect(draftMoving({ picks: [slot], closed: null, onClock: running, auction: auction('done') })).toBe(true);
});
