import { expect, it } from 'vitest';
import type { Draft } from './draft';
import { wordsFor } from './trayAction';

// During a running auction the commissioner pauses the auction, not a pick clock it does not have.
it('words pause and resume for a running auction', () => {
  const snake = { startup: true, picks: [] } as unknown as Draft;
  const auction = { ...snake, auction: { phase: 'bidding' } } as unknown as Draft;
  expect(wordsFor({ kind: 'pause' }, snake).confirm).toBe('Pause the clock');
  expect(wordsFor({ kind: 'pause' }, auction).title).toBe('Pause the auction');
  expect(wordsFor({ kind: 'resume' }, auction).confirm).toBe('Resume the auction');
});
