import { describe, expect, it } from 'vitest';
import { arrive, step } from './pickReveal';

const k = (...keys: string[]) => keys.map(key => ({ key }));

describe('pick reveal', () => {
  it('shows the picks already made at once and queues new ones oldest first', () => {
    let s = arrive(undefined, k('1:b', '1:a'));
    expect([...s.shown]).toEqual(['1:b', '1:a']);
    s = arrive(s, k('1:e', '1:d', '1:c', '1:b', '1:a'));
    expect(s.waiting).toEqual(['1:c', '1:d', '1:e']);
    expect(arrive(s, k('1:e', '1:d', '1:c', '1:b', '1:a'))).toBe(s);
  });
  it('reveals one waiting pick per step and marks it fresh, then clears fresh', () => {
    let s = arrive(arrive(undefined, []), k('1:b', '1:a'));
    s = step(s);
    expect(s.fresh).toBe('1:a');
    expect(s.shown.has('1:b')).toBe(false);
    s = step(step(s));
    expect(s.shown.has('1:b')).toBe(true);
    expect(s.fresh).toBeUndefined();
  });
});
