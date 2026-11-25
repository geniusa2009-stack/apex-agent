// Phase-2 browser capabilities against the "unknown site" lab: refs, regions/rows, page understanding, tabs,
// history, dialogs, uploads, downloads, menus, extraction, visual (OCR) fallback, disconnect/reconnect.
import assert from 'node:assert/strict';
import { mkdtempSync, writeFileSync } from 'node:fs';
import type { AddressInfo } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { after, before, describe, test } from 'node:test';
import { createLab } from '../lab/server.ts';
import type { LabState } from '../lab/server.ts';
import { BrowserRuntime } from '../src/runtime.ts';
import { createApp } from '../src/server.ts';

let lab = '';
let api = '';
let labState: LabState;
let rt: BrowserRuntime;
const uploadDir = mkdtempSync(join(tmpdir(), 'apex-up-'));
const closers: (() => Promise<void> | void)[] = [];

async function listen(server: import('node:http').Server): Promise<string> {
  await new Promise<void>((r) => server.listen(0, '127.0.0.1', () => r()));
  closers.push(() => new Promise<void>((r) => server.close(() => r())));
  return `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
}
async function call(path: string, body?: unknown) {
  const res = await fetch(api + path, body === undefined ? {} : { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  return { status: res.status, json: (await res.json()) as any };
}
async function ok(path: string, body?: unknown): Promise<any> {
  const r = await call(path, body);
  assert.equal(r.status, 200, `${path} → ${r.status} ${JSON.stringify(r.json)}`);
  return r.json;
}

before(async () => {
  process.env.BROWSER_UPLOAD_ROOTS = uploadDir;
  const l = createLab();
  labState = l.state;
  lab = await listen(l.server);
  rt = new BrowserRuntime();
  rt.headless = true;
  api = await listen(createApp(rt));
  closers.push(() => rt.close());
});
after(async () => {
  for (const c of closers.reverse()) await c();
});

describe('page understanding', () => {
  test('identifies page type, regions, dialogs, tables and refs', async () => {
    await ok('/v1/navigate', { url: lab + '/docs' });
    const o = await ok('/v1/observe', {});
    assert.equal(o.page.state, 'dialog_open');
    assert.ok(o.page.dialogs[0].buttons.includes('Reject non-essential'));
    assert.ok(o.page.regions.some((r: any) => r.role === 'navigation' && r.name === 'Documentation'));
    const link = o.page.controls.find((c: any) => c.name === 'Getting started' && c.region?.includes('Documentation'));
    assert.ok(link?.ref, 'controls carry refs with region context');
    await ok('/v1/navigate', { url: lab + '/docs/getting-started' });
    const g = await ok('/v1/observe', {});
    assert.equal(g.page.page_type, 'documentation');
    await ok('/v1/navigate', { url: lab + '/shop' });
    const s = await ok('/v1/observe', {});
    assert.equal(s.page.page_type, 'listing');
    assert.deepEqual(s.page.tables[0].headers.slice(0, 3), ['SKU', 'Product', 'Price']);
    assert.ok(s.page.controls.some((c: any) => c.name === 'Details' && c.row?.includes('Mechanical Keyboard')));
  });

  test('compact observation for LLM prompts is bounded and grounded', async () => {
    await ok('/v1/navigate', { url: lab + '/complex', force: true });
    const c = await ok('/v1/observe', { mode: 'compact' });
    assert.match(c.text, /\[e\d+\] button "Save" \(in region:Billing/);
    assert.ok(c.text.length < 12000, `compact text too large: ${c.text.length}`);
  });
});

describe('grounded action selection', () => {
  test('acts on an observation ref and reports the verified target', async () => {
    await ok('/v1/navigate', { url: lab + '/complex', force: true });
    const o = await ok('/v1/observe', {});
    const save = o.page.controls.find((c: any) => c.name === 'Save' && c.region?.includes('Shipping'));
    const r = await ok('/v1/act', { action: 'click', target: { ref: save.ref } });
    assert.equal(r.level, 3);
    assert.equal(r.target.text, 'Save');
  });

  test('stale refs are detected after the page changes', async () => {
    await ok('/v1/navigate', { url: lab + '/dynamic', force: true });
    const o = await ok('/v1/observe', {});
    await ok('/v1/navigate', { url: lab + '/nav2', force: true });
    const r = await call('/v1/act', { action: 'click', target: { ref: o.page.controls[0]?.ref ?? 'e1' } });
    assert.ok(r.status === 404 || r.status === 409, JSON.stringify(r.json));
  });

  test('disambiguates identical buttons by region and table row', async () => {
    await ok('/v1/navigate', { url: lab + '/complex', force: true });
    const amb = await call('/v1/act', { action: 'click', target: { name: 'Save', exact: true } });
    assert.equal(amb.status, 409);
    assert.ok(amb.json.details.candidates.some((c: string) => c.includes('Billing')), JSON.stringify(amb.json));
    const billing = await ok('/v1/act', { action: 'hover', target: { name: 'Save', within: 'Billing' } });
    assert.match(billing.locator, /Billing/);
    await ok('/v1/navigate', { url: lab + '/shop', force: true });
    const row = await ok('/v1/act', { action: 'click', target: { name: 'Add to cart', row: 'USB-C Cable' }, expect: { text_visible: 'Added USB-C Cable to cart' } });
    assert.equal(row.verified, true);
  });

  test('name-only resolution uses one in-page scan (fast)', async () => {
    await ok('/v1/navigate', { url: lab + '/complex', force: true });
    const times: number[] = [];
    for (let i = 0; i < 10; i++) times.push((await ok('/v1/act', { action: 'hover', target: { name: 'View Product 37' } })).timings.resolve_ms);
    times.sort((a, b) => a - b);
    assert.ok(times[5] < 25, `median resolve ${times[5]}ms`);
  });

  test('visual (OCR) fallback clicks a canvas-only control', { skip: process.platform !== 'darwin' }, async () => {
    await ok('/v1/navigate', { url: lab + '/canvas', force: true });
    const r = await ok('/v1/act', { action: 'click', target: { name: 'START GAME' }, expect: { text_visible: 'Game started' } });
    assert.equal(r.level, 4);
    assert.equal(r.verified, true);
    assert.match(r.locator, /visual-ocr/);
  });
});

describe('tabs, history, dialogs, files, menus', () => {
  test('follows a link that opens a new tab, lists and switches tabs', async () => {
    await ok('/v1/navigate', { url: lab + '/shop', force: true });
    const r = await ok('/v1/act', { action: 'click', target: { name: 'Details', row: 'Mechanical Keyboard' } });
    assert.equal(r.new_tab, 1);
    assert.match(r.url_after, /KB-01/);
    const t = await ok('/v1/tabs', { op: 'list' });
    assert.equal(t.tabs.length, 2);
    assert.equal(t.active, 1);
    const ex = await ok('/v1/extract', { contains: 'Warranty' });
    assert.match(ex.text, /Warranty: 2 years/);
    await ok('/v1/tabs', { op: 'switch', index: 0 });
    await ok('/v1/tabs', { op: 'close', index: 1 });
    assert.equal((await ok('/v1/tabs', { op: 'list' })).tabs.length, 1);
  });

  test('back and forward', async () => {
    await ok('/v1/navigate', { url: lab + '/', force: true });
    await ok('/v1/navigate', { url: lab + '/nav2', force: true });
    const b = await ok('/v1/history', { op: 'back' });
    assert.ok(b.url.endsWith('/'));
    const f = await ok('/v1/history', { op: 'forward' });
    assert.match(f.url, /nav2/);
  });

  test('native confirm is dismissed unless approved; alert is accepted', async () => {
    await ok('/v1/navigate', { url: lab + '/confirm', force: true });
    const d = await call('/v1/act', { action: 'click', target: { name: 'Archive item' } });
    assert.equal(d.status, 200, JSON.stringify(d.json));
    assert.equal(d.json.dialogs[0].action, 'dismissed');
    assert.equal((await ok('/v1/extract', { contains: 'Archive' })).text.includes('Archive cancelled'), true);
    const a = await ok('/v1/act', { action: 'click', target: { name: 'Archive item' }, approved: true, expect: { text_visible: 'Archived' } });
    assert.equal(a.dialogs[0].action, 'accepted');
    const s = await ok('/v1/act', { action: 'click', target: { name: 'Save draft' } });
    assert.equal(s.dialogs[0].type, 'alert');
  });

  test('uploads only from permitted roots', async () => {
    const f = join(uploadDir, 'report.csv');
    writeFileSync(f, 'a,b\n1,2\n');
    await ok('/v1/navigate', { url: lab + '/upload', force: true });
    const r = await ok('/v1/act', { action: 'upload', target: { label: 'Report file' }, files: [f], expect: { text_visible: 'Selected: report.csv' } });
    assert.equal(r.verified, true);
    const denied = await call('/v1/act', { action: 'upload', target: { label: 'Report file' }, files: ['/etc/hosts'] });
    assert.equal(denied.status, 403);
  });

  test('downloads are blocked unless explicitly allowed', async () => {
    await ok('/v1/navigate', { url: lab + '/download', force: true });
    await ok('/v1/act', { action: 'click', target: { name: 'Download report' } });
    let h = (rt.sessions.get('default')!.downloads.at(-1))!;
    for (let i = 0; i < 200 && !h; i++) await new Promise((r) => setTimeout(r, 20)), (h = rt.sessions.get('default')!.downloads.at(-1)!);
    assert.equal(h.status, 'blocked');
    await ok('/v1/act', { action: 'click', target: { name: 'Download report' }, allow_download: true });
    let last = rt.sessions.get('default')!.downloads.at(-1)!;
    for (let i = 0; i < 250 && last.status !== 'saved'; i++) await new Promise((r) => setTimeout(r, 20)), (last = rt.sessions.get('default')!.downloads.at(-1)!);
    assert.equal(last.status, 'saved');
  });

  test('menus and tabs (ARIA widgets)', async () => {
    await ok('/v1/navigate', { url: lab + '/menu', force: true });
    await ok('/v1/act', { action: 'click', target: { role: 'button', name: 'Account' } });
    const o = await ok('/v1/observe', {});
    assert.deepEqual(o.page.menus[0], ['Profile', 'Billing']);
    await ok('/v1/act', { action: 'click', target: { role: 'menuitem', name: 'Billing' }, expect: { text_visible: 'Billing settings' } });
    const t = await ok('/v1/act', { action: 'click', target: { role: 'tab', name: 'Activity' }, expect: { text_visible: 'Activity panel' } });
    assert.equal(t.verified, true);
  });

  test('extracts a documentation section by heading and a table', async () => {
    await ok('/v1/navigate', { url: lab + '/docs/getting-started', force: true });
    const sec = await ok('/v1/extract', { within: 'Configuration' });
    assert.match(sec.text, /doculib\.toml/);
    assert.ok(!sec.text.includes('doculib build'), 'section must stop at the next heading');
    await ok('/v1/navigate', { url: lab + '/shop', force: true });
    const tbl = await ok('/v1/extract', { table: 0 });
    assert.equal(tbl.total_rows, 5);
  });

  test('select_text and read_text', async () => {
    await ok('/v1/navigate', { url: lab + '/docs/getting-started', force: true });
    const r = await ok('/v1/act', { action: 'read_text', target: { text: 'pip install doculib==4.2.0' } });
    assert.equal(r.text, 'pip install doculib==4.2.0');
  });
});

describe('connection control', () => {
  test('disconnect stays detached until reconnect, which restores the page', async () => {
    await ok('/v1/navigate', { url: lab + '/nav2', force: true });
    await ok('/v1/control', { op: 'disconnect' });
    const r = await call('/v1/observe', {});
    assert.equal(r.status, 503);
    assert.equal(r.json.code, 'browser_detached');
    await ok('/v1/control', { op: 'reconnect' });
    const o = await ok('/v1/observe', {});
    assert.equal(o.page.title, 'Page Two');
  });
});
