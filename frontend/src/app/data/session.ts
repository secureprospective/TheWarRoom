// Shared and private legacy views retain their existing end-of-session behavior.
type Member = { invalidate: () => void; reset: () => void };
export type SessionEnd = 'shared' | 'private';
export type ReadIdentity = {
  serverId: string; serverEpoch: string; accountId: string; authGeneration: string;
  league: string; view: string; season?: number;
};
export type Dependency = {
  kind: 'league' | 'team' | 'scores' | 'values' | 'clock';
  franchise?: string; season?: number; week?: number; run?: string;
};
export type ReadTopic = Dependency & { league: string; version: string };
export type ReadTags = {
  serverEpoch: string; league: Record<string, string>; football: string; live: string; values: string;
};
export type TaggedReply<T> = { tags: ReadTags } & ({ data: T; unchanged?: false } | { unchanged: true });
export type Retention = { policy: 'memory' | 'persist'; public?: boolean };
export type PublicStorage = {
  get: (key: string) => Promise<string | undefined>;
  put: (key: string, value: string) => Promise<void>;
  remove: (key: string) => Promise<void>;
  retainScope?: (serverId: string, league: string) => Promise<void>;
};
type ReadSpec<T> = Retention & {
  dependencies: Dependency[];
  read: (known?: ReadTags) => Promise<TaggedReply<T>>;
  decode?: (value: unknown) => T;
};
type Entry = Retention & {
  key: string; context: string; serverId: string; serverEpoch: string; league: string;
  publicKey: string; dependencies: Dependency[]; stale: boolean; serial: number; bytes: number;
  hasValue: boolean; value?: unknown; tags?: ReadTags; flight?: Promise<unknown>;
};
type KeyMeta = { serverId: string; serverEpoch: string; league: string; publicKey: string };

function estimateBytes(value: unknown, seen = new WeakSet<object>()): number {
  if (value === null || value === undefined) return 4;
  const kind = typeof value;
  if (kind === 'string') return (value as string).length * 2;
  if (kind === 'number' || kind === 'boolean') return 8;
  if (kind !== 'object') return 8;
  const obj = value as object;
  if (seen.has(obj)) return 0;
  seen.add(obj);
  if (Array.isArray(obj)) {
    let total = 16;
    for (let i = 0; i < obj.length; i++) total += estimateBytes(obj[i], seen);
    return total;
  }
  let total = 16;
  for (const [k, v] of Object.entries(obj)) {
    total += k.length * 2 + estimateBytes(v, seen);
  }
  return total;
}

function fallbackMeta(key: string): KeyMeta {
  try {
    const parts = JSON.parse(key) as unknown[];
    if (Array.isArray(parts) && parts.length >= 9) {
      return {
        serverId: String(parts[0] ?? ''),
        serverEpoch: String(parts[1] ?? ''),
        league: String(parts[4] ?? ''),
        publicKey: JSON.stringify([parts[0], parts[1], parts[4], parts[6], parts[7], parts[8]]),
      };
    }
  } catch { /* Non-JSON test key falls back to its raw string. */ }
  return { serverId: '', serverEpoch: '', league: '', publicKey: key };
}

export function normalized(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(normalized);
  if (value !== null && typeof value === 'object') return Object.fromEntries(Object.entries(value)
    .filter(([, item]) => item !== undefined).sort(([a], [b]) => a.localeCompare(b))
    .map(([key, item]) => [key, normalized(item)]));
  return value;
}

// The wire scope spelling is kind[:franchise|season[:week]|run]. Omitted fields are wildcards
// for dependency matching, not additional version counters.
export function topicKey(topic: Dependency): string {
  return [topic.kind, topic.franchise, topic.season, topic.week, topic.run]
    .filter(value => value !== undefined).join(':');
}
function matches(dependency: Dependency, topic: Dependency): boolean {
  return dependency.kind === topic.kind && (['franchise', 'season', 'week', 'run'] as const)
    .every(field => dependency[field] === undefined || topic[field] === undefined
      || dependency[field] === topic[field]);
}
function validTags(value: unknown): value is ReadTags {
  if (!value || typeof value !== 'object') return false;
  const tags = value as ReadTags;
  return ['serverEpoch', 'football', 'live', 'values'].every(key =>
    typeof tags[key as keyof ReadTags] === 'string') && !!tags.league
    && typeof tags.league === 'object' && !Array.isArray(tags.league)
    && Object.values(tags.league).every(version => typeof version === 'string' && /^\d+$/.test(version));
}
export class RejectedRead extends Error {
  constructor() { super('Read superseded by session or topic change'); }
}

export function createReadSession(options: {
  identity?: ReadIdentity; storage?: PublicStorage; maxEntries?: number; maxBytes?: number;
} = {}) {
  const members = new Map<Member, SessionEnd>();
  const entries = new Map<string, Entry>();
  const keyMeta = new Map<string, KeyMeta>();
  const watchers = new Map<string, Set<(ended?: boolean) => void>>();
  const versions = new Map<string, ReadTopic>();
  const encoder = new TextEncoder();
  let identity = options.identity ? { ...options.identity } : undefined;
  let identityContext = identity ? JSON.stringify(normalized(identity)) : '';
  let generation = 0;
  const maxEntries = options.maxEntries ?? 32;
  const maxBytes = options.maxBytes ?? 4 * 1024 * 1024;
  const ignore = () => undefined;
  function remove(entry: Entry) {
    entries.delete(entry.key);
    keyMeta.delete(entry.key);
    if (entry.policy === 'persist' && entry.public) void options.storage?.remove(entry.key).catch(ignore);
  }
  function trim() {
    let bytes = [...entries.values()].reduce((sum, entry) => sum + entry.bytes, 0);
    for (const entry of entries.values()) {
      if (entries.size <= maxEntries && bytes <= maxBytes) break;
      bytes -= entry.bytes;
      remove(entry);
    }
  }
  function current(entry: Entry, tags: ReadTags) {
    return tags.serverEpoch === identity?.serverEpoch && [...versions.values()].every(topic =>
      !entry.dependencies.some(dependency => matches(dependency, topic))
      || BigInt(tags.league[topicKey(topic)] ?? '-1') >= BigInt(topic.version));
  }
  function markStale(entry: Entry) {
    entry.stale = true;
    entry.serial++;
    if (entry.policy === 'persist' && entry.public) void options.storage?.remove(entry.key).catch(ignore);
  }
  function observe(tags: ReadTags) {
    for (const [key, version] of Object.entries(tags.league)) {
      const [kind, scope, week] = key.split(':');
      if (!['league', 'team', 'scores', 'values', 'clock'].includes(kind)) continue;
      const topic: ReadTopic = { kind: kind as Dependency['kind'], league: identity!.league, version };
      if (kind === 'team') topic.franchise = scope;
      else if (kind === 'values') topic.run = scope;
      else if (scope !== undefined) {
        if (!/^\d+$/.test(scope) || (week !== undefined && !/^\d+$/.test(week))) continue;
        topic.season = Number(scope);
        if (week !== undefined) topic.week = Number(week);
      }
      if (BigInt(version) > BigInt(versions.get(key)?.version ?? '-1')) versions.set(key, topic);
    }
  }
  function endSession(_reason: string = 'session ended') {
    generation++;
    identity = undefined;
    identityContext = '';
    versions.clear();
    for (const entry of entries.values()) {
      entry.serial++;
      if (!entry.public) remove(entry);
    }
    for (const listeners of watchers.values()) for (const notify of [...listeners]) notify(true);
    for (const [query, end] of [...members]) {
      if (end === 'private') query.reset();
      else query.invalidate();
    }
  }
  return {
    join(query: Member, end: SessionEnd) {
      members.set(query, end);
      return () => { members.delete(query); };
    },
    end: endSession, endSession,
    setIdentity(next: ReadIdentity) {
      const nextContext = JSON.stringify(normalized(next));
      if (identityContext === nextContext) return;
      // Learning the first epoch establishes provenance, not a different signed-in identity.
      if (identity?.serverEpoch === '' && next.serverEpoch
        && JSON.stringify(normalized({ ...identity, serverEpoch: next.serverEpoch })) === nextContext) {
        identity = { ...next };
        identityContext = nextContext;
        for (const entry of entries.values()) {
          entry.context = nextContext;
          entry.serverEpoch = next.serverEpoch;
          markStale(entry);
        }
        return;
      }
      for (const entry of entries.values()) {
        if (entry.public && (entry.serverId !== next.serverId || entry.league !== next.league
          || entry.serverEpoch !== next.serverEpoch)) remove(entry);
      }
      void options.storage?.retainScope?.(next.serverId, next.league).catch(ignore);
      endSession('identity changed');
      identity = { ...next };
      identityContext = nextContext;
    },
    key(command: string, schemaVersion: string, args: unknown) {
      if (!identity) throw new RejectedRead();
      const id = identity;
      const normArgs = normalized(args);
      const season = id.season ?? null;
      const versioned = `${command}@${schemaVersion}`;
      const fullKey = JSON.stringify([id.serverId, id.serverEpoch, id.accountId, id.authGeneration,
        id.league, id.view, season, versioned, normArgs]);
      const publicKey = JSON.stringify([id.serverId, id.serverEpoch, id.league, season, versioned, normArgs]);
      keyMeta.set(fullKey, {
        serverId: id.serverId, serverEpoch: id.serverEpoch, league: id.league, publicKey,
      });
      return fullKey;
    },
    watch(key: string, notify: (ended?: boolean) => void) {
      let held = watchers.get(key);
      if (!held) { held = new Set(); watchers.set(key, held); }
      held.add(notify);
      const listeners = held;
      return () => { listeners.delete(notify); if (!listeners.size) watchers.delete(key); };
    },
    invalidate(key: string) { const entry = entries.get(key); if (entry) markStale(entry); },
    drop(key: string) { const entry = entries.get(key); if (entry) remove(entry); },
    applyTopics(topics: ReadTopic[]) {
      const changed = topics.filter(topic => topic.league === identity?.league
        && /^\d+$/.test(topic.version)
        && BigInt(topic.version) > BigInt(versions.get(topicKey(topic))?.version ?? '-1'));
      for (const topic of changed) {
        const previous = versions.get(topicKey(topic));
        if (!previous || BigInt(topic.version) > BigInt(previous.version)) {
          versions.set(topicKey(topic), topic);
        }
      }
      const stale = [...entries.values()].filter(entry =>
        entry.context === identityContext && changed.some(topic =>
          entry.dependencies.some(dependency => matches(dependency, topic))));
      for (const entry of stale) markStale(entry);
      for (const entry of stale) for (const notify of [...(watchers.get(entry.key) ?? [])]) notify();
    },
    async read<T>(key: string, spec: ReadSpec<T>): Promise<T> {
      if (!identity) throw new RejectedRead();
      let entry = entries.get(key);
      if (!entry) {
        const meta = keyMeta.get(key) ?? fallbackMeta(key);
        entry = { key, ...spec, context: identityContext,
          serverId: meta.serverId || identity.serverId,
          serverEpoch: meta.serverEpoch || identity.serverEpoch,
          league: meta.league || identity.league,
          publicKey: meta.publicKey,
          dependencies: spec.dependencies.map(item => ({ ...item })),
          stale: true, serial: 0, bytes: 0, hasValue: false };
        entries.set(key, entry);
        trim();
      }
      if (spec.public && !entry.hasValue) {
        const target = entry.publicKey;
        const reusable = [...entries.values()].find(other =>
          other !== entry && other.public && !other.stale && other.hasValue && other.publicKey === target);
        if (reusable) Object.assign(entry, { value: reusable.value, tags: reusable.tags,
          hasValue: true, stale: false, bytes: reusable.bytes });
      }
      const held = entry;
      entries.delete(key);
      entries.set(key, held);
      if (held.flight) return held.flight as Promise<T>;
      if (!held.stale && held.hasValue) return held.value as T;
      const started = generation;
      const serial = held.serial;
      const allowed = () => started === generation;
      const run = async () => {
        if (!held.hasValue && spec.policy === 'persist' && spec.public && spec.decode) {
          try {
            const raw = await options.storage?.get(key);
            if (raw) {
              const saved = JSON.parse(raw);
              if (saved.schema === 1 && validTags(saved.tags) && current(held, saved.tags)
                && allowed() && serial === held.serial) {
                held.value = spec.decode(saved.data);
                held.tags = saved.tags;
                held.hasValue = true;
                held.stale = false;
                held.bytes = encoder.encode(key + raw).byteLength;
                observe(saved.tags);
                trim();
              }
            }
          } catch { /* Optional public storage never prevents an online read. */ }
        }
        if (!allowed()) throw new RejectedRead();
        if (!held.stale && held.hasValue) return held.value as T;
        const reply = await spec.read(held.tags);
        if (!allowed() || !validTags(reply.tags) || !current(held, reply.tags)) throw new RejectedRead();
        if (reply.unchanged && !held.hasValue) throw new Error('Unchanged read has no held data');
        const value = reply.unchanged ? held.value as T : reply.data;
        const shouldPersist = held.policy === 'persist' && held.public;
        const saved = shouldPersist
          ? JSON.stringify({ schema: 1, tags: reply.tags, data: value })
          : undefined;
        held.value = value;
        held.tags = reply.tags;
        observe(reply.tags);
        held.hasValue = true;
        held.stale = false;
        held.bytes = saved !== undefined
          ? encoder.encode(key + saved).byteLength
          : key.length * 2 + estimateBytes(reply.tags) + estimateBytes(value);
        trim();
        if (allowed() && entries.get(key) === held && shouldPersist && saved !== undefined) {
          await options.storage?.put(key, saved).catch(ignore);
          if (!allowed()) await options.storage?.remove(key).catch(ignore);
        }
        if (!allowed() || !current(held, reply.tags)) throw new RejectedRead();
        return value;
      };
      const flight = run();
      held.flight = flight;
      try { return await flight; } finally { if (held.flight === flight) held.flight = undefined; }
    },
  };
}
export type ReadSession = ReturnType<typeof createReadSession>;
