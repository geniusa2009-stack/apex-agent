// Adaptive navigation engine: real Chromium against layouts that defeat naive scrolling and clicking.
// Outcomes are checked server-side (what the lab actually received), not only from the engine's own report.
import assert from 'node:assert/strict';
import type { AddressInfo } from 'node:net';
import { after, before, beforeEach, describe, test } from 'node:test';
import { createLab } from '../lab/server.ts';
import { BrowserRuntime } from '../src/runtime.ts';
import { createApp } from '../src/server.ts';

let lab = '';
let api = '';
let rt: BrowserRuntime;
const closers: (() => Promise<void> | void)[] = [];

async function listen(server: import('node:http').Server): Promise<string> {
  await new Promise<void>((r) => server.listen(0, '127.0.0.1', () => r()));
  closers.push(() => new Promise<void>((r) => server.close(() => r())));
  return `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
}

async function post(path: string, body: unknown): Promise<{ status: number; json: any }> {
  const res = await fetch(api + path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  return { status: res.status, json: await res.json() };
}
async function nav(body: Record<string, unknown>): Promise<any> {
  const r = await post('/v1/nav', body);
  assert.equal(r.status, 200, JSON.stringify(r.json));
  return r.json;
}
async function open(path: string) {
  const r = await post('/v1/navigate', { url: lab + path, force: true });
  assert.equal(r.status, 200, JSON.stringify(r.json));
}
async function clicks(): Promise<string[]> {
  return (await (await fetch(lab + '/navlab/api/state')).json()).clicks;
}
const strategies = (r: any) => (r.attempts ?? r.reach?.attempts ?? []).map((a: any) => a.strategy);

before(async () => {
  const l = createLab();
  lab = await listen(l.server);
  rt = new BrowserRuntime();
  rt.headless = true;
  api = await listen(createApp(rt));
  closers.push(() => rt.close());
});
after(async () => {
  for (const c of closers.reverse()) await c();
});
beforeEach(async () => {
  await fetch(lab + '/navlab/api/reset');
});

describe('adaptive navigation engine', () => {
  test('inspection finds the container that owns the content, sticky/fixed elements, overlays and iframes', async () => {
    await open('/navlab/nested');
    const i = (await nav({ op: 'inspect' })).inspection;
    const doc = i.containers.find((c: any) => c.kind === 'document');
    assert.ok(doc.at_bottom && doc.at_top, 'the document itself cannot scroll on this page');
    assert.ok(i.containers.some((c: any) => c.kind === 'element' && /Lesson panel/.test(c.label)), JSON.stringify(i.containers));
    await open('/navlab/sticky');
    const s = (await nav({ op: 'inspect' })).inspection;
    assert.ok(s.fixed.some((f: any) => f.position === 'sticky') && s.fixed.some((f: any) => f.position === 'fixed'), JSON.stringify(s.fixed));
    await open('/navlab/overlay');
    const o = (await nav({ op: 'inspect' })).inspection;
    assert.equal(o.page_kind, 'dialog');
    assert.ok(o.overlays[0].buttons.includes('Reject non-essential'));
    await open('/navlab/iframe');
    assert.equal((await nav({ op: 'inspect' })).inspection.iframes[0].same_origin, true);
  });

  test('normal document scrolling reaches and clicks a target at the end', async () => {
    await open('/navlab/long');
    const r = await nav({ op: 'interact', target: { role: 'button', name: 'Reach me' } });
    assert.equal(r.outcome, 'completed', JSON.stringify(r));
    assert.deepEqual(await clicks(), ['long']);
    assert.ok(strategies(r).includes('scroll_into_view'));
  });

  test('nested container: scrolls the inner panel (not the document) and loads content until the target mounts', async () => {
    await open('/navlab/nested');
    const r = await nav({ op: 'interact', target: { role: 'button', name: 'Open exercise' } });
    assert.equal(r.outcome, 'completed', JSON.stringify(r.reach));
    assert.deepEqual(await clicks(), ['nested']);
    const scrolls = r.reach.attempts.filter((a: any) => a.phase === 'scroll' && a.strategy.startsWith('search'));
    assert.ok(scrolls.length >= 2, 'content had to be loaded incrementally');
    assert.ok(scrolls.every((a: any) => /Lesson panel/.test(a.container)), JSON.stringify(scrolls.map((a: any) => a.container)));
    assert.ok(scrolls.some((a: any) => a.new_content), 'newly loaded content was detected');
  });

  test('scroll boundary: reports not_found within a bounded number of steps', async () => {
    await open('/navlab/boundary');
    const t0 = Date.now();
    const r = await nav({ op: 'reach', target: { text: 'Nonexistent control' }, visual: false });
    assert.equal(r.outcome, 'not_found');
    assert.ok(r.diagnoses.some((d: string) => /boundary/.test(d)), JSON.stringify(r.diagnoses));
    assert.ok(Date.now() - t0 < 30000);
  });

  test('three consecutive failed wheel scrolls are diagnosed and a different method reaches the target', async () => {
    await open('/navlab/wheel-trap');
    const r = await nav({ op: 'interact', target: { role: 'button', name: 'Finish reading' } });
    assert.equal(r.outcome, 'completed', JSON.stringify(r.reach.attempts.slice(-6)));
    const a = r.reach.attempts;
    const wheel = a.filter((x: any) => x.strategy === 'search_wheel');
    assert.ok(wheel.length >= 3 && wheel.slice(0, 3).every((x: any) => x.moved === false), 'wheel failed three times');
    assert.ok(a.some((x: any) => x.phase === 'diagnose' && /wheel/.test(x.diagnosis)), 'the failure was diagnosed');
    assert.ok(a.some((x: any) => x.strategy === 'search_dom' && x.moved), 'a different method then moved the container');
    assert.equal(wheel.length, 3, 'wheel was not repeated after the diagnosis');
    assert.deepEqual(await clicks(), ['wheel-trap']);
  });

  test('sticky header and fixed banner: an obscured target is cleared before a real click', async () => {
    await open('/navlab/sticky');
    const r = await nav({ op: 'interact', target: { role: 'button', name: 'Covered action' } });
    assert.equal(r.outcome, 'completed', JSON.stringify(r.reach));
    assert.ok(strategies(r).includes('clear_obstruction'), JSON.stringify(strategies(r)));
    assert.deepEqual(await clicks(), ['sticky'], 'clicked exactly once');
  });

  test('modal overlay: dismissed with the privacy-preserving choice, never "Accept all"', async () => {
    await open('/navlab/overlay');
    const r = await nav({ op: 'interact', target: { role: 'button', name: 'Behind button' } });
    assert.equal(r.outcome, 'completed', JSON.stringify(r.reach));
    assert.ok(strategies(r).includes('dismiss_overlay'));
    assert.deepEqual(await clicks(), ['overlay']);
  });

  test('hidden targets: opens a closed <details> and an aria-controlled panel first', async () => {
    await open('/navlab/hidden');
    const a = await nav({ op: 'interact', target: { role: 'button', name: 'Hidden action' } });
    assert.equal(a.outcome, 'completed', JSON.stringify(a.reach));
    const b = await nav({ op: 'interact', target: { role: 'button', name: 'Panel action' } });
    assert.equal(b.outcome, 'completed', JSON.stringify(b.reach));
    assert.deepEqual(await clicks(), ['details', 'panel']);
  });

  test('virtualised list: row 734 only exists after scrolling to it', async () => {
    await open('/navlab/virtual');
    const r = await nav({ op: 'interact', target: { role: 'button', name: 'Record 734', exact: true }, timeout_ms: 60000 });
    assert.equal(r.outcome, 'completed', JSON.stringify(r.reach.attempts.slice(-4)));
    assert.deepEqual(await clicks(), ['row-734']);
  });

  test('same-origin iframe: reaches and clicks a control inside the frame', async () => {
    await open('/navlab/iframe');
    const r = await nav({ op: 'interact', target: { role: 'button', name: 'Inside frame' } });
    assert.equal(r.outcome, 'completed', JSON.stringify(r.reach));
    assert.deepEqual(await clicks(), ['iframe']);
  });

  test('alternative interaction methods: hidden checkbox via its label, custom dropdown, tabs, disabled control', async () => {
    await open('/navlab/controls');
    const c = await nav({ op: 'interact', target: { role: 'checkbox', name: 'I have read the lesson' }, action: 'check' });
    assert.equal(c.outcome, 'completed', JSON.stringify(c));
    assert.ok(c.methods_tried.length >= 1);
    const again = await nav({ op: 'interact', target: { role: 'checkbox', name: 'I have read the lesson' }, action: 'check' });
    assert.equal(again.outcome, 'no_action_needed', 'a checked box is never toggled back');
    const d = await nav({ op: 'interact', target: { role: 'button', name: 'Choose level' }, action: 'select', value: 'Advanced' });
    assert.equal(d.outcome, 'completed', JSON.stringify(d));
    const t = await nav({ op: 'interact', target: { role: 'tab', name: 'Practice' }, action: 'tab' });
    assert.equal(t.outcome, 'completed');
    const locked = await nav({ op: 'interact', target: { role: 'button', name: 'Locked chapter' } });
    assert.equal(locked.outcome, 'blocked');
    assert.deepEqual(await clicks(), ['agree:true', 'level:Advanced', 'tab:Practice']);
  });

  test('advance: moves question → question → completion screen → next chapter, verifying each transition', async () => {
    await open('/navlab/lesson/q1');
    const seen: string[] = [];
    for (let i = 0; i < 4; i++) {
      const r = await nav({ op: 'advance' });
      assert.equal(r.outcome, 'completed', JSON.stringify(r));
      assert.equal(r.transition.navigated, true);
      assert.ok(r.state.last_transition?.verified);
      seen.push(new URL(r.transition.to).pathname);
    }
    assert.deepEqual(seen, ['/navlab/lesson/q2', '/navlab/lesson/q3', '/navlab/lesson/done', '/navlab/chapter/2']);
    assert.deepEqual(await clicks(), ['next-1', 'next-2', 'next-3', 'next-chapter']);
    const st = (await nav({ op: 'state' })).state;
    assert.equal(st.page_kind, 'content');
    const end = await nav({ op: 'advance' });
    assert.equal(end.outcome, 'not_found', 'no forward control on the last page');
  });

  test('a pattern-only target is accepted and reaches the matching control', async () => {
    await open('/navlab/lesson/q1');
    const r = await nav({ op: 'reach', target: { pattern: '^(Next|Continue)$' } });
    assert.equal(r.outcome, 'reached', JSON.stringify(r));
  });

  test('a blank tab is reported at once instead of waiting for content', async () => {
    const opened = await post('/v1/tabs', { op: 'open' });
    assert.equal(opened.status, 200, JSON.stringify(opened.json));
    const t0 = Date.now();
    const r = await nav({ op: 'reach', target: { text: 'anything' } });
    assert.equal(r.outcome, 'not_found');
    assert.match(r.reason, /blank/);
    assert.ok(Date.now() - t0 < 1500, `took ${Date.now() - t0} ms`);
    await post('/v1/tabs', { op: 'close', index: opened.json.active });
  });

  test('advance skips a disabled Next and takes the enabled route', async () => {
    await open('/navlab/disabled-next');
    const r = await nav({ op: 'advance' });
    assert.equal(r.outcome, 'completed', JSON.stringify(r));
    assert.deepEqual(r.candidates.map((c: any) => c.name), ['Go to the next lesson']);
    assert.deepEqual(await clicks(), ['next-lesson']);
  });

  test('advance searches past disabled Next buttons for a forward control that mounts later', async () => {
    await open('/navlab/disabled-then-lazy');
    const r = await nav({ op: 'advance' });
    assert.equal(r.outcome, 'completed', JSON.stringify(r));
    assert.deepEqual(await clicks(), ['lazy-next-lesson']);
  });

  test('advance takes "go to the review", never "back" or a test', async () => {
    await open('/navlab/to-review');
    const r = await nav({ op: 'advance' });
    assert.equal(r.outcome, 'completed', JSON.stringify(r));
    assert.deepEqual(r.candidates.map((c: any) => c.name), ['Go to the review']);
    assert.deepEqual(await clicks(), ['review']);
  });

  test('advance never restarts or starts anything (live: "ابدأ من البداية" on a review)', async () => {
    await open('/navlab/restart-only');
    const r = await nav({ op: 'advance' });
    assert.equal(r.outcome, 'not_found', JSON.stringify(r));
    assert.deepEqual(await clicks(), []);
  });

  test('Arabic labels must match as a whole: only "الانتقال إلى الدرس التالي" is forward', async () => {
    await open('/navlab/arabic-forward');
    const r = await nav({ op: 'advance' });
    assert.equal(r.outcome, 'completed', JSON.stringify(r));
    assert.deepEqual(r.candidates.map((c: any) => c.name), ['الانتقال إلى الدرس التالي']);
    assert.deepEqual(await clicks(), ['next']);
  });

  test('advance never starts a graded test', async () => {
    await open('/navlab/test-gate');
    const r = await nav({ op: 'advance' });
    assert.equal(r.outcome, 'not_found', JSON.stringify(r));
    assert.deepEqual(await clicks(), []);
  });

  test('irreversible targets still need approval', async () => {
    await open('/irreversible');
    const r = await post('/v1/nav', { op: 'interact', target: { role: 'button', name: 'Delete account' } });
    assert.equal(r.status, 409);
    assert.equal(r.json.error?.code ?? r.json.code, 'approval_required', JSON.stringify(r.json));
  });
});
