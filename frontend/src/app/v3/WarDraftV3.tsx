// Desktop v3 War Room, Draft room, after TheWarRoom-mock-v3-FINAL.html (screens.js war.draft): the clock
// and picks made, the board of players still available, my picks and my auto-pick queue. Reads are the
// War Room's own (draft.read, draft.queue.read); making a pick stays in the league draft room, opened below.
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState, type DragEvent,
  type ReactNode } from 'react';
import { hostedWorkflow } from '../commissioner/api';
import { hostedDraftPort } from '../draftroom/hostedPort';
import { FailureAlert } from '../data/FailureAlert';
import { poll } from '../data/query';
import { errorCodeFor } from '../data/errorCodes';
import { HQAct } from '../shell/HQAct';
import { useWarRoomRead, type WarRoomContext } from '../shell/warroomReads';
import { readWarRoomDraft, saveWarRoomDraftQueue, sendWarRoomAuction, setWarRoomAutodraft }
  from '../shell/warroomDraftReads';
import { AuctionBlock, auctionSaleRows, auctionStatus, type AuctionSend } from './AuctionBlock';
import { dollars } from '../draftroom/auction';
import { draftMoving, liveAuction, oldestOwedPick, type Draft, type Player } from '../draftroom/draft';
import { HoldToFire } from '../commissioner/HoldToFire';
import { newKey } from '../commissioner/forms';
import { parseReceipt, refusalText } from '../commissioner/proxy';
import { useRereadOnDraftChange } from './draftChangeReread';
import { DraftScoutCard } from './DraftScoutCard';
import { draftLiveEvents } from './draftLive';
import { usePickReveal } from './pickReveal';
import { DraftBoardTable, orderForPosition, sortBoard, type BoardOrder } from './DraftBoardTable';
import { homeCardReading } from './model';

const DraftRoom = lazy(() => import('../draftroom/DraftRoom'));
const St = ({ children }: { children: ReactNode }) =>
  <div className="st"><div className="eng">{children}</div></div>;
// The server sends year 1 for a date it does not have yet.
const when = (at?: string) => at && Date.parse(at) > 0
  ? new Date(at).toLocaleString('en-US', { month: 'short', day: 'numeric',
  hour: 'numeric', minute: '2-digit', timeZone: 'America/Chicago' }) + ' CT' : '';
function Panel({ title, badge, children, foot, style, tag }: { title: string; badge: ReactNode;
  children: ReactNode; foot?: ReactNode; style?: React.CSSProperties; tag?: ReactNode }) {
  return <section className="pc panel sz-L" style={style}>
    <div className="ph">{badge}<b className="pt">{title}</b><span className="sp" />{tag}</div>
    <div className="pb">{children}</div>
    {foot && <div className="pf"><span className="ell">{foot}</span></div>}</section>;
}

/** Picks made, newest first, with the drafted player. */
export function madePicks(draft: Draft) {
  const owner = (id: string) => draft.owners.find(o => o.id === id)?.name ?? id;
  return draft.picks.filter(p => p.player || p.skipped || p.forfeited)
    .sort((a, b) => b.round - a.round || b.slot - a.slot)
    .map(p => ({ key: `${p.round}:${p.original}`, no: `${p.round}.${String(p.slot).padStart(2, '0')}`,
      team: owner(p.owner), player: p.skipped ? 'skipped' : p.forfeited ? 'forfeited'
        : draft.players[p.player]?.name ?? p.player, position: draft.players[p.player]?.position }));
}

/** Who took a queued player, as "1.03 · Franchise 32"; undefined while he is still on the board. */
export function takenBy(draft: Draft, id: string): string | undefined {
  const p = draft.picks.find(x => x.player === id);
  return p && `${p.round}.${String(p.slot).padStart(2, '0')} · ${
    draft.owners.find(o => o.id === p.owner)?.name ?? p.owner}`;
}

/** The next picks still to be made, in draft order, for the top strip; `until` counts the picks before
 * this franchise's next one (0 = on the clock now, -1 = none in view). */
export function upcomingPicks(draft: Draft, mine: string, n = 8) {
  const done = new Set(draft.picks.filter(p => p.player || p.skipped || p.forfeited)
    .map(p => `${p.round}:${p.original}`));
  const next = draft.order.flatMap(r => r.picks).filter(p => !done.has(`${p.round}:${p.original}`))
    .slice(0, n).map(p => ({ key: `${p.round}:${p.original}`, no: pickNo(p.round, p.slot),
      team: draft.owners.find(o => o.id === p.owner)?.name ?? p.owner, mine: p.owner === mine }));
  return { next, until: next.findIndex(p => p.mine) };
}

/** The strip across the top of the room: who is on the clock, the next picks, and loud when it is yours. */
export function DraftStrip({ draft, mine, myTurn }: { draft: Draft; mine: string; myTurn: boolean }) {
  const clock = draft.onClock;
  if (!clock || draft.closed) return null;
  const soon = upcomingPicks(draft, mine);
  const who = draft.owners.find(o => o.id === clock.owner)?.name ?? clock.owner;
  return <div className={`dstrip${myTurn ? ' mine' : ''}`} role="status">
    <div className="now"><span className="lab">{myTurn ? 'YOUR PICK' : 'ON THE CLOCK'}</span>
      <span className="no">{pickNo(clock.round, clock.slot)}</span>
      <span className="who ell">{myTurn ? "YOU'RE ON THE CLOCK" : who}</span>
      {draft.autodraft?.includes(clock.owner) ? <span className="autot" title="Autodraft is on for this team">
        AUTO</span> : null}</div>
    <div className="next">{soon.next.map((p, i) => <span key={p.key}
      className={`ds${i === 0 ? ' cur' : ''}${p.mine ? ' me' : ''}`} title={p.team}>
      {p.no}{p.mine ? ' YOU' : ''}</span>)}
      {!myTurn && soon.until > 0 ? <span className={`until${soon.until <= 2 ? ' soon' : ''}`}>
        {soon.until === 1 ? "YOU'RE UP NEXT" : `${soon.until} picks until you`}</span> : null}</div>
    <div className="clk">{clock.paused ? 'paused' : when(clock.deadline)}
      <small>{myTurn ? 'hold a player to draft' : 'pick due'}</small></div>
  </div>;
}

const ORDER = ['QB', 'RB', 'WR', 'TE', 'K', 'PK', 'OL', 'DT', 'DE', 'DL', 'LB', 'CB', 'S', 'DB'];
const same = (a: string, b: string) => a === b || (a === 'K' && b === 'PK') || (a === 'PK' && b === 'K');

/** The position chips: every position the league's lineup uses (its lineup.positions setting), else every
 * position in the draft pool, in football order. */
export function boardPositions(league: { code: string; max?: number }[] | undefined,
  pool: Player[]): string[] {
  const used = league?.length ? league.filter(p => p.max !== 0).map(p => p.code)
    : [...new Set(pool.map(p => p.position))];
  const rank = (c: string) => { const i = ORDER.indexOf(c); return i < 0 ? ORDER.length : i; };
  return ['All', ...[...new Set(used)].sort((a, b) => rank(a) - rank(b) || a.localeCompare(b))];
}

/** The player the hold-to-draft bar would draft: the one staged from the board while still available,
 * else the first queued player still available. */
export function stagedPick(draft: Draft, queue: string[] | undefined, staged?: string):
  { id: string; from: 'board' | 'queue' } | undefined {
  const open = new Set(draft.available.map(p => p.id));
  if (staged && open.has(staged)) return { id: staged, from: 'board' };
  const top = queue?.find(id => open.has(id));
  return top ? { id: top, from: 'queue' } : undefined;
}
const pickNo = (round: number, slot: number) => `${round}.${String(slot).padStart(2, '0')}`;
export type BoardSort = 'season' | 'dynasty' | 'name';

/** The available players for one position chip whose name or team holds the search, in the order
 * chosen: the computer's own Season or Dynasty ranking (unranked last, by name), or by name. With no
 * ranking from the server every order falls back to name. Each row carries its rank in that ranking. */
export function boardRows(draft: Draft, pos: string, sort: BoardSort, search = ''):
  (Player & { rank?: number })[] {
  const q = search.trim().toLowerCase();
  const rows = draft.available.filter(p => (pos === 'All' || same(pos, p.position))
    && (!q || p.name.toLowerCase().includes(q) || p.team.toLowerCase() === q));
  const order = sort === 'name' ? undefined : draft.ranks?.[sort];
  const at = new Map(order?.map((id, i) => [id, i + 1]));
  return rows.map(p => ({ ...p, rank: at.get(p.id) }))
    .sort((a, b) => (a.rank ?? Infinity) - (b.rank ?? Infinity) || a.name.localeCompare(b.name));
}

/** One player by id: the drafted players map only holds picked players, so the available pool is checked
 * too (the queue holds available players). */
export function playerOf(draft: Draft | undefined, id: string): Player | undefined {
  return draft?.players[id] ?? draft?.available.find(p => p.id === id);
}

/** The queue after dropping a player at a place: moved if already queued, inserted otherwise. */
export function queueDrop(queue: string[], id: string, at: number): string[] {
  const from = queue.indexOf(id);
  const next = queue.filter(x => x !== id);
  const to = Math.max(0, Math.min(from >= 0 && from < at ? at - 1 : at, next.length));
  next.splice(to, 0, id);
  return next;
}

/** Every pick this franchise holds, in draft order, with the player once it is made. */
export function myPicks(draft: Draft, mine: string) {
  const made = new Map(draft.picks.map(p => [`${p.round}:${p.original}`, p]));
  const owner = (id: string) => draft.owners.find(o => o.id === id)?.name ?? id;
  return draft.order.flatMap(r => r.picks).filter(p => p.owner === mine).map(p => {
    const done = made.get(`${p.round}:${p.original}`);
    const player = done?.player ? draft.players[done.player] : undefined;
    return { key: `${p.round}:${p.original}`, no: `${p.round}.${String(p.slot).padStart(2, '0')}`,
      from: p.original === mine ? 'own' : `from ${owner(p.original)}`,
      player: done?.skipped ? 'skipped' : done?.forfeited ? 'forfeited'
        : player ? `${player.name} · ${player.position}` : done?.player ?? '' };
  });
}

const WIDTHS = 'twr.draft.widths';
const DRAG = 'application/x-twr-player';
const startWidths = (): number[] => {
  try { const w = JSON.parse(localStorage.getItem(WIDTHS) ?? ''); if (Array.isArray(w) && w.length === 3
    && w.every(n => typeof n === 'number' && n > 0)) return w; } catch { /* default */ }
  return [1, 1.4, 0.9];
};

/** A drag handle between two panels: dragging moves width from one to the other. */
function Splitter({ onDrag, label }: { onDrag(dx: number): void; label: string }) {
  const last = useRef(0);
  return <div role="separator" aria-orientation="vertical" aria-label={label}
    style={{ cursor: 'col-resize', width: 6, alignSelf: 'stretch', touchAction: 'none' }}
    onPointerDown={e => { last.current = e.clientX; e.currentTarget.setPointerCapture(e.pointerId); }}
    onPointerMove={e => { if (!e.currentTarget.hasPointerCapture(e.pointerId)) return;
      onDrag(e.clientX - last.current); last.current = e.clientX; }} />;
}

/** How often a moving draft room looks again without the live stream. */
export const AUCTION_LOOK_MS = 5000;

export function WarDraftV3({ context, badge }: { context: WarRoomContext; badge: ReactNode }) {
  const native = context.native;
  const draftPort = useMemo(() => hostedDraftPort(native?.port ?? hostedWorkflow), [native?.port]);
  const live = useMemo(() => draftLiveEvents(native?.league), [native?.league]);
  const reading = useWarRoomRead(JSON.stringify([native?.league, context.mine]), () =>
    readWarRoomDraft(context), live);
  const draft = reading.reading?.draft;
  // While the draft moves (bids, nominations, a running pick clock) the room also looks again every few
  // seconds, so every bid and computer pick shows even when the live stream does not reach this person.
  const auction = draft ? liveAuction(draft) : undefined;
  const moving = draft ? draftMoving(draft) : false;
  useEffect(() => (moving ? poll(() => live.reread(), AUCTION_LOOK_MS) : undefined), [moving, live]);
  useRereadOnDraftChange(live);
  const owner = native?.owner !== false;
  const queueKey = JSON.stringify([native?.league, context.mine]);
  const [held, setHeld] = useState<{ key: string; players: string[] }>();
  const [saving, setSaving] = useState(false);
  const [problem, setProblem] = useState('');
  const [problemCode, setProblemCode] = useState<string>();
  const [room, setRoom] = useState(false);
  useEffect(() => {
    setHeld(undefined); confirmed.current = undefined; setProblem(''); setProblemCode(undefined);
  }, [queueKey]);
  const queue = held?.key === queueKey ? held.players : reading.reading?.queue;
  // The queue changes on screen at once; saves run one after another behind it. A refused save puts
  // the queue back to what the server last confirmed.
  const confirmed = useRef<string[]>();
  const chain = useRef(Promise.resolve());
  const save = (players: string[]) => {
    if (!native || !queue) return;
    confirmed.current ??= queue;
    setHeld({ key: queueKey, players }); setProblem(''); setProblemCode(undefined); setSaving(true);
    chain.current = chain.current.then(async () => {
      try { confirmed.current = await saveWarRoomDraftQueue(native, players); }
      catch (cause) {
        setHeld({ key: queueKey, players: confirmed.current ?? [] });
        setProblem('The queue was not saved. Try again.');
        setProblemCode(errorCodeFor(cause));
      }
    }).finally(() => setSaving(false));
  };
  const move = (i: number, d: number) => {
    if (!queue) return;
    const next = [...queue]; const [p] = next.splice(i, 1); next.splice(i + d, 0, p); void save(next);
  };
  const name = (id: string) => draft?.owners.find(o => o.id === id)?.name ?? id;
  const made = useMemo(() => draft ? madePicks(draft) : undefined, [draft]);
  const reveal = usePickReveal(made);
  const freshPick = reveal.fresh ? reveal.shown.find(p => p.key === reveal.fresh) : undefined;
  const clock = draft?.onClock;
  const [view, setView] = useState<'all' | 'mine'>('all');
  const [pos, setPos] = useState('All');
  const [order, setOrder] = useState<BoardOrder>({ key: 'dynasty', asc: false });
  const [search, setSearch] = useState('');
  const [collapsed, setCollapsed] = useState(false);
  const [widths, setWidths] = useState(startWidths);
  const lay = useRef<HTMLDivElement>(null);
  useEffect(() => { localStorage.setItem(WIDTHS, JSON.stringify(widths)); }, [widths]);
  const drag = (left: number) => (dx: number) => setWidths(w => {
    const total = w.reduce((a, b) => a + b, 0);
    const delta = dx / Math.max(lay.current?.clientWidth ?? 1200, 1) * total;
    const next = [...w]; const min = total * 0.12;
    next[left] = Math.max(min, w[left] + delta); next[left + 1] = Math.max(min, w[left + 1] - delta);
    return next[left] + next[left + 1] === w[left] + w[left + 1] ? next : w;
  });
  const positions = useMemo(() => boardPositions(native?.reading?.settings.positions, draft?.available ?? []),
    [native?.reading?.settings.positions, draft?.available]);
  const rows = draft ? sortBoard(boardRows(draft, pos, 'name', search), draft, order) : [];
  const picksMine = draft ? myPicks(draft, context.mine) : [];
  const actor = native?.sessionFranchise ?? context.mine;
  const [staged, setStaged] = useState<string>();
  const [cardId, setCardId] = useState<string>();
  const [picking, setPicking] = useState(false);
  const [pickSaid, setPickSaid] = useState<{ bad: boolean; text: string }>();
  const request = useRef({ sig: '', key: '' });
  const owed = draft && owner ? oldestOwedPick(draft, actor) : undefined;
  const myTurn = !!(clock && !clock.paused && clock.owner === actor && !draft?.closed);
  const slotNow = owed ? pickNo(owed.round, owed.slot)
    : myTurn && clock ? pickNo(clock.round, clock.slot) : '';
  const stage = draft && owner ? stagedPick(draft, queue, staged) : undefined;
  const stagedP = stage && playerOf(draft, stage.id);
  const draftNow = async (player: string) => {
    if (!draft || !slotNow || picking) return;
    const sig = `${draft.league}/${draft.season}/${actor}/${player}/${draft.revision}`;
    if (request.current.sig !== sig) request.current = { sig, key: newKey() };
    setPicking(true); setPickSaid(undefined);
    try {
      const receipt = parseReceipt(await draftPort.pick({ league: draft.league, season: draft.season,
        franchise: actor, player, expected: draft.revision, request: request.current.key,
        ...(draft.startup ? { startup: true } : {}) }));
      setPickSaid({ bad: false, text: receipt.message }); setStaged(undefined);
    } catch (cause) { setPickSaid({ bad: true, text: refusalText(cause) }); }
    finally { setPicking(false); live.reread(); }
  };
  const ranksAt = useMemo(() => ({
    season: new Map(draft?.ranks?.season.map((id, i) => [id, i + 1])),
    dynasty: new Map(draft?.ranks?.dynasty.map((id, i) => [id, i + 1])) }), [draft?.ranks]);
  const rankOf = (id: string) => draft?.ranks
    ? `Season ${ranksAt.season.get(id) ?? '–'} · Dynasty ${ranksAt.dynasty.get(id) ?? '–'}` : '';
  const dropAt = (e: DragEvent, at: number) => {
    e.preventDefault(); e.stopPropagation();
    const id = e.dataTransfer.getData(DRAG);
    if (id && queue && owner) void save(queueDrop(queue, id, at));
  };
  const col = (i: number) => `minmax(0,${widths[i]}fr)`;
  const bar = stagedP ? <div className={`stagebar${slotNow ? '' : ' wait'}`}>
    <div className="mini"><img src={`/v1/headshot/350/${stagedP.id}`} alt=""
      onError={e => { e.currentTarget.style.visibility = 'hidden'; }} /></div>
    <div style={{ minWidth: 0 }}><div className="nm ell">{stagedP.name}</div>
      <div className="sub ell">{stagedP.position} · {stagedP.team}
        {rankOf(stagedP.id) ? ` · ${rankOf(stagedP.id)}`
        : ''} · staged from {stage?.from === 'board' ? 'the board' : 'the top of your queue'}</div></div>
    <HQAct className="btn" onAction={() => setCardId(stagedP.id)}>Scouting card</HQAct>
    {slotNow ? <HoldToFire ms={800} disabled={picking}
      label={`Hold to draft at ${slotNow}`} body="" onConfirm={() => void draftNow(stagedP.id)} />
      : <span className="mute m" style={{ font: '11px var(--mono)', color: 'var(--ink3)' }}>
        {picksMine.find(p => !p.player) ? `Your next pick: ${picksMine.find(p => !p.player)?.no}`
          : 'Not your pick'}</span>}
    {pickSaid && <div className={`said${pickSaid.bad ? ' bad' : ''}`} role="status">{pickSaid.text}</div>}
  </div> : null;
  useEffect(() => {
    if (!myTurn || !slotNow) return undefined;
    const was = document.title;
    document.title = `● YOUR PICK ${slotNow} · Draft room`;
    return () => { document.title = was; };
  }, [myTurn, slotNow]);
  // The switch shows what the owner chose at once; the server's reading takes over once it agrees.
  const autoServer = !!draft?.autodraft?.includes(actor);
  const [autoWant, setAutoWant] = useState<boolean>();
  useEffect(() => { if (autoWant === autoServer) setAutoWant(undefined); }, [autoWant, autoServer]);
  const autoOn = autoWant ?? autoServer;
  const [autoBusy, setAutoBusy] = useState(false);
  const switchAuto = async () => {
    if (!native || !draft || autoBusy) return;
    const next = !autoOn;
    setAutoWant(next); setAutoBusy(true); setProblem(''); setProblemCode(undefined);
    try { await setWarRoomAutodraft(native, draft, actor, next); }
    catch (cause) {
      setAutoWant(undefined);
      setProblem(`Autodraft was not switched ${next ? 'on' : 'off'}. Try again.`);
      setProblemCode(errorCodeFor(cause));
    } finally { setAutoBusy(false); live.reread(); }
  };
  const strip = draft && clock ? <DraftStrip draft={draft} mine={actor} myTurn={myTurn} /> : null;
  const cardP = cardId ? playerOf(draft, cardId) : undefined;
  const closeCard = useCallback(() => setCardId(undefined), []);
  const card = native && cardP ? <DraftScoutCard player={cardP} reading={native.reading ?? homeCardReading()}
    league={native.league} mine={context.mine} port={native.port} rank={rankOf(cardP.id)}
    slot={owner ? slotNow : ''} picking={picking} close={closeCard} stage={setStaged}
    draft={id => { setCardId(undefined); void draftNow(id); }} /> : null;
  const auctionSend: AuctionSend = async (step, player, amount) => {
    if (!native || !draft) throw new Error('The draft is not loaded yet.');
    try { await sendWarRoomAuction(native, draft, step, actor, player, amount); }
    catch (cause) { throw new Error(refusalText(cause)); }
    finally { live.reread(); }
    if (step === 'draft.bid') return `Bid ${dollars(amount)} sent.`;
    setStaged(undefined);
    return 'Nominated.';
  };
  const lane = auction ? <AuctionBlock auction={auction} mine={actor} owner={owner} name={name}
    playerName={id => playerOf(draft, id)?.name ?? id} staged={stage?.id} send={auctionSend} /> : bar;
  return <div className="wbody scr scr-war" style={{ display: 'flex', flexDirection: 'column' }}>{strip}{lane}
    <div className="lay" ref={lay} style={{ flex: 1, minHeight: 0,
    gridTemplateColumns: `${collapsed ? '44px' : col(0)} 6px ${col(1)} 6px ${col(2)}`, columnGap: 0,
    gridTemplateRows: room ? 'minmax(0,1fr) minmax(0,1.2fr)' : 'minmax(0,1fr)' }}>
    {collapsed ? <section className="pc panel sz-L"><div className="ph">
      <HQAct className="btn sm" onAction={() => setCollapsed(false)} title="Show the draft clock and board">
        ▸</HQAct></div>
      <div className="pb"><St>{clock ? `${clock.round}.${clock.slot}` : ''}</St></div></section>
    : <Panel title="Draft clock and board" badge={badge}
      foot={auction ? view === 'mine' ? 'your buys, newest first' : 'newest sale first'
        : view === 'mine' ? 'your picks in draft order' : draft?.words || 'newest pick first'}
      tag={<HQAct className="btn sm" onAction={() => setCollapsed(true)}
        title="Collapse the draft clock and board">◂</HQAct>}>
      <div className="fbar">{([['all', auction ? 'All sales' : 'All picks'],
        ['mine', auction ? 'My buys' : 'My picks']] as const).map(([v, t]) =>
        <HQAct key={v} className="chip" active={view === v} onAction={() => setView(v)}>{t}</HQAct>)}</div>
      {!draft ? <St>{reading.error ? `The draft could not be read. ${reading.error}`
        : 'Reading the draft…'}</St>
        : auction ? <><St>{auctionStatus(auction)}</St>
          {(() => {
            const rows = auctionSaleRows(auction, view === 'mine' ? actor : null, name,
              id => playerOf(draft, id)?.name ?? id);
            return rows.length ? rows : view === 'mine' ? <St>You have bought no player yet.</St> : null;
          })()}</>
        : <>{draft.auction && !auction ? <St>{`Auction done: ${draft.auction.sales.length} players sold. ${
          draft.exhausted ? 'The snake rounds are done.' : 'Snake rounds begin.'}`}</St> : null}
          {clock ? <div className="row" style={{ gridTemplateColumns: 'auto minmax(0,1fr) auto' }}>
          <span className="tag o">ON THE CLOCK</span>
          <span className="ell">{pickNo(clock.round, clock.slot)} {name(
            clock.owner)}</span>
          <span className="m">{clock.paused ? 'paused' : when(clock.deadline)}</span></div>
          : <St>{draft.started ? draft.exhausted ? 'The draft is complete.' : 'No pick is on the clock.'
            : `The draft has not started.${when(draft.start)
              ? ` It opens ${when(draft.start)}.` : ''}`}</St>}
          {view === 'all' && freshPick ? <div className="dann" key={freshPick.key} aria-live="polite">
            <span className="p">{freshPick.no}</span> · {freshPick.team}{freshPick.position ? <> took{' '}
              <b>{freshPick.player}</b> {freshPick.position}</> : ` · ${freshPick.player}`}</div> : null}
          {view === 'all' ? reveal.shown.map(p => <div key={p.key}
            className={p.key === reveal.fresh ? 'row dnew' : 'row'}
            style={{ gridTemplateColumns: '38px minmax(0,1fr) minmax(0,1fr)' }}>
            <span className="m">{p.no}</span><span className="ell">{p.team}</span>
            <span className="ell">{p.player}{p.position ? ` · ${p.position}` : ''}</span></div>)
          : !picksMine.length ? <St>This franchise holds no picks in this draft.</St>
          : picksMine.map(p => <div key={p.key} className="row"
            style={{ gridTemplateColumns: '44px minmax(0,1fr) minmax(0,1fr)' }}>
            <span className="m">{p.no}</span><span className="ell">{p.player || p.from}</span>
            <span className="ell">{p.player ? p.from : ''}</span></div>)}</>}
    </Panel>}
    <Splitter onDrag={drag(0)} label="Resize the draft clock and the player board" />
    <Panel title="Player board" badge={badge}
      foot={draft ? `${rows.length} shown · ${draft.available.length} available · ${auction
        ? `${auction.sales.length} sold` : `${made?.length ?? 0} taken`}${
        !draft.values ? ' · engine values are not ready on this server' : ''}`
        : ''}
      tag={<span style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 0, flexWrap: 'wrap',
        flex: 1, justifyContent: 'flex-end' }}>
        {positions.map(c => <HQAct key={c} className="chip" active={pos === c}
          onAction={() => { setPos(c); setOrder(o => orderForPosition(o, c)); }}>{c}</HQAct>)}
        <input className="srch" aria-label="Search players or team" placeholder="Search player or team"
          value={search} onChange={e => setSearch(e.target.value)} style={{ width: 170 }} />
        </span>}>
      {!draft ? <St>Reading the board…</St> : !rows.length ? <St>{search ? `No available player matches "${
        search}".` : 'No players are available.'}</St>
        : <DraftBoardTable rows={rows} draft={draft} pos={pos} order={order} setOrder={setOrder}
          queue={queue} owner={owner} staged={stage?.id} stage={setStaged} card={setCardId}
          queueOne={id => { if (queue) save([...queue, id]); }}
          drag={(e, id) => { e.dataTransfer.setData(DRAG, id); e.dataTransfer.effectAllowed = 'move'; }} />}
    </Panel>
    <Splitter onDrag={drag(1)} label="Resize the player board and your queue" />
    <Panel title="My queue" badge={badge}
      tag={owner && draft && !draft.closed ? <HQAct className={`chip autod${autoOn ? ' on' : ''}`}
        active={autoOn}
        disabled={autoBusy} onAction={() => void switchAuto()}
        title={auction ? autoOn
          ? 'Autodraft is on: the computer nominates from this queue and bids for you'
          : 'Turn autodraft on to have the computer nominate from this queue and bid for you'
          : autoOn ? 'Autodraft is on: your pick is made from this queue as soon as you are on the clock'
          : 'Turn autodraft on to have your pick made from this queue as soon as you are on the clock'}>
        {autoOn ? '● Autodraft on' : 'Autodraft off'}</HQAct> : undefined}
      foot={saving ? 'Saving your queue…' : auction ? autoOn
        ? 'autodraft on: the computer nominates from the top of this queue and bids for you'
        : 'when your nomination clock runs out, the top of this queue is nominated for you'
        : autoOn
          ? 'autodraft on: your pick is made from the top of this queue the moment you are on the clock'
        : 'when your clock runs out, the top of this queue is picked for you'}>
      {problem && <St><FailureAlert message={problem} code={problemCode}
        league={native?.league} screen="War Room · Draft room" route="war/draft-room"
        port={native?.port} /></St>}
      {!owner ? <St>The queue is visible only to this franchise's owner.</St>
        : !queue ? <St>{reading.reading?.queueError ?? 'Reading your queue…'}</St>
          : <div style={{ minHeight: '100%' }} onDragOver={e => { e.preventDefault(); }}
            onDrop={e => dropAt(e, queue.length)}>
            {!queue.length ? <St>Drag players here, or press + Queue on the board.</St>
            : queue.map((id, i) => { const p = playerOf(draft, id); const r = rankOf(id);
              const taken = draft && takenBy(draft, id);
              const gone = taken ? `Drafted ${taken}` : p ? undefined : `Player ${id} · remove with ✕`;
              return <div key={id} className={gone ? 'row gone' : 'row'} title={gone}
              draggable onDragStart={e => e.dataTransfer.setData(DRAG, id)}
              onDragOver={e => e.preventDefault()} onDrop={e => dropAt(e, i)}
              style={{ gridTemplateColumns: '18px 30px minmax(0,1fr) auto', cursor: 'grab' }}>
              <span className="m">{i + 1}</span>
              <span className="pos">{p?.position ?? '—'}</span>
              <span style={{ minWidth: 0 }}><span className="ell" style={{ display: 'block' }}>
                {p?.name ?? 'Not in this draft'}</span>
                <span className="m ell" style={{ display: 'block', fontSize: 10, color: 'var(--ink3)' }}>
                  {gone ?? [p?.team, r].filter(Boolean).join(' · ')}</span></span>
              <span className="acts">
                <HQAct className="btn sm" disabled={i === 0} onAction={() => move(i, -1)}>▲</HQAct>
                <HQAct className="btn sm" disabled={i === queue.length - 1}
                  onAction={() => move(i, 1)}>▼</HQAct>
                <HQAct className="btn sm"
                  onAction={() => void save(queue.filter(x => x !== id))}>✕</HQAct></span></div>; })}
          </div>}
      {native && <div className="tbar"><HQAct className="btn sm" onAction={() => setRoom(v => !v)}>
        {room ? 'Close the draft room' : 'Open the draft room to pick ▾'}</HQAct></div>}
    </Panel>
    {room && native && <section className="pc panel sz-L" style={{ gridColumn: '1/-1', overflow: 'auto' }}>
      <div className="ph">{badge}<b className="pt">League draft room</b><span className="sp" /></div>
      <div className="pb"><Suspense fallback={<St>Opening the draft room…</St>}>
        <DraftRoom league={native.league} franchise={context.mine}
          sessionFranchise={native.sessionFranchise ?? context.mine} port={draftPort}
          mayChangeRules={native.commissioner} />
      </Suspense></div></section>}
  </div>{card}</div>;
}
