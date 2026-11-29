import { useEffect, useState } from 'react';

/** How long each newly arrived pick holds the stage before the next one shows. */
export const REVEAL_MS = 700;

export type Reveal = { shown: Set<string>; waiting: string[]; fresh?: string };

/** Picks already on screen when the room opens are shown at once; picks that arrive afterwards wait their
 * turn, oldest first. `made` is newest first, as the picks column lists it. */
export function arrive(state: Reveal | undefined, made: { key: string }[]): Reveal {
  if (!state) return { shown: new Set(made.map(p => p.key)), waiting: [] };
  const known = new Set([...state.shown, ...state.waiting]);
  const added = made.filter(p => !known.has(p.key)).map(p => p.key).reverse();
  return added.length ? { ...state, waiting: [...state.waiting, ...added] } : state;
}

/** Shows the next waiting pick; it is the fresh one until the next arrives. */
export function step(state: Reveal): Reveal {
  const [next, ...rest] = state.waiting;
  return next ? { shown: new Set([...state.shown, next]), waiting: rest, fresh: next }
    : { ...state, fresh: undefined };
}

const calm = () => typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches;

/** The picks to show and the one just revealed. New picks appear one by one, REVEAL_MS apart, so a burst
 * of computer picks reads as a sequence rather than one jump; with reduced motion they appear at once.
 * `made` is undefined until the draft is first read, so the picks already made never replay. */
export function usePickReveal<T extends { key: string }>(made: T[] | undefined) {
  const [state, setState] = useState<Reveal>();
  useEffect(() => {
    if (!made) return;
    setState(s => { const next = arrive(calm() ? undefined : s, made);
      return s && next.waiting.length === s.waiting.length && next.shown.size === s.shown.size ? s : next; });
  }, [made]);
  const busy = !!state?.waiting.length;
  useEffect(() => {
    if (!busy && !state?.fresh) return undefined;
    const t = setTimeout(() => setState(s => s && step(s)), busy ? REVEAL_MS : REVEAL_MS * 3);
    return () => clearTimeout(t);
  }, [busy, state]);
  const shown = state && made ? made.filter(p => state.shown.has(p.key)) : made ?? [];
  return { shown, fresh: state?.fresh, live: busy };
}
