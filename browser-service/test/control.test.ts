// Single-controller lease, process lock, crash recovery, persistence and deduplication (real Chromium).
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { mkdtempSync, readFileSync, writeFileSync } from 'node:fs';
import type { AddressInfo } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { after, before, beforeEach, describe, test } from 'node:test';
import { createLab } from '../lab/server.ts';
import { acquireProcessLock } from '../src/control.ts';
import { BrowserRuntime } from '../src/runtime.ts';
import { createApp } from '../src/server.ts';

process.env.BROWSER_TEST_HOOKS = '1';
let lab = '';
let rt: BrowserRuntime;
const stateDir = mkdtempSync(join(tmpdir(), 'apex-state-'));
const closers: (() => Promise<void> | void)[] = [];
const servers: import('node:http').Server[] = [];

async function listen(server: import('node:http').Server): Promise<string> {
  await new Promise<void>((r) => server.listen(0, '127.0.0.1', () => r()));
  servers.push(server);
  return `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
}
async function post(base: string, path: string, body: unknown, lease?: string) {
  const res = await fetch(base + path, { method: 'POST', headers: { 'Content-Type': 'application/json', ...(lease ? { 'x-apex-lease': lease } : {}) }, body: JSON.stringify(body) });
  return { status: res.status, json: (await res.json()) as any };
}
const clicks = async (): Promise<string[]> => (await (await fetch(lab + '/navlab/api/state')).json()).clicks;

before(async () => {
  const l = createLab();
  lab = await listen(l.server);
  rt = new BrowserRuntime();
  rt.headless = true;
  closers.push(() => rt.close());
});
after(async () => {
  for (const c of closers.reverse()) await c();
  for (const s of servers) s.closeAllConnections?.(), s.close();
});
beforeEach(async () => {
  await fetch(lab + '/navlab/api/reset');
});

describe('single controller', () => {
  test('a held lease locks state-changing requests to its holder; reads and emergency pause stay open', async () => {
    const api = await listen(createApp(rt, { stateDir: mkdtempSync(join(tmpdir(), 'apex-lease-')) }));
    const a = await post(api, '/v1/lease', { op: 'acquire', owner: 'apexd:test', ttl_ms: 60000 });
    assert.equal(a.status, 200);
    const other = await post(api, '/v1/lease', { op: 'acquire', owner: 'another-agent' });
    assert.equal(other.status, 423);
    assert.equal(other.json.code, 'controller_locked');
    const denied = await post(api, '/v1/navigate', { url: lab + '/navlab/long', force: true });
    assert.equal(denied.status, 423, 'navigation without the lease is refused');
    assert.equal((await post(api, '/v1/nav', { op: 'state' })).status, 200, 'reading state is open');
    assert.equal((await post(api, '/v1/navigate', { url: lab + '/navlab/long', force: true }, a.json.token)).status, 200);
    assert.equal((await post(api, '/v1/nav', { op: 'interact', target: { role: 'button', name: 'Reach me' } })).status, 423);
    const ok = await post(api, '/v1/nav', { op: 'interact', target: { role: 'button', name: 'Reach me' } }, a.json.token);
    assert.equal(ok.json.outcome, 'completed');
    assert.equal((await post(api, '/v1/control', { op: 'pause' })).status, 200, 'an emergency pause is never locked out');
    assert.equal((await post(api, '/v1/control', { op: 'resume' })).status, 423, 'resuming needs the lease');
    assert.equal((await post(api, '/v1/control', { op: 'resume' }, a.json.token)).status, 200);
    const h = await (await fetch(api + '/v1/health')).json();
    assert.equal(h.control.lease.owner, 'apexd:test');
    assert.equal((await post(api, '/v1/lease', { op: 'release', token: a.json.token })).json.released, true);
    assert.equal((await post(api, '/v1/navigate', { url: lab + '/navlab/boundary', force: true })).status, 200, 'released: open again');
    assert.deepEqual(await clicks(), ['long']);
  });

  test('an expired lease no longer locks the browser', async () => {
    const api = await listen(createApp(rt, { stateDir: mkdtempSync(join(tmpdir(), 'apex-lease-')) }));
    const a = await post(api, '/v1/lease', { op: 'acquire', owner: 'short', ttl_ms: 5000 });
    assert.equal((await post(api, '/v1/lease', { op: 'acquire', owner: 'other' })).status, 423);
    await new Promise((r) => setTimeout(r, 5300));
    const b = await post(api, '/v1/lease', { op: 'acquire', owner: 'other' });
    assert.equal(b.status, 200);
    assert.notEqual(b.json.token, a.json.token);
    await post(api, '/v1/lease', { op: 'release', token: b.json.token });
  });

  test('a lease whose holder process exited is freed at once, not after its TTL', async () => {
    const api = await listen(createApp(rt, { stateDir: mkdtempSync(join(tmpdir(), 'apex-lease-')) }));
    const child = spawn('sleep', ['30']);
    const held = await post(api, '/v1/lease', { op: 'acquire', owner: 'apexd:old', pid: child.pid, ttl_ms: 600000 });
    assert.equal(held.status, 200);
    assert.equal((await post(api, '/v1/lease', { op: 'acquire', owner: 'apexd:new' })).status, 423, 'locked while the holder lives');
    child.kill();
    await new Promise((r) => child.once('exit', r));
    const next = await post(api, '/v1/lease', { op: 'acquire', owner: 'apexd:new' });
    assert.equal(next.status, 200, JSON.stringify(next.json));
    await post(api, '/v1/lease', { op: 'release', token: next.json.token });
  });

  test('process lock: a live holder refuses a second controller; a dead holder is taken over', async () => {
    const dir = mkdtempSync(join(tmpdir(), 'apex-locks-'));
    const first = acquireProcessLock('cdp-127.0.0.1-9222', dir);
    // another live process holds it
    const child = spawn('sleep', ['30']);
    writeFileSync(first.path, JSON.stringify({ pid: child.pid, key: 'k', started: 'now' }));
    assert.throws(() => acquireProcessLock('cdp-127.0.0.1-9222', dir), /already controls/);
    child.kill();
    await new Promise((r) => child.once('exit', r));
    const again = acquireProcessLock('cdp-127.0.0.1-9222', dir);
    assert.equal(again.took_over_stale, child.pid);
    again.release();
  });
});

describe('crash recovery, persistence and deduplication', () => {
  test('a replayed idempotency key returns the recorded result after a restart; the click happens once', async () => {
    const api1 = await listen(createApp(rt, { stateDir }));
    await post(api1, '/v1/navigate', { url: lab + '/navlab/long', force: true });
    const first = await post(api1, '/v1/nav', { op: 'interact', target: { role: 'button', name: 'Reach me' }, idempotency_key: 'step-42' });
    assert.equal(first.json.outcome, 'completed');
    // "restart": a new app over the same state directory
    const api2 = await listen(createApp(rt, { stateDir }));
    const replay = await post(api2, '/v1/nav', { op: 'interact', target: { role: 'button', name: 'Reach me' }, idempotency_key: 'step-42' });
    assert.equal(replay.json.deduplicated, true);
    assert.equal(replay.json.outcome, 'completed');
    assert.deepEqual(await clicks(), ['long'], 'clicked exactly once');
    const persisted = JSON.parse(readFileSync(join(stateDir, 'actions.json'), 'utf8'));
    assert.ok(persisted.actions.some((a: any) => a.key.endsWith('|step-42')));
    await new Promise((r) => setTimeout(r, 300));
    const nav = JSON.parse(readFileSync(join(stateDir, 'nav.json'), 'utf8'));
    assert.ok(nav.states.default.last_transition || nav.states.default.outcome, 'navigation state is on disk');
  });

  test('a crashed tab is recovered and the navigation operation still completes', async () => {
    const api = await listen(createApp(rt, { stateDir: mkdtempSync(join(tmpdir(), 'apex-crash-')) }));
    await post(api, '/v1/navigate', { url: lab + '/navlab/nested', force: true });
    await rt.crashPage();
    const r = await post(api, '/v1/nav', { op: 'interact', target: { role: 'button', name: 'Open exercise' } });
    assert.equal(r.status, 200, JSON.stringify(r.json));
    assert.equal(r.json.outcome, 'completed');
    assert.ok(rt.recoveries >= 1);
    assert.deepEqual(await clicks(), ['nested']);
  });

  test('a crashed browser process is relaunched and navigation continues', async () => {
    const api = await listen(createApp(rt, { stateDir: mkdtempSync(join(tmpdir(), 'apex-crash-')) }));
    await post(api, '/v1/navigate', { url: lab + '/navlab/long', force: true });
    assert.equal((await post(api, '/v1/control', { op: 'crash' })).status, 200);
    await post(api, '/v1/navigate', { url: lab + '/navlab/long', force: true });
    const r = await post(api, '/v1/nav', { op: 'interact', target: { role: 'button', name: 'Reach me' } });
    assert.equal(r.json.outcome, 'completed', JSON.stringify(r.json));
    assert.deepEqual(await clicks(), ['long']);
  });
});

describe('fixes found on the live platform', () => {
  test('a target above the starting position is found by searching upward after the bottom', async () => {
    const api = await listen(createApp(rt, { stateDir: mkdtempSync(join(tmpdir(), 'apex-up-')) }));
    await post(api, '/v1/navigate', { url: lab + '/navlab/virtual-mid', force: true });
    const r = await post(api, '/v1/nav', { op: 'interact', target: { role: 'button', name: 'Entry 30', exact: true }, timeout_ms: 90000 });
    assert.equal(r.json.outcome, 'completed', JSON.stringify(r.json.reach?.diagnoses));
    assert.ok(r.json.reach.diagnoses.some((d: string) => /searched next/.test(d)));
    assert.deepEqual(await clicks(), ['entry-30']);
  });

  test('a lesson kept covered by a lock layer is reported as blocked, not clicked', async () => {
    const api = await listen(createApp(rt, { stateDir: mkdtempSync(join(tmpdir(), 'apex-lock-')) }));
    await post(api, '/v1/navigate', { url: lab + '/navlab/locked', force: true });
    const r = await post(api, '/v1/nav', { op: 'interact', target: { role: 'link', name: 'Practice lesson' } });
    assert.equal(r.json.outcome, 'blocked', JSON.stringify(r.json));
    assert.match(r.json.reason, /lock/);
    assert.deepEqual(await clicks(), []);
  });

  test('a page that mounts its content after load is waited for, not reported empty', async () => {
    const api = await listen(createApp(rt, { stateDir: mkdtempSync(join(tmpdir(), 'apex-shell-')) }));
    await post(api, '/v1/navigate', { url: lab + '/navlab/late-shell', force: true });
    const r = await post(api, '/v1/nav', { op: 'interact', target: { role: 'button', name: 'Try writing the code' } });
    assert.equal(r.json.outcome, 'completed', JSON.stringify(r.json.reach));
    assert.ok(r.json.reach.attempts.some((a: any) => a.strategy === 'wait_for_content'));
    assert.deepEqual(await clicks(), ['late']);
  });

  test('a fill-in-the-blank exercise is detected as an editor, read, filled with verification, run, and its output read', async () => {
    const api = await listen(createApp(rt, { stateDir: mkdtempSync(join(tmpdir(), 'apex-blanks-')) }));
    await post(api, '/v1/navigate', { url: lab + '/navlab/blanks', force: true });
    const reach = await post(api, '/v1/nav', { op: 'reach', target: { css: 'input[name="fitbBlock1"]' } });
    assert.equal(reach.json.outcome, 'reached', JSON.stringify(reach.json));
    const obs = await post(api, '/v1/observe', { mode: 'full' });
    const eds = obs.json.page.editors;
    const blanksAt = eds.findIndex((e: any) => e.type === 'blanks');
    assert.ok(blanksAt >= 0, 'the fill-in-the-blank block is listed as an editor: ' + JSON.stringify(eds));
    const sec = await post(api, '/v1/section', { editor_index: blanksAt });
    assert.equal(sec.status, 200, JSON.stringify(sec.json));
    assert.equal(sec.json.editor.type, 'blanks');
    assert.equal(sec.json.blanks.length, 1);
    assert.match(sec.json.editor.text, /⟦____⟧\nif books == 100:/);
    assert.ok(sec.json.controls.some((c: any) => c.name === 'Run code'), 'the section owns its Run control');
    const set = await post(api, '/v1/editor', { op: 'set', code: 'books = 80', editor: { type: 'blanks', index: 0 } });
    assert.equal(set.status, 422, 'the program is never replaced wholesale');
    const fill = await post(api, '/v1/nav', { op: 'interact', action: 'fill', value: 'books = 80', target: { css: 'input[name="fitbBlock1"]' } });
    assert.equal(fill.json.outcome, 'completed', JSON.stringify(fill.json));
    const again = await post(api, '/v1/nav', { op: 'interact', action: 'fill', value: 'books = 80', target: { css: 'input[name="fitbBlock1"]' } });
    assert.equal(again.json.outcome, 'no_action_needed');
    const read = await post(api, '/v1/editor', { op: 'read', editor: { type: 'blanks', index: 0 } });
    assert.match(read.json.text, /⟦books = 80⟧/);
    const run = await post(api, '/v1/nav', { op: 'interact', target: { role: 'button', name: 'Run code', near: 'input[name="fitbBlock1"]' } });
    assert.equal(run.json.outcome, 'completed', JSON.stringify(run.json));
    const after = await post(api, '/v1/section', { editor_index: blanksAt });
    assert.match(after.json.text, /books is 80, so nothing is printed/);
    // once done, the platform disables the blank: the exercise stays listed, as locked
    const done = await post(api, '/v1/observe', { mode: 'full' });
    const ed = done.json.page.editors.find((e: any) => e.type === 'blanks');
    assert.ok(ed && ed.locked === true, JSON.stringify(done.json.page.editors));
    assert.equal(after.json.editor.locked, true);
    assert.deepEqual(await clicks(), ['run:books = 80']);
  });

  test('a locked lesson card (plain text, no link) is reported blocked quickly; an open one is followed', async () => {
    const api = await listen(createApp(rt, { stateDir: mkdtempSync(join(tmpdir(), 'apex-cards-')) }));
    await post(api, '/v1/navigate', { url: lab + '/navlab/lesson-list', force: true });
    const t0 = Date.now();
    const locked = await post(api, '/v1/nav', { op: 'interact', target: { text: 'Practice lesson', exact: true } });
    assert.equal(locked.json.outcome, 'blocked', JSON.stringify(locked.json));
    assert.match(locked.json.reason, /not an interactive control/);
    assert.ok(Date.now() - t0 < 2500, `took ${Date.now() - t0} ms`);
    const open = await post(api, '/v1/nav', { op: 'interact', target: { text: 'Statement lesson', exact: true } });
    assert.equal(open.json.outcome, 'completed', JSON.stringify(open.json));
    assert.deepEqual(await clicks(), ['open-lesson']);
  });

  test('a sign-in wall is reported as blocked at once, for reach and advance', async () => {
    const api = await listen(createApp(rt, { stateDir: mkdtempSync(join(tmpdir(), 'apex-login-')) }));
    await post(api, '/v1/navigate', { url: lab + '/navlab/login', force: true });
    const t0 = Date.now();
    const r = await post(api, '/v1/nav', { op: 'reach', target: { text: 'Lesson 3' } });
    assert.equal(r.json.outcome, 'blocked', JSON.stringify(r.json));
    assert.match(r.json.reason, /sign-in/);
    const a = await post(api, '/v1/nav', { op: 'advance' });
    assert.equal(a.json.outcome, 'blocked');
    assert.ok(Date.now() - t0 < 3000, `took ${Date.now() - t0} ms`);
    const st = (await post(api, '/v1/nav', { op: 'state' })).json.state;
    assert.equal(st.page_kind, 'login');
    // the dashboard state describes THIS operation: no stale strategy or failures from earlier ones
    assert.equal(st.history.at(-1).strategy, 'sign_in_wall');
    assert.equal(st.failed_interactions, 0);
  });

  test('advance finds a Next control that mounts only at the end of a nested panel, in one bounded search', async () => {
    const api = await listen(createApp(rt, { stateDir: mkdtempSync(join(tmpdir(), 'apex-adv-')) }));
    await post(api, '/v1/navigate', { url: lab + '/navlab/lazy-next', force: true });
    const t0 = Date.now();
    const r = await post(api, '/v1/nav', { op: 'advance' });
    assert.equal(r.json.outcome, 'completed', JSON.stringify(r.json));
    assert.equal(new URL(r.json.transition.to).pathname, '/navlab/chapter/2');
    assert.ok(Date.now() - t0 < 25000);
    assert.deepEqual(await clicks(), ['lazy-next']);
  });
});
