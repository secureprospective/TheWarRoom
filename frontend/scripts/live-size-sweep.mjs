// Run with Node 22+: node frontend/scripts/live-size-sweep.mjs --out /tmp/sweep-test
// Fixture mode needs installed frontend deps, not a built bundle or an app server.
import {spawn} from 'node:child_process';
import {once} from 'node:events';
import {lstat, mkdir, mkdtemp, readFile, rm, stat, writeFile} from 'node:fs/promises';
import {join, resolve} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {setTimeout as sleep} from 'node:timers/promises';
import {parseArgs} from 'node:util';

const frontend = fileURLToPath(new URL('../', import.meta.url));
const readyTimeout = 10_000;
// DevTools Phone/Tablet types, default (not spanned) geometry:
// https://github.com/ChromeDevTools/devtools-frontend/blob/d4b8b247c71d560bd4c229c9c9efca67cb8d9cc3/front_end/models/emulation/EmulatedDevices.ts
const devices = [
  ['iPhone SE', 375, 667, 2],
  ['iPhone XR', 414, 896, 2],
  ['iPhone 12 Pro', 390, 844, 3],
  ['iPhone 14', 390, 844, 3],
  ['iPhone 14 Plus', 428, 926, 3],
  ['iPhone 14 Pro', 393, 852, 3],
  ['iPhone 14 Pro Max', 430, 932, 3],
  ['iPhone 15', 393, 852, 3],
  ['iPhone 15 Plus', 430, 932, 3],
  ['iPhone 15 Pro', 393, 852, 3],
  ['iPhone 15 Pro Max', 430, 932, 3],
  ['iPhone 16e', 390, 844, 3],
  ['iPhone 16', 393, 852, 3],
  ['iPhone 16 Plus', 430, 932, 3],
  ['iPhone 16 Pro', 402, 874, 3],
  ['iPhone 16 Pro Max', 440, 956, 3],
  ['Pixel 7', 412, 915, 2.625],
  ['Pixel 8', 412, 915, 2.625],
  ['Pixel 8 Pro', 448, 997, 3],
  ['Pixel 8a', 412, 915, 2.625],
  ['Pixel 9', 412, 924, 2.625],
  ['Pixel 9 Pro', 427, 952, 3],
  ['Pixel 9 Pro XL', 448, 997, 3],
  ['Pixel 10', 412, 924, 2.625],
  ['Samsung Galaxy S8+', 360, 740, 4],
  ['Samsung Galaxy S20 Ultra', 412, 915, 3.5],
  ['Surface Pro 7', 912, 1368, 2, 1368, 912],
  ['iPad Mini', 768, 1024, 2, 1024, 768],
  ['iPad Pro 13', 1032, 1376, 2, 1376, 1032],
  ['Surface Pro 10', 960, 1440, 2, 1440, 960],
  ['Surface Duo', 540, 720, 2.5],
  ['Samsung Galaxy A55', 360, 800, 2.25],
  ['Pixel 9 Pro Fold', 412, 922, 2.625],
  ['Galaxy Z Fold 6', 412, 968, 2.625],
  ['Galaxy Z Fold 5', 344, 882, 2.625],
  ['Asus Zenbook Fold', 853, 1280, 1.5, 1280, 853],
  ['Samsung Galaxy A51/71', 412, 914, 2.625],
  ['Galaxy Tab S4', 712, 1138, 2.25, 1138, 712],
  ['JioPhone 2', 240, 320, 1],
  ['Moto G4', 360, 640, 3],
  ['Moto G Power', 412, 823, 1.75],
  ['Facebook on Android', 412, 892, 3.5],
  ['Samsung Galaxy S25', 360, 780, 3],
];
const sizes = devices.flatMap(([device, width, height, dpr, landscapeWidth, landscapeHeight]) => [
  {device, width, height, dpr, orientation: 'portrait'},
  ...(landscapeWidth ? [{device, width: landscapeWidth, height: landscapeHeight, dpr, orientation: 'landscape'}] : []),
]);

// A separate Vite entry rendered only by the local harness. Nothing is added to the app bundle.
const fixtureEntry = `
import React from 'react';
import {createRoot} from 'react-dom/client';
import '/src/style.css';
import {LiveWall} from '/src/app/wall/LiveWall';
import {LiveTab} from '/src/app/phone/LiveTab';
import {LiveField} from '/src/app/phone/LiveField';
import {PhoneAppFrame} from '/src/app/shell/PhoneAppFrame';
import {createDemoFeed, demoBoard, fakeWallPort, wallGame} from '/src/app/wall/fixtures';
import {parseHostedGame} from '/src/app/now/liveContract';

const {screen, state} = Object.fromEntries(new URLSearchParams(location.search));
const h = React.createElement;
Date.now = () => Date.parse('2026-11-22T19:00:00Z');
const feed = createDemoFeed(0);
const live = state === 'live' || state === 'turnover';
if (state === 'turnover') { feed.advance(); feed.advance(); }
const games = live ? feed.games : demoBoard().map((g, i) => wallGame(i, state, g.kickoff));
const featured = games[1];
if (live) {
  featured.home.score = state === 'turnover' ? 103 : 24;
  featured.away.score = 9;
  Object.assign(featured.last, {homeScore: featured.home.score, awayScore: featured.away.score});
}
const port = fakeWallPort(games);
const subscribe = () => () => {};
const league = {id: 'league', name: 'Rehearsal League', app: true, franchise: 'mine',
  franchiseName: 'Iron Curtain', role: 'Owner'};
const points = state === 'pre' ? [0, 0] : [103.4, 98.2];
const brief = {pulse: {league: 'league', week: 11, season: 2026, seats: []},
  results: {league: 'league', week: 11, season: 2026,
    games: [{week: 11, home: 'mine', away: 'other', homeName: 'Iron Curtain', awayName: 'Gridlock',
      status: live ? 'in' : state, homeProvisional: points[0], awayProvisional: points[1], why: []}],
    scores: ['mine', 'other'].map((franchise, i) => ({franchise, provisional: points[i], starters: []}))},
  matchup: {lineups: {}, projections: {}, errors: []}, at: {}, errors: {}};
const tab = h(LiveTab, {league, port, subscribe, readBrief: async () => brief});
const root = createRoot(document.querySelector('#root'));
if (screen === 'wall') root.render(h(LiveWall, {league: league.id, port, subscribe}));
if (screen === 'phone-live') root.render(h(PhoneAppFrame, {activeTab: 'live', leagues: [league],
  selectedLeagueId: league.id, weekLabel: 'Week 11', live, onSelectTab: () => {}, tabs: {live: tab}}, tab));
if (screen === 'scorebug') {
  document.body.classList.add('sweep-scorebug');
  const {data} = await port({command: 'nfl.game.read', arguments: {game: featured.id}});
  root.render(h(LiveField, {game: parseHostedGame(data, league.id, featured.id)}));
}
`;

async function startFixtures(cacheDir) {
  const {createServer} = await import('vite');
  const entry = '/__live-size-sweep.mjs';
  const page = '/__live-size-sweep';
  const entryId = join(frontend, entry);
  const server = await createServer({root: frontend, cacheDir, publicDir: false,
    server: {host: '127.0.0.1', port: 0, hmr: false, watch: null},
    optimizeDeps: {noDiscovery: true, include: ['react', 'react-dom/client', 'react/jsx-dev-runtime', 'zustand', 'zustand/middleware']},
    plugins: [{name: 'live-size-sweep-fixtures',
      resolveId: id => id === entry ? entryId : undefined,
      load: id => id === entryId ? fixtureEntry : undefined,
      configureServer(dev) {
        dev.middlewares.use(async (request, response, next) => {
          if (request.url?.split('?')[0] !== page) return next();
          try {
            const html = await dev.transformIndexHtml(page, `<!doctype html><html lang="en"><head>
              <meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
              <style>.sweep-scorebug .lf > :not(.score) {display:none}</style></head>
              <body><div id="root"></div><script type="module" src="${entry}"></script></body></html>`);
            response.setHeader('Content-Type', 'text/html; charset=utf-8');
            response.end(html);
          } catch (error) { next(error); }
        });
      },
    }],
  });
  try {
    await server.listen();
    return {url: `http://127.0.0.1:${server.httpServer.address().port}${page}`, close: () => server.close()};
  } catch (error) {
    await server.close();
    throw error;
  }
}

async function until(check, description) {
  const deadline = Date.now() + readyTimeout;
  do {
    const result = await check();
    if (result) return result;
    await sleep(40);
  } while (Date.now() < deadline);
  throw new Error(`Timed out waiting for ${description}`);
}

async function devToolsSocket(url) {
  const socket = new WebSocket(url);
  try {
    await once(socket, 'open', {signal: AbortSignal.timeout(readyTimeout)});
  } catch (error) {
    socket.close();
    throw error;
  }
  let nextId = 0;
  const pending = new Map();
  socket.addEventListener('message', event => {
    const message = JSON.parse(event.data);
    pending.get(message.id)?.(message);
  });
  return {
    close: () => socket.close(),
    get connected() { return socket.readyState === WebSocket.OPEN; },
    send(method, params = {}) {
      if (socket.readyState !== WebSocket.OPEN) return Promise.reject(new Error(`Chromium disconnected before ${method}`));
      const id = ++nextId;
      return new Promise((resolve, reject) => {
        const finish = (error, result) => {
          clearTimeout(timer);
          pending.delete(id);
          socket.removeEventListener('close', closed);
          if (error) reject(error); else resolve(result);
        };
        const closed = () => finish(new Error(`Chromium disconnected during ${method}`));
        const timer = setTimeout(() => finish(new Error(`Chromium timed out on ${method}`)), readyTimeout);
        pending.set(id, message => finish(message.error && new Error(`${method}: ${message.error.message}`), message.result));
        socket.addEventListener('close', closed, {once: true});
        try { socket.send(JSON.stringify({id, method, params})); } catch (error) { finish(error); }
      });
    },
  };
}

export async function withChromium({chromium, profile, work}, use) {
  const lock = await lstat(join(profile, 'SingletonLock')).catch(error => {
    if (error.code !== 'ENOENT') throw error;
  });
  if (lock) throw new Error('Chromium profile is locked; use a closed, dedicated profile');
  const markerPath = join(profile, 'DevToolsActivePort');
  const markerTime = () => stat(markerPath).then(file => file.mtimeMs).catch(error => {
    if (error.code !== 'ENOENT') throw error;
  });
  const previousMarker = await markerTime();
  const browser = spawn(chromium, ['--headless', '--remote-debugging-port=0', '--no-first-run',
    '--disable-background-networking', '--disable-extensions', '--no-default-browser-check',
    `--user-data-dir=${profile}`, 'about:blank'], {env: {...process.env, XDG_CACHE_HOME: work, XDG_DATA_HOME: join(work, 'data')}, stdio: 'ignore'});
  let failure;
  browser.once('error', error => { failure = error; });
  browser.once('exit', (code, signal) => { failure = new Error(`Chromium exited (${code ?? signal})`); });
  let cdp;
  try {
    const port = await until(async () => {
      if (failure) throw failure;
      // Do not attach to a debugger left by an earlier browser or an already-open profile.
      if (await markerTime() === previousMarker) return false;
      const marker = await readFile(markerPath, 'utf8').catch(error => {
        if (error.code !== 'ENOENT') throw error;
        return '';
      });
      const value = Number(marker.split('\n')[0]);
      if (!Number.isInteger(value) || value < 1 || value > 65535) return false;
      return value;
    }, 'Chromium debugging port');
    const tabs = await fetch(`http://127.0.0.1:${port}/json/list`, {signal: AbortSignal.timeout(readyTimeout)});
    if (!tabs.ok) throw new Error(`Chromium tab list: HTTP ${tabs.status}`);
    const target = (await tabs.json()).find(tab => tab.type === 'page' && tab.url === 'about:blank');
    if (!target) throw new Error('Chromium did not open the blank sweep tab');
    cdp = await devToolsSocket(target.webSocketDebuggerUrl);
    return await use(cdp);
  } finally {
    if (browser.pid && browser.exitCode === null && browser.signalCode === null) {
      const stopped = once(browser, 'exit');
      const terminate = setTimeout(() => browser.kill(), 2000);
      const force = setTimeout(() => browser.kill('SIGKILL'), 4000);
      try {
        if (cdp?.connected) await cdp.send('Browser.close').catch(() => {}); // May disconnect before replying.
        else browser.kill();
        await stopped;
      } finally {
        clearTimeout(terminate);
        clearTimeout(force);
        cdp?.close();
      }
    } else cdp?.close();
  }
}

export async function evaluate(cdp, expression) {
  const {result, exceptionDetails} = await cdp.send('Runtime.evaluate', {expression, returnByValue: true, awaitPromise: true});
  if (exceptionDetails) throw new Error(`Page evaluation failed: ${result.description ?? exceptionDetails.text}`);
  return result.value;
}

// Runs in Chromium; all distances are CSS px, including transformed wall tiles.
export function inspectLayout(selector = 'body') {
  const root = document.querySelector(selector);
  if (!root) throw new Error(`Layout root did not render: ${selector}`);
  const problems = [];
  const page = document.documentElement;
  const viewport = {left: 0, right: page.clientWidth, top: 0, bottom: page.clientHeight};
  const round = n => Math.round(n * 100) / 100;
  const report = (kind, element, numbers, against) => problems.push({kind, element,
    ...(against ? {against} : {}), numbers: Object.fromEntries(Object.entries(numbers).map(([k, v]) => [k, round(v)]))});
  if (page.scrollWidth > page.clientWidth) {
    report('page-overflow', 'html', {scrollWidth: page.scrollWidth, clientWidth: page.clientWidth,
      excess: page.scrollWidth - page.clientWidth});
  }
  const intersect = (a, b) => ({left: Math.max(a.left, b.left), right: Math.min(a.right, b.right),
    top: Math.max(a.top, b.top), bottom: Math.min(a.bottom, b.bottom)});
  const area = r => r.right > r.left && r.bottom > r.top;
  const mid = r => (r.left + r.right) / 2;
  const names = new Map();
  function name(el) {
    if (names.has(el)) return names.get(el);
    const nth = n => [...n.parentElement.children].indexOf(n) + 1;
    const part = el.id ? `#${CSS.escape(el.id)}` : el.localName
      + [...el.classList].slice(0, 2).map(c => `.${CSS.escape(c)}`).join('')
      + (el.parentElement?.children.length > 1 ? `:nth-child(${nth(el)})` : '');
    const path = el === root || !el.parentElement ? part : `${name(el.parentElement)} > ${part}`;
    names.set(el, path);
    return path;
  }
  const bounds = new Map();
  function childClip(el) {
    if (!el) return viewport;
    if (bounds.has(el)) return bounds.get(el);
    const prior = childClip(el.parentElement);
    const style = getComputedStyle(el);
    const box = el.getBoundingClientRect();
    const clip = intersect(prior, {
      left: style.overflowX === 'visible' ? -Infinity : box.left,
      right: style.overflowX === 'visible' ? Infinity : box.right,
      top: style.overflowY === 'visible' ? -Infinity : box.top,
      bottom: style.overflowY === 'visible' ? Infinity : box.bottom,
    });
    bounds.set(el, clip);
    return clip;
  }
  const textBoxes = [];
  const range = document.createRange();
  for (const el of [root, ...root.querySelectorAll('*')]) {
    if (el.ownerSVGElement || el.matches('script, style, template')) continue;
    if (!el.checkVisibility({opacityProperty: true, visibilityProperty: true, contentVisibilityAuto: true})) continue;
    const box = el.getBoundingClientRect();
    const clip = childClip(el.parentElement);
    if (!area(intersect(box, clip))) continue;
    const runs = [];
    for (const node of el.childNodes) {
      if (node.nodeType !== Node.TEXT_NODE || !node.textContent.trim()) continue;
      range.selectNodeContents(node);
      runs.push(...[...range.getClientRects()].filter(area));
    }
    // The playing surface is scenery; markers and text are meant to sit over it.
    const icon = el.matches('svg:not(.v2-turf), img, [role="img"]:empty');
    if (!icon && !runs.length) continue;
    for (const r of icon ? [box] : runs) {
      const visible = intersect(r, childClip(el));
      if (area(visible)) textBoxes.push({el, box: visible});
    }
    if (!runs.length) continue;
    const style = getComputedStyle(el);
    const scale = box.width / (el.offsetWidth || box.width);
    const clientWidth = el.clientWidth;
    const scrollWidth = el.scrollWidth;
    const availableWidth = (clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight)) * scale;
    const textWidth = Math.max(...runs.map(r => r.width));
    const excess = Math.max(clientWidth ? (scrollWidth - clientWidth) * scale : 0,
      clientWidth ? textWidth - availableWidth : 0);
    if (excess > 0.5) report('overflow', name(el), {scrollWidth, clientWidth, textWidth, availableWidth, excess});
    const parent = el.parentElement;
    const parentStyle = getComputedStyle(parent);
    const flex = parentStyle.display.includes('flex');
    const column = flex && parentStyle.flexDirection.startsWith('column');
    const grid = parentStyle.display.includes('grid') && !parentStyle.gridTemplateColumns.includes(' ');
    const centeredItem = el.matches('.center,.centered,.centred')
      || (grid && (style.justifySelf === 'center' || (style.justifySelf === 'auto' && parentStyle.justifyItems === 'center')))
      || (column && (style.alignSelf === 'center' || (style.alignSelf === 'auto' && parentStyle.alignItems === 'center')))
      || (flex && !column && parent.children.length === 1 && parentStyle.justifyContent === 'center');
    const alignText = style.textAlign === 'center' && !/^(inline|flex|inline-flex|grid|inline-grid)$/.test(style.display);
    if (centeredItem || alignText) {
      const container = centeredItem ? parent : el;
      const containerBox = container.getBoundingClientRect();
      const containerStyle = centeredItem ? parentStyle : style;
      const layoutScale = containerBox.width / (container.offsetWidth || containerBox.width);
      const containerCenter = mid(containerBox) + layoutScale * (
        parseFloat(containerStyle.paddingLeft) + parseFloat(containerStyle.borderLeftWidth)
        - parseFloat(containerStyle.paddingRight) - parseFloat(containerStyle.borderRightWidth)) / 2;
      const labelCenter = centeredItem ? mid(box) : (Math.min(...runs.map(r => r.left)) + Math.max(...runs.map(r => r.right))) / 2;
      const offset = Math.abs(labelCenter - containerCenter);
      if (offset > 3) report('off-centre', name(el), {labelCenter, containerCenter, offset}, name(container));
    }
  }
  // Sweep along x and emit each element pair once, at its largest intersecting text/icon fragment.
  textBoxes.sort((a, b) => a.box.left - b.box.left);
  const overlaps = new Map();
  for (let i = 0; i < textBoxes.length; i++) {
    const a = textBoxes[i];
    for (let j = i + 1; j < textBoxes.length; j++) {
      const b = textBoxes[j];
      if (a.box.right - b.box.left <= 2) break;
      const overlap = intersect(a.box, b.box);
      const width = overlap.right - overlap.left, height = overlap.bottom - overlap.top;
      // Line boxes are taller than their glyphs, so stacked lines touch by a few px without any ink
      // overlapping (12-01 review: most of 1,246 findings). Count it only past a third of the shorter box.
      const shorter = Math.min(a.box.bottom - a.box.top, b.box.bottom - b.box.top);
      if (width <= 2 || height <= 2 || height <= shorter / 3 || a.el.contains(b.el) || b.el.contains(a.el)) continue;
      const elements = [name(a.el), name(b.el)].sort();
      const key = JSON.stringify(elements);
      const prior = overlaps.get(key);
      if (!prior || width * height > prior.width * prior.height) overlaps.set(key, {elements, width, height});
    }
  }
  for (const {elements: [element, against], width, height} of overlaps.values()) {
    report('overlap', element, {width, height}, against);
  }
  return problems;
}

const roots = {
  wall: '[data-testid="live-wall"]',
  'phone-live': '[data-testid="live-tab"]',
  scorebug: '[data-testid="live-field"] > .score',
};
const states = ['pre', 'live', 'turnover', 'post'];
const frameReady = `document.fonts.ready.then(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(() => done(true)))))`;

async function capture(cdp, {screen, size, state, fixture, base, file}) {
  const {width, height, dpr, orientation} = size;
  await cdp.send('Emulation.setDeviceMetricsOverride', {width, height, deviceScaleFactor: dpr, mobile: true,
    screenOrientation: {type: `${orientation}Primary`, angle: orientation === 'portrait' ? 0 : 90}});
  const url = fixture ? `${fixture}?${new URLSearchParams({screen, state})}`
    : new URL(screen === 'wall' ? 'wall' : './', base).href;
  await evaluate(cdp, 'window.__liveSizeSweepPreviousDocument = true');
  const {errorText} = await cdp.send('Page.navigate', {url});
  if (errorText) throw new Error(errorText);
  const root = roots[screen];
  let ready = root;
  if (fixture && screen === 'wall') ready += state === 'post' ? ' .wall__tk--post' : ' .wall__tile';
  if (fixture && screen === 'phone-live') ready += ' .live6__gc';
  await until(() => evaluate(cdp, `(() => {
    if (window.__liveSizeSweepPreviousDocument || document.readyState === 'loading') return false;
    if (${Boolean(fixture)} && location.href !== ${JSON.stringify(url)}) return false;
    if (!${Boolean(fixture)} && ${screen !== 'wall'} && !document.querySelector(${JSON.stringify(roots['phone-live'])})) {
      document.querySelector('[role="tab"][aria-label^="Live"]')?.click();
    }
    return !!document.querySelector(${JSON.stringify(ready)});
  })()`), `${screen} ${state} fixture content or signed-in screen`);
  if (fixture && screen === 'phone-live') {
    await evaluate(cdp, `document.querySelector('.live6__gc[aria-label="Follow DAL at PHI"]').click()`);
    const content = state === 'pre' ? '[data-testid="live-pregame"]' : roots.scorebug;
    await until(() => evaluate(cdp, `Array.from(document.querySelectorAll(${JSON.stringify(content + ' :is(.tm-ab,.bc-ab)')}))
      .some(el => el.textContent === 'PHI')`), 'PHI game detail');
  }
  if (!fixture && screen === 'scorebug') {
    await evaluate(cdp, `document.querySelector(${JSON.stringify(root)}).scrollIntoView({block:'center', behavior:'instant'})`);
  }
  await evaluate(cdp, frameReady);
  const measured = await evaluate(cdp, '[screen.width, screen.height, devicePixelRatio]');
  if (measured[0] !== width || measured[1] !== height || Math.abs(measured[2] - dpr) > 0.001) {
    throw new Error(`Expected viewport ${width}×${height} @${dpr}, measured ${measured.join(' / ')}`);
  }
  const problems = await evaluate(cdp, `(${inspectLayout.toString()})(${JSON.stringify(screen === 'phone-live' ? 'body' : root)})`);
  const screenshotOptions = {format: 'png', fromSurface: true};
  if (!fixture && screen === 'scorebug') {
    screenshotOptions.clip = await evaluate(cdp, `(() => {
      const {x, y, width, height} = document.querySelector(${JSON.stringify(root)}).getBoundingClientRect();
      return {x: x + scrollX, y: y + scrollY, width, height, scale: 1};
    })()`);
  }
  const {data} = await cdp.send('Page.captureScreenshot', screenshotOptions);
  await writeFile(file, data, 'base64');
  return problems;
}

function markdown(report) {
  const escape = value => String(value).replace(/[\\|`<>]/g, '\\$&').replace(/[\r\n]/g, ' ');
  const label = ({device, orientation, width, height, dpr}) => `${device} ${orientation} ${width}×${height} @${dpr}`;
  return ['# Live size sweep', '',
    `${report.mode} · ${report.screenshots.length}/${report.expectedScreenshots} PNGs · ${report.problems.length} findings · ${report.errors.length} capture errors`, '',
    'Geometry candidates, not confirmed bugs. Measurements are CSS px within the captured viewport;',
    'intentional truncation or layered UI can be flagged. Scrollable offscreen content is not audited.', '',
    'Screen | Size | State | Element (vs.) | Kind | Measurements | PNG', '---|---|---|---|---|---|---',
    ...report.problems.map(p => [p.screen, label(p.size), p.state, p.against ? `${p.element} vs. ${p.against}` : p.element,
      p.kind, Object.entries(p.numbers).map(([k, v]) => `${k}: ${v}`).join(', '), `[PNG](${p.png})`].map(escape).join(' | ')),
    '', '## Capture errors', '', ...(report.errors.length ? report.errors.map(e =>
      `- ${escape(e.screen ?? 'Setup')} ${e.size ? escape(label(e.size)) : ''} ${e.state ?? ''}: ${escape(e.error)}`) : ['None.']), '',
  ].join('\n');
}

async function main() {
  const {values} = parseArgs({options: {
    out: {type: 'string', default: 'live-size-sweep-output'}, chromium: {type: 'string', default: 'chromium'},
    url: {type: 'string'}, 'user-data-dir': {type: 'string'}, 'fail-on-problem': {type: 'boolean'}, help: {type: 'boolean'},
  }});
  if (values.help) {
    console.log('Usage: node frontend/scripts/live-size-sweep.mjs --out <folder> [--chromium <path>] [--fail-on-problem]\n'
      + 'Fixture mode is default. --url <origin or /app/ base> --user-data-dir <closed, dedicated signed-in Chromium profile>\n'
      + 'captures current hosted state only; the application may not expose the phone Live tab at tablet widths.');
    return;
  }
  const out = resolve(values.out);
  const mode = values.url ? 'hosted' : 'fixture';
  const cases = sizes.flatMap(size => Object.keys(roots).flatMap(screen =>
    (values.url ? ['current'] : states).map(state => ({screen, size, state}))));
  const report = {mode, expectedScreenshots: cases.length, screenshots: [], problems: [], errors: []};
  await mkdir(out, {recursive: true});
  const work = await mkdtemp(join(out, '.work-'));
  let fixtures;
  try {
    if (values['user-data-dir'] && !values.url) throw new Error('--user-data-dir requires --url');
    const base = values.url ? new URL(values.url) : undefined;
    if (base) {
      if (!['http:', 'https:'].includes(base.protocol) || base.username || base.password || base.search || base.hash) {
        throw new Error('--url must be an HTTP(S) origin or app base without credentials, query or fragment');
      }
      if (base.pathname === '/') base.pathname = '/app/';
      if (!base.pathname.endsWith('/')) base.pathname += '/';
    }
    const profile = values['user-data-dir'] ? resolve(values['user-data-dir']) : join(work, 'chromium');
    await withChromium({chromium: values.chromium, profile, work}, async cdp => {
      if (!base) fixtures = await startFixtures(join(work, 'vite'));
      await cdp.send('Emulation.setTouchEmulationEnabled', {enabled: true});
      await cdp.send('Emulation.setEmulatedMedia', {features: [{name: 'prefers-reduced-motion', value: 'reduce'}]});
      for (const item of cases) {
        const {screen, size, state} = item;
        const slug = size.device.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/-$/, '');
        const png = `${screen}--${slug}--${size.orientation}--${state}.png`;
        try {
          const found = await capture(cdp, {...item, fixture: fixtures?.url, base, file: join(out, png)});
          report.screenshots.push({...item, png});
          report.problems.push(...found.map(problem => ({...item, png, ...problem})));
        } catch (error) {
          report.errors.push({...item, error: error.message});
          if (report.errors.length === 1) console.error(`${screen} ${state}: ${error.message}`);
          if (!cdp.connected) break;
        }
      }
    });
  } catch (error) {
    console.error(error.message);
    report.errors.push({error: error.message});
  } finally {
    try { await fixtures?.close(); } finally { await rm(work, {recursive: true, force: true, maxRetries: 4}); }
  }
  await writeFile(join(out, 'report.json'), `${JSON.stringify(report, null, 2)}\n`);
  await writeFile(join(out, 'REPORT.md'), markdown(report));
  console.log(`${report.screenshots.length}/${cases.length} PNGs; ${report.problems.length} findings; ${report.errors.length} errors: ${out}`);
  if (values['fail-on-problem'] && (report.problems.length || report.errors.length)) process.exitCode = 1;
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  await main().catch(error => {
    console.error(error.message);
    if (process.argv.includes('--fail-on-problem')) process.exitCode = 1;
  });
}
