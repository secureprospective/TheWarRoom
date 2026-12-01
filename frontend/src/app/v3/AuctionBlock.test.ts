import { describe, expect, it } from 'vitest';
import { renderToStaticMarkup } from 'react-dom/server';
import { createElement } from 'react';
import { parseAuction, leastBid, type Auction } from '../draftroom/auction';
import { AuctionBlock, BID_STEPS, auctionSaleRows, auctionStatus, bidProblem, quickBids, typedCents }
  from './AuctionBlock';

const wire = {
  phase: 'bidding', nominator: 'f2', nominateBy: '2026-12-01T19:01:00Z',
  block: { player: '1001', high: 300000000, holder: 'f2', deadline: '2099-12-01T19:00:30Z' },
  teams: [{ franchise: 'f1', room: 1000000000, spent: 0, maxBid: 400000000, bought: 0 },
    { franchise: 'f2', room: 1000000000, spent: 0, maxBid: 400000000, bought: 0 }],
  sales: [{ player: '1002', franchise: 'f1', salary: 50000000, soldAt: '2026-12-01T18:59:00Z' }],
  quota: 10, minimumRaise: 1000000, minimumSalary: 33000000, bidSeconds: 30,
};

describe('auction reading and block', () => {
  it('parses the server auction and refuses an unknown field', () => {
    const a = parseAuction(wire);
    expect(a.block?.high).toBe(300000000);
    expect(leastBid(a)).toBe(301000000);
    expect(() => parseAuction({ ...wire, surprise: 1 })).toThrow('unexpected field');
  });
  it('offers only bids the team can pay', () => {
    const a = parseAuction(wire) as Auction;
    expect(quickBids(a, 400000000)).toEqual([301000000, 311000000, 351000000]);
    expect(quickBids(a, 320000000)).toEqual([301000000, 311000000]);
  });
  it('shows the block, the high bidder, the bid buttons and recent sales', () => {
    const html = renderToStaticMarkup(createElement(AuctionBlock, { auction: parseAuction(wire), mine: 'f1',
      owner: true, name: f => (f === 'f2' ? 'Team Two' : 'Team One'), playerName: id => `P${id}`,
      send: async () => '' }));
    expect(html).toContain('P1001');
    expect(html).toContain('$3,000,000');
    expect(html).toContain('Team Two');
    expect(html).toContain('Bid $3,010,000');
    expect(html).toContain('SOLD: P1002 to Team One for $500,000');
    expect(html).toContain('most you can bid $4,000,000');
  });
  it('reads typed amounts and says what is wrong in plain words', () => {
    expect(typedCents('$3,050,000')).toBe(305000000);
    expect(typedCents('3050000.5')).toBe(305000050);
    expect(typedCents('abc')).toBeNaN();
    expect(typedCents('')).toBeNaN();
    expect(bidProblem(300000000, 301000000, 400000000)).toBe('The least you can bid is $3,010,000.');
    expect(bidProblem(500000000, 301000000, 400000000)).toBe('The most you can bid is $4,000,000.');
    expect(bidProblem(NaN, 1, 2)).toBe('Type an amount in dollars.');
    expect(bidProblem(350000000, 301000000, 400000000)).toBe('');
  });
  it('shows the raise steps, Max and the amount box on the bid pad', () => {
    const html = renderToStaticMarkup(createElement(AuctionBlock, { auction: parseAuction(wire), mine: 'f1',
      owner: true, name: () => 'T', playerName: id => `P${id}`, send: async () => '' }));
    for (const s of BID_STEPS) expect(html).toContain(`+$${(s / 100).toLocaleString('en-US')}`);
    expect(html).toContain('Max');
    expect(html).toContain('aria-label="Your bid in dollars"');
  });
  it('tells a team that cannot afford the next bid, and the high bidder that they hold it', () => {
    const poor = { ...wire, teams: wire.teams.map(t => ({ ...t, maxBid: 100000000 })) };
    const html = renderToStaticMarkup(createElement(AuctionBlock, { auction: parseAuction(poor), mine: 'f1',
      owner: true, name: () => 'T', playerName: id => `P${id}`, send: async () => '' }));
    expect(html).toContain('You cannot afford the next bid');
    expect(html).not.toContain('+$10,000');
    const held = renderToStaticMarkup(createElement(AuctionBlock, { auction: parseAuction(wire), mine: 'f2',
      owner: true, name: () => 'T', playerName: id => `P${id}`, send: async () => '' }));
    expect(held).toContain('You hold the high bid.');
    expect(held).not.toContain('Max');
  });
  it('lists sales newest first for the board column, everyone or only mine', () => {
    const a = parseAuction({ ...wire, sales: [...wire.sales,
      { player: '1003', franchise: 'f2', salary: 70000000, soldAt: '2026-12-01T19:00:00Z' }] });
    const names = (f: string) => (f === 'f2' ? 'Team Two' : 'Team One');
    const rows = (mine: string | null) =>
      renderToStaticMarkup(createElement('div', null, auctionSaleRows(a, mine, names, id => `P${id}`)));
    const all = rows(null);
    expect(all.indexOf('P1003')).toBeLessThan(all.indexOf('P1002'));
    expect(all).toContain('$700,000');
    const mine = rows('f1');
    expect(mine).toContain('P1002');
    expect(mine).not.toContain('P1003');
    expect(auctionStatus(a)).toBe('Auction · 2 sold');
    expect(auctionStatus({ ...a, sales: [] })).toBe('Auction · no player sold yet.');
  });
});
