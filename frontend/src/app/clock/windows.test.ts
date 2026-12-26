import { readFileSync } from 'node:fs';
import { describe, it, expect, vi } from 'vitest';
import fixture from '../data/fixtures/clock.json';
import { parseClock } from '../data/parse';
import { FixtureProvider } from '../data/provider';
import { createCommands } from '../commands/registry';
import { setWindow } from './windowState';

const at = '2026-11-02T18:00:00Z';

describe('league window editing', () => {
  it('rejects a dated window without at and an unknown window with at', () => {
    const value = JSON.parse(JSON.stringify(fixture));
    value.value.windows[0].status = 'dated';
    expect(() => parseClock(value)).toThrow('date required exactly when window is dated');
    value.value.windows[0].status = 'unknown';
    value.value.windows[0].at = at;
    expect(() => parseClock(value)).toThrow('date required exactly when window is dated');
  });
  it('window.set calls the provider and records failures in command history', async () => {
    const provider = new FixtureProvider();
    const save = vi.spyOn(provider, 'setWindow').mockRejectedValue(new Error('Date could not be saved'));
    const commands = createCommands(() => undefined, provider);
    await commands.dispatch('window.set', { kind: 'cut_day', at });
    expect(commands.history().at(-1)).toMatchObject({ status: 'failed', reason: 'Date could not be saved' });
    expect(save).toHaveBeenCalledWith('cut_day', at);
    await expect(setWindow(provider, 'draft', at)).rejects.toThrow('Date could not be saved');
    expect(commands.registry['window.set'].gravity).toBe('G2');
  });
  it('fixture edits and resets its clock and emits a reread event', async () => {
    const provider = new FixtureProvider();
    const changed = vi.fn();
    const stop = provider.onClockChange(changed);
    await provider.setWindow('cut_day', at);
    expect((await provider.clock()).value.windows.find(w => w.kind === 'cut_day'))
      .toMatchObject({ moved: true, status: 'dated', at });
    await provider.setWindow('cut_day', '');
    expect((await provider.clock()).value.windows.find(w => w.kind === 'cut_day'))
      .toMatchObject({ moved: false, status: 'unknown' });
    expect(changed).toHaveBeenCalledTimes(2);
    stop();
  });
});

it('gives the Calendar date fields the shell dark face, overridable by any screen', () => {
  const css = readFileSync('src/app/shell/shell.css', 'utf8');
  const rule = css.match(/\.twr-app :where\(input:not\([^)]*\), textarea\) \{([^}]+)\}/)![1];
  for (const want of ['color-scheme: dark', 'background-color: var(--surface-2)',
    'color: var(--surface-tx1)'])
    expect(rule).toContain(want);
});
