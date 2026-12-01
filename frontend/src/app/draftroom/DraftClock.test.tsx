// @vitest-environment jsdom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, expect, it } from 'vitest';
import { parseDraft } from './draft';
import { DraftClock } from './DraftClock';

let root: Root | undefined;
let host: HTMLDivElement | undefined;
afterEach(async () => {
  if (root) await act(async () => root!.unmount());
  host?.remove();
});

it('does not say an expired pick closes when the league waits on its owner', async () => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  const draft = parseDraft({ league: 'native.test', season: 2026, revision: 2,
    rules: [{ label: 'Expired draft clock', words: 'Wait for the owner or commissioner (no expiry)' }],
    owners: [{ id: 'franchise.01', name: 'Team One' }], order: [], words: 'Draft running',
    nextOwnedPick: null, closed: null, players: {}, available: [], checkpoints: [],
    draft: { start: '2026-05-01T00:00:00Z', started: true, exhausted: false,
      picks: [], onClock: { round: 1, original: 'franchise.01', owner: 'franchise.01', slot: 1,
        openedAt: '2026-05-01T00:00:00Z', deadline: '2026-05-01T00:01:00Z',
        contract: { salaryCents: 1000000, years: 3, rfaAfter: false }, paused: false, remaining: 0 },
    },
  });
  await act(async () => root!.render(<DraftClock draft={draft} may={false}
    now={Date.parse(draft.onClock!.deadline)} />));
  expect(host.textContent).toContain('The pick stays open until its owner or commissioner acts.');
  expect(host.textContent).not.toContain('The pick closes');
});

// A running startup auction has no pick on the clock; the commissioner still gets pause and resume, and
// nothing to skip or set (the auction's clocks are league settings).
it('offers the commissioner pause and resume during an auction', async () => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  host = document.createElement('div'); document.body.append(host); root = createRoot(host);
  const base = parseDraft({ league: 'native.test', season: 2026, revision: 2, rules: [], owners: [],
    order: [], words: '', nextOwnedPick: null, closed: null, players: {}, available: [], checkpoints: [],
    draft: { start: '2026-05-01T00:00:00Z', started: false, exhausted: false, picks: [], onClock: null } });
  const auction = (phase: string, sales: unknown[] = []) =>
    ({ ...base, auction: { phase, sales } }) as unknown as typeof base;
  await act(async () => root!.render(<DraftClock draft={auction('bidding')} may now={0} />));
  expect(host.textContent).toContain('Pause the auction');
  expect(host.textContent).not.toContain('Skip this pick');
  expect(host.textContent).not.toContain('Undo the last sale');
  const sold = { ...auction('bidding', [{}]),
    checkpoints: [{ entry: 'sale' }, { entry: 'open' }] } as typeof base;
  await act(async () => root!.render(<DraftClock draft={sold} may now={0} />));
  expect(host.textContent).not.toContain('Undo the last sale');
  expect(host.textContent).toContain('To undo a sale, pause the auction first.');
  const paused = { ...sold, auction: { ...sold.auction, phase: 'paused' } } as typeof base;
  await act(async () => root!.render(<DraftClock draft={paused} may now={0} />));
  expect(host.textContent).toContain('Undo the last sale');
  expect(host.textContent).toContain('End the auction');
  await act(async () => root!.render(<DraftClock draft={auction('paused')} may now={0} />));
  expect(host.textContent).toContain('Resume the auction');
  await act(async () => root!.render(<DraftClock draft={auction('bidding')} may={false} now={0} />));
  expect(host.textContent).not.toContain('Pause the auction');
});
