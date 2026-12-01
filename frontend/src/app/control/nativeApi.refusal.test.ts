import { afterEach, expect, it, vi } from 'vitest';
import type { NativeRequest } from '../commands/native';
import { hostedWorkflow } from './nativeApi';

afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks(); });

const lapsed = 'Your commissioner access needs a fresh authenticator code. '
  + 'Sign out, then sign in again with a new code.';

// A refused reading says the server's plain reason (a lapsed authenticator), not the general fallback.
it('shows the server wording for a 403 on a read', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(lapsed, {
    status: 403, headers: { 'Content-Type': 'text/plain; charset=utf-8' } })));
  const request = { command: 'commish.rules.read', mode: 'read',
    arguments: { league: 'native.test' } } as NativeRequest;
  await expect(hostedWorkflow(request)).rejects.toThrow('fresh authenticator code');
});
