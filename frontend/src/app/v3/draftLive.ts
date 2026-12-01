// The draft room hears every pick as it lands: a league change announced by the server (another owner's
// pick, an automatic pick, a commissioner's change) or this window's own pick rereads the draft, keeping
// the board on screen while the new reading comes in.
import { onHostedTopics } from '../data/hostedReads';
import type { ReadTopic } from '../data/session';
import { hqEvents } from '../shell/hqReads';

type Listen = (load: () => void) => () => void;
type Topics = (listener: (topics: ReadTopic[]) => void) => () => void;

export function draftLiveEvents(league: string | undefined, base: Listen = hqEvents.onChange,
  topics: Topics = onHostedTopics) {
  const loads = new Set<() => void>();
  return {
    onChange(load: () => void) {
      loads.add(load);
      const stops = [base(load), topics(changed => {
        if (league && changed.some(t => t.league === league && t.kind === 'league')) load();
      })];
      return () => { loads.delete(load); stops.forEach(stop => stop()); };
    },
    /** reread asks for a fresh reading now, as after this window's own pick. */
    reread() { for (const load of [...loads]) load(); },
  };
}
