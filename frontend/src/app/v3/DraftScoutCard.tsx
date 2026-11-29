// Draft room scouting card: a centred popup with the full player card (news, season stats,
// projections, contract and status) and, when it is your pick, Hold to draft.
import { useEffect, useMemo } from 'react';
import { createPortal } from 'react-dom';
import { hostedWorkflow } from '../commissioner/api';
import type { HostedPort } from '../commissioner/hostedRoom';
import type { NativeHQ } from '../commissioner/hqReading';
import { HoldToFire } from '../commissioner/HoldToFire';
import type { Player } from '../draftroom/draft';
import { usePlayerCard } from '../shell/PlayerCard';
import { HQAct } from '../shell/HQAct';
import type { Position } from '../data/contract';

/** The reading with this draft player in its player list, so the card can name him: a startup pool
 * player is on no roster and may be missing from the league reading. */
export function withDraftPlayer(reading: NativeHQ, p: Player): NativeHQ {
  const players = reading.snapshot.players;
  if (players.value.some(x => x.id === p.id)) return reading;
  return { ...reading, snapshot: { ...reading.snapshot, players: { ...players, value: [...players.value,
    { id: p.id, name: p.name, position: p.position as Position, team: p.team }] } } };
}

export function DraftScoutCard({ player, reading, league, mine, port, rank, slot, picking, close, draft,
  stage }: { player: Player; reading: NativeHQ; league: string; mine: string; port?: HostedPort;
  rank: string; slot: string; picking: boolean; close(): void; draft(id: string): void;
  stage(id: string): void }) {
  const held = useMemo(() => withDraftPlayer(reading, player), [reading, player]);
  const card = usePlayerCard({ id: player.id, reading: held, league, mine, port: port ?? hostedWorkflow });
  useEffect(() => {
    const esc = (e: KeyboardEvent) => { if (e.key === 'Escape') close(); };
    document.addEventListener('keydown', esc);
    return () => document.removeEventListener('keydown', esc);
  }, [close]);
  const body = <div className="dscrim">
    <div className="dcard" role="dialog" aria-label={`${player.name} scouting card`}>
      <div className="dch">
        <div style={{ minWidth: 0 }}>
          {slot && <span className="tag o">ON THE CLOCK · PICK {slot}</span>}
          <h2 className="ell">{player.name}</h2>
          <div className="sub ell">{player.position} · {player.team}{rank ? ` · ${rank}` : ''}</div>
        </div>
        <span className="sp" />
        <HQAct className="btn sm" onAction={close}>Close ✕</HQAct>
      </div>
      <div className="fbar dctabs">{card.tabs}</div>
      <div className="dcb"><div className="dcm">{card.main}</div><div className="dcs">{card.side}</div></div>
      <div className="dcf">
        {slot ? <><span className="said">Draft <b>{player.name}</b> with pick <b>{slot}</b>. A pick cannot
          be taken back without the commissioner.</span>
          <HoldToFire ms={800} disabled={picking} label={`Hold to draft at ${slot}`} body=""
            onConfirm={() => draft(player.id)} /></>
          : <><span className="said">Not your pick right now. Stage him to keep him ready.</span>
            <HQAct className="btn" onAction={() => { stage(player.id); close(); }}>Stage</HQAct></>}
      </div>
    </div>
  </div>;
  return typeof document === 'undefined' ? body : createPortal(body, document.body);
}
