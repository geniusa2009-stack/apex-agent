// After a restart in CDP mode, the session re-adopts the tab it was last working in (persisted navigation state),
// instead of a pattern match or a new blank tab. Real Chromium with a remote debugging port.
import assert from 'node:assert/strict';
import { mkdtempSync, writeFileSync } from 'node:fs';
import type { AddressInfo } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { after, before, test } from 'node:test';
import { chromium } from 'playwright';
import type { BrowserContext } from 'playwright';
import { createLab } from '../lab/server.ts';
import { BrowserRuntime } from '../src/runtime.ts';
import { createApp } from '../src/server.ts';

let lab = '';
let chrome: BrowserContext;
let port = 0;
const closers: (() => Promise<void> | void)[] = [];

before(async () => {
  const l = createLab();
  await new Promise<void>((r) => l.server.listen(0, '127.0.0.1', () => r()));
  lab = `http://127.0.0.1:${(l.server.address() as AddressInfo).port}`;
  closers.push(() => new Promise<void>((r) => l.server.close(() => r())));
  port = 9300 + Math.floor(Math.random() * 500);
  chrome = await chromium.launchPersistentContext(mkdtempSync(join(tmpdir(), 'apex-cdp-')), { headless: true, args: [`--remote-debugging-port=${port}`] });
  closers.push(() => chrome.close());
});
after(async () => {
  for (const c of closers.reverse()) await c();
});

test('a restarted service re-adopts the tab its session was last working in', async () => {
  // the user's browser: several tabs; the session had been working in /navlab/long
  const a = await chrome.newPage();
  await a.goto(lab + '/navlab/boundary');
  const b = await chrome.newPage();
  await b.goto(lab + '/navlab/long');
  const stateDir = mkdtempSync(join(tmpdir(), 'apex-adopt-'));
  writeFileSync(join(stateDir, 'nav.json'), JSON.stringify({ states: { adopt: { page: lab + '/navlab/long', phase: 'verify', history: [] } } }));
  const rt = new BrowserRuntime();
  rt.cdpUrl = `http://127.0.0.1:${port}`;
  rt.mode = 'cdp';
  const app = createApp(rt, { stateDir });
  await new Promise<void>((r) => app.listen(0, '127.0.0.1', () => r()));
  const api = `http://127.0.0.1:${(app.address() as AddressInfo).port}`;
  closers.push(() => new Promise<void>((r) => { app.closeAllConnections?.(); app.close(() => r()); }));
  const res = await fetch(api + '/v1/nav', { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ op: 'inspect', session: 'adopt' }) });
  const j: any = await res.json();
  assert.equal(res.status, 200, JSON.stringify(j));
  assert.equal(j.inspection.url, lab + '/navlab/long', 'the session continued in its own tab');
  const pagesAfter = chrome.pages().length;
  // a remembered sign-in page does not win over a working tab that matches the adopt pattern
  const stateDir2 = mkdtempSync(join(tmpdir(), 'apex-adopt-'));
  const login = await chrome.newPage();
  await login.goto(lab + '/navlab/login');
  writeFileSync(join(stateDir2, 'nav.json'), JSON.stringify({ states: { adopt2: { page: lab + '/navlab/login', phase: 'verify', history: [] } } }));
  process.env.BROWSER_ADOPT_TAB_PATTERN = '/navlab/boundary';
  const rt2 = new BrowserRuntime();
  rt2.cdpUrl = `http://127.0.0.1:${port}`;
  rt2.mode = 'cdp';
  const app2 = createApp(rt2, { stateDir: stateDir2 });
  await new Promise<void>((r) => app2.listen(0, '127.0.0.1', () => r()));
  closers.push(() => new Promise<void>((r) => { app2.closeAllConnections?.(); app2.close(() => r()); }));
  const r2: any = await (await fetch(`http://127.0.0.1:${(app2.address() as AddressInfo).port}/v1/nav`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ op: 'inspect', session: 'adopt2' }) })).json();
  delete process.env.BROWSER_ADOPT_TAB_PATTERN;
  assert.equal(r2.inspection.url, lab + '/navlab/boundary', 'the working tab was adopted, not the stale sign-in page');
  assert.equal(pagesAfter, 3, 'no blank tab was opened'); // the initial blank + the two tabs above
});

test('viewport checks use the real window size when the browser has no fixed viewport (CDP)', async () => {
  const port2 = port + 1;
  const c2 = await chromium.launchPersistentContext(mkdtempSync(join(tmpdir(), 'apex-cdp2-')), { headless: true, viewport: null, args: [`--remote-debugging-port=${port2}`, '--window-size=1200,1000'] });
  closers.push(() => c2.close());
  const p = c2.pages()[0] ?? (await c2.newPage());
  await p.goto(lab + '/navlab/bottom-button');
  const inner = await p.evaluate(() => window.innerHeight);
  assert.ok(inner > 930, `window inner height ${inner}`);
  const stateDir = mkdtempSync(join(tmpdir(), 'apex-vp-'));
  writeFileSync(join(stateDir, 'nav.json'), JSON.stringify({ states: { vp: { page: lab + '/navlab/bottom-button', phase: 'verify', history: [] } } }));
  const rt3 = new BrowserRuntime();
  rt3.cdpUrl = `http://127.0.0.1:${port2}`;
  rt3.mode = 'cdp';
  const app3 = createApp(rt3, { stateDir });
  await new Promise<void>((r) => app3.listen(0, '127.0.0.1', () => r()));
  closers.push(() => new Promise<void>((r) => { app3.closeAllConnections?.(); app3.close(() => r()); }));
  const r: any = await (await fetch(`http://127.0.0.1:${(app3.address() as AddressInfo).port}/v1/nav`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ op: 'reach', session: 'vp', target: { role: 'button', name: 'Answer' } }) })).json();
  assert.equal(r.outcome, 'no_action_needed', JSON.stringify(r));
});
