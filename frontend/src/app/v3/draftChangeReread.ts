import { useEffect } from 'react';
import { leagueState } from '../commissioner/proxy';

// useRereadOnDraftChange reads the room again when a commissioner's draft change from the tray (pause, undo,
// resume) is recorded, so it shows at once, also while the room is still and not polling (Lab 11-30: after a
// paused undo the board kept the old sold count until a refresh).
export function useRereadOnDraftChange(live: { reread(): void }) {
  const outcome = leagueState.use().outcome;
  const landed = outcome.status === 'done' && outcome.form.startsWith('draft.') ? outcome.receipt.entry : '';
  useEffect(() => { if (landed) live.reread(); }, [landed, live]);
}
