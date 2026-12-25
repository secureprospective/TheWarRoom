import { useEffect, useRef, useState } from 'react';
import { onHostedTopics } from '../data/hostedReads';
import { poll } from '../data/query';
import { draftRoom } from './state';

// The room looks at the draft again this often, to see other franchises' picks; the clock running out
// makes it look at once.
const lookEveryMs = 15_000;

// useNow is the time a countdown is read against, ticking each second while there is anything to count.
export function useNow(counting: boolean): number {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    if (!counting) return undefined;
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [counting]);
  return now;
}

// useDraftReading keeps the draft read for one franchise: now, on a steady look, on league change
// events, and the moment something is due (pick on the clock running out or draft start arriving).
export function useDraftReading(league: string, franchise: string, due: string, now: number, reread: string,
  startup = false, read = draftRoom.read) {
  const looked = useRef('');
  const readRef = useRef(read);
  readRef.current = read;
  useEffect(() => {
    if (!league || !franchise) return undefined;
    const stopPoll = poll(() => readRef.current(league, franchise), lookEveryMs);
    const stopTopics = onHostedTopics(topics => {
      if (topics.some(t => t.kind === 'league' && (!t.league || t.league === league))) {
        void readRef.current(league, franchise);
      }
    });
    return () => {
      stopPoll();
      stopTopics();
    };
  }, [league, franchise, reread, startup]);
  useEffect(() => {
    if (!due || !league || now < Date.parse(due) || looked.current === due) return;
    looked.current = due;
    void read(league, franchise);
  }, [now, due, league, franchise, read]);
}
