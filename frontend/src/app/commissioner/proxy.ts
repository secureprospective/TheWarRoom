import { array, choice, integer, object, text, timestamp } from '../data/parseValues';
import { parseControls, type Controls } from './controls';
import { parseJobs, type Jobs } from './jobs';
import { parseDigests, parseNotes, type Digests, type LeagueNotes } from './notes';
import { parsePeople, type People } from './people';
import { parseRules, type Rules } from './rules';
import { parsePreview } from './preview';
import { createReadQuery } from '../data/query';
import { footballFor, hostedWorkflow } from '../control/nativeApi';
import type { NativeRequest } from '../commands/native';
import { createReadSession } from '../data/session';

type Receipt = {
  entry: string; league: string; revision: number; recordedAt: string; message: string;
};
export type LedgerEntry = {
  id: string; who: string; what: string; why: string; when: string; gravity: string;
  // Where Go lets this principal reverse the entry, and who may read the reversal.
  undo: '' | 'league' | 'private'; replacedAt?: string;
};
export type Ledger = { league: string; name: string; revision: number; entries: LedgerEntry[] };
type NativeLeague = { id: string; name: string };
export type Port = {
  execute(body: string): Promise<unknown>;
  preview(body: string): Promise<unknown>;
  ledger(league: string): Promise<unknown>;
  leagues(): Promise<unknown>;
  rules(league: string): Promise<unknown>;
  people(league: string): Promise<unknown>;
  jobs(league: string): Promise<unknown>;
  controls(): Promise<unknown>;
  notices(league: string): Promise<unknown>;
  digests(league: string): Promise<unknown>;
};


const unavailable = async (): Promise<never> => {
  throw new Error('The league ledger requires the desktop app.');
};
// A change goes to the league server as a workflow request: the same body the desktop sent, previewed or
// executed. The hosted reply's data is the preview or the receipt.
const hostedChange = (mode: 'preview' | 'execute') => async (body: string): Promise<unknown> => {
  const sent = JSON.parse(body) as { command: string; league: string };
  const request = { command: sent.command, mode, arguments: sent } as NativeRequest;
  return (await hostedWorkflow(request, footballFor(sent.league))).data;
};
const live: Port = {
  execute: hostedChange('execute'), preview: hostedChange('preview'),
  ledger: unavailable, leagues: unavailable, rules: unavailable, people: unavailable,
  jobs: unavailable, controls: unavailable, notices: unavailable, digests: unavailable,
};
// A confirmed rollover receipt also carries the plan it applied, already reviewed in its preview.
export function parseReceipt(v: unknown): Receipt {
  const r = object(v, 'League receipt', ['entry', 'league', 'revision', 'recordedAt', 'message', 'plan']);
  return {
    entry: text(r.entry, 'Entry'), league: text(r.league, 'League'),
    revision: integer(r.revision, 'League version', 1), recordedAt: timestamp(r.recordedAt, 'Recorded time'),
    message: text(r.message, 'Receipt'),
  };
}
export function parseLedger(v: unknown): Ledger {
  const r = object(v, 'League ledger', ['league', 'name', 'revision', 'entries']);
  return {
    league: text(r.league, 'League'), name: text(r.name, 'League name'),
    revision: integer(r.revision, 'League version'),
    entries: array(r.entries, 'Entries', (v, p) => {
      const e = object(v, p, ['id', 'who', 'what', 'why', 'when', 'gravity', 'undo', 'replacedAt']);
      return {
        id: text(e.id, p), who: text(e.who, p), what: text(e.what, p), why: text(e.why, p),
        when: timestamp(e.when, p), gravity: text(e.gravity, p),
        replacedAt: e.replacedAt === undefined ? '' : timestamp(e.replacedAt, `${p}.replacedAt`),
        undo: choice(e.undo, `${p}.undo`, ['', 'league', 'private'] as const),
      };
    }),
  };
}
export function createProxy(port: Port) {
  return {
    execute: async (body: string) => parseReceipt(await port.execute(body)),
    preview: async (body: string) => parsePreview(await port.preview(body)),
    ledger: async (league: string) => parseLedger(await port.ledger(league)),
    rules: async (league: string) => parseRules(await port.rules(league)),
    people: async (league: string) => parsePeople(await port.people(league)),
    jobs: async (league: string) => parseJobs(await port.jobs(league)),
    controls: async () => parseControls(await port.controls()),
    notices: async (league: string) => parseNotes(await port.notices(league)),
    digests: async (league: string) => parseDigests(await port.digests(league)),
    leagues: async () => array(await port.leagues(), 'App leagues', (v, p): NativeLeague => {
      const r = object(v, p, ['id', 'name']);
      return { id: text(r.id, p), name: text(r.name, p) };
    }),
  };
}

// A form is told apart by its command, so the registry command needs no extra argument.
export function formOf(body: string): string {
  try {
    const sent = JSON.parse(body) as { command?: string; args?: { entry?: string } };
    if (sent.command === 'commish.league.create') return 'create';
    if (sent.command === 'commish.rules.set') return 'rule';
    if (sent.command === 'commish.correction.revert') return `undo:${sent.args?.entry ?? ''}`;
    if (sent.command === 'commish.notice.publish') return 'notice';
    if (sent.command === 'commish.whatsnew.post') return 'note';
    if (sent.command?.startsWith('draft.')) return sent.command;
    return sent.command?.startsWith('commish.role.') ? 'role' : sent.command ?? 'other';
  } catch {
    return 'other';
  }
}
export const staleWords = 'The league changed while you were editing; review and confirm again.';
// Go words a stale league version as "reread before changing it".
const isStale = (message: string) => message.includes('reread before changing it');
export const refusalText = (cause: unknown) =>
  (cause instanceof Error ? cause.message : String(cause)).replace(/^Error: /, '');

type Outcome =
  | { status: 'idle' }
  | { status: 'sending'; form: string }
  | { status: 'done'; form: string; receipt: Receipt }
  | { status: 'refused'; form: string; message: string };
type LeagueState = {
  choices: NativeLeague[]; selected: string; ledger?: Ledger; rules?: Rules; people?: People;
  // The jobs and the control list are read apart from the rest: if either fails, the screens still work
  // and the landing says what it could not read.
  jobs?: Jobs; controls?: Controls; landingError: string;
  // The notices and digests are read apart too, so the rules and the ledger never wait on them.
  notes?: LeagueNotes; digests?: Digests; opsError: string;
  error: string; pending: boolean; outcome: Outcome;
};
// One state serves the picker, the three readings and every form, so a receipt reloads them together.
// The held readings are one shared registry query keyed by the selected league; forms stay outside it.
export function createLeagueState(proxy = createProxy(live)) {
  const readings = { ledger: undefined, rules: undefined, people: undefined, jobs: undefined,
    notes: undefined, digests: undefined };
  const query = createReadQuery('commissioner.TargetCommissionerLedger', {
    initial: (): Omit<LeagueState, 'pending' | 'error'> => ({
      choices: [], selected: '', landingError: '', opsError: '', outcome: { status: 'idle' } }),
    companions: ['commissioner.TargetCommissionerRules', 'commissioner.TargetCommissionerPeople',
      'commissioner.TargetCommissionerJobs', 'commissioner.TargetCommissionerNotices',
      'commissioner.TargetCommissionerDigests'],
    read: async (selected: string) => {
      const [core, landing, ops] = await Promise.all([
        readCore(selected), readLanding(selected), readOps(selected)]);
      return { ...core, ...landing, ...ops };
    },
    accept: bundle => bundle,
    // A league that is gone, or a picker that cannot be read, leaves no readings behind.
    failure: cause => {
      query.set(readings);
      return String(cause);
    },
  });
  const store = query.store;
  store.setState({ pending: true });
  // The control list does not depend on the league, so it is read once.
  async function readLanding(selected: string) {
    type Landing = Pick<LeagueState, 'jobs' | 'controls' | 'landingError'>;
    const landing: Landing = { jobs: undefined, landingError: '' };
    const failed: string[] = [];
    const [jobs, controls] = await Promise.allSettled([
      selected ? proxy.jobs(selected) : Promise.resolve(undefined),
      store.getState().controls ?? proxy.controls()]);
    if (jobs.status === 'fulfilled') landing.jobs = jobs.value;
    else failed.push(`the jobs (${refusalText(jobs.reason)})`);
    if (controls.status === 'fulfilled') landing.controls = controls.value;
    else failed.push(`the list of controls (${refusalText(controls.reason)})`);
    if (failed.length > 0) landing.landingError = `The league page could not read ${failed.join(' or ')}.`;
    return landing;
  }
  async function readOps(selected: string) {
    type Ops = Pick<LeagueState, 'notes' | 'digests' | 'opsError'>;
    const ops: Ops = { notes: undefined, digests: undefined, opsError: '' };
    if (!selected) return ops;
    const [notes, digests] = await Promise.allSettled([proxy.notices(selected), proxy.digests(selected)]);
    const failed: string[] = [];
    if (notes.status === 'fulfilled') ops.notes = notes.value;
    else failed.push(`the league notices (${refusalText(notes.reason)})`);
    if (digests.status === 'fulfilled') ops.digests = digests.value;
    else failed.push(`the digest of changes (${refusalText(digests.reason)})`);
    if (failed.length > 0) ops.opsError = `The league page could not read ${failed.join(' or ')}.`;
    return ops;
  }
  async function readCore(selected: string) {
    type Core = Pick<LeagueState, 'ledger' | 'rules' | 'people' | 'error'>;
    const core: Core = { ledger: undefined, rules: undefined, people: undefined, error: '' };
    if (!selected) return core;
    const [ledger, rules, people] = await Promise.allSettled([
      proxy.ledger(selected), proxy.rules(selected), proxy.people(selected)]);
    const failed: string[] = [];
    if (ledger.status === 'fulfilled') core.ledger = ledger.value;
    else failed.push(`the ledger (${refusalText(ledger.reason)})`);
    if (rules.status === 'fulfilled') core.rules = rules.value;
    else failed.push(`the league rules (${refusalText(rules.reason)})`);
    if (people.status === 'fulfilled') core.people = people.value;
    else failed.push(`the people (${refusalText(people.reason)})`);
    if (failed.length > 0) core.error = `This league could not be read: ${failed.join(', ')}.`;
    return core;
  }
  // The picker is read first and kept even when one league cannot be read, so the commissioner can still
  // choose another league or fix this one; each reading that failed is named. The query samples the league
  // only for its current request, so a superseded choice never publishes its picker or starts its readings.
  async function choose(league?: string) {
    const was = store.getState().selected;
    if (league !== undefined && league !== was) store.setState(readings);
    let choices: NativeLeague[] = [];
    let selected = '';
    await query.load(() => {
      store.setState({ choices, selected });
      return [selected];
    }, { before: async () => {
      choices = await proxy.leagues();
      selected = league ?? (was || choices[0]?.id || '');
      if (selected && !choices.some(choice => choice.id === selected))
        throw new Error('This app league is no longer available. Choose another league.');
    } });
  }
  async function execute(body: string) {
    const form = formOf(body);
    store.setState({ outcome: { status: 'sending', form } });
    try {
      const receipt = await proxy.execute(body);
      store.setState({ outcome: { status: 'done', form, receipt } });
      // The change is recorded; the league readings this state shows follow it. A screen with its own
      // readings (the hosted draft room) never chose a league here, so nothing is reread and no failed reread
      // shows as an error (Lab 11-30: "The league ledger requires the desktop app" after a pause).
      if (store.getState().selected) await choose(receipt.league).catch(() => undefined);
      return receipt;
    } catch (cause) {
      const stale = isStale(refusalText(cause));
      const existingForm = ['rule', 'role', 'create', 'notice', 'note'].includes(form) ||
        form.startsWith('undo:');
      const message = stale && existingForm ? staleWords : refusalText(cause);
      store.setState({ outcome: { status: 'refused', form, message } });
      if (stale) await choose();
      throw new Error(message);
    }
  }
  // A seat is one read session: another seat may see other leagues, roles and controls, so its sign-in
  // clears the old seat's readings and fences their replies, then rereads the same league as before.
  const seat = createReadSession();
  seat.join(query, 'private');
  async function changeSeat() {
    const was = store.getState().selected;
    seat.end();
    await choose(was);
  }
  const forget = () => store.setState({ outcome: { status: 'idle' } });
  return { choose, changeSeat, execute, forget, use: query.use, peek: store.getState };
}
export const leagueState = createLeagueState();
export const execute = leagueState.execute;

export type LedgerFilter = { person: string; kind: string; from: string; before: string };
export const readPreview = createProxy(live).preview;
