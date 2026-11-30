import { afterEach, expect, it, vi } from 'vitest';
import { flush, mount, render, unmount } from '../commissioner/commissionerDom';

vi.mock('../control/nativeApi', () => ({
  footballFor: () => '',
  hostedWorkflow: async () => ({ data: { entry: 'e9', league: 'native.x', revision: 5,
    recordedAt: '2026-11-30T23:50:00Z', message: 'Undone' } }),
}));

afterEach(async () => { await unmount(); });

// Lab 11-30: after a commissioner's undo while the auction was paused, the board kept the old sold count.
it('reads the room again when a tray draft change lands', async () => {
  const { execute } = await import('../commissioner/proxy');
  const { useRereadOnDraftChange } = await import('./draftChangeReread');
  const live = { reread: vi.fn() };
  const Probe = () => { useRereadOnDraftChange(live); return null; };
  await mount(render(Probe));
  expect(live.reread).not.toHaveBeenCalled();
  await execute(JSON.stringify({ league: 'native.x', command: 'draft.revert', args: {}, reason: 'Test',
    expected: 4, request: 'k9', effective: 'now', visibility: 'league' }));
  await flush();
  expect(live.reread).toHaveBeenCalledTimes(1);
});
