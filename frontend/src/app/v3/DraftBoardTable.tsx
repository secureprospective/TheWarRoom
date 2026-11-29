// Draft room player board as a real table: one header row whose columns every row shares, so the
// columns line up by construction. Click a heading to sort; click it again to flip the order.
import type { DragEvent } from 'react';
import type { Draft, DraftValue, Player } from '../draftroom/draft';
import { HQAct } from '../shell/HQAct';

export type BoardKey = 'name' | 'team' | 'season' | 'dynasty' | 'scouting' | 'games';
export type BoardOrder = { key: BoardKey; asc: boolean };

type Col = { key: BoardKey; label: string; tip: string; num: boolean };
const PLAYER: Col[] = [
  { key: 'name', label: 'Player', tip: 'Player name. Click it to open his scouting card.', num: false },
  { key: 'team', label: 'Team', tip: 'His NFL team', num: false },
];
const ENGINE: Col[] = [
  { key: 'season', label: 'Season', tip: 'Our engine: league points per game this season', num: true },
  { key: 'dynasty', label: 'Dynasty', tip: 'Our engine: league points per game over his career from here',
    num: true },
  { key: 'scouting', label: 'Scouting', tip: 'Our engine: talent before production (draft slot, testing, '
    + 'college), 0 to 100', num: true },
  { key: 'games', label: 'Games', tip: 'Games behind the engine reading', num: true },
];

const pick = (p: Player, v: DraftValue | undefined, key: BoardKey): number | string | undefined =>
  key === 'name' ? p.name : key === 'team' ? p.team : v?.[key];

/** The rows in the order chosen. Players the engine did not score sort last whichever way it runs;
 * with no engine values at all, Season and Dynasty fall back to the server's ranking order. */
export function sortBoard(rows: Player[], draft: Pick<Draft, 'values' | 'ranks'>,
  order: BoardOrder): Player[] {
  const { key, asc } = order;
  const rank = !draft.values && (key === 'season' || key === 'dynasty') ? draft.ranks?.[key] : undefined;
  const at = rank && new Map(rank.map((id, i) => [id, i]));
  return [...rows].sort((a, b) => {
    if (at) return ((at.get(a.id) ?? Infinity) - (at.get(b.id) ?? Infinity)) * (asc ? -1 : 1)
      || a.name.localeCompare(b.name);
    const x = pick(a, draft.values?.[a.id], key), y = pick(b, draft.values?.[b.id], key);
    if (x === undefined || y === undefined)
      return x === y ? a.name.localeCompare(b.name) : x === undefined ? 1 : -1;
    const c = typeof x === 'string' ? x.localeCompare(String(y)) : x - Number(y);
    return (asc ? c : -c) || a.name.localeCompare(b.name);
  });
}

export function DraftBoardTable({ rows, draft, order, setOrder, queue, owner, staged, queueOne, stage, card,
  drag }: { rows: Player[]; draft: Draft; order: BoardOrder; setOrder(o: BoardOrder): void;
  queue?: string[]; owner: boolean; staged?: string; queueOne(id: string): void; stage(id: string): void;
  card(id: string): void; drag(e: DragEvent, id: string): void }) {
  const head = (c: Col, i = 0, group = false) => <th key={c.key}
    className={`${c.num ? 'n' : ''}${group && i === 0 ? ' gd' : ''}`} title={c.tip}
    aria-sort={order.key === c.key ? order.asc ? 'ascending' : 'descending' : 'none'}>
    <HQAct className={`sorth${order.key === c.key ? ' on' : ''}`} label={`Sort by ${c.label}`}
      onAction={() => setOrder(order.key === c.key ? { key: c.key, asc: !order.asc }
        : { key: c.key, asc: !c.num })}>
      {c.label}{order.key === c.key ? order.asc ? ' ▲' : ' ▼' : ''}</HQAct></th>;
  const engine = !!draft.values;
  const cols = engine ? ENGINE : [];
  return <div className="dbw"><table className="dbt">
    <thead>
      <tr className="grp"><th colSpan={4}>Player</th>
        {engine && <th colSpan={4} className="gd">Our engine</th>}
        <th className="gd" /></tr>
      <tr><th className="n">#</th><th>Pos</th>{PLAYER.map(c => head(c))}
        {cols.map((c, i) => head(c, i, true))}
        <th className="gd" /></tr>
    </thead>
    <tbody>{rows.map((p, i) => { const v = draft.values?.[p.id]; return <tr key={p.id}
      draggable={owner && !!queue} onDragStart={e => drag(e, p.id)}
      className={staged === p.id ? 'staged' : undefined}>
      <td className="n m">{i + 1}</td><td><span className="pos">{p.position}</span></td>
      <td className="nm"><HQAct className="lk" title="Open the scouting card" onAction={() => card(p.id)}>
        {p.name}</HQAct></td>
      <td className="m">{p.team}</td>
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
    </tr>; })}</tbody>
  </table></div>;
}

