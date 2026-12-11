// pnpm test -- scripts/live-size-sweep.test.mjs (override the binary with SWEEP_CHROMIUM).
import assert from 'node:assert/strict';
import {spawnSync} from 'node:child_process';
import {mkdtemp, rm} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {test} from 'vitest';
import {evaluate, inspectLayout, withChromium} from './live-size-sweep.mjs';

const page = body => `<!doctype html><style>
  body { font: 16px monospace; }
  #frame { position: relative; width: 180px; height: 35px; }
  #label { position: absolute; left: 65px; width: 50px; text-align: center; }
</style><body><div id="frame"><span id="label" class="centred">label</span></div>${body}`;

const chromium = process.env.SWEEP_CHROMIUM ?? 'chromium';
const missing = !process.env.SWEEP_CHROMIUM && spawnSync(chromium, ['--version']).error?.code === 'ENOENT';

test.skipIf(missing)('Chromium flags planted layout faults and leaves a clean page alone', async () => {
  const work = await mkdtemp(join(tmpdir(), 'twr-live-size-sweep-'));
  try {
    await withChromium({chromium, profile: join(work, 'profile'), work}, async cdp => {
      await cdp.send('Emulation.setDeviceMetricsOverride', {width: 320, height: 240, deviceScaleFactor: 2, mobile: false});
      const inspect = async html => {
        await evaluate(cdp, `document.open(); document.write(${JSON.stringify(html)}); document.close(); true`);
        return evaluate(cdp, `(${inspectLayout.toString()})()`);
      };
      assert.deepEqual(await inspect(page(`<p>Width fits</p><p>Text stays separate</p>
        <svg class="v2-turf" width="180" height="120" style="position:absolute;left:8px;top:8px">
          <rect width="180" height="120"/>
        </svg>`)), []);
      const problems = await inspect(page(`
        <div id="overflow" style="width:22px;white-space:nowrap;overflow:hidden">Text too wide</div>
        <div style="width:450px;height:1px"></div>
        <span id="text" style="position:absolute;left:50px;top:100px">Overlap</span>
        <svg id="icon" aria-hidden="true" width="24" height="16" style="position:absolute;left:55px;top:100px">
          <rect width="24" height="16"/>
        </svg>
        <span style="position:absolute;left:200px;top:150px;line-height:20px">Upper line</span>
        <span style="position:absolute;left:200px;top:166px;line-height:20px">Lower line</span>
        <style>#label { left:85px; }</style>`));
      assert.equal(problems.length, 4, JSON.stringify(problems));
      const find = (kind, selector) => {
        const found = problems.find(p => p.kind === kind && p.element.endsWith(selector));
        assert.ok(found, `missing ${kind} on ${selector}`);
        return found;
      };
      assert.ok(find('overflow', '#overflow').numbers.excess > 1);
      assert.ok(find('page-overflow', 'html').numbers.excess >= 130);
      const overlap = find('overlap', '#icon');
      assert.ok(overlap.against.endsWith('#text'));
      assert.ok(overlap.numbers.width > 2 && overlap.numbers.height > 2);
      assert.equal(find('off-centre', '#label').numbers.offset, 20);
    });
  } finally {
    await rm(work, {recursive: true, force: true, maxRetries: 4});
  }
}, 30_000);
