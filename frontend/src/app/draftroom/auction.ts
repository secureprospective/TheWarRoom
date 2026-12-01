import { array, integer, object, text, timestamp } from '../data/parseValues';

// The live startup auction in draft.read (docs/specs/auction-draft.md). Money is in cents.
export type AuctionPhase = 'nominating' | 'bidding' | 'paused' | 'done';
export type AuctionLot = { player: string; high: number; holder: string; deadline: string };
export type AuctionTeam = { franchise: string; room: number; spent: number; maxBid: number; bought: number };
export type AuctionSale = { player: string; franchise: string; salary: number; soldAt: string };
export type Auction = {
  phase: AuctionPhase; nominator: string; nominateBy: string | null; block: AuctionLot | null;
  teams: AuctionTeam[]; sales: AuctionSale[]; quota: number;
  minimumRaise: number; minimumSalary: number; bidSeconds: number;
};

const PHASES: AuctionPhase[] = ['nominating', 'bidding', 'paused', 'done'];
const money = (v: unknown, p: string) => integer(v, p, 0);

function phaseOf(v: unknown): AuctionPhase {
  const said = text(v, 'Auction.phase');
  const found = PHASES.find(p => p === said);
  if (!found) throw new Error('Auction.phase: unknown phase');
  return found;
}

function lotOf(v: unknown): AuctionLot | null {
  if (v === undefined || v === null) return null;
  const b = object(v, 'Auction.block', ['player', 'high', 'holder', 'deadline']);
  return { player: text(b.player, 'Auction.block.player'), high: money(b.high, 'Auction.block.high'),
    holder: text(b.holder, 'Auction.block.holder'),
    deadline: timestamp(b.deadline, 'Auction.block.deadline') };
}

export function parseAuction(value: unknown): Auction {
  const r = object(value, 'Auction', ['phase', 'nominator', 'nominateBy', 'block', 'teams', 'sales', 'quota',
    'minimumRaise', 'minimumSalary', 'bidSeconds']);
  return {
    phase: phaseOf(r.phase),
    nominator: r.nominator === undefined ? '' : text(r.nominator, 'Auction.nominator'),
    nominateBy: r.nominateBy === undefined || r.nominateBy === null ? null
      : timestamp(r.nominateBy, 'Auction.nominateBy'),
    block: lotOf(r.block),
    teams: array(r.teams, 'Auction.teams', (v, p) => {
      const t = object(v, p, ['franchise', 'room', 'spent', 'maxBid', 'bought']);
      return { franchise: text(t.franchise, p), room: integer(t.room, p, -Number.MAX_SAFE_INTEGER),
        spent: money(t.spent, p), maxBid: money(t.maxBid, p), bought: integer(t.bought, p, 0) };
    }),
    sales: array(r.sales, 'Auction.sales', (v, p) => {
      const s = object(v, p, ['player', 'franchise', 'salary', 'soldAt']);
      return { player: text(s.player, p), franchise: text(s.franchise, p), salary: money(s.salary, p),
        soldAt: timestamp(s.soldAt, p) };
    }),
    quota: integer(r.quota, 'Auction.quota', 1), minimumRaise: money(r.minimumRaise, 'Auction.minimumRaise'),
    minimumSalary: money(r.minimumSalary, 'Auction.minimumSalary'),
    bidSeconds: integer(r.bidSeconds, 'Auction.bidSeconds', 1),
  };
}

// The least a team may bid now: the high bid plus the smallest raise, or the minimum salary to open.
export function leastBid(a: Auction): number {
  return a.block ? a.block.high + Math.max(a.minimumRaise, 1) : a.minimumSalary;
}

export function dollars(cents: number): string {
  return '$' + Math.round(cents / 100).toLocaleString('en-US');
}
