import { useRead } from '../data/useRead';
import type { ReadArguments, ReadCommandId } from '../commands/reads.gen';
import { selectProvider } from '../data/provider';
import { commands } from '../commands/registry';
import { controlAPI } from '../control/api';
import { report } from '../reports/contract';
import { raceAPI } from '../race/api';

export function useHQRead<K extends ReadCommandId, T>(command: K, args: ReadArguments<K>,
  read: (...args: ReadArguments<K>) => Promise<T>, enabled = true) {
  const key = JSON.stringify([command, args]);
  const state = useRead<T>(key, () => read(...args), {
    enabled, subscribe: hqEvents.onChange, deps: [read],
  });
  return {
    pending: state.pending,
    error: state.error ?? '',
    errorCode: state.errorCode,
    value: enabled && !state.error ? state.reading : undefined,
  };
}
export const readHQSettings = async () => report(await controlAPI.settings(), 'League settings');
export const readHQRace = (week: number, team: string, mine: string, mode: string) =>
  raceAPI.read(week, team, mine, mode);

export const hqEvents = { onChange: (load: () => void) => {
  const stop = [selectProvider().onSeasonChange(load), commands.onMovesChange(load)];
  return () => stop.forEach(unsubscribe => unsubscribe());
} };

export async function addHQTrade(mine: string, player: string, snapshot: import('../data/contract').Snapshot,
  league?: string): Promise<void> {
  if (!snapshot.rosters.value.find(r => r.franchiseId === mine)?.players.some(p => p.id === player))
    throw new Error('This player is not on your held trade roster. Refresh before retrying.');
  await commands.dispatch('nav.open', { node: 'war', workspace: 'trade-desk',
    trade: { mine, player, league } });
}
