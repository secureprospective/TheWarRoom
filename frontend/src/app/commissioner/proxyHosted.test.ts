import { expect, it, vi } from 'vitest';

const sent: unknown[] = [];
const footballs: string[] = [];
vi.mock('../control/nativeApi', () => ({
  footballFor: (league: string) => (league === 'native.x' ? 'fb-7' : ''),
  hostedWorkflow: async (request: unknown, football: string) => {
    sent.push(request);
    footballs.push(football);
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
  // It carries the football evidence the league's server last answered with (Lab 11-30: refused without it).
  expect(footballs[0]).toBe('fb-7');
});

// The hosted draft room never chose a league in this state, so a confirmed change rereads nothing and no
// failed reread shows as an error (Lab 11-30: "The league ledger requires the desktop app" after a pause).
it('leaves no league error after a hosted change', async () => {
  const { execute, leagueState } = await import('./proxy');
  await execute(JSON.stringify({ league: 'native.x', command: 'draft.timer', args: {}, reason: 'Test',
    expected: 3, request: 'k2', effective: 'now', visibility: 'league' }));
  expect(leagueState.peek().error ?? '').toBe('');
  expect(leagueState.peek().outcome.status).toBe('done');
});
