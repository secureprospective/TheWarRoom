// @vitest-environment jsdom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { ContractPanel, ContractReading } from './ContractPanel';
import type { ContractsProvider, PlayerContract, Reading } from './contract';
import type { WhatIf, WhatIfProvider } from './whatif';

const provenance = {
  source: 'League ledger',
  kind: 'live' as const,
  freshness: { state: 'live' as const, fetchedAt: '2026-10-01T12:00:00Z', note: 'Held' },
};
const base = {
  provenance, count: 1, threshold: 0, baseline: '', cutoff: '',
  method: 'League ledger', inputSHA: '', buildStamp: 'dev', howCounted: 'Annual commitments.',
};

let root: Root;
let host: HTMLDivElement;

beforeEach(() => {
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  host = document.createElement('div');
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  vi.restoreAllMocks();
});

const flush = () => act(async () => { await new Promise(r => setTimeout(r, 10)); });

const emptyWhatIf: WhatIfProvider = {
  query: async (): Promise<Reading<WhatIf>> => ({
    ...base, status: 'not_wired', absenceReason: 'Not available',
  }),
  change: async () => {},
  onChange: () => () => {},
};

it('renders ContractPanel years and updates when player id changes', async () => {
  const playerReading = (id: string, name: string, text: string): Reading<PlayerContract> => ({
    ...base, status: 'ok', absenceReason: null,
    value: {
      player: {
        id, franchiseId: 'f1', team: 'Alpha', name, position: 'QB',
        salary: { cents: 1000000, text }, expiration: 2027, status: 'ACT', info: 'RFA',
      },
      years: [{
        season: 2026, cost: { cents: 1000000, text }, inferred: false, tag: 'Observed',
        reason: 'Recorded league contract',
      }],
    },
  });
  const provider: ContractsProvider = {
    contracts: async () => { throw new Error('unused'); },
    onChange: () => () => {},
    player: vi.fn(async (id: string) => id === '0042'
      ? playerReading('0042', 'Alpha QB', '$1.00M')
      : playerReading('0099', 'Beta WR', '$2.50M')),
  };
  await act(async () => root.render(<ContractPanel id="0042" provider={provider} whatIf={emptyWhatIf} />));
  await flush();
  expect(host.textContent).toContain('Alpha QB');
  expect(host.textContent).toContain('$1.00M');
  expect(host.textContent).toContain('MFL contract info: RFA');
  await act(async () => root.render(<ContractPanel id="0099" provider={provider} whatIf={emptyWhatIf} />));
  await flush();
  expect(host.textContent).toContain('Beta WR');
  expect(host.textContent).toContain('$2.50M');
  expect(host.textContent).not.toContain('Alpha QB');
});

it('renders error and not_wired states cleanly in ContractReading', async () => {
  await act(async () => root.render(
    <ContractReading title="Contract years" error="offline" />,
  ));
  expect(host.querySelector('[role="alert"]')?.textContent).toContain('offline');

  const notWired: Reading<PlayerContract> = {
    ...base, status: 'not_wired', absenceReason: 'No contract held',
  };
  await act(async () => root.render(
    <ContractReading title="Contract years" reading={notWired} />,
  ));
  expect(host.textContent).toContain('Not wired');
  expect(host.textContent).toContain('No contract held');
});
