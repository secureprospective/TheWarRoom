// @vitest-environment jsdom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import type { NativeRequest } from '../commands/native';
import { hostedReads, observeView } from '../data/hostedReads';
import HostedLeague from './HostedLeague';
import type { HostedPort } from './hostedRoom';

const league = 'native.test';
let host: HTMLDivElement;
let root: Root;
let authGeneration = 0;

beforeEach(() => {
  hostedReads.endSession();
  authGeneration++;
  observeView({
    authGeneration: String(authGeneration), server: 'https://league.test', league,
    message: '', name: 'Owner', role: 'Owner', franchise: 'franchise.1', franchiseName: 'Team 1',
    seed: '', connection: '', helperId: '', confirmation: '', seats: [],
  });
  Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
  host = document.createElement('div');
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  hostedReads.endSession();
  host.remove();
  vi.restoreAllMocks();
});

const assets = {
  league, revision: 7, seeded: true, source: 'held', pool: [], identities: [],
  snapshot: {
    season: 2026,
    franchises: [
      { id: 'franchise.1', heldId: 'franchise.1', name: 'Team 1', abbreviation: 'T1', division: '' },
      { id: 'franchise.2', heldId: 'franchise.2', name: 'Team 2', abbreviation: 'T2', division: '' },
    ],
    players: [{ id: '0042', name: 'Josh Allen', franchise: 'franchise.2', status: 'ROSTER',
      salaryCents: 100, expirationYear: 2027 }],
    picks: [],
    pool: [{ player: '0044', name: 'Free Agent', season: 2026 }],
  },
};

function setValue(input: HTMLInputElement, value: string) {
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(input, value);
  input.dispatchEvent(new Event('input', { bubbles: true }));
}

it('finds a player rostered on another team from the owner Home screen', async () => {
  const port = vi.fn<HostedPort>(async (request: NativeRequest) => {
    if (request.command === 'native.assets.read')
      return { data: assets, label: 'League server', writable: false, football: '' };
    throw new Error(`Unexpected hosted request: ${request.command}`);
  });
  await act(async () => root.render(<HostedLeague league={league} franchise="franchise.1"
    name="Team 1" role="Owner" port={port} />));
  await act(async () => { await new Promise(resolve => setTimeout(resolve, 30)); });
  const input = host.querySelector<HTMLInputElement>('#thin-player-search');
  expect(input).not.toBeNull();
  await act(async () => setValue(input!, 'Josh Allen'));
  expect(host.textContent).toContain('Josh Allen');
  expect(host.querySelector('button[aria-label="Open Josh Allen player card"]')).not.toBeNull();
  await act(async () => setValue(input!, 'Free Agent'));
  expect(host.querySelector('button[aria-label="Open Free Agent player card"]')).not.toBeNull();
});

it('does not mount or read Control Room jobs for a plain hosted owner', async () => {
  const port = vi.fn<HostedPort>(async (request: NativeRequest) => {
    if (request.command === 'native.assets.read')
      return { data: assets, label: 'League server', writable: false, football: '' };
    throw new Error(`Unexpected hosted request: ${request.command}`);
  });
  await act(async () => root.render(<HostedLeague league={league} franchise="franchise.1"
    name="Team 1" role="Owner" port={port} />));
  await act(async () => { await new Promise(resolve => setTimeout(resolve, 30)); });
  expect(host.querySelector('[data-testid="hosted-control-room"]')).toBeNull();
  const visibleControlRoom = [...host.querySelectorAll('button')]
    .some(button => button.textContent?.includes('Control Room'));
  expect(visibleControlRoom).toBe(false);
  expect(port.mock.calls.some(([request]) => request.command === 'commish.jobs.read')).toBe(false);
});
