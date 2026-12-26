import { useEffect, useMemo, useRef, useState } from 'react';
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
  const [board, setBoard] = useState<{ view?: LiveView; error: string; at?: number; seq: number }>({
    error: '', seq: 0,
  });
  const [detail, setDetail] = useState<{ gameId: string; followed: Game | null; error?: string }>();
  const [chosen, choose] = useState('');
  const [preferred, prefer] = useState('');
  const detailGeneration = useRef(0);
  useEffect(() => {
    let live = true;
    let generation = 0;
    const loadBoard = async () => {
      const request = ++generation;
      const current = () => live && request === generation;
      try {
        const reply = await port({ command: 'nfl.games.read', mode: 'read', arguments: { league } });
        const view = parseHostedGames(reply.data, league);
        if (current()) setBoard({ view, error: '', at: Date.now(), seq: request });
      } catch (e: unknown) {
        const error = e instanceof Error ? e.message : String(e);
        if (current()) setBoard(prior => ({ ...prior, error }));
      }
    };
    void loadBoard();
    const off = onChange(() => { void loadBoard(); });
    return () => { live = false; off(); };
  }, [league, port, onChange]);

  const key = chosen || preferred;
  const selected = useMemo(() => {
    if (!board.view) return undefined;
    return board.view.games.find(g => `${g.away.abbreviation}-${g.home.abbreviation}` === key)
      ?? board.view.games.find(g => g.status === 'in');
  }, [board.view, key]);
  const selectedId = selected?.id ?? '';

  useEffect(() => {
    if (!selected || !selectedId) return;
    let live = true;
    const request = ++detailGeneration.current;
    const current = () => live && request === detailGeneration.current;
    const loadDetail = async () => {
      try {
        const reply = await port({ command: 'nfl.game.read', mode: 'read',
          arguments: { league, game: selectedId } });
        let followed = parseHostedGame(reply.data, league, selectedId)
          ?? (selected.status === 'pre' ? selected : null);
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
        if (current()) setDetail({ gameId: selectedId, followed, error: '' });
      } catch (e: unknown) {
        const error = e instanceof Error ? e.message : String(e);
        if (current()) setDetail(prior => ({
          gameId: selectedId,
          followed: prior?.gameId === selectedId ? prior.followed : null,
          error,
        }));
      }
    };
    void loadDetail();
    return () => { live = false; };
    // Re-read detail when the board refreshes (board.seq) or the selected game changes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [league, port, board.seq, selectedId]);

  const view = useMemo<LiveView | undefined>(() => {
    if (!board.view) return undefined;
    const followed = selectedId && detail?.gameId === selectedId ? detail.followed : null;
    return { ...board.view, followed };
  }, [board.view, detail, selectedId]);
  const error = board.error || (selectedId ? detail?.error ?? '' : '');
  // heldAt: when the last held board read resolved (the view's asOf is only a display string).
  return { view, error, heldAt: board.at, follow: choose, prefer };
}
