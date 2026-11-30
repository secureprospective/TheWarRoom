import { describe, expect, it } from 'vitest';
import { renderToStaticMarkup } from 'react-dom/server';
import { createElement } from 'react';
import { parseAuction, leastBid, type Auction } from '../draftroom/auction';
import { AuctionBlock, quickBids } from './AuctionBlock';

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
});
