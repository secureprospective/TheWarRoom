// Control Room powered by useHostedControlRoom and the Ctrl*V3 bodies. Inside V3Shell the shell
// owns the tab strip; standalone mode (phone / HostedCommissionerLeague) renders its own tab bar.
import { useCallback, useEffect, useMemo, useRef, type ReactNode } from 'react';
import { hostedSnapshot, onHostedChange, onHostedTopics } from '../data/hostedReads';
import { HQAct } from '../shell/HQAct';
import type { HostedLeagueRoom, HostedPort } from '../commissioner/hostedRoom';
import { useHostedControlRoom, type HostedControlRoomState }
  from '../commissioner/useHostedControlRoom';
import type { People } from '../commissioner/people';
import {
  createHostedPeopleQuery, hostedControlTabs, type HostedControlTab,
} from '../commissioner/hostedControlRoomData';
import { CtrlJobsV3 } from './CtrlJobsV3';
import { CtrlSituationsV3 } from './CtrlSituationsV3';
import { CtrlRulesV3 } from './CtrlRulesV3';
import { CtrlSeasonV3 } from './CtrlSeasonV3';
import { CtrlFixV3 } from './CtrlFixV3';
import { CtrlPicksV3 } from './CtrlPicksV3';
import { CtrlPeopleV3 } from './CtrlPeopleV3';
import { CtrlFeedbackV3 } from './CtrlFeedbackV3';
import { CtrlLeagueV3 } from './CtrlLeagueV3';
import { CtrlServerV3 } from './CtrlServerV3';
import '../commissioner/commissioner.css';
import './controlRoomStandalone.css';

export type ControlBodyProps = { c: HostedControlRoomState; league: string; port?: HostedPort;
  badge: ReactNode; people?: People; peoplePending?: boolean; peopleError?: string;
  peopleErrorCode?: string; refreshPeople?: () => void };

/** v3 bodies by tab; Record enforces full coverage of HostedControlTab. */
const BODIES: Record<HostedControlTab, (p: ControlBodyProps) => ReactNode> = {
  jobs: p => <CtrlJobsV3 {...p} />,
  situations: p => <CtrlSituationsV3 {...p} />,
  rules: p => <CtrlRulesV3 {...p} />,
  season: p => <CtrlSeasonV3 {...p} />,
  fix: p => <CtrlFixV3 {...p} />,
  picks: p => <CtrlPicksV3 {...p} />,
  people: p => <CtrlPeopleV3 {...p} />,
  feedback: p => <CtrlFeedbackV3 {...p} />,
  league: p => <CtrlLeagueV3 {...p} />,
  server: p => <CtrlServerV3 {...p} />,
};

const PEOPLE_TABS = new Set<HostedControlTab>(['people', 'fix', 'league', 'feedback', 'server']);

export default function ControlRoomV3({ league, port, tab: controlledTab, setTab, badge = null, heldRoom }: {
  league: string;
  port?: HostedPort;
  tab?: HostedControlTab;
  setTab?: (t: HostedControlTab) => void;
  badge?: ReactNode;
  heldRoom?: HostedLeagueRoom;
}) {
  const standalone = controlledTab === undefined;
  const c = useHostedControlRoom(league, port, heldRoom, controlledTab ?? 'jobs');
  const activeTab = standalone ? c.tab : controlledTab;
  const peopleQuery = useMemo(() => createHostedPeopleQuery(league, port), [league, port]);
  const peopleReading = peopleQuery.use();
  const people = !peopleReading.error ? peopleReading.people : undefined;
  const tabRef = useRef(activeTab);
  tabRef.current = activeTab;
  const peopleLoadedRef = useRef<{ league: string; identityKey: string }>();
  const refreshPeople = useCallback(() => {
    const snap = hostedSnapshot();
    peopleLoadedRef.current = { league, identityKey: snap.key };
    peopleQuery.invalidate();
    void peopleQuery.load([league], { overlap: 'after' });
  }, [league, peopleQuery]);
  useEffect(() => {
    peopleLoadedRef.current = undefined;
    let identity = hostedSnapshot();
    const unsubscribeIdentity = onHostedChange(() => {
      const next = hostedSnapshot();
      if (next.blocked) {
        peopleLoadedRef.current = undefined;
        peopleQuery.reset();
      } else if (identity.blocked || next.key !== identity.key) {
        peopleLoadedRef.current = undefined;
        peopleQuery.reset();
        if (PEOPLE_TABS.has(tabRef.current)) refreshPeople();
      }
      identity = next;
    });
    const unsubscribeTopics = onHostedTopics(topics => {
      if (!topics.some(topic => topic.league === league && topic.kind === 'league')) return;
      if (PEOPLE_TABS.has(tabRef.current) || peopleQuery.peek().people) refreshPeople();
    });
    return () => { unsubscribeIdentity(); unsubscribeTopics(); peopleQuery.dispose(); };
  }, [league, peopleQuery, refreshPeople]);
  useEffect(() => {
    if (!PEOPLE_TABS.has(activeTab)) return;
    const snap = hostedSnapshot();
    if (snap.blocked) return;
    if (peopleLoadedRef.current?.league === league && peopleLoadedRef.current.identityKey === snap.key) {
      return;
    }
    refreshPeople();
  }, [league, refreshPeople, activeTab]);
  // The shell owns the tab when controlled; the room may move it too (a job opens its tool).
  useEffect(() => {
    if (!standalone && controlledTab !== undefined && c.tab !== controlledTab) c.navigateTo(controlledTab);
  }, [controlledTab, standalone]); // eslint-disable-line react-hooks/exhaustive-deps
  // After mount, a move the room makes itself (a job opening its tool) syncs back to the shell.
  const settled = useRef(false);
  useEffect(() => {
    if (standalone || controlledTab === undefined) return;
    if (!settled.current) { settled.current = true; return; }
    if (c.tab !== controlledTab) setTab?.(c.tab);
  }, [c.tab, standalone]); // eslint-disable-line react-hooks/exhaustive-deps
  const Body = BODIES[activeTab];
  const body = Body({ c, league, port, badge, people, peoplePending: peopleReading.pending,
    peopleError: peopleReading.error, peopleErrorCode: peopleReading.errorCode, refreshPeople });
  if (!standalone) return <>{body}</>;
  const choose = (next: HostedControlTab) => {
    c.navigateTo(next);
    setTab?.(next);
  };
  return <section className="crx hosted-control-room cr-standalone" data-testid="hosted-control-room"
    aria-label="Hosted Control Room">
    <div className="ws-tabs" role="tablist" aria-label="Control Room">
      {hostedControlTabs.map(([id, label]) => <HQAct key={id} role="tab" selected={activeTab === id}
        label={label} onAction={() => choose(id)}>
        {label}{id === 'jobs' && c.jobCount !== undefined
          ? <> <span className="cr-st">{c.jobCount}</span></> : null}
      </HQAct>)}
      <HQAct className="hosted-control-refresh" disabled={c.roomState.pending || c.jobsState.pending
        || c.snoozePending !== ''}
        onAction={c.refreshAll}>
        Refresh
      </HQAct>
    </div>
    {body}
  </section>;
}
