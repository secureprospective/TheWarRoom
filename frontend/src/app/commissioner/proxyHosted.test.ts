import { expect, it, vi } from 'vitest';

const sent: unknown[] = [];
vi.mock('../control/nativeApi', () => ({
  hostedWorkflow: async (request: unknown) => {
    sent.push(request);
    return { data: { entry: 'e1', league: 'native.x', revision: 4, recordedAt: '2026-11-30T20:00:00Z',
      message: 'Paused' } };
  },
}));

// The commissioner's live-draft tray previews and confirms on the hosted server: the change body goes out
// as a workflow request (Lab 11-30: the tray said the ledger needed the desktop app).
it('sends a commissioner change to the hosted server', async () => {
  const { execute } = await import('./proxy');
  const body = JSON.stringify({ league: 'native.x', command: 'draft.timer', args: {}, reason: 'Test',
    expected: 3, request: 'k1', effective: 'now', visibility: 'league' });
  const receipt = await execute(body);
  expect(receipt.message).toBe('Paused');
  expect(sent[0]).toEqual({ command: 'draft.timer', mode: 'execute', arguments: JSON.parse(body) });
});
