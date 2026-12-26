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

/** The Control Room's reads, tab state and actions; the old room and the desktop v3 bodies both use it. */
export function useHostedControlRoom(league: string, port?: HostedPort, heldRoom?: HostedLeagueRoom) {
  const room = useMemo(() => heldRoom ?? createHostedLeagueRoom(league, port),
    [heldRoom, league, port]);
  const jobsQuery = useMemo(() => createHostedJobsQuery(league, port), [league, port]);
  const fixQuery = useMemo(() => createHostedFixQuery(league, port), [league, port]);
  const roomState = room.use();
  const jobsState = jobsQuery.use();
  const fixState = fixQuery.use();
  const [tab, setTab] = useState<HostedControlTab>('jobs');
  const [definition, setDefinition] = useState<ActDefinition>();
  const [openedTab, setOpenedTab] = useState<HostedControlTab>('jobs');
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
  const preferencePort = port ?? hostedWorkflow;
  const snoozeRead = useRead<JobSnoozes>(
    JSON.stringify(['job-snoozes', league]),
    async () => {
      const response = await preferencePort({ command: 'job.snoozes.read', mode: 'read', arguments: {} });
      return parseJobSnoozes(response.data);
    },
    {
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
    const refreshJobs = () => {
      jobsQuery.invalidate();
      void jobsQuery.load([league], { overlap: 'after' });
    };
    const refreshFixes = () => {
      fixQuery.invalidate();
      void fixQuery.load([league], { overlap: 'after' });
    };
    if (!heldRoom) void room.refresh();
    refreshJobs();
    const unsubscribe = onHostedTopics(topics => {
      if (!topics.some(topic => topic.league === league)) return;
      refreshJobs();
      if (fixQuery.peek().fixes || fixQuery.peek().pending) refreshFixes();
      if (topics.some(topic => topic.kind === 'league') && !room.peek().pending)
        void room.refresh();
    });
    return () => {
      unsubscribe();
      if (!heldRoom) room.dispose();
      jobsQuery.dispose();
      fixQuery.dispose();
    };
  }, [fixQuery, heldRoom, jobsQuery, league, room]);

  const refreshFixes = () => {
    fixQuery.invalidate();
    void fixQuery.load([league], { overlap: 'after' });
  };
  const writeJobSnooze = async (request: NativeRequest, jobID: string) => {
    if (snoozePending) return;
    const requestedLeague = league;
    setSnoozePending(jobID);
    setWriteSnoozeError(undefined);
    try {
      const response = await preferencePort(request);
      if (activeLeagueRef.current !== requestedLeague) return;
      setWrittenSnoozes({ league: requestedLeague, value: parseJobSnoozes(response.data) });
    } catch (cause) {
      if (activeLeagueRef.current !== requestedLeague) return;
      setWriteSnoozeError({
        league: requestedLeague,
        text: 'Could not update your private job snoozes. Refresh and try again.',
        code: errorCodeFor(cause),
      });
    } finally {
      if (activeLeagueRef.current === requestedLeague) setSnoozePending('');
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
    void room.refresh(); jobsQuery.invalidate(); void jobsQuery.load([league]);
    void loadJobSnoozes(); if (tab === 'fix') refreshFixes();
    if (tab === 'feedback') setFeedbackRefreshVersion(version => version + 1);
  };
  return {
    room, roomState, jobsState, fixState, tab, definition, openedTab, initialValues, job, routeWords,
    feedbackRefreshVersion, jobSnoozes, snoozeError, snoozeErrorCode, snoozePending, jobNow, snoozeJob,
    wakeJob, openTool, openSeasonTool, showRoute, navigateTo, jobCount, refreshAll,
  };
}

export type HostedControlRoomState = ReturnType<typeof useHostedControlRoom>;
