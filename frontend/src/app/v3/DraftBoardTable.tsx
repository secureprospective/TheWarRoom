// Draft room player board as a real table: one header row whose columns every row shares, so the
// columns line up by construction. Click a heading to sort; click it again to flip the order.
import type { DragEvent } from 'react';
import type { Draft, DraftStats, Player } from '../draftroom/draft';
import { HQAct } from '../shell/HQAct';

export type StatKey = 'statGames' | 'cmpPct' | 'passYds' | 'passTD' | 'intThrown' | 'rushAtt' | 'rushYds'
  | 'ydsPerCarry' | 'rushTD' | 'targets' | 'rec' | 'recYds' | 'ydsPerRec' | 'totalTD' | 'tackles' | 'sacks'
  | 'defInt' | 'forcedFumbles' | 'passesDefended' | 'fgMade' | 'fgLong' | 'xpMade' | 'ptsPerGame';
export type BoardKey = 'name' | 'team' | 'depth' | StatKey | 'season' | 'dynasty' | 'scouting' | 'games';
export type BoardOrder = { key: BoardKey; asc: boolean };

type Col = { key: BoardKey; label: string; tip: string; num: boolean; ascFirst?: boolean };
type StatFmt = 'int' | 'dec' | 'fg' | 'xp';
export type StatCol = Col & { key: StatKey; fmt: StatFmt };

const PLAYER: Col[] = [
  { key: 'name', label: 'Player', tip: 'Player name. Click it to open his scouting card.',
    num: false, ascFirst: true },
  { key: 'team', label: 'Team', tip: 'His NFL team', num: false, ascFirst: true },
];
const DEPTH: Col = {
  key: 'depth', label: 'Depth', tip: 'Depth chart spot on his NFL team this week. QB1 = the starter.',
  num: false, ascFirst: true,
};
const ENGINE: Col[] = [
  { key: 'season', label: 'Season', tip: 'Our engine: league points per game this season', num: true },
  { key: 'dynasty', label: 'Dynasty', tip: 'Our engine: league points per game over his career from here',
    num: true },
  { key: 'scouting', label: 'Scouting', tip: 'Our engine: talent before production (draft slot, testing, '
    + 'college), 0 to 100', num: true },
  { key: 'games', label: 'Games', tip: 'Games behind the engine reading', num: true },
];

const sc = (key: StatKey, label: string, tip: string, fmt: StatFmt = 'int'): StatCol =>
  ({ key, label, tip, num: true, fmt });
const G_COL = sc('statGames', 'G', 'Games played');
const FP_COL = sc('ptsPerGame', 'Pts/G', 'Fantasy points per game under this league\'s scoring', 'dec');

const STAT_ALL: StatCol[] = [G_COL, FP_COL];
const STAT_QB: StatCol[] = [
  G_COL, sc('cmpPct', 'Cmp%', 'Completion percentage', 'dec'),
  sc('passYds', 'Pass yds', 'Passing yards'), sc('passTD', 'Pass TD', 'Passing touchdowns'),
  sc('intThrown', 'INT', 'Interceptions thrown'), sc('rushYds', 'Rush yds', 'Rushing yards'),
  sc('rushTD', 'Rush TD', 'Rushing touchdowns'), FP_COL,
];
const STAT_RB: StatCol[] = [
  G_COL, sc('rushAtt', 'Att', 'Rushing attempts'), sc('rushYds', 'Rush yds', 'Rushing yards'),
  sc('ydsPerCarry', 'Y/C', 'Yards per carry', 'dec'), sc('rec', 'Rec', 'Receptions'),
  sc('recYds', 'Rec yds', 'Receiving yards'), sc('totalTD', 'TD', 'Total touchdowns'), FP_COL,
];
const STAT_REC: StatCol[] = [
  G_COL, sc('targets', 'Tgt', 'Targets'), sc('rec', 'Rec', 'Receptions'),
  sc('recYds', 'Yds', 'Receiving yards'), sc('ydsPerRec', 'Y/R', 'Yards per reception', 'dec'),
  sc('totalTD', 'TD', 'Touchdowns'), FP_COL,
];
const STAT_IDP: StatCol[] = [
  G_COL, sc('tackles', 'Tkl', 'Total tackles'), sc('sacks', 'Sacks', 'Sacks', 'dec'),
  sc('defInt', 'INT', 'Interceptions'), sc('forcedFumbles', 'FF', 'Forced fumbles'),
  sc('passesDefended', 'PD', 'Passes defended'), FP_COL,
];
const STAT_K: StatCol[] = [
  G_COL, sc('fgMade', 'FG', 'Field goals made / tried', 'fg'),
  sc('fgLong', 'Long', 'Longest field goal'), sc('xpMade', 'XP', 'Extra points made / tried', 'xp'), FP_COL,
];

/** The prior-season stat columns shown for a position chip. */
export function statColsFor(pos: string): StatCol[] {
  switch (pos) {
    case 'QB': return STAT_QB;
    case 'RB': return STAT_RB;
    case 'WR': case 'TE': return STAT_REC;
    case 'DT': case 'DE': case 'LB': case 'CB': case 'S': case 'DL': case 'DB': return STAT_IDP;
    case 'K': case 'PK': return STAT_K;
    default: return STAT_ALL;
  }
}

const FIXED_KEYS = new Set<BoardKey>(['name', 'team', 'depth', 'season', 'dynasty', 'scouting', 'games']);

/** Keeps the current sort when the new position chip still shows that column, else returns to Dynasty. */
export function orderForPosition(order: BoardOrder, pos: string): BoardOrder {
  if (FIXED_KEYS.has(order.key) || statColsFor(pos).some(c => c.key === order.key)) return order;
  return { key: 'dynasty', asc: false };
}

function statValue(s: DraftStats | undefined, key: StatKey): number | undefined {
  if (!s) return undefined;
  return key === 'statGames' ? s.games : s[key];
}

function formatStat(s: DraftStats | undefined, col: StatCol): string {
  if (!s) return '—';
  if (col.fmt === 'fg') {
    return s.fgMade !== undefined && s.fgAtt !== undefined ? `${s.fgMade}/${s.fgAtt}` : '—';
  }
  if (col.fmt === 'xp') {
    return s.xpMade !== undefined && s.xpAtt !== undefined ? `${s.xpMade}/${s.xpAtt}` : '—';
  }
  const v = statValue(s, col.key);
  if (v === undefined) return '—';
  return col.fmt === 'dec' ? v.toFixed(1) : v.toLocaleString('en-US');
}

type SortDraft = Pick<Draft, 'values' | 'ranks' | 'depth' | 'stats'>;

function pick(p: Player, draft: SortDraft, key: BoardKey): number | string | undefined {
  if (key === 'name') return p.name;
  if (key === 'team') return p.team;
  if (key === 'depth') return draft.depth?.[p.id]?.rank;
  if (key === 'season' || key === 'dynasty' || key === 'scouting' || key === 'games') {
    return draft.values?.[p.id]?.[key];
  }
  return statValue(draft.stats?.[p.id], key);
}

/** The rows in the order chosen. Missing values sort last whichever way the sort runs; with no
 * engine values at all, Season and Dynasty fall back to the server's ranking order. */
export function sortBoard(rows: Player[], draft: SortDraft, order: BoardOrder): Player[] {
  const { key, asc } = order;
  const rank = !draft.values && (key === 'season' || key === 'dynasty') ? draft.ranks?.[key] : undefined;
  const at = rank && new Map(rank.map((id, i) => [id, i]));
  return [...rows].sort((a, b) => {
    if (at) {
      return ((at.get(a.id) ?? Infinity) - (at.get(b.id) ?? Infinity)) * (asc ? -1 : 1)
        || a.name.localeCompare(b.name);
    }
    const x = pick(a, draft, key), y = pick(b, draft, key);
    if (x === undefined || y === undefined) {
      return x === y ? a.name.localeCompare(b.name) : x === undefined ? 1 : -1;
    }
    const c = typeof x === 'string' ? x.localeCompare(String(y)) : x - Number(y);
    return (asc ? c : -c) || a.name.localeCompare(b.name);
  });
}

export function DraftBoardTable({ rows, draft, pos = 'All', order, setOrder, queue, owner, staged,
  queueOne, stage, card, drag }: { rows: Player[]; draft: Draft; pos?: string; order: BoardOrder;
  setOrder(o: BoardOrder): void; queue?: string[]; owner: boolean; staged?: string;
  queueOne(id: string): void; stage(id: string): void; card(id: string): void;
  drag(e: DragEvent, id: string): void }) {
  const head = (c: Col, i = 0, group = false) => <th key={c.key}
    className={`${c.num ? 'n' : ''}${group && i === 0 ? ' gd' : ''}`} title={c.tip}
    aria-sort={order.key === c.key ? order.asc ? 'ascending' : 'descending' : 'none'}>
    <HQAct className={`sorth${order.key === c.key ? ' on' : ''}`} label={`Sort by ${c.label}`}
      onAction={() => setOrder(order.key === c.key ? { key: c.key, asc: !order.asc }
        : { key: c.key, asc: Boolean(c.ascFirst) })}>
      {c.label}{order.key === c.key ? order.asc ? ' ▲' : ' ▼' : ''}</HQAct></th>;
  const hasDepth = Boolean(draft.depth);
  const hasStats = Boolean(draft.stats);
  const engine = Boolean(draft.values);
  const statCols = hasStats ? statColsFor(pos) : [];
  const engCols = engine ? ENGINE : [];
  const statsTitle = `${draft.statsSeason ?? 2025} stats${pos === 'All' ? '' : ` · ${pos}`}`;
  return <div className="dbw"><table className="dbt">
    <thead>
      <tr className="grp"><th colSpan={hasDepth ? 5 : 4}>Player</th>
        {hasStats && <th colSpan={statCols.length} className="gd">{statsTitle}</th>}
        {engine && <th colSpan={4} className="gd">Our engine</th>}
        <th className="gd" /></tr>
      <tr><th className="n">#</th><th>Pos</th>{PLAYER.map(c => head(c))}
        {hasDepth && head(DEPTH)}
        {statCols.map((c, i) => head(c, i, true))}
        {engCols.map((c, i) => head(c, i, true))}
        <th className="gd" /></tr>
    </thead>
    <tbody>{rows.map((p, i) => {
      const v = draft.values?.[p.id];
      const d = draft.depth?.[p.id];
      const s = draft.stats?.[p.id];
      return <tr key={p.id} draggable={owner && Boolean(queue)} onDragStart={e => drag(e, p.id)}
        className={staged === p.id ? 'staged' : undefined}>
        <td className="n m">{i + 1}</td><td><span className="pos">{p.position}</span></td>
        <td className="nm"><HQAct className="lk" title="Open the scouting card" onAction={() => card(p.id)}>
          {p.name}</HQAct></td>
        <td className="m">{p.team}</td>
        {hasDepth && <td>{d ? <span className={`dep s${Math.min(d.rank, 3)}`}>{d.pos}{d.rank}</span>
          : <span className="m">—</span>}</td>}
        {statCols.map((c, j) => {
          const txt = formatStat(s, c);
          return <td key={c.key} className={`n${j === 0 ? ' gd' : ''}${txt === '—' ? ' m' : ''}`}>
            {txt}</td>;
        })}
        {engine && <><td className="n gd">{v ? v.season.toFixed(1) : '—'}</td>
          <td className="n">{v ? <><i className="vb" style={{ width: Math.min(48, v.dynasty * 1.6) }} />
            {v.dynasty.toFixed(1)}</> : '—'}</td>
          <td className="n">{v ? v.scouting : '—'}</td>
          <td className="n">{v ? Math.round(v.games) : '—'}</td></>}
        <td className="gd acts">{queue?.includes(p.id) ? <span className="tag">QUEUED</span>
          : <HQAct className="btn sm" disabled={!owner || !queue}
            title={!owner ? 'Only this franchise\'s owner keeps a queue' : undefined}
            onAction={() => queueOne(p.id)}>+ Queue</HQAct>}
          {owner && <HQAct className="btn sm" active={staged === p.id}
            title="Put this player in the draft bar" onAction={() => stage(p.id)}>Stage</HQAct>}</td>
      </tr>;
    })}</tbody>
  </table></div>;
}
