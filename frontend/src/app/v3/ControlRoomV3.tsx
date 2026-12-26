// Desktop v3 Control Room, after TheWarRoom-mock-v3-FINAL.html (screens.js control.*). The v3 shell draws
// the tab strip and rail leaves; this file draws the body for the chosen tab. Reads and actions are the
// hosted room's own (useHostedControlRoom), shared with the old room.
import { useCallback, useEffect, useMemo, useRef, type ReactNode } from 'react';
import { hostedSnapshot, onHostedChange, onHostedTopics } from '../data/hostedReads';
import type { HostedPort } from '../commissioner/hostedRoom';
import { useHostedControlRoom, type HostedControlRoomState }
  from '../commissioner/useHostedControlRoom';
import { createHostedPeopleQuery } from '../commissioner/HostedControlRoomPeople';
import type { People } from '../commissioner/people';
import type { HostedControlTab } from '../commissioner/hostedControlRoomData';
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
import '../control/room/controlRoom.css';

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

export default function ControlRoomV3({ league, port, tab, setTab, badge }: { league: string;
  port?: HostedPort; tab: HostedControlTab; setTab: (t: HostedControlTab) => void; badge: ReactNode }) {
  const c = useHostedControlRoom(league, port, undefined, tab);
  const peopleQuery = useMemo(() => createHostedPeopleQuery(league, port), [league, port]);
  const peopleReading = peopleQuery.use();
  const people = !peopleReading.error ? peopleReading.people : undefined;
  const tabRef = useRef(tab);
  tabRef.current = tab;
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
    if (!PEOPLE_TABS.has(tab)) return;
    const snap = hostedSnapshot();
    if (snap.blocked) return;
    if (peopleLoadedRef.current?.league === league && peopleLoadedRef.current.identityKey === snap.key) {
      return;
    }
    refreshPeople();
  }, [league, refreshPeople, tab]);
  // The shell owns the tab; the room may move it too (a job opens its tool on another tab).
  // On mount and whenever the shell picks a tab, the room follows the shell.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(() => { if (c.tab !== tab) c.navigateTo(tab); }, [tab]);
  // After mount, a move the room makes itself (a job opening its tool on another tab) goes back to the shell.
  const settled = useRef(false);
  useEffect(() => {
    if (!settled.current) { settled.current = true; return; }
    if (c.tab !== tab) setTab(c.tab);
  }, [c.tab]); // eslint-disable-line react-hooks/exhaustive-deps
  const Body = BODIES[tab];
  return <>{Body({ c, league, port, badge, people, peoplePending: peopleReading.pending,
    peopleError: peopleReading.error, peopleErrorCode: peopleReading.errorCode, refreshPeople })}</>;
}
