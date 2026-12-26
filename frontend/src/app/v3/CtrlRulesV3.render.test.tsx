// @vitest-environment jsdom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { NativeRequest } from '../commands/native';
import { createHostedLeagueRoom, type HostedPort } from '../commissioner/hostedRoom';
import type { HostedControlRoomState } from '../commissioner/useHostedControlRoom';
import type { RuleRow, Rules } from '../commissioner/rules';
import { CtrlRulesV3 } from './CtrlRulesV3';

const league = 'native.test';
const port: HostedPort = async (req: NativeRequest) => { throw new Error(`Unexpected read ${req.command}`); };
const label = 'Players each team buys at auction before picks begin';
const row: RuleRow = {
  field: 'draft.auctionPlayers', label, value: '10', state: 'Set', citation: '', changedAt: '',
  competitive: false, nowOnly: false, pending: [], current: 10, unit: '', governed: null,
  schema: { kind: 'count', choices: [], fields: [] },
  safeguards: { nextRollover: 'confirm', now: 'confirm' },
};
const rules: Rules = { league, name: 'Test', revision: 1, rollover: 'Mon',
  sections: [{ label: 'Draft', rows: [row] }] };

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  host = document.createElement('div');
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => { act(() => root.unmount()); host.remove(); });

describe('settings board change buttons', () => {
  // The row already names the setting; a button repeating it squeezed long names to "Players ea…".
  it('says Change and gives its setting as the accessible name', async () => {
    const c = { room: createHostedLeagueRoom(league, port),
      roomState: { pending: false, error: '', stale: false, message: '', reading: { rules } },
      refreshAll: vi.fn() } as unknown as HostedControlRoomState;
    await act(async () => root.render(<CtrlRulesV3 c={c} league={league} port={port} badge={null} />));
    const button = host.querySelector<HTMLButtonElement>('.acts button');
    expect(button?.textContent?.trim()).toBe('Change');
    expect(button?.getAttribute('aria-label')).toBe(`Change ${label}`);
    expect(host.textContent).toContain(label);
  });
});
