import { expect, it, vi } from 'vitest';
import type { ReadTopic } from '../data/session';
import { draftLiveEvents } from './draftLive';

it('rereads the draft when the server announces a change to this league, or after our own pick', () => {
  let announce: (topics: ReadTopic[]) => void = () => {};
  const stopTopics = vi.fn();
  const live = draftLiveEvents('native.rt', () => () => {},
    listener => { announce = listener; return stopTopics; });
  const load = vi.fn();
  const stop = live.onChange(load);

  announce([{ kind: 'league', league: 'native.rt', version: '7' }]);
  expect(load).toHaveBeenCalledTimes(1);
  announce([{ kind: 'league', league: 'native.other', version: '8' }]);
  announce([{ kind: 'scores', league: 'native.rt', version: '9' }]);
  expect(load).toHaveBeenCalledTimes(1);
  live.reread();
  expect(load).toHaveBeenCalledTimes(2);

  stop();
  expect(stopTopics).toHaveBeenCalled();
  live.reread();
  expect(load).toHaveBeenCalledTimes(2);
});
