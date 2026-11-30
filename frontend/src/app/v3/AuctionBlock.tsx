import { useEffect, useState } from 'react';
import { dollars, leastBid, type Auction } from '../draftroom/auction';
import { HQAct } from '../shell/HQAct';

// The live auction in the draft room (docs/specs/auction-draft.md): whose turn to nominate, the player on
// the block with the high bid and a clock that restarts on every bid, quick bid buttons, and every team's
// money. It replaces the pick bar for an auction; the board, queue and scouting card stay as they are.

export type AuctionStep = 'draft.nominate' | 'draft.bid';
export type AuctionSend = (step: AuctionStep, player: string, amount: number) => Promise<string>;

type Props = {
  auction: Auction; mine: string; owner: boolean; name: (franchise: string) => string;
  playerName: (id: string) => string; staged?: string; send: AuctionSend;
};

function secondsLeft(deadline: string | null, now: number): number {
  return deadline ? Math.max(0, Math.ceil((Date.parse(deadline) - now) / 1000)) : 0;
}

function useNow(on: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!on) return undefined;
    const t = window.setInterval(() => setNow(Date.now()), 250);
    return () => window.clearInterval(t);
  }, [on]);
  return now;
}

/** Quick bids: the least allowed, then +$100,000 and +$500,000 over it, each only if the team can pay. */
export function quickBids(a: Auction, most: number): number[] {
  const least = leastBid(a);
  return [least, least + 10000000, least + 50000000].filter(v => v <= most);
}

export function AuctionBlock({ auction: a, mine, owner, name, playerName, staged, send }: Props) {
  const now = useNow(a.phase === 'bidding' || a.phase === 'nominating');
  const me = a.teams.find(t => t.franchise === mine);
  const most = owner && me ? me.maxBid : 0;
  const [typed, setTyped] = useState('');
  const [busy, setBusy] = useState(false);
  const [said, setSaid] = useState<{ bad: boolean; text: string }>();
  const go = async (step: 'draft.nominate' | 'draft.bid', player: string, amount: number) => {
    if (busy) return;
    setBusy(true); setSaid(undefined);
    try { setSaid({ bad: false, text: await send(step, player, amount) }); setTyped(''); }
    catch (cause) { setSaid({ bad: true, text: cause instanceof Error ? cause.message : String(cause) }); }
    finally { setBusy(false); }
  };
  const typedCents = Math.round(Number(typed.replace(/[$,\s]/g, '')) * 100);
  const typedOk = Number.isFinite(typedCents) && typedCents >= leastBid(a) && typedCents <= most;
  const myNomination = a.phase === 'nominating' && a.nominator === mine && owner;
  const block = a.block;
  const holding = !!block && block.holder === mine;
  const last = a.sales.slice(-5).reverse();

  let head: string;
  if (a.phase === 'done') head = 'Auction done';
  else if (a.phase === 'paused') head = 'Auction paused';
  else if (block) head = `Bidding · ${secondsLeft(block.deadline, now)}s`;
  else head = `${myNomination ? 'Your turn to nominate' : `${name(a.nominator)} nominates`}`
    + ` · ${secondsLeft(a.nominateBy, now)}s`;

  return <section className="auction" aria-label="Auction">
    <div className="ahead"><b>{head}</b>
      {me && <span className="amoney">Room {dollars(me.room - me.spent)}
        {' '}· most you can bid {dollars(me.maxBid)}
        {' '}· bought {me.bought} of {a.quota}</span>}</div>
    {block ? <div className="alot">
      <div className="anm ell">{playerName(block.player)}</div>
      <div className="ahigh">{dollars(block.high)}
        {' '}<span>{holding ? 'your bid' : name(block.holder)}</span></div>
      {owner && !holding && a.phase === 'bidding' && <div className="abids">
        {quickBids(a, most).map(v => <HQAct key={v} className="btn" disabled={busy}
          label={`Bid ${dollars(v)} for ${playerName(block.player)}`}
          onAction={() => go('draft.bid', block.player, v)}>Bid {dollars(v)}</HQAct>)}
        <input aria-label="Your bid in dollars" inputMode="numeric" placeholder={dollars(leastBid(a))}
          value={typed} onChange={e => setTyped(e.target.value)} />
        <HQAct className="btn" disabled={busy || !typedOk} label="Bid the amount typed"
          onAction={() => go('draft.bid', block.player, typedCents)}>Bid</HQAct>
        {most < leastBid(a) && <span className="mute">You cannot afford the next bid.</span>}
      </div>}
    </div> : myNomination ? <div className="alot">
      {staged ? <>
        <div className="anm ell">{playerName(staged)}</div>
        <div className="abids">
          <input aria-label="Opening bid in dollars" inputMode="numeric"
            placeholder={dollars(a.minimumSalary)}
            value={typed} onChange={e => setTyped(e.target.value)} />
          <HQAct className="btn" disabled={busy}
            label={`Nominate ${playerName(staged)}`}
            onAction={() => go('draft.nominate', staged,
              typed && typedOk ? typedCents : a.minimumSalary)}>Nominate</HQAct>
        </div></> : <div className="mute">Stage a player from the board or your queue to nominate him.</div>}
    </div> : null}
    {said && <div className={`said${said.bad ? ' bad' : ''}`} role="status">{said.text}</div>}
    {last.length > 0 && <ol className="asold" aria-label="Recent sales">
      {last.map(s => <li key={`${s.player}:${s.soldAt}`}>SOLD: {playerName(s.player)} to {name(s.franchise)}
        {' '}for {dollars(s.salary)}</li>)}</ol>}
  </section>;
}
