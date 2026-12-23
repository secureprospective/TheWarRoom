import { useEffect, useMemo } from 'react';
import { HQAct } from '../shell/HQAct';
import { FailureAlert } from '../data/FailureAlert';
import { hostedWorkflow } from '../control/nativeApi';
import { HostedRules } from './HostedRules';
import { HostedCommissionerActTray } from './CommissionerActTray';
import { HostedBackupNow } from './HostedBackupNow';
import { HostedControlRoomJobs } from './HostedControlRoomJobs';
import { HostedControlRoomPicks } from './HostedControlRoomPicks';
import { HostedControlRoomPeople } from './HostedControlRoomPeople';
import { HostedControlRoomFeedback } from './HostedControlRoomFeedback';
import { HostedControlRoomSituations } from './HostedControlRoomSituations';
import { HostedControlRoomFix } from './HostedControlRoomFix';
import { HostedControlRoomLeague } from './HostedControlRoomLeague';
import { HostedControlRoomSeason } from './HostedControlRoomSeason';
import { createHostedLedgerQuery, hostedControlRoomNotOnServer,
  hostedControlTabs } from './hostedControlRoomData';
import type { HostedLeagueRoom, HostedPort } from './hostedRoom';
import { useHostedControlRoom, type HostedControlRoomState } from './useHostedControlRoom';
import './commissioner.css';
import '../control/room/controlRoom.css';

export { useHostedControlRoom, type HostedControlRoomState };

export function HostedControlRoom({ league, port, heldRoom }: {
  league: string; port?: HostedPort; heldRoom?: HostedLeagueRoom;
}) {
  const c = useHostedControlRoom(league, port, heldRoom);

  return <section className="crx hosted-control-room" data-testid="hosted-control-room"
    aria-label="Hosted Control Room">
    <main className="work">
      <div className="ws-tabs" role="tablist" aria-label="Control Room">
        {hostedControlTabs.map(([id, label]) => <HQAct key={id} role="tab" selected={c.tab === id}
          label={label} onAction={() => c.navigateTo(id)}>
          {label}{id === 'jobs' && c.jobCount !== undefined
            ? <> <span className="cr-st">{c.jobCount}</span></> : null}
        </HQAct>)}
        <HQAct className="hosted-control-refresh" disabled={c.roomState.pending || c.jobsState.pending
          || c.snoozePending !== ''}
          onAction={c.refreshAll}>
          Refresh
        </HQAct>
      </div>
      <section className="cr-main on hosted-control-content"
        aria-label={hostedControlTabs.find(([id]) => id === c.tab)?.[1]}>
        <HostedControlRoomBody c={c} league={league} port={port} />
      </section>
    </main>
    <aside className="insp" aria-label="League health">
      <div className="cr-ins">
        <h3>League health</h3>
        <div className="lbl">CURRENT JOB COUNT</div>
        <div className="big">{c.jobCount === undefined ? '—' : c.jobCount}</div>
        <p className="sub">One count from the league jobs reading. No separate health
          producer is available here.</p>
        <div className="lbl">SERVER RULES</div>
        <p className="sub">{c.roomState.reading?.rules.name || c.roomState.error
          || 'Reading from the league server…'}</p>
      </div>
    </aside>
  </section>;
}

/** One Control Room tab's body, as the old room draws it; the desktop v3 room falls back to it
 *  for any tab that has no v3 body yet. */
export function HostedControlRoomBody({ c, league, port }: {
  c: HostedControlRoomState; league: string; port?: HostedPort }) {
  return <>
    {c.routeWords && <p role="status" className="cr-note">{c.routeWords}</p>}
    {c.tab === 'jobs' && <div className="hosted-jobs-column">
      {c.jobsState.error && <FailureAlert
        message={c.jobsState.error}
        code={c.jobsState.errorCode}
        className="cr-note"
        league={league}
        screen="Control Room · Jobs"
        route="control/jobs"
        port={port}
      />}
      <HostedControlRoomJobs league={league} jobs={c.jobsState.jobs} snoozes={c.jobSnoozes} now={c.jobNow}
        snoozeError={c.snoozeError} snoozeErrorCode={c.snoozeErrorCode} port={port}
        pendingJob={c.snoozePending} onSnooze={c.snoozeJob} onWake={c.wakeJob}
        onOpen={c.openTool} onUnavailable={c.showRoute} />
      {c.definition && c.openedTab === 'jobs' && <HostedCommissionerActTray definition={c.definition}
        league={league} room={c.room} port={port} initial={c.initialValues} />}
      {c.job && <p className="hosted-job-source">Opened from: {c.job.name}</p>}
    </div>}
    {c.tab === 'situations' && <HostedControlRoomSituations
      onTab={c.navigateTo} onTool={next => c.openTool(next)} onUnavailable={c.showRoute} />}
    {c.tab === 'rules' && c.roomState.error && <FailureAlert
      message={c.roomState.error}
      code={c.roomState.errorCode}
      league={league}
      screen="Control Room · Rules"
      route="control/rules"
      port={port}
    />}
    {c.tab === 'rules' && c.roomState.stale &&
      <p role="status">Rules are read-only until refreshed from the league server.</p>}
    {c.tab === 'rules' && c.roomState.message && <p role="status">{c.roomState.message}</p>}
    {c.tab === 'rules' && c.roomState.reading
      ? <HostedRules rules={c.roomState.reading.rules} commissioner room={c.room} />
      : c.tab === 'rules' && <p role="status">{c.roomState.error || 'Reading league rules…'}</p>}
    {c.tab === 'league' && <HostedControlRoomLeague key={league} league={league}
      room={c.room} port={port} />}
    {c.tab === 'season' && <div className="hosted-jobs-column">
      <HostedControlRoomSeason league={league} port={port} onTool={c.openSeasonTool} />
      {c.definition && <HostedCommissionerActTray definition={c.definition} league={league}
        room={c.room} port={port} />}
    </div>}
    {c.tab === 'server' && <HostedServerTab league={league} port={port} />}
    {c.tab === 'picks' && <HostedControlRoomPicks league={league} room={c.room} port={port} />}
    {c.tab === 'people' && <HostedControlRoomPeople league={league} room={c.room} port={port} />}
    {c.tab === 'feedback' && <HostedControlRoomFeedback league={league} port={port}
      refreshVersion={c.feedbackRefreshVersion} />}
    {c.tab === 'fix' && <HostedControlRoomFix league={league} room={c.room} port={port}
      readings={c.fixState.fixes} pending={c.fixState.pending} error={c.fixState.error}
      errorCode={c.fixState.errorCode}
      definition={c.openedTab === 'fix' ? c.definition : undefined} initial={c.initialValues}
      onOpen={(next, initial) => c.openTool(next, undefined, 'fix', initial)} />}
    {!['jobs', 'situations', 'rules', 'season', 'server', 'picks', 'people', 'feedback', 'fix', 'league']
      .includes(c.tab)
      && <p className="cr-note hosted-unported">{hostedControlRoomNotOnServer}</p>}
  </>;
}

function HostedServerTab({ league, port = hostedWorkflow }: { league: string; port?: HostedPort }) {
  const ledgerQuery = useMemo(() => createHostedLedgerQuery(league, port), [league, port]);
  const ledgerState = ledgerQuery.use();
  useEffect(() => {
    void ledgerQuery.load([league, '']);
    return () => ledgerQuery.dispose();
  }, [league, ledgerQuery]);
  const ledger = ledgerState.ledger;
  const error = ledgerState.error;
  return <div className="cr-note" aria-label="Server status">
    <h3>Server</h3>
    <p>Commissioners can save and verify a fresh league backup. Restore, feed controls and upgrades
      are operator-only.</p>
    <HostedBackupNow league={league} port={port} />
    <p>Restore is operator-only and unavailable here.</p>
    <h4>Feeds and upgrades</h4>
    <p>Feed controls and upgrades are operator-only and unavailable here.</p>
    <h4>Ledger</h4>
    {error && <FailureAlert
      message={error}
      code={ledgerState.errorCode}
      league={league}
      screen="Control Room · Server"
      route="control/server"
      port={port}
    />}
    {!ledger && !error && <p role="status">Reading server ledger…</p>}
    {ledger && (ledger.entries.length ? <ol>{ledger.entries.map(entry => <li key={entry.id}>
      <strong>{entry.what}</strong><p>By {entry.who} · {new Date(entry.when).toLocaleString()}</p>
      <p>Reason: {entry.why || 'No reason recorded'}</p><p>Safeguard: {entry.gravity}</p>
    </li>)}</ol> : <p>No changes are visible to you in this league yet.</p>)}
  </div>;
}
