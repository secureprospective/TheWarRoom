import { useEffect, useMemo, useRef, useState } from 'react';
import { useRead } from '../data/useRead';
import { kickoffText } from '../now/LiveGame';
import {
  parseHostedGame, parseHostedGames, parseHostedPregame, type Game, type LiveView,
} from '../now/liveContract';
import type { PulseScope } from './pulseReads';

export type HostedGamesState = {
  view?: LiveView; error: string; follow: (id: string) => void;
};

/** useNow is the current time, re-read every `ms` (one interval, cleared on unmount), for text that ages. */
export function useNow(ms: number) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), ms);
    return () => clearInterval(id);
  }, [ms]);
  return now;
}

/** followKey is how useHostedGames names a game to follow: away-home abbreviations. */
export function followKey(g: Game) { return `${g.away.abbreviation}-${g.home.abbreviation}`; }
/** clockWords is a game's short state: kickoff time, quarter and clock, or FINAL. */
export function clockWords(g: Game) {
  if (g.status === 'post') return 'FINAL';
  if (g.status === 'pre') return kickoffText(g.kickoff);
  return `${g.period > 4 ? 'OT' : `Q${g.period}`} ${g.clock}`;
}

export function useHostedGames(league: string, port: NonNullable<PulseScope['port']>,
  onChange: (load: () => void) => () => void):
  HostedGamesState & { prefer: (key: string) => void; heldAt?: number } {
  const seqRef = useRef(0);
  const lastBoardRef = useRef<{ league: string; view?: LiveView; at?: number }>({ league });
  if (lastBoardRef.current.league !== league) lastBoardRef.current = { league };
  const boardRead = useRead<{ view: LiveView; at: number; seq: number }>(
    JSON.stringify(['games-board', league]),
    async () => {
      const request = ++seqRef.current;
      const reply = await port({ command: 'nfl.games.read', mode: 'read', arguments: { league } });
      const view = parseHostedGames(reply.data, league);
      lastBoardRef.current = { league, view, at: Date.now() };
      return { view, at: lastBoardRef.current.at!, seq: request };
    },
    { subscribe: onChange, deps: [port] },
  );
  const boardView = boardRead.reading?.view ?? lastBoardRef.current.view;
  const boardAt = boardRead.reading?.at ?? lastBoardRef.current.at;
  const boardSeq = boardRead.reading?.seq ?? 0;
  const [chosen, choose] = useState('');
  const [preferred, prefer] = useState('');

  const key = chosen || preferred;
  const selected = useMemo(() => {
    if (!boardView) return undefined;
    return boardView.games.find(g => `${g.away.abbreviation}-${g.home.abbreviation}` === key)
      ?? boardView.games.find(g => g.status === 'in');
  }, [boardView, key]);
  const selectedId = selected?.id ?? '';

  const lastDetailRef = useRef<{ key: string; followed: Game | null }>({ key: '', followed: null });
  const detailKey = JSON.stringify(['games-detail', league, selectedId]);
  if (lastDetailRef.current.key !== detailKey) lastDetailRef.current = { key: detailKey, followed: null };
  const detailRead = useRead<{ gameId: string; followed: Game | null }>(
    detailKey,
    async () => {
      const reply = await port({ command: 'nfl.game.read', mode: 'read',
        arguments: { league, game: selectedId } });
      let followed = parseHostedGame(reply.data, league, selectedId)
        ?? (selected?.status === 'pre' ? selected : null);
      if (followed && followed.status === 'pre') {
        try {
          const pre = await port({ command: 'nfl.game.pregame.read', mode: 'read',
            arguments: { league, game: selectedId } });
          followed = { ...followed, ...parseHostedPregame(pre.data, league, selectedId) };
        } catch (error: unknown) {
          // Older servers or unavailable pre-game cache still render the preview without these fields.
          console.debug('Pre-game read failed:', error);
        }
      }
      lastDetailRef.current = { key: detailKey, followed };
      return { gameId: selectedId, followed };
    },
    { enabled: Boolean(selected && selectedId), deps: [port, boardSeq] },
  );

  const view = useMemo<LiveView | undefined>(() => {
    if (!boardView) return undefined;
    const followed = selectedId
      ? (detailRead.reading?.gameId === selectedId ? detailRead.reading.followed
        : lastDetailRef.current.followed)
      : null;
    return { ...boardView, followed };
  }, [boardView, detailRead.reading, selectedId]);
  const error = boardRead.error || (selectedId ? detailRead.error ?? '' : '');
  // heldAt: when the last held board read resolved (the view's asOf is only a display string).
  return { view, error, heldAt: boardAt, follow: choose, prefer };
}
