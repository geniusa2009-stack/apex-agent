// Real Playwright tests against the deterministic local lab (no network, no mocks).
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import type { ChildProcess } from 'node:child_process';
import { mkdtempSync } from 'node:fs';
import type { AddressInfo } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { after, before, describe, test } from 'node:test';
import { chromium } from 'playwright';
import { createLab } from '../lab/server.ts';
import type { LabState } from '../lab/server.ts';
import { BrowserRuntime } from '../src/runtime.ts';
import { createApp } from '../src/server.ts';

let lab = '';
let api = '';
let labState: LabState;
let rt: BrowserRuntime;
const closers: (() => Promise<void> | void)[] = [];

async function listen(server: import('node:http').Server): Promise<string> {
  await new Promise<void>((r) => server.listen(0, '127.0.0.1', () => r()));
  closers.push(() => new Promise<void>((r) => server.close(() => r())));
  return `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
}

async function call(path: string, body?: unknown, base = api): Promise<{ status: number; json: any }> {
  const res = await fetch(base + path, body === undefined ? {} : { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  return { status: res.status, json: await res.json() };
}

async function ok(path: string, body?: unknown): Promise<any> {
  const r = await call(path, body);
  assert.equal(r.status, 200, `${path} → ${r.status} ${JSON.stringify(r.json)}`);
  return r.json;
}

before(async () => {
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

describe('runtime & navigation', () => {
  test('navigates, observes and reuses one browser', async () => {
    const nav = await ok('/v1/navigate', { url: lab + '/' });
    assert.equal(nav.title, 'Lab Home');
    assert.equal(nav.status, 200);
    const obs = await ok('/v1/observe', { mode: 'full' });
    assert.equal(obs.page.title, 'Lab Home');
    assert.ok(obs.page.controls.some((c: any) => c.role === 'link' && c.name === 'Go to page two'));
    await ok('/v1/navigate', { url: lab + '/nav2' });
    await ok('/v1/navigate', { url: lab + '/' });
    assert.equal(rt.launches, 1, 'browser must not be relaunched between actions');
  });

  test('skips redundant navigation', async () => {
    await ok('/v1/navigate', { url: lab + '/nav2' });
    const again = await ok('/v1/navigate', { url: lab + '/nav2' });
    assert.equal(again.navigated, false);
  });

  test('slow page loads; short timeout reports timeout', async () => {
    const slow = await ok('/v1/navigate', { url: lab + '/slow?ms=600', force: true });
    assert.equal(slow.title, 'Slow page');
    const r = await call('/v1/navigate', { url: lab + '/slow?ms=3000', timeout_ms: 300, force: true });
    assert.equal(r.status, 504);
    assert.equal(r.json.code, 'timeout');
  });

  test('rejects non-http schemes', async () => {
    const r = await call('/v1/navigate', { url: 'file:///etc/passwd' });
    assert.equal(r.status, 422);
    assert.equal(r.json.code, 'invalid_url');
  });

  test('link click detects navigation', async () => {
    await ok('/v1/navigate', { url: lab + '/', force: true });
    const r = await ok('/v1/act', { action: 'click', target: { role: 'link', name: 'Go to page two' } });
    assert.equal(r.navigated, true);
    assert.equal(r.settle, 'navigated');
    assert.match(r.url_after, /nav2$/);
  });
});

describe('waiting & element resolution', () => {
  test('waits for a delayed element (event-driven) and verifies outcome', async () => {
    await ok('/v1/navigate', { url: lab + '/dynamic' });
    const r = await ok('/v1/act', { action: 'click', target: { role: 'button', name: 'Load more' }, expect: { text_visible: 'Loaded!' } });
    assert.equal(r.verified, true);
    assert.match(r.locator, /role\(button/);
  });

  test('waits for slow content', async () => {
    await ok('/v1/navigate', { url: lab + '/slow-content' });
    const r = await ok('/v1/act', { action: 'hover', target: { text: 'Finally here' } });
    assert.equal(r.ok, true);
  });

  test('clicks reliably while the element is constantly re-rendered (stale locators)', async () => {
    await ok('/v1/navigate', { url: lab + '/stale' });
    for (let i = 0; i < 5; i++) await ok('/v1/act', { action: 'click', target: { role: 'button', name: 'Increment' } });
    const obs = await ok('/v1/observe', {});
    assert.match(obs.page.text, /clicks: 5/);
  });

  test('ambiguous targets are refused unless nth is explicit', async () => {
    await ok('/v1/navigate', { url: lab + '/ambiguous' });
    const r = await call('/v1/act', { action: 'click', target: { role: 'button', name: 'Save', exact: true } });
    assert.equal(r.status, 409);
    assert.equal(r.json.code, 'ambiguous');
    assert.equal(r.json.details.candidates.length, 2);
    const unique = await ok('/v1/act', { action: 'click', target: { role: 'button', name: 'Save draft' } });
    assert.equal(unique.ok, true);
    const nth = await ok('/v1/act', { action: 'click', target: { role: 'button', name: 'Save', exact: true, nth: 1 } });
    assert.match(nth.locator, /nth=1/);
  });

  test('not found reports what was tried', async () => {
    const r = await call('/v1/act', { action: 'click', target: { role: 'button', name: 'Does not exist' }, timeout_ms: 500 });
    assert.equal(r.status, 404);
    assert.equal(r.json.code, 'not_found');
  });

  test('Arabic accessible names', async () => {
    await ok('/v1/navigate', { url: lab + '/arabic' });
    const r = await ok('/v1/act', { action: 'click', target: { name: 'حفظ' }, expect: { text_visible: 'تم الحفظ' } });
    assert.equal(r.verified, true);
  });
});

describe('forms, safety & duplicates', () => {
  test('fills a form, detects validation errors, then submits once', async () => {
    labState.submissions = 0;
    await ok('/v1/navigate', { url: lab + '/form', force: true });
    await ok('/v1/act', { action: 'click', target: { role: 'button', name: 'Validate form' } });
    const errs = await ok('/v1/observe', {});
    assert.ok(errs.page.errors.includes('Name is required'), JSON.stringify(errs.page.errors));
    const f1 = await ok('/v1/act', { action: 'fill', target: { label: 'Full name' }, value: 'Alice' });
    assert.equal(f1.verified, true);
    await ok('/v1/act', { action: 'fill', target: { placeholder: 'you@example.com' }, value: 'alice@example.com' });
    await ok('/v1/act', { action: 'select', target: { label: 'Topic' }, value: 'Support' });
    const chk = await ok('/v1/act', { action: 'check', target: { label: 'I agree to the terms' } });
    assert.equal(chk.verified, true);
    const first = await ok('/v1/act', { action: 'click', target: { role: 'button', name: 'Send message' }, approved: true, idempotency_key: 'submit-1', expect: { text_visible: 'Thanks, Alice' } });
    assert.equal(first.verified, true);
    const dup = await ok('/v1/act', { action: 'click', target: { role: 'button', name: 'Send message' }, approved: true, idempotency_key: 'submit-1' });
    assert.equal(dup.deduplicated, true);
    assert.equal(labState.submissions, 1, 'duplicate submission must be prevented');
  });

  test('irreversible clicks require approval', async () => {
    await ok('/v1/navigate', { url: lab + '/irreversible' });
    const r = await call('/v1/act', { action: 'click', target: { role: 'button', name: 'Delete account' } });
    assert.equal(r.status, 409);
    assert.equal(r.json.code, 'approval_required');
    await ok('/v1/act', { action: 'click', target: { role: 'button', name: 'Refresh' } });
    const approved = await ok('/v1/act', { action: 'click', target: { role: 'button', name: 'Delete account' }, approved: true });
    assert.equal(approved.ok, true);
  });

  test('refuses to type credentials', async () => {
    await ok('/v1/navigate', { url: lab + '/login' });
    await ok('/v1/act', { action: 'fill', target: { label: 'Username' }, value: 'alice' });
    const r = await call('/v1/act', { action: 'fill', target: { label: 'Password' }, value: 'hunter2' });
    assert.equal(r.status, 403);
    assert.equal(r.json.code, 'credentials_refused');
  });

  test('observation excludes hidden content', async () => {
    await ok('/v1/navigate', { url: lab + '/hidden' });
    const obs = await ok('/v1/observe', { include_aria: true });
    const all = JSON.stringify(obs);
    for (const secret of ['ANSWER_KEY_42', 'SECRET_HIDDEN_VALUE', 'HIDDEN_TOO']) assert.ok(!all.includes(secret), `leaked ${secret}`);
    assert.match(obs.page.text, /What is 6 x 7/);
  });

  test('incremental observation skips unchanged pages and diffs changed ones', async () => {
    await ok('/v1/navigate', { url: lab + '/dynamic', force: true });
    await ok('/v1/act', { action: 'click', target: { role: 'button', name: 'Load more' }, expect: { text_visible: 'Loaded!' } });
    await ok('/v1/observe', { mode: 'full' });
    const same = await ok('/v1/observe', { mode: 'incremental' });
    assert.equal(same.changed, false);
    await ok('/v1/navigate', { url: lab + '/dynamic', force: true });
    await ok('/v1/observe', { mode: 'full' });
    await ok('/v1/act', { action: 'click', target: { role: 'button', name: 'Load more' }, expect: { text_visible: 'Loaded!' } });
    const changed = await ok('/v1/observe', { mode: 'incremental' });
    assert.equal(changed.changed, true);
    assert.ok(changed.diff.new_text.includes('Loaded!'), JSON.stringify(changed.diff));
  });
});

const SOLUTION = `def solve(nums):
    seen = {}
    for i, n in enumerate(nums):
        if (9 - n) in seen:
            return [seen[9 - n], i]
        seen[n] = i
    return []`;

describe('code editors', () => {
  for (const kind of ['textarea', 'contenteditable', 'codemirror5', 'monaco']) {
    test(`${kind}: detect → enter → verify → submit → read result`, async () => {
      await ok('/v1/navigate', { url: lab + '/editor/' + kind, force: true });
      if (kind === 'monaco') await ok('/v1/act', { action: 'hover', target: { css: '#container[data-ready="1"]' } });
      const det = await ok('/v1/editor', { op: 'detect' });
      assert.ok(det.editors.length >= 1, JSON.stringify(det));
      const expected = kind === 'contenteditable' ? 'contenteditable' : kind;
      assert.equal(det.editors[0].type, expected);
      const r = await ok('/v1/editor', { op: 'submit', code: SOLUTION, submit_target: { role: 'button', name: 'Run' }, result_expect: { text_visible: 'Accepted' } });
      assert.equal(r.verified, true, `entry not verified: ${JSON.stringify(r.attempts)} ${r.mismatch ?? ''}`);
      assert.equal(r.submitted, true);
      assert.equal(r.outcome, 'success', JSON.stringify(r));
      const read = await ok('/v1/editor', { op: 'read' });
      assert.equal(read.text.replace(/ /g, ' ').trimEnd(), SOLUTION);
    });
  }

  test('a transparent textarea over a highlight layer is still a detected editor', async () => {
    await ok('/v1/navigate', { url: lab + '/course/transparent-editor', force: true });
    const obs = await ok('/v1/observe', { mode: 'full' });
    const eds = (obs.page?.editors ?? []) as { type: string }[];
    assert.equal(eds.length, 1, JSON.stringify(obs.page?.editors));
    assert.equal(eds[0].type, 'textarea');
    const set = await ok('/v1/editor', { op: 'set', code: 'print("hello")' });
    assert.equal(set.verified, true, JSON.stringify(set));
    const read = await ok('/v1/editor', { op: 'read' });
    assert.equal(read.text, 'print("hello")');
  });

  test('a click can be scoped to the section that owns a given editor', async () => {
    await ok('/v1/navigate', { url: lab + '/course/two-exercises', force: true });
    const obs = await ok('/v1/observe', { mode: 'full' });
    const eds = (obs.page?.editors ?? []) as { type: string; index: number }[];
    assert.equal(eds.length, 2, JSON.stringify(obs.page?.editors));
    await ok('/v1/act', { action: 'click', target: { name: 'تشغيل الكود', role: 'button' }, scope_editor: 1 });
    const after = await ok('/v1/observe', { mode: 'full' });
    assert.match(after.page?.text ?? '', /ran ex2/, 'the second section\'s Run button must be the one clicked');
    // The same click without a scope is refused rather than guessed, which is why the scope exists.
    const unscoped = await call('/v1/act', { action: 'click', target: { name: 'تشغيل الكود', role: 'button' } });
    assert.equal(unscoped.status, 409);
  });

  test('a section read returns one exercise, not the whole page', async () => {
    await ok('/v1/navigate', { url: lab + '/course/two-exercises', force: true });
    const first = await ok('/v1/section', { editor_index: 0 });
    assert.match(first.text, /اطبع "one"/);
    assert.doesNotMatch(first.text, /اطبع "two"/);
    assert.deepEqual(first.controls.map((c: any) => c.name), ['تشغيل الكود']);
    const second = await ok('/v1/section', { editor_index: 1 });
    assert.match(second.text, /اطبع "two"/);
    assert.equal(second.editor.index, 1);
    const missing = await call('/v1/section', { editor_index: 9 });
    assert.equal(missing.status, 404);
  });

  test('preparing a lazily rendered page mounts its sections, and clicking works through an overlay', async () => {
    await ok('/v1/navigate', { url: lab + '/course/lazy-lesson', force: true });
    const before = await ok('/v1/observe', { mode: 'full' });
    assert.doesNotMatch(before.page?.text ?? '', /اطبع "lazy"/, 'the exercise is not mounted before the page is walked');

    const prepared = await ok('/v1/prepare', {});
    assert.equal(prepared.empty_sections, 0, JSON.stringify(prepared));
    assert.ok(prepared.editors_visible > 0, 'the exercise editor mounted while the page was walked');
    const mounted = await ok('/v1/observe', { mode: 'full' });
    assert.match(mounted.page?.text ?? '', /اطبع "lazy"/);

    // The Run control sits under a transparent overlay: Playwright's hit-tested click cannot land on it.
    const click = await ok('/v1/act', { action: 'click', target: { name: 'تشغيل الكود', role: 'button' } });
    assert.match(String(click.strategy ?? ''), /dom-click|label-click/, JSON.stringify(click));
    const after = await ok('/v1/observe', { mode: 'full' });
    assert.match(after.page?.text ?? '', /ran lazily/);
  });

  test('a disabled control is never pressed by the click fallbacks', async () => {
    await ok('/v1/navigate', { url: lab + '/course/lazy-lesson', force: true });
    await ok('/v1/prepare', {});
    const attempt = await call('/v1/act', { action: 'click', target: { name: 'التالي', role: 'button' }, timeout_ms: 3000 });
    assert.notEqual(attempt.status, 200, 'a disabled control must not be activated');
    const obs = await ok('/v1/observe', { mode: 'full' });
    assert.doesNotMatch(String((obs.page as any)?.text ?? ''), /clicked/);
  });

  test('a checkbox gate is ticked, verified, and its button pressed', async () => {
    await ok('/v1/navigate', { url: lab + '/course/gate-open', force: true });
    const inspect = await ok('/v1/gate', { dry_run: true });
    assert.equal(inspect.found, true, JSON.stringify(inspect));
    assert.equal(inspect.gate.checked, false);
    assert.equal(inspect.gate.dependent_button.disabled, true);

    const done = await ok('/v1/gate', {});
    assert.equal(done.completed, true, JSON.stringify(done));
    const steps = (done.evidence as any[]).map((e) => e.step);
    assert.ok(steps.includes('checkbox ticked'), steps.join(', '));
    assert.ok(steps.includes('button enabled'), steps.join(', '));
    // The page moved on through its own route.
    const after = await ok('/v1/observe', { mode: 'full' });
    assert.match(after.page?.url ?? '', /\/course\/lesson-1$/);
  });

  test('a checkbox the platform disabled is reported, never forced', async () => {
    await ok('/v1/navigate', { url: lab + '/course/gate-settled', force: true });
    const res = await ok('/v1/gate', {});
    assert.equal(res.found, true, JSON.stringify(res));
    assert.equal(res.actionable, false, JSON.stringify(res));
    assert.match(String(res.reason), /disabled by the platform/);
    const after = await ok('/v1/observe', { mode: 'full' });
    assert.match(after.page?.url ?? '', /\/course\/gate-settled$/, 'nothing was clicked on a settled screen');
  });

  test('a multiple-choice option is selected through its visible label', async () => {
    await ok('/v1/navigate', { url: lab + '/course/lazy-lesson', force: true });
    await ok('/v1/prepare', {});
    const choice = await ok('/v1/act', { action: 'click', target: { name: '2 print("x")', role: 'radio' } });
    assert.equal(choice.verified, true, JSON.stringify(choice));
    // The page itself reports which option it now holds, so the assertion rests on the platform's state, not the click.
    const obs = await ok('/v1/observe', { mode: 'full' });
    assert.match(obs.page?.text ?? '', /selected: b/, JSON.stringify(choice.strategy));
  });

  test('link discovery reads the page\'s own forward links for navigation', async () => {
    await ok('/v1/navigate', { url: lab + '/course/lazy-lesson', force: true });
    const links = await ok('/v1/links', { pattern: 'التالي', include_buttons: true });
    const item = (links.items as any[]).find((i) => i.kind === 'link');
    assert.ok(item, JSON.stringify(links));
    assert.match(item.text, /الانتقال إلى الدرس التالي/);
    assert.match(item.href, /\/course\/lesson-1$/);
  });

  test('a section read separates the example panel from the hints that follow it', async () => {
    await ok('/v1/navigate', { url: lab + '/course/example-panel', force: true });
    const sec = await ok('/v1/section', { editor_index: 0 });
    assert.match(sec.example_text, /مثال: النتيجة/);
    assert.match(sec.example_text, /10/);
    assert.doesNotMatch(sec.example_text, /تلميح|variable = value/, 'the hint list is not part of the expected result');
    // The whole section still carries everything the page shows.
    assert.match(sec.text, /تلميح/);
  });

  test('an Ace editor is detected, reports its lock, and accepts code after the page reset', async () => {
    await ok('/v1/navigate', { url: lab + '/course/ace-locked', force: true });
    const obs = await ok('/v1/observe', { mode: 'full' });
    const eds = (obs.page?.editors ?? []) as { type: string; locked?: boolean }[];
    assert.equal(eds.length, 1, JSON.stringify(obs.page?.editors));
    assert.equal(eds[0].type, 'ace');
    assert.equal(eds[0].locked, true);
    // A locked Ace editor refuses input: that is reported at once instead of burning the fill timeout.
    const blocked = await ok('/v1/editor', { op: 'set', code: 'apples = 2' });
    assert.equal(blocked.verified, false);
    assert.equal(blocked.locked, true);
    // The page's own reset control unlocks it, and the same fill then verifies through Ace's own value.
    await ok('/v1/act', { action: 'click', target: { name: 'أعد المحاولة' } });
    const set = await ok('/v1/editor', { op: 'set', code: 'apples = 2\napples = apples + 8\nprint(apples)' });
    assert.equal(set.verified, true, JSON.stringify(set));
    assert.equal(set.read_method, 'ace#getValue');
    const read = await ok('/v1/editor', { op: 'read' });
    assert.equal(read.text, 'apples = 2\napples = apples + 8\nprint(apples)');
  });

  test('a textarea holding old code is replaced, never appended to', async () => {
    await ok('/v1/navigate', { url: lab + '/course/py-sum', force: true });
    // replacing existing content must be authorized explicitly (replace: true); unauthorized it is refused, untouched
    const refused = await call('/v1/editor', { op: 'set', code: 'print(120+80)' });
    assert.equal(refused.status, 409);
    const first = await ok('/v1/editor', { op: 'set', code: 'print(120+80)', replace: true });
    assert.equal(first.verified, true, JSON.stringify(first));
    assert.equal(first.previous_content.trim(), '# Write your code here');
    const second = await ok('/v1/editor', { op: 'set', code: 'print("Cookies and juice cost " + str(120+80) + " codycoins")', replace: true });
    assert.equal(second.verified, true, `entry not verified: ${JSON.stringify(second)}`);
    const read = await ok('/v1/editor', { op: 'read' });
    assert.equal(read.text, 'print("Cookies and juice cost " + str(120+80) + " codycoins")');
  });

  test('reports a wrong answer as an error, not success', async () => {
    await ok('/v1/navigate', { url: lab + '/editor/textarea', force: true });
    const r = await ok('/v1/editor', { op: 'submit', code: 'print("hi")', submit_target: { role: 'button', name: 'Run' }, result_expect: { text_visible: 'Wrong answer' } });
    assert.equal(r.outcome, 'error');
    assert.ok(r.visible_errors.some((e: string) => e.includes('Wrong answer')));
  });
});

describe('control & recovery', () => {
  test('pause holds actions until resume; stop rejects them', async () => {
    await ok('/v1/navigate', { url: lab + '/', force: true });
    await ok('/v1/control', { op: 'pause' });
    let done = false;
    const p = call('/v1/act', { action: 'hover', target: { role: 'link', name: 'Go to page two' } }).then((r) => ((done = true), r));
    await new Promise((r) => setTimeout(r, 300));
    assert.equal(done, false, 'action ran while paused');
    await ok('/v1/control', { op: 'resume' });
    assert.equal((await p).status, 200);
    await ok('/v1/control', { op: 'stop' });
    const stopped = await call('/v1/act', { action: 'hover', target: { role: 'link', name: 'Go to page two' } });
    assert.equal(stopped.status, 423);
    await ok('/v1/control', { op: 'resume' });
  });

  test('recovers from a page (renderer) crash', async () => {
    await ok('/v1/navigate', { url: lab + '/nav2', force: true });
    await rt.crashPage();
    await new Promise((r) => setTimeout(r, 200));
    const obs = await ok('/v1/observe', {});
    assert.equal(obs.page.title, 'Page Two');
  });

  test('recovers from a full browser crash and restores the page', async () => {
    await ok('/v1/navigate', { url: lab + '/nav2', force: true });
    const before = rt.recoveries;
    await rt.crashBrowser();
    const deadline = Date.now() + 5000;
    while (rt.browser?.isConnected() && Date.now() < deadline) await new Promise((r) => setTimeout(r, 50));
    const obs = await ok('/v1/observe', {});
    assert.equal(obs.page.title, 'Page Two');
    assert.ok(rt.recoveries > before);
    assert.equal(rt.launches, 2);
  });

  test('health reports live state', async () => {
    const h = await ok('/v1/health');
    for (const k of ['connected', 'mode', 'current_url', 'title', 'recoveries', 'paused', 'stopped', 'last_action_ms']) assert.ok(k in h, k);
    assert.equal(h.connected, true);
    const m = await ok('/v1/metrics');
    assert.ok(m.metrics.some((x: any) => x.name === 'navigate'));
  });

  test('rejects browser-origin requests', async () => {
    const res = await fetch(api + '/v1/health', { headers: { Origin: 'https://evil.example' } });
    assert.equal(res.status, 403);
  });
});

describe('CDP attachment', () => {
  test('attaches over CDP and reconnects after the browser restarts', async () => {
    const port = 9300 + Math.floor(Math.random() * 500);
    const exe = chromium.executablePath();
    const startChrome = (): ChildProcess =>
      spawn(exe, [`--remote-debugging-port=${port}`, '--headless=new', `--user-data-dir=${mkdtempSync(join(tmpdir(), 'apex-cdp-'))}`, '--no-first-run', '--no-default-browser-check', 'about:blank'], { stdio: 'ignore' });
    const waitUp = async () => {
      for (let i = 0; i < 100; i++) {
        try {
          if ((await fetch(`http://127.0.0.1:${port}/json/version`)).ok) return;
        } catch {}
        await new Promise((r) => setTimeout(r, 100));
      }
      throw new Error('chrome did not start');
    };
    let chrome = startChrome();
    await waitUp();
    const cdp = new BrowserRuntime();
    cdp.cdpUrl = `http://127.0.0.1:${port}`;
    cdp.mode = 'cdp';
    const s1 = await cdp.session('cdp');
    await s1.page.goto(lab + '/nav2');
    assert.equal(await s1.page.title(), 'Page Two');
    chrome.kill('SIGKILL');
    const deadline = Date.now() + 5000;
    while (cdp.browser?.isConnected() && Date.now() < deadline) await new Promise((r) => setTimeout(r, 50));
    chrome = startChrome();
    await waitUp();
    const s2 = await cdp.session('cdp');
    assert.equal(cdp.launches, 2, 'should have re-attached');
    assert.equal(await s2.page.title(), 'Page Two', 'last URL restored after reconnect');
    await cdp.close();
    chrome.kill('SIGKILL');
  });
});
