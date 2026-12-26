import type { LiveView } from '../now/liveContract';

export function liveTeam(team?: string, view?: LiveView): boolean {
  return Boolean(team && view?.games.some(g => g.status === 'in' &&
    [g.home.abbreviation, g.away.abbreviation].includes(team)));
}
