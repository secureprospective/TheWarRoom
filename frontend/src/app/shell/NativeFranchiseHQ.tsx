import { pointsLabel, type PulseResults } from '../data/nativePulse';
import { FailureAlert } from '../data/FailureAlert';
import { RailLeaguePicker } from './leaguePicker';
import type { Node } from './nodes';
import { useNativeLineup, NativeLineupReview } from './hqNativeLineup';
import { HQAct } from './HQAct';
import type { PlayerCandidate } from './ThinPlayerSearch';
import { lazy, Suspense, useEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { readNativeHQ, readNativeCut, type NativeHQ } from '../commissioner/hqReading';
import type { HostedPort } from '../commissioner/hostedRoom';
import { contractDecisionRequest } from './hqContractDecisions';
import { useRead } from '../data/useRead';
import { hqEvents } from './hqReads';
import { HQShell, type HostedHQTab, type HQTab } from './HQShell';
import { HQHeader } from './HQHeader';
import { HQBoard } from './HQBoard';
import { HQContracts, HQReserves } from './HQPanels';
import type { ContractDecisionSubmit } from './hqContractDecisions';
import { HQMoveHistory } from './HQMoveHistory';
import { HQMoves, HQQueue } from './HQMoves';
import { HQRelease } from './HQRelease';
import { HQInspector } from './HQInspector';
import { absent, unavailable } from './hqModel';
import { HQNativeWhatIf } from './HQNativeWhatIf';
import { countdown } from '../clock/urgency';
import { connectClock } from '../clock/ticker';
import './hq.css';
import { HQLineupV3, HQTabs, TeamPick } from '../v3/HQLineupV3';
import { HQMovesV3 } from '../v3/HQMovesV3';
import { OWNER_ONLY_MOVES } from '../commissioner/hqReading';
import { HQContractsV3 } from '../v3/HQContractsV3';
import { PlayerCardDrawer } from '../v3/PlayerCardDrawer';
import { BDrawer } from '../v3/pulseDrawers';
import { ContractDecisionList } from './HQPanels';
import type { ReactNode } from 'react';

const MflMovesPanel = lazy(() => import('./MflMovesPanel'));

export default function NativeFranchiseHQ({ league, mine, name, port, leave, embedded,
  tab: activeTab, navigate, canManage = true, onPlayers, v3, openGame, mflMoves = false }: {
  league: string; mine: string; name: string; port?: HostedPort; leave: (node?: Node) => void;
  embedded?: boolean; canManage?: boolean; tab?: HostedHQTab; navigate?: (tab: HostedHQTab) => void;
  onPlayers?: (players: PlayerCandidate[]) => void;
  /** Draw in the desktop v3 frame: its tab strip, plate and board, with this league's badge. */
  v3?: { badge: ReactNode; kind: string; pickTeam?: (id: string) => void }; openGame?: () => void;
  /** Show My MFL moves: on the hosted franchise screens only, never in local desktop mode. */
  mflMoves?: boolean;
}) {
  const root = useRef<HTMLDivElement>(null);
  const [localTab, setLocalTab] = useState<HostedHQTab>('lineup-and-roster');
  const tab = activeTab ?? localTab;
  const setTab = navigate ?? setLocalTab;
  const [drawer, setDrawer] = useState<'ir' | 'taxi' | 'whatif' | 'decide' | 'player'>();
  const [release, setRelease] = useState<string>();
  const [selected, select] = useState<string>();
  const openCard = (id: string) => { select(id); setDrawer('player'); };
  const [revision, refresh] = useState(0);
  const provider = useMemo(() => ({ onChange: hqEvents.onChange }), [port]);
  const { reading, error, errorCode, pending } = useRead<NativeHQ>(
    JSON.stringify([league, mine, revision, canManage]),
    ({ publish }) => readNativeHQ(league, mine, port, publish, canManage, true),
    { subscribe: provider.onChange, deps: [port] });
  useEffect(() => {
    if (reading) onPlayers?.(reading.searchPlayers);
  }, [onPlayers, reading]);
  const editor = useNativeLineup(league, mine, reading?.lineup, port, canManage);
  const chosen = selected ?? reading?.lineup?.starters[0]?.id;
  const quote = useRead(JSON.stringify([league, mine, chosen]), () => chosen
    ? readNativeCut(league, mine, chosen, port) : Promise.resolve(undefined),
    { subscribe: provider.onChange, deps: [port] });
  useEffect(() => {
    if (!root.current || !reading?.lock) return;
    return connectClock(root.current, [{ id: 'native-lineup', label: 'Lineup', at: reading.lock, urgency:
      'U1', pinned: false, promoted: false }]);
  }, [reading?.lock]);
  useEffect(() => { const key = (e: KeyboardEvent) => { if (e.key === 'Escape') { setDrawer(undefined);
    setRelease(undefined); } };
    document.addEventListener('keydown', key); return () => document.removeEventListener('keydown', key);
      }, []);
  if (!reading) return <div className="hq-v10">{!embedded && <RailLeaguePicker />}
    {error ? <FailureAlert
      message={error}
      code={errorCode}
      className="empty"
      league={league}
      screen="Franchise HQ"
      route="hq/lineup"
      port={port}
    /> : <p className="empty" role="status">{absent(pending)}</p>}
  </div>;
  const { snapshot, lineup, runway, moves = [] } = reading;
  const settings = { ...reading.settings };
  const positions = new Map(lineup?.starters.concat(lineup.bench).map(p => [p.id, p.position ||
    snapshot.players.value.find(v => v.id === p.id)?.position || '—']));
  const roster = snapshot.rosters.value.find(r => r.franchiseId === mine)?.players ?? [];
  if (settings.reserveExcluded === false && settings.active !== undefined)
    settings.active -= roster.filter(p => p.rosterStatus !== 'ROSTER').length;
  const cut = quote.reading?.revision === reading.revision ? quote.reading : undefined;
  const reviewDecision = (selection: ContractDecisionSubmit) => {
    const hosted = editor.state.reading;
    const decisions = reading.contractDecisions;
    if (!canManage || !hosted || !decisions || !editor.room.canChange() ||
      hosted.roster.revision !== reading.revision || decisions.revision !== reading.revision) {
      void editor.room.refresh(reading.week ?? 1);
      refresh(n => n + 1);
      return;
    }
    const request = contractDecisionRequest(league, mine, decisions.revision, selection);
    const playerName = decisions.players.find(p => p.player === selection.player)?.name ?? selection.player;
    void editor.room.review(request, `Record ${selection.action.replace('_', ' ')} for ${playerName}`);
  };
  const mflPanel = <Suspense fallback={<p role="status">Opening My MFL moves…</p>}>
    <MflMovesPanel league={league} week={reading.week} port={port} /></Suspense>;
  const teamName = snapshot.franchises.value.find(f => f.id === mine)?.name ?? name;
  const others = <>
    <NativeLineupReview editor={editor} refresh={() => refresh(n => n + 1)} />
    {release && <HQRelease native id={release} mine={mine} snapshot={snapshot} activeLimit={settings.active}
      cut={cut?.player === release ? cut : undefined} beforeRoom={runway?.[0]?.room}
      starter={lineup?.starters.some(p => p.id === release)} close={() => setRelease(undefined)} />}
    {v3 && drawer === 'whatif' && <HQNativeWhatIf snapshot={snapshot} league={league} mine={mine}
      chosen={chosen} select={select} port={port} close={() => setDrawer(undefined)} />}
    {v3 && drawer === 'decide' && <BDrawer title="Contract decisions" close={() => setDrawer(undefined)}
      sub={`priced by league rules · season ${reading.contractDecisions?.season
        ?? snapshot.league.value.season}`}>
      <ContractDecisionList reading={reading.contractDecisions} canDecide={editor.canEdit}
        decide={selection => { setDrawer(undefined); reviewDecision(selection); }} /></BDrawer>}
    {v3 && drawer === 'player' && selected && <PlayerCardDrawer id={selected} reading={reading}
      league={league} mine={mine} port={port} cut={cut?.player === selected ? cut : undefined}
      close={() => setDrawer(undefined)} />}</>;
  if (v3) return <>
    <HQTabs tab={tab} navigate={setTab} badge={v3.badge} kind={v3.kind} moves={moves.length}
      mflMoves={mflMoves}
      pick={v3.pickTeam && <TeamPick mine={mine} pick={v3.pickTeam}
        teams={snapshot.franchises.value.map(f => ({ id: f.id, name: f.name ?? f.id }))} />} />
    {!mine ? <div className="wbody"><div className="st"><div className="eng">Choose a franchise above. As
      commissioner you can open and run any team in this league.</div></div></div>
    : tab === 'lineup-and-roster' ? <HQLineupV3 reading={reading} mine={mine} name={teamName} editor={editor}
      select={openCard} badge={v3.badge} league={league} port={port} now={Date.now()} openGame={openGame} />
      : tab === 'contracts-and-cap' ? <HQContractsV3 reading={reading} mine={mine} badge={v3.badge}
        select={openCard} chosen={selected} whatIf={() => setDrawer('whatif')}
        release={canManage ? () => { if (selected) setRelease(selected); } : undefined}
        decide={canManage && reading.contractDecisions ? () => setDrawer('decide') : undefined} />
      : mflMoves && tab === 'mfl-moves' ? <div className="wbody">{mflPanel}</div>
      : <HQMovesV3 snapshot={snapshot} moves={moves}
        available={reading.moves !== undefined && reading.moveReason !== OWNER_ONLY_MOVES}
        reason={reading.moveReason} badge={v3.badge} history={<HQMoveHistory
          key={JSON.stringify([league, mine, snapshot.league.value.season])}
          league={league} franchise={mine} season={snapshot.league.value.season} port={port} />} />}
    {others}</>;
  const view = <HQShell fullscreen={!embedded} embedded={embedded} root={root} tab={tab as HQTab}
    navigate={setTab}
    mflMoves={mflMoves ? { selected: tab === 'mfl-moves', open: () => setTab('mfl-moves') } : undefined}
    week={reading.week}
    leagueName={reading.leagueName}
    navigateNode={node => { if (node !== 'hq') leave(node); }} lock={reading.lock ? { at: reading.lock } :
      undefined}
    queue={<HQQueue moves={moves} available={reading.moves !== undefined} />}
    inspector={<HQInspector
      native
      league={league}
      port={port}
      snapshot={snapshot}
      mine={mine}
      id={chosen}
      cut={cut}
      valuesPreparing={reading.values?.preparing}
      leagueValue={reading.values?.players.find(p => p.player === chosen)}
      projection={reading.projections?.get(chosen ?? '')}
      annual={reading.contracts?.get(chosen ?? '')}
      position={lineup?.starters.concat(lineup.bench).find(p => p.id === chosen)?.position ||
        snapshot.players.value.find(v => v.id === chosen)?.position}
      bench={editor.canEdit && chosen && editor.edited?.starters.some(p => p.id === chosen) ?
        id => editor.assign(editor.edited!.starters.filter(p => p.id !== id).map(p => p.id)) : undefined}
      toIR={editor.canEdit && roster.some(p => p.id === chosen && p.rosterStatus === 'ROSTER') ?
        id => { void editor.reserve(id); } : undefined} />}>
    {!mine && <p role="status">No franchise is assigned to you. This view is read-only.</p>}
    <div>{reading.weekNote && <p role="status" className="empty">{reading.weekNote}</p>}
    <HQHeader name={snapshot.franchises.value.find(f => f.id === mine)?.name ?? name}
      active={roster.filter(p => p.rosterStatus === 'ROSTER').length} settings={settings}
      cap={runway?.[0] ?? { season: snapshot.league.value.season }} check={reading.check ?? unavailable}
      record={reading.record} standing={reading.standing} standingsNote={reading.standingsNote}
      lock={reading.lock ? { id: 'native-lineup', at:
        reading.lock, text: countdown(reading.lock, Date.now()) } : undefined} /></div>
    {tab === 'lineup-and-roster' ? <HQBoard showContracts snapshot={snapshot} mine={mine} key={editor.version}
      reading={editor.edited} matchup={<NativeHQMatchup results={reading.thisWeek} mine={mine} />}
      playerForm={reading.playerForm} formPending={reading.formPending} formError={reading.formError}
      formNote={reading.formNote}
      error={reading.errors.join(' · ')}
      settings={settings} values={reading.projections ?? new Map()} select={select} canEdit={editor.canEdit}
      changed={editor.changed} assign={editor.assign} />
      : tab === 'contracts-and-cap' ? <HQContracts native snapshot={snapshot} mine={mine} runway={runway}
        positions={positions} annual={reading.contracts} values={reading.values} decisions={reading.decisions}
        contractDecisions={reading.contractDecisions} decisionReady={editor.canEdit} decide={reviewDecision}
        cutCosts={cut?.deadNow === undefined ? undefined : new Map([[cut.player, cut.deadNow]])}
        select={id => { select(id); setRelease(id); }} />
        : mflMoves && tab === 'mfl-moves' ? mflPanel
        : <HQMoves native snapshot={snapshot} moves={moves} available={reading.moves !== undefined}
          reason={reading.moveReason} history={<HQMoveHistory
            key={JSON.stringify([league, mine, snapshot.league.value.season])}
            league={league} franchise={mine} season={snapshot.league.value.season} port={port} />} />}
    <div className="tray"><div className="pulls" style={{ visibility: tab === 'lineup-and-roster' ?
      'visible' : 'hidden' }}>
      {(['taxi', 'ir'] as const).map(kind => <HQAct key={kind} className="pull" expanded={drawer === kind}
        onAction={() => setDrawer(drawer === kind ? undefined : kind)}>
        {kind.toUpperCase()} <b>{roster.filter(p => p.rosterStatus === (kind === 'ir' ? 'IR' :
          'TAXI_SQUAD')).length} / {settings[kind] ?? unavailable}</b></HQAct>)}
      <HQAct className="pull" expanded={drawer === 'whatif'}
        onAction={() => setDrawer(drawer === 'whatif' ? undefined : 'whatif')}>WHAT-IF</HQAct></div>
      <span className="msg" title={[...reading.errors, quote.error ??
        ''].join(' · ')}>{editor.message}</span><HQAct
        className="btn sp" disabled={!editor.dirty || editor.state.pending}
          onAction={editor.discard}>DISCARD</HQAct><HQAct className="btn g2"
        disabled={!editor.canEdit || !editor.changed.length} onAction={() => { void editor.save(); }}
        >CHECK AND SAVE PLAN</HQAct>
      </div>
    <NativeLineupReview editor={editor} refresh={() => refresh(n => n + 1)} />
    {drawer === 'whatif' && <HQNativeWhatIf snapshot={snapshot} league={league} mine={mine} chosen={chosen}
      select={select} port={port} close={() => setDrawer(undefined)} />}
    {(drawer === 'ir' || drawer === 'taxi') && <HQReserves native kind={drawer} snapshot={snapshot}
      mine={mine} settings={settings}
      countedIRPay={runway?.[0]?.ir} values={reading.values} reserveNotes={reading.reserveNotes}
      reserveExperience={reading.reserveExperience}
      activate={editor.canEdit ? id => { setDrawer(undefined); void editor.reserve(id, 'active'); } :
        undefined}
      week={reading.week} close={() => setDrawer(undefined)} />}
    {release && <HQRelease native id={release} mine={mine} snapshot={snapshot} activeLimit={settings.active}
      cut={cut?.player === release ? cut : undefined} beforeRoom={runway?.[0]?.room}
        starter={lineup?.starters.some(p => p.id === release)}
      close={() => setRelease(undefined)} />}
  </HQShell>;
  return embedded || typeof document === 'undefined' ? view : createPortal(view, document.body);
}

function NativeHQMatchup({ results, mine }: { results?: PulseResults; mine: string }) {
  const game = results?.games.find(g => g.home === mine || g.away === mine);
  const own = results?.scores.find(s => s.franchise === mine);
  const other = game && results?.scores.find(s => s.franchise === (game.home === mine ? game.away :
    game.home));
  const ownPoints = own?.points ?? own?.provisional;
  const otherPoints = other?.points ?? other?.provisional;
  return <div className="mu"><div className="ch"><b>THIS WEEK{results ? ` · WK ${results.week}` : ''}</b>
    <span>{game?.status ?? unavailable}</span></div>
    <div className="mu-h"><div className="side"><b>{pointsLabel(ownPoints)}</b>
      <span>{own?.name ?? unavailable}</span></div>
      <div className="wp">{game?.words ?? results?.words ?? unavailable}</div>
      <div className="side them"><b>{pointsLabel(otherPoints)}</b>
        <span>{other?.name ?? unavailable}</span></div></div>
    <div className="mu-rows">{own?.starters.length ? own.starters.map(p => <div key={p.player}>
      <span className="sl">{p.position ?? '—'}</span><span>{p.name}</span>
      <span className="n" title={p.words}>{pointsLabel(p.points ?? p.provisional)}</span>
    </div>) : <p className="empty">{results?.bye === mine ? results.byeName : unavailable}</p>}</div>
  </div>;
}
