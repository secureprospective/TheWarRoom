import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { onHostedTopics } from '../data/hostedReads';
import { createReadQuery } from '../data/query';
import type { NativeRequest } from '../commands/native';
import { createHostedLedgerQuery } from './hostedControlRoomData';
import { parseNotes, type LeagueNotes } from './notes';
import { newKey } from './forms';
import type { HostedLeagueRoom, HostedPort } from './hostedRoom';
import { hostedWorkflow } from './api';

type LeaguePageState = { notices?: LeagueNotes };
export type LedgerChip = '' | 'rules' | 'corrections' | 'people';
export const ledgerChips: [string, LedgerChip | null][] = [
  ['ALL', ''], ['RULES', 'rules'], ['FIXES', 'corrections'], ['TRADES', null],
  ['PEOPLE', 'people'], ['VIA AI', null], ['SYSTEM', null],
];
export const hostedLeagueUnavailable = 'This part of the Control Room is not on the server app yet.';

function createLeagueNoticesQuery(league: string, port: HostedPort) {
  return createReadQuery('commissioner.TargetCommissionerNotices', {
    initial: (): LeaguePageState => ({}),
    read: async (scope: string): Promise<LeagueNotes> => {
      const response = await port({ command: 'commish.notices.read', mode: 'read',
        arguments: { league: scope } });
      const notices = parseNotes(response.data);
      if (scope !== league || notices.league !== league)
        throw new Error('League notices belong to another league.');
      return notices;
    },
    accept: (notices: LeagueNotes) => ({ notices }),
  });
}

/** League notices, ledger reads, and notice/note composer state for the Control Room League tab. */
export function useHostedLeague(league: string, room: HostedLeagueRoom, port: HostedPort = hostedWorkflow) {
  const [chip, setChip] = useState<LedgerChip>('');
  const ledgerQuery = useMemo(() => createHostedLedgerQuery(league, port), [league, port]);
  const ledgerState = ledgerQuery.use();
  const noticesQuery = useMemo(() => createLeagueNoticesQuery(league, port), [league, port]);
  const noticesState = noticesQuery.use();
  const roomState = room.use();
  const [kind, setKind] = useState<'notice' | 'note' | 'newsletter'>('notice');
  const [text, setText] = useState('');
  const [pin, setPin] = useState(false);
  const [reason, setReason] = useState('');
  const awaitingReceipt = useRef(false);
  const ledger = ledgerState.ledger;
  const notices = noticesState.notices;
  const refresh = useCallback(() => {
    ledgerQuery.invalidate();
    noticesQuery.invalidate();
    void ledgerQuery.load([league, chip], { overlap: 'after' });
    void noticesQuery.load([league], { overlap: 'after' });
  }, [chip, league, ledgerQuery, noticesQuery]);
  useEffect(() => {
    ledgerQuery.set({ ledger: undefined, error: '' });
    void ledgerQuery.load([league, chip]);
  }, [chip, league, ledgerQuery]);
  useEffect(() => {
    void noticesQuery.load([league]);
  }, [league, noticesQuery]);
  useEffect(() => () => ledgerQuery.dispose(), [ledgerQuery]);
  useEffect(() => () => noticesQuery.dispose(), [noticesQuery]);
  useEffect(() => onHostedTopics(topics => {
    if (!topics.some(topic => topic.kind === 'league' && topic.league === league)) return;
    void ledgerQuery.load([league, chip], { overlap: 'join' });
    noticesQuery.invalidate();
    void noticesQuery.load([league], { overlap: 'after' });
  }), [chip, league, ledgerQuery, noticesQuery]);
  useEffect(() => {
    if (!awaitingReceipt.current || !roomState.message || roomState.pending || roomState.review) return;
    awaitingReceipt.current = false;
    setText('');
    setPin(false);
    setReason('');
    refresh();
  }, [roomState.message, roomState.pending, roomState.review, refresh]);

  const changeKind = kind === 'notice' || kind === 'note' ? kind : undefined;
  const title = changeKind === 'notice' ? 'Post an official notice' : 'Post a league note';
  const fieldLabel = changeKind === 'notice' ? 'Notice' : 'League note';
  const command = changeKind === 'notice' ? 'commish.notice.publish' : 'commish.whatsnew.post';
  const revisionMatches = ledger !== undefined
    && roomState.reading?.rules.revision === ledger.revision;
  const preview = async () => {
    if (!ledger || !changeKind || !revisionMatches || !text.trim() || !reason.trim()) return;
    const request = { command, mode: 'preview', arguments: {
      league, command, args: { note: { text: text.trim(), pin } }, reason: reason.trim(),
      expected: ledger.revision, request: newKey(), effective: 'now', visibility: 'league',
    } } as NativeRequest;
    awaitingReceipt.current = true;
    await room.review(request, title);
    if (!room.peek().review) awaitingReceipt.current = false;
  };
  const disabled = !room.canChange() || roomState.pending || !ledger || !revisionMatches
    || !text.trim() || !reason.trim();

  return {
    chip, setChip, ledgerState, ledger, noticesState, notices, roomState,
    kind, setKind, text, setText, pin, setPin, reason, setReason, refresh,
    changeKind, title, fieldLabel, revisionMatches, preview, disabled,
  };
}
