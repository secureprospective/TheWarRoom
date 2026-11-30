import { expect, it } from 'vitest';
import type { Draft } from './draft';
import { firstInputs, noInputs, wordsFor } from './trayAction';

// During a running auction the commissioner pauses the auction, not a pick clock it does not have.
it('words pause and resume for a running auction', () => {
  const snake = { startup: true, picks: [] } as unknown as Draft;
  const auction = { ...snake, auction: { phase: 'bidding' } } as unknown as Draft;
  expect(wordsFor({ kind: 'pause' }, snake).confirm).toBe('Pause the clock');
  expect(wordsFor({ kind: 'pause' }, auction).title).toBe('Pause the auction');
  expect(wordsFor({ kind: 'resume' }, auction).confirm).toBe('Resume the auction');
});

// Undo the last sale: the restore opens at the point before the latest sale, worded as undoing sales.
it('starts an auction undo at the point before the latest sale', () => {
  const auction = { startup: true, picks: [], auction: { phase: 'bidding' },
    checkpoints: [{ entry: 'sale.2' }, { entry: 'sale.1' }, { entry: 'open' }] } as unknown as Draft;
  expect(firstInputs({ kind: 'restore' }, auction).checkpoint).toBe('sale.1');
  expect(wordsFor({ kind: 'restore' }, auction).title).toBe('Undo sales');
  const snake = { ...auction, auction: undefined } as unknown as Draft;
  expect(firstInputs({ kind: 'restore' }, snake)).toEqual(noInputs);
});
