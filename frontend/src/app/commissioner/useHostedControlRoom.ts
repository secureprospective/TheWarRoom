import { useEffect, useMemo, useRef, useState } from 'react';
import { onHostedTopics } from '../data/hostedReads';
import { errorCodeFor } from '../data/errorCodes';
import { useRead } from '../data/useRead';
import { createHostedFixQuery, createHostedJobsQuery, type HostedControlTab } from './hostedControlRoomData';
import { createHostedLeagueRoom, type HostedLeagueRoom, type HostedPort } from './hostedRoom';
import type { ActValues } from './actBody';
import type { NativeRequest } from '../commands/native';
import { activeJobSnoozes, parseJobSnoozes, type Job, type JobSnooze, type JobSnoozes } from './jobs';
import type { ActDefinition } from './actTable';
import { hostedWorkflow } from '../control/nativeApi';

const ROOM_TABS = new Set<HostedControlTab>(['rules', 'league', 'picks', 'people', 'fix', 'season']);

/** The Control Room's reads, tab state and actions for ControlRoomV3 (shell-hosted and standalone). */
export function useHostedControlRoom(
  league: string,
  port?: HostedPort,
  heldRoom?: HostedLeagueRoom,
  initialTab: HostedControlTab = 'jobs',
) {
  const room = useMemo(() => heldRoom ?? createHostedLeagueRoom(league, port),
    [heldRoom, league, port]);
  const jobsQuery = useMemo(() => createHostedJobsQuery(league, port), [league, port]);
  const fixQuery = useMemo(() => createHostedFixQuery(league, port), [league, port]);
  const roomState = room.use();
  const jobsState = jobsQuery.use();
  const fixState = fixQuery.use();
  const [tab, setTab] = useState<HostedControlTab>(initialTab);
  const [definition, setDefinition] = useState<ActDefinition>();
  const [openedTab, setOpenedTab] = useState<HostedControlTab>(initialTab);
  const [initialValues, setInitialValues] = useState<ActValues>();
  const [job, setJob] = useState<Job>();
  const [routeWords, setRouteWords] = useState('');
  const [feedbackRefreshVersion, setFeedbackRefreshVersion] = useState(0);
  const [writtenSnoozes, setWrittenSnoozes] = useState<{ league: string; value: JobSnoozes }>();
  const [writeSnoozeError, setWriteSnoozeError] = useState<{ league: string; text: string; code?: string }>();
  const [snoozePending, setSnoozePending] = useState('');
  const [jobNow, setJobNow] = useState(Date.now());
  const activeLeagueRef = useRef(league);
  activeLeagueRef.current = league;
  const snoozeTurnRef = useRef(0);
  const tabRef = useRef(tab);
  tabRef.current = tab;
  const roomLoadedRef = useRef('');
  const jobsLoadedRef = useRef('');
  const fixLoadedRef = useRef('');
  const preferencePort = port ?? hostedWorkflow;
  const snoozeRead = useRead<JobSnoozes>(
    JSON.stringify(['job-snoozes', league]),
    async () => {
      const response = await preferencePort({ command: 'job.snoozes.read', mode: 'read', arguments: {} });
      return parseJobSnoozes(response.data);
    },
    {
      enabled: tab === 'jobs',
      deps: [preferencePort],
      formatError: () => 'Your private job snoozes could not be read. Jobs are shown normally.',
    },
  );
  const jobSnoozes = writtenSnoozes?.league === league ? writtenSnoozes.value : snoozeRead.reading;
  const snoozeError = writeSnoozeError?.league === league
    ? writeSnoozeError.text : (snoozeRead.error ?? '');
  const snoozeErrorCode = writeSnoozeError?.league === league
    ? writeSnoozeError.code : snoozeRead.errorCode;
  const loadJobSnoozes = () => {
    setWrittenSnoozes(undefined);
    setWriteSnoozeError(undefined);
    snoozeRead.refresh();
  };

  useEffect(() => {
    const next = activeJobSnoozes(jobSnoozes, league, jobNow)
      .map(snooze => Date.parse(snooze.until)).sort((a, b) => a - b)[0];
    if (next === undefined) return;
    const delay = Math.min(2_147_483_647, Math.max(0, next - jobNow + 1));
    const timer = window.setTimeout(() => setJobNow(Date.now()), delay);
    return () => window.clearTimeout(timer);
  }, [jobNow, jobSnoozes, league]);

  useEffect(() => {
    roomLoadedRef.current = '';
    jobsLoadedRef.current = '';
    fixLoadedRef.current = '';
    snoozeTurnRef.current++;
    setSnoozePending('');
    const unsubscribe = onHostedTopics(topics => {
      if (!topics.some(topic => topic.league === league && topic.kind !== 'scores')) return;
      if (tabRef.current === 'jobs' || jobsQuery.peek().jobs) {
        jobsQuery.invalidate();
        void jobsQuery.load([league], { overlap: 'after' });
      }
      if (tabRef.current === 'fix' || fixQuery.peek().fixes) {
        fixQuery.invalidate();
        void fixQuery.load([league], { overlap: 'after' });
      }
      if (topics.some(topic => topic.league === league && topic.kind === 'league')
        && (room.peek().reading || room.peek().error) && !room.peek().pending) {
        void room.refresh();
      }
    });
    return () => {
      unsubscribe();
      if (!heldRoom) room.dispose();
      jobsQuery.dispose();
      fixQuery.dispose();
    };
  }, [fixQuery, heldRoom, jobsQuery, league, room]);

  useEffect(() => {
    if (tab === 'jobs' && jobsLoadedRef.current !== league) {
      jobsLoadedRef.current = league;
      jobsQuery.invalidate();
      void jobsQuery.load([league], { overlap: 'after' });
    }
    if (tab === 'fix' && fixLoadedRef.current !== league) {
      fixLoadedRef.current = league;
      fixQuery.invalidate();
      void fixQuery.load([league], { overlap: 'after' });
    }
    if (!heldRoom && (ROOM_TABS.has(tab) || definition !== undefined)
      && roomLoadedRef.current !== league && !room.peek().reading && !room.peek().pending) {
      roomLoadedRef.current = league;
      void room.refresh();
    }
  }, [definition, fixQuery, heldRoom, jobsQuery, league, room, tab]);

  const refreshFixes = () => {
    fixLoadedRef.current = league;
    fixQuery.invalidate();
    void fixQuery.load([league], { overlap: 'after' });
  };
  const writeJobSnooze = async (request: NativeRequest, jobID: string) => {
    if (snoozePending) return;
    const requestedLeague = league;
    const turn = ++snoozeTurnRef.current;
    setSnoozePending(jobID);
    setWriteSnoozeError(undefined);
    try {
      const response = await preferencePort(request);
      if (activeLeagueRef.current !== requestedLeague || turn !== snoozeTurnRef.current) return;
      setWrittenSnoozes({ league: requestedLeague, value: parseJobSnoozes(response.data) });
    } catch (cause) {
      if (activeLeagueRef.current !== requestedLeague || turn !== snoozeTurnRef.current) return;
      setWriteSnoozeError({
        league: requestedLeague,
        text: 'Could not update your private job snoozes. Refresh and try again.',
        code: errorCodeFor(cause),
      });
    } finally {
      if (activeLeagueRef.current === requestedLeague && turn === snoozeTurnRef.current) {
        setSnoozePending('');
      }
    }
  };
  const snoozeJob = (source: Job, until: string) => void writeJobSnooze({
    command: 'job.snooze.set', mode: 'execute',
    arguments: { league, jobId: source.id, until },
  }, source.id);
  const wakeJob = (source: JobSnooze) => void writeJobSnooze({
    command: 'job.snooze.wake', mode: 'execute',
    arguments: { league: source.league, jobId: source.jobId },
  }, source.jobId);
  const openTool = (next: ActDefinition, source?: Job, destination: HostedControlTab = 'jobs',
    initial?: ActValues) => {
    setDefinition(next);
    setOpenedTab(destination);
    setInitialValues(initial);
    setJob(source);
    setRouteWords('');
    setTab(destination);
  };
  const openSeasonTool = (next: ActDefinition) => {
    setDefinition(next);
    setJob(undefined);
    setRouteWords('');
  };
  const showRoute = (words: string) => {
    setDefinition(undefined);
    setJob(undefined);
    setRouteWords(words);
  };
  const navigateTo = (next: HostedControlTab) => {
    setTab(next);
    setDefinition(undefined);
    setInitialValues(undefined);
    setJob(undefined);
    setRouteWords('');
    if (next === 'fix') refreshFixes();
  };
  const jobCount = jobsState.jobs?.jobs.length;
  const refreshAll = () => {
    if (ROOM_TABS.has(tab) || definition !== undefined || room.peek().reading) void room.refresh();
    if (tab === 'jobs' || jobsQuery.peek().jobs) {
      jobsLoadedRef.current = league;
      jobsQuery.invalidate();
      void jobsQuery.load([league]);
      loadJobSnoozes();
    }
    if (tab === 'fix') refreshFixes();
    if (tab === 'feedback') setFeedbackRefreshVersion(version => version + 1);
  };
  return {
    room, roomState, jobsState, fixState, tab, definition, openedTab, initialValues, job, routeWords,
    feedbackRefreshVersion, jobSnoozes, snoozeError, snoozeErrorCode, snoozePending, jobNow, snoozeJob,
    wakeJob, openTool, openSeasonTool, showRoute, navigateTo, jobCount, refreshAll,
  };
}

export type HostedControlRoomState = ReturnType<typeof useHostedControlRoom>;
