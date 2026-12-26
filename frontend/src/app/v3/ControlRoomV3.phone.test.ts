import { readFileSync } from 'node:fs';
import { expect, it } from 'vitest';

const css = readFileSync(new URL('./controlRoomStandalone.css', import.meta.url), 'utf8');
const rulesOnly = css.replace(/\/\*[\s\S]*?\*\//g, '');
const phone = rulesOnly.slice(rulesOnly.indexOf('@media (max-width: 699px)'));

it('keeps standalone ControlRoomV3 phone-ready and isolated from global html/body resets', () => {
  expect(rulesOnly).toContain('@media (max-width: 699px)');
  expect(rulesOnly).toMatch(/\.cr-standalone \.ws-tabs\s*\{[^}]*overflow-x:\s*auto/);
  expect(rulesOnly).toMatch(/\.cr-standalone \.pb\s*\{[^}]*overflow-x:\s*auto/);
  expect(phone).toContain('min-height: 44px');
  expect(phone).toContain('.cr-standalone .ws-tabs button');
  expect(phone).toContain('.cr-standalone .btn');
  expect(phone).toContain('.cr-standalone .chip');
  expect(phone).toContain('.cr-standalone .league-form button');
  expect(phone).toContain('.cr-standalone .lay { grid-template-columns: minmax(0, 1fr) !important; }');
  expect(phone).toContain('.cr-standalone .row { grid-template-columns: minmax(0, 1fr) !important; }');
  expect(phone).toContain('.cr-standalone .sit-cards { grid-template-columns: minmax(0, 1fr) !important; }');
  expect(rulesOnly).toMatch(/\.cr-standalone \.ws-tabs button\[aria-selected="true"\]\s*\{[^}]*box-shadow/);
  expect(rulesOnly).not.toMatch(/(^|[}\s,])(html|body)[\s,{]/m);
});
