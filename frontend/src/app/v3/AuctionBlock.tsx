import { useState } from 'react';
import { dollars, leastBid, type Auction } from '../draftroom/auction';
import { HQAct } from '../shell/HQAct';
import { useNow } from '../draftroom/useDraftReading';

// The live auction in the draft room (docs/specs/auction-draft.md): whose turn to nominate, the player on
// the block with the high bid and a clock that restarts on every bid, the bid pad, and every team's
// money. It replaces the pick bar for an auction; the board, queue and scouting card stay as they are.

export type AuctionStep = 'draft.nominate' | 'draft.bid';
export type AuctionSend = (step: AuctionStep, player: string, amount: number) => Promise<string>;

type Props = {
  auction: Auction; mine: string; owner: boolean; name: (franchise: string) => string;
  playerName: (id: string) => string; staged?: string; send: AuctionSend;
};

/** The raises on the bid pad, in cents: each adds to the amount being built. */
export const BID_STEPS = [1000000, 5000000, 10000000, 50000000, 100000000];

function secondsLeft(deadline: string | null, now: number): number {
  return deadline ? Math.max(0, Math.ceil((Date.parse(deadline) - now) / 1000)) : 0;
}

/** Quick bids: the least allowed, then +$100,000 and +$500,000 over it, each only if the team can pay. */
export function quickBids(a: Auction, most: number): number[] {
  const least = leastBid(a);
  return [least, least + 10000000, least + 50000000].filter(v => v <= most);
}

/** Cents from what the owner typed ("$3,050,000", "3050000"); NaN when it is not an amount. */
export function typedCents(typed: string): number {
  const clean = typed.replace(/[$,\s]/g, '');
  return clean === '' || !/^\d+(\.\d{0,2})?$/.test(clean) ? NaN : Math.round(Number(clean) * 100);
}

/** What is wrong with an amount, in plain words, or '' when it can be sent. */
export function bidProblem(cents: number, least: number, most: number): string {
  if (!Number.isFinite(cents)) return 'Type an amount in dollars.';
  if (cents < least) return `The least you can bid is ${dollars(least)}.`;
  if (cents > most) return `The most you can bid is ${dollars(most)}.`;
  return '';
}

type PadProps = {
  least: number; most: number; base: number; verb: string; busy: boolean; inputLabel: string;
  quick: number[]; fire: (cents: number) => void;
};

// The bid pad: one-tap buttons for common bids, raise steps that build an amount, a typed amount, Max,
// and one send button. Enter in the amount box sends it (a form, so no key handler).
function BidPad({ least, most, base, verb, busy, inputLabel, quick, fire }: PadProps) {
  const [typed, setTyped] = useState('');
  const cents = typedCents(typed);
  const problem = typed ? bidProblem(cents, least, most) : '';
  const build = (step: number) => {
    const from = Number.isFinite(cents) ? cents : base;
    setTyped(String(Math.round(Math.min(from + step, Math.max(most, least)) / 100)));
  };
  const send = () => { if (!busy && !problem && Number.isFinite(cents)) { fire(cents); setTyped(''); } };
  if (most < least) return <div className="abids"><span className="mute">You cannot afford the next bid
    ({dollars(least)}; the most you can bid is {dollars(most)}).</span></div>;
  return <div className="apad">
    <div className="abids">
      {quick.map((v, i) => <HQAct key={v} className={`btn${i === 0 ? ' go' : ''}`} disabled={busy}
        label={`${verb} ${dollars(v)}`} onAction={() => fire(v)}>{verb} {dollars(v)}</HQAct>)}
    </div>
    <div className="abids">
      {BID_STEPS.map(s => <HQAct key={s} className="btn sm" disabled={busy}
        label={`Add ${dollars(s)} to your amount`} onAction={() => build(s)}>+{dollars(s)}</HQAct>)}
      <HQAct className="btn sm" disabled={busy}
        label={`Set your amount to the most you can bid, ${dollars(most)}`}
        onAction={() => setTyped(String(Math.round(most / 100)))}>Max</HQAct>
    </div>
    <form className="abids" onSubmit={e => { e.preventDefault(); send(); }}>
      <input aria-label={inputLabel} inputMode="numeric" placeholder={dollars(least)} value={typed}
        aria-invalid={!!problem} onChange={e => setTyped(e.target.value)} />
      <HQAct className="btn solid" disabled={busy || !typed || !!problem} submit
        label={`${verb} the amount typed`}>
        {verb}{Number.isFinite(cents) && !problem ? ` ${dollars(cents)}` : ''}</HQAct>
      {typed && <HQAct className="btn sm" disabled={busy} label="Clear your amount"
        onAction={() => setTyped('')}>Clear</HQAct>}
      {problem && <span className="said bad">{problem}</span>}
    </form>
  </div>;
}

/** The auction's sales for the draft board column, newest first: every team's, or only this team's. */
export function auctionSaleRows(a: Auction, mine: string | null, name: (f: string) => string,
  playerName: (id: string) => string) {
  return a.sales.map((s, i) => ({ ...s, no: i + 1 }))
    .filter(s => mine === null || s.franchise === mine).reverse()
    .map(s => <div key={`${s.player}:${s.soldAt}`} className="row"
      style={{ gridTemplateColumns: '30px minmax(0,0.8fr) minmax(0,1.4fr) auto' }}>
      <span className="m">{s.no}</span><span className="ell">{name(s.franchise)}</span>
      <span className="ell">{playerName(s.player)}</span>
      <span className="m">{dollars(s.salary)}</span></div>);
}

/** The words over the sales column: how far the auction has got. */
export function auctionStatus(a: Auction): string {
  if (a.phase === 'done') return `The auction is done: ${a.sales.length} players sold.`;
  return a.sales.length ? `Auction · ${a.sales.length} sold` : 'Auction · no player sold yet.';
}

export function AuctionBlock({ auction: a, mine, owner, name, playerName, staged, send }: Props) {
  const now = useNow(a.phase === 'bidding' || a.phase === 'nominating');
  const me = a.teams.find(t => t.franchise === mine);
  const most = owner && me ? me.maxBid : 0;
  const [busy, setBusy] = useState(false);
  const [said, setSaid] = useState<{ bad: boolean; text: string }>();
  const go = async (step: AuctionStep, player: string, amount: number) => {
    if (busy) return;
    setBusy(true); setSaid(undefined);
    try { setSaid({ bad: false, text: await send(step, player, amount) }); }
    catch (cause) { setSaid({ bad: true, text: cause instanceof Error ? cause.message : String(cause) }); }
    finally { setBusy(false); }
  };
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
      {owner && holding && a.phase === 'bidding' && <span className="mute">You hold the high bid.</span>}
      {owner && !holding && a.phase === 'bidding' && <BidPad least={leastBid(a)} most={most} base={block.high}
        verb="Bid" busy={busy} inputLabel="Your bid in dollars" quick={quickBids(a, most)}
        fire={v => void go('draft.bid', block.player, v)} />}
    </div> : myNomination ? <div className="alot">
      {staged ? <>
        <div className="anm ell">{playerName(staged)}</div>
        <BidPad least={a.minimumSalary} most={most} base={a.minimumSalary} verb="Nominate at" busy={busy}
          inputLabel="Opening bid in dollars" quick={[a.minimumSalary].filter(v => v <= most)}
          fire={v => void go('draft.nominate', staged, v)} />
      </> : <div className="mute">Stage a player from the board or your queue to nominate him.</div>}
    </div> : null}
    {said && <div className={`said${said.bad ? ' bad' : ''}`} role="status">{said.text}</div>}
    {last.length > 0 && <ol className="asold" aria-label="Recent sales">
      {last.map(s => <li key={`${s.player}:${s.soldAt}`}>SOLD: {playerName(s.player)} to {name(s.franchise)}
        {' '}for {dollars(s.salary)}</li>)}</ol>}
  </section>;
}
