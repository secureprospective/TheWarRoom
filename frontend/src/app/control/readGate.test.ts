import { describe, expect, it } from 'vitest';
import { createReadGate } from './readGate';

describe('createReadGate', () => {
  it('never has more than the limit open, and runs every read in the end', async () => {
    const gate = createReadGate(3);
    let open = 0, most = 0;
    const releases: (() => void)[] = [];
    const reads = Array.from({ length: 10 }, (_, i) => gate(async () => {
      open++; most = Math.max(most, open);
      await new Promise<void>(r => releases.push(r));
      open--;
      return i;
    }));
    while (releases.length || open) {
      await Promise.resolve(); await Promise.resolve();
      releases.shift()?.();
      await new Promise(r => setTimeout(r, 0));
    }
    expect(await Promise.all(reads)).toEqual([0, 1, 2, 3, 4, 5, 6, 7, 8, 9]);
    expect(most).toBe(3);
  });

  it('a failed read frees its place', async () => {
    const gate = createReadGate(1);
    await expect(gate(async () => { throw new Error('busy'); })).rejects.toThrow('busy');
    expect(await gate(async () => 'next')).toBe('next');
  });
});
