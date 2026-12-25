// @vitest-environment jsdom
import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import https from 'node:https';
import os from 'node:os';
import path from 'node:path';
import readline from 'node:readline';
import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest';
import type { Snapshot } from '../data/contract';
import type { ReadTopic } from '../data/session';
import type { WarRoomContext } from './warroomReads';

type HarnessInfo = {
  url: string;
  host: string;
  ca: string;
  league: string;
  commissioner: { username: string; password: string; code: string };
};

type CapFranchise = {
  franchise: string;
  salaryCents: number | null;
  roomCents: number | null;
  committedCents: number | null;
  contracts?: Array<{ player: string; years: Array<{ season: number; amountCents: number }> }>;
};

type RosterFranchise = { franchise: string; counted: number; fits: boolean; words: string };

const repoRoot = path.resolve(__dirname, '../../../..');
const READY_PREFIX = 'E2E_READY ';
const OPEN_STREAMS = new Set<() => void>();

function waitForExit(child: ChildProcess, timeoutMs: number): Promise<void> {
  if (child.exitCode !== null || child.signalCode !== null) return Promise.resolve();
  return new Promise(resolve => {
    const timer = setTimeout(() => {
      try {
        child.kill('SIGTERM');
      } catch {
        // Already exited.
      }
      resolve();
    }, timeoutMs);
    child.once('exit', () => {
      clearTimeout(timer);
      resolve();
    });
  });
}

function createHttpsFetchShim(harness: HarnessInfo) {
  const base = new URL(harness.url);
  const cookies = new Map<string, string>();

  const storeCookies = (raw: string | string[] | undefined) => {
    const list = raw === undefined ? [] : Array.isArray(raw) ? raw : [raw];
    for (const entry of list) {
      const pair = entry.split(';')[0]?.trim() ?? '';
      const eq = pair.indexOf('=');
      if (eq <= 0) continue;
      const name = pair.slice(0, eq).trim();
      const val = pair.slice(eq + 1).trim();
      if (!val) cookies.delete(name);
      else cookies.set(name, val);
    }
  };

  const cookieHeader = () =>
    [...cookies.entries()].map(([name, val]) => `${name}=${val}`).join('; ');

  const shim: typeof fetch = (input, init) => {
    const rawUrl = typeof input === 'string'
      ? input
      : input instanceof URL
        ? input.toString()
        : input.url;
    const method = (init?.method ?? (input instanceof Request ? input.method : 'GET')).toUpperCase();
    const target = rawUrl.startsWith('/') ? new URL(rawUrl, base) : new URL(rawUrl);
    if (target.hostname === harness.host) {
      target.hostname = base.hostname;
      target.port = base.port;
    }

    const headers: Record<string, string> = {};
    const incoming = new Headers(init?.headers ?? (input instanceof Request ? input.headers : undefined));
    incoming.forEach((value, key) => {
      headers[key] = value;
    });
    headers['Host'] = harness.host;
    if (method !== 'GET' && method !== 'HEAD') {
      headers['Origin'] = `https://${harness.host}`;
    } else {
      delete headers['origin'];
      delete headers['Origin'];
    }
    const jar = cookieHeader();
    if (jar) headers['Cookie'] = jar;

    const signal = init?.signal ?? undefined;

    return new Promise<Response>((resolve, reject) => {
      if (signal?.aborted) {
        reject(new DOMException('The operation was aborted.', 'AbortError'));
        return;
      }

      const req = https.request(
        {
          protocol: 'https:',
          hostname: target.hostname,
          port: target.port || 443,
          path: target.pathname + target.search,
          method,
          headers,
          ca: harness.ca,
          servername: harness.host,
        },
        res => {
          storeCookies(res.headers['set-cookie']);
          const respHeaders = new Headers();
          for (const [k, v] of Object.entries(res.headers)) {
            if (v === undefined) continue;
            if (Array.isArray(v)) {
              for (const item of v) respHeaders.append(k, item);
            } else {
              respHeaders.set(k, v);
            }
          }
          const status = res.statusCode ?? 500;
          const isNoBody = status === 204 || status === 205 || status === 304;
          const isSSE = (respHeaders.get('content-type') ?? '').includes('text/event-stream');

          if (isNoBody) {
            res.resume();
            resolve(new Response(null, {
              status,
              statusText: res.statusMessage ?? '',
              headers: respHeaders,
            }));
            return;
          }

          const cleanup = () => {
            OPEN_STREAMS.delete(abortReq);
            signal?.removeEventListener('abort', abortReq);
          };
          const abortReq = () => {
            cleanup();
            res.destroy();
            req.destroy();
          };
          OPEN_STREAMS.add(abortReq);
          signal?.addEventListener('abort', abortReq, { once: true });

          if (isSSE) {
            const stream = new ReadableStream<Uint8Array>({
              start(controller) {
                res.on('data', (chunk: Buffer) => {
                  try {
                    controller.enqueue(new Uint8Array(chunk));
                  } catch {
                    abortReq();
                  }
                });
                res.on('end', () => {
                  cleanup();
                  try {
                    controller.close();
                  } catch {
                    // Already closed.
                  }
                });
                res.on('error', err => {
                  cleanup();
                  try {
                    controller.error(err);
                  } catch {
                    // Already closed.
                  }
                });
              },
              cancel() {
                abortReq();
              },
            });
            resolve(new Response(stream, {
              status,
              statusText: res.statusMessage ?? '',
              headers: respHeaders,
            }));
            return;
          }

          const chunks: Buffer[] = [];
          res.on('data', (chunk: Buffer) => chunks.push(chunk));
          res.on('end', () => {
            cleanup();
            const body = Buffer.concat(chunks);
            resolve(new Response(body, {
              status,
              statusText: res.statusMessage ?? '',
              headers: respHeaders,
            }));
          });
          res.on('error', err => {
            cleanup();
            reject(err);
          });
        },
      );

      const onAbort = () => {
        req.destroy(new DOMException('The operation was aborted.', 'AbortError'));
      };
      signal?.addEventListener('abort', onAbort, { once: true });
      req.once('close', () => signal?.removeEventListener('abort', onAbort));
      req.on('error', reject);

      if (init?.body !== undefined && init.body !== null) {
        req.write(typeof init.body === 'string' ? init.body : String(init.body));
      }
      req.end();
    });
  };

  return { shim, cookies };
}

async function waitFor<T>(
  probe: () => T | Promise<T>,
  check: (value: T) => boolean,
  label: string,
  timeoutMs = 15_000,
): Promise<T> {
  const deadline = Date.now() + timeoutMs;
  let last: unknown;
  while (Date.now() < deadline) {
    try {
      const value = await probe();
      if (check(value)) return value;
      last = value;
    } catch (err) {
      last = err;
    }
    await new Promise(r => setTimeout(r, 50));
  }
  throw new Error(`Timed out waiting for ${label}: ${String(last)}`);
}

function emptySnapshot(): Snapshot {
  const provenance = {
    source: 'e2e',
    freshness: { state: 'live' as const, fetchedAt: '0001-01-01T00:00:00Z', note: '' },
    kind: 'live' as const,
  };
  return {
    league: { value: { season: 2026, franchiseCount: 0 }, provenance },
    franchises: { value: [], provenance },
    rosters: { value: [], provenance },
    players: { value: [], provenance },
    eligibility: {
      players: {},
      feeds: { injuries: provenance, players: provenance, rosters: provenance },
    },
  };
}

describe('full-path E2E (React -> HTTPS Go server -> SQLite -> SSE -> screen)', () => {
  let child: ChildProcess | undefined;
  let binDir: string | undefined;
  let harness: HarnessInfo;
  let origFetch: typeof fetch;
  let jarCookies: Map<string, string>;

  beforeAll(async () => {
    origFetch = globalThis.fetch;
    const goBin = process.env.GO_BIN ?? 'go';
    binDir = fs.mkdtempSync(path.join(os.tmpdir(), 'twr-e2e-'));
    const binPath = path.join(binDir, 'serverhttp.test');
    execFileSync(goBin, ['test', '-c', '-o', binPath, './internal/serverhttp'], {
      cwd: repoRoot,
      env: process.env,
      stdio: 'pipe',
    });
    child = spawn(
      binPath,
      ['-test.v', '-test.run', '^TestE2EHarnessServer$'],
      {
        cwd: repoRoot,
        env: { ...process.env, TWR_E2E_HARNESS: '1' },
        stdio: ['pipe', 'pipe', 'pipe'],
      },
    );

    const stderrLines: string[] = [];
    const stderrReader = readline.createInterface({ input: child.stderr! });
    stderrReader.on('line', line => stderrLines.push(line));

    harness = await new Promise<HarnessInfo>((resolve, reject) => {
      const stdoutReader = readline.createInterface({ input: child!.stdout! });
      const timer = setTimeout(() => {
        reject(new Error(`Harness timed out. stderr:\n${stderrLines.join('\n')}`));
      }, 80_000);
      child!.once('error', err => {
        clearTimeout(timer);
        reject(err);
      });
      child!.once('exit', (code, sig) => {
        clearTimeout(timer);
        reject(new Error(`Harness exited early (${code}/${sig}). stderr:\n${stderrLines.join('\n')}`));
      });
      stdoutReader.on('line', line => {
        if (!line.startsWith(READY_PREFIX)) return;
        clearTimeout(timer);
        try {
          resolve(JSON.parse(line.slice(READY_PREFIX.length)) as HarnessInfo);
        } catch (err) {
          reject(err);
        }
      });
    });

    const { shim, cookies } = createHttpsFetchShim(harness);
    jarCookies = cookies;
    globalThis.fetch = shim;
  }, 90_000);

  afterAll(async () => {
    for (const closeStream of [...OPEN_STREAMS]) closeStream();
    OPEN_STREAMS.clear();
    globalThis.fetch = origFetch;
    if (child) {
      try {
        child.stdin?.end();
      } catch {
        // Already closed.
      }
      await waitForExit(child, 5_000);
    }
    if (binDir) {
      fs.rmSync(binDir, { recursive: true, force: true });
    }
  }, 15_000);

  it('signs in, drafts rookie 5001 via SSE refresh, updates cap/roster, persists on reload', async () => {
    (globalThis as Record<string, unknown>).IS_REACT_ACT_ENVIRONMENT = true;

    const mountHost = async () => {
      const React = await import('react');
      const { act } = React;
      const { createRoot } = await import('react-dom/client');
      const nativeApi = await import('../control/nativeApi');
      const hostedReads = await import('../data/hostedReads');
      const { parseHostedRoster } = await import('../commissioner/hostedReadings');
      const { hostedDraftPort } = await import('../draftroom/hostedPort');
      const { WarRoomDraft } = await import('./WarRoomDraft');

      const seenTopics: ReadTopic[] = [];
      const unsubscribe = hostedReads.onHostedTopics(topics => {
        seenTopics.push(...topics);
      });

      const draftPort = hostedDraftPort(nativeApi.hostedWorkflow);
      const context: WarRoomContext = {
        snapshot: emptySnapshot(),
        mine: 'franchise.01',
        week: 1,
        native: {
          embedded: true,
          league: harness.league,
          mine: 'franchise.01',
          sessionFranchise: 'franchise.01',
          port: nativeApi.hostedWorkflow,
          leave: () => {},
          week: 1,
        },
      };
      const hostEl = React.createElement(WarRoomDraft, { context, select: () => {} });

      const container = document.createElement('div');
      document.body.appendChild(container);
      const root = createRoot(container);

      const unmount = async () => {
        unsubscribe();
        await act(async () => {
          root.unmount();
        });
        container.remove();
      };

      return { act, nativeApi, hostedReads, parseHostedRoster, draftPort, hostEl, root,
        container, seenTopics, unmount };
    };

    const readChecks = async (
      hostedWorkflow: (typeof import('../control/nativeApi'))['hostedWorkflow'],
      parseRoster: (typeof import('../commissioner/hostedReadings'))['parseHostedRoster'],
    ) => {
      const [capRes, rosterRes, assetsRes] = await Promise.all([
        hostedWorkflow({
          command: 'native.cap.check',
          mode: 'read',
          arguments: { league: harness.league, viewerZone: 'UTC' },
        }),
        hostedWorkflow({
          command: 'native.roster.check',
          mode: 'read',
          arguments: { league: harness.league },
        }),
        hostedWorkflow({
          command: 'native.assets.read',
          mode: 'read',
          arguments: { league: harness.league },
        }),
      ]);
      const capData = capRes.data as { franchises: CapFranchise[] };
      const rosterData = rosterRes.data as { franchises: RosterFranchise[] };
      const assets = parseRoster(assetsRes.data);
      const cap01 = capData.franchises.find(f => f.franchise === 'franchise.01');
      const roster01 = rosterData.franchises.find(f => f.franchise === 'franchise.01');
      const players01 = assets.players.filter(p => p.franchise === 'franchise.01');
      return { cap01, roster01, players01 };
    };

    // 1. Sign in via real POST /app/session with cookie + TOTP code.
    const app1 = await mountHost();
    const view1 = await app1.nativeApi.nativeAction(
      'login',
      harness.commissioner.username,
      harness.commissioner.password,
      harness.commissioner.code,
    );
    expect(view1.league).toBe(harness.league);
    expect(view1.franchise).toBe('franchise.01');
    expect(jarCookies.size).toBeGreaterThan(0);

    // 2. Read baseline cap/roster/assets and mount real <DraftRoom>.
    const base = await readChecks(app1.nativeApi.hostedWorkflow, app1.parseHostedRoster);
    expect(base.cap01).toBeDefined();
    expect(base.roster01).toBeDefined();
    expect(base.players01.some(p => p.id === '5001')).toBe(false);
    const baseCount = base.roster01!.counted;
    const baseSalary = base.cap01!.salaryCents ?? 0;

    await app1.act(async () => {
      app1.root.render(app1.hostEl);
    });

    await waitFor(
      () => app1.container.textContent ?? '',
      text => text.includes('Practice team 1') && text.includes('Practice rookie'),
      'initial draft room render',
    );

    const draftBefore = (await app1.draftPort.read({
      league: harness.league,
      season: 0,
      franchise: 'franchise.01',
      at: '0001-01-01T00:00:00Z',
    })) as { season: number; revision: number };

    const initialTopic = await waitFor(
      () => app1.seenTopics.find(t => t.kind === 'league'),
      Boolean,
      'initial SSE league topic',
    );
    app1.seenTopics.length = 0;

    // 3. Submit real draft.pick for rookie 5001 and wait for real SSE invalidation + UI update.
    await app1.draftPort.pick({
      league: harness.league,
      season: draftBefore.season,
      franchise: 'franchise.01',
      player: '5001',
      request: 'e2e-draft-pick-5001',
      expected: draftBefore.revision,
    });

    await waitFor(
      () => app1.seenTopics.some(t => t.kind === 'league' && t.version !== initialTopic!.version),
      Boolean,
      'post-pick SSE league invalidation topic',
    );

    await waitFor(
      () => app1.container.textContent ?? '',
      text => text.includes('On the clock: Practice team 2') && text.includes('Practice rookie'),
      'post-pick draft room UI update',
      5_000,
    );
    expect(app1.container.textContent ?? '').toContain('On the clock: Practice team 2');

    // 4. Verify cap & roster reflect the drafted rookie.
    const afterPick = await readChecks(app1.nativeApi.hostedWorkflow, app1.parseHostedRoster);
    expect(afterPick.roster01!.counted).toBe(baseCount + 1);
    expect(afterPick.players01.some(p => p.id === '5001')).toBe(true);
    const hasContract = afterPick.cap01!.contracts?.some(c => c.player === '5001') ?? false;
    const salaryChanged = (afterPick.cap01!.salaryCents ?? 0) !== baseSalary;
    expect(hasContract || salaryChanged).toBe(true);

    // 5. Full reload persistence: unmount, resetModules (keep cookie jar), re-import & verify.
    await app1.unmount();
    for (const closeStream of [...OPEN_STREAMS]) closeStream();
    OPEN_STREAMS.clear();
    vi.resetModules();

    const app2 = await mountHost();
    const view2 = await app2.nativeApi.nativeStartup();
    expect(view2.league).toBe(harness.league);
    expect(view2.franchise).toBe('franchise.01');

    await app2.act(async () => {
      app2.root.render(app2.hostEl);
    });

    await waitFor(
      () => app2.container.textContent ?? '',
      text => text.includes('On the clock: Practice team 2') && text.includes('Practice rookie'),
      'reloaded draft room UI',
    );

    const afterReload = await readChecks(app2.nativeApi.hostedWorkflow, app2.parseHostedRoster);
    expect(afterReload.roster01!.counted).toBe(baseCount + 1);
    expect(afterReload.players01.some(p => p.id === '5001')).toBe(true);
    const reloadedContract = afterReload.cap01!.contracts?.some(c => c.player === '5001') ?? false;
    const reloadedSalaryChanged = (afterReload.cap01!.salaryCents ?? 0) !== baseSalary;
    expect(reloadedContract || reloadedSalaryChanged).toBe(true);

    await app2.unmount();
  }, 30_000);
});
