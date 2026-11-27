// Action lifecycle and verification infrastructure: delayed reactions (never failure by time), selection-only state,
// late controls, editor preservation/clearing/integrity, re-rendering, interrupted requests without duplication.
import assert from 'node:assert/strict';
import { mkdtempSync } from 'node:fs';
import type { AddressInfo } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { after, before, beforeEach, describe, test } from 'node:test';
import { createLab } from '../lab/server.ts';
import { BrowserRuntime } from '../src/runtime.ts';
import { createApp } from '../src/server.ts';

let lab = '';
let api = '';
let rt: BrowserRuntime;
const servers: import('node:http').Server[] = [];
async function listen(server: import('node:http').Server): Promise<string> {
  await new Promise<void>((r) => server.listen(0, '127.0.0.1', () => r()));
  servers.push(server);
  return `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
}
async function post(path: string, body: unknown, signal?: AbortSignal) {
  const res = await fetch(api + path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body), signal });
  return { status: res.status, json: (await res.json()) as any };
}
const open = (p: string) => post('/v1/navigate', { url: lab + p, force: true });
const clicks = async (): Promise<string[]> => (await (await fetch(lab + '/navlab/api/state')).json()).clicks;

before(async () => {
  lab = await listen(createLab().server);
  rt = new BrowserRuntime();
  rt.headless = true;
  api = await listen(createApp(rt, { stateDir: mkdtempSync(join(tmpdir(), 'apex-life-')) }));
});
after(async () => {
  await rt.close();
  for (const s of servers) s.closeAllConnections?.(), s.close();
});
beforeEach(async () => {
  await fetch(lab + '/navlab/api/reset');
});

describe('action lifecycle', () => {
  test('a reaction 2.5 s after the click is verified, with its reaction time', async () => {
    await open('/navlab/delayed');
    const r = (await post('/v1/nav', { op: 'interact', target: { role: 'button', name: 'Check answer' } })).json;
    assert.equal(r.outcome, 'completed', JSON.stringify(r));
    assert.equal(r.lifecycle.state, 'verified');
    assert.ok(r.lifecycle.reaction_ms >= 2000, String(r.lifecycle.reaction_ms));
  });

  test('a reaction after 6 s is "unknown" (never failed), and settling later verifies it without clicking again', async () => {
    await open('/navlab/very-delayed');
    const r = (await post('/v1/nav', { op: 'interact', target: { role: 'button', name: 'Check answer' } })).json;
    assert.equal(r.outcome, 'unknown', JSON.stringify(r));
    assert.equal(r.lifecycle.state, 'unknown');
    const st = (await post('/v1/nav', { op: 'state' })).json.state;
    assert.equal(st.actions.at(-1).state, 'unknown', 'a pending reaction is not recorded as failure');
    const s = (await post('/v1/nav', { op: 'settle', action_id: r.lifecycle.id, timeout_ms: 6000 })).json;
    assert.equal(s.action.state, 'verified', JSON.stringify(s.action));
    assert.equal(s.action.late, true);
    assert.deepEqual(await clicks(), ['very-delayed'], 'clicked exactly once');
  });

  test('a selection that changes only a class, or only a hidden radio under a deep label, is verified', async () => {
    await open('/navlab/selection-only');
    const a = (await post('/v1/nav', { op: 'interact', target: { text: 'Option B', exact: true } })).json;
    assert.equal(a.outcome, 'completed', JSON.stringify(a));
    const c = (await post('/v1/nav', { op: 'interact', target: { text: 'Option C', exact: true } })).json;
    assert.equal(c.outcome, 'completed', JSON.stringify(c));
  });

  test('a control hidden at first and shown 1.5 s later is waited for, not reported blocked', async () => {
    await open('/navlab/late-control');
    const r = (await post('/v1/nav', { op: 'interact', target: { role: 'button', name: 'Submit step' } })).json;
    assert.equal(r.outcome, 'completed', JSON.stringify(r.reach));
    assert.deepEqual(await clicks(), ['late-control']);
  });

  test('a target re-rendered every 200 ms is clicked exactly once', async () => {
    await open('/navlab/rerender');
    const r = (await post('/v1/nav', { op: 'interact', target: { role: 'button', name: 'Save progress' }, verify_ms: 1500 })).json;
    assert.ok(['completed', 'unknown'].includes(r.outcome), JSON.stringify(r));
    assert.deepEqual(await clicks(), ['rerender']);
  });
});

describe('editor preservation, clearing and integrity', () => {
  test('existing content is preserved unless replacement is authorized; the previous content is returned', async () => {
    await open('/navlab/editor-starter');
    const refused = await post('/v1/editor', { op: 'set', code: 'print(1)' });
    assert.equal(refused.status, 409);
    assert.equal(refused.json.code, 'replace_not_authorized');
    assert.equal(refused.json.details.current, 'print()');
    assert.equal((await post('/v1/editor', { op: 'read' })).json.text, 'print()', 'nothing was changed');
    const ok = (await post('/v1/editor', { op: 'set', code: 'print(1)', replace: true })).json;
    assert.equal(ok.verified, true, JSON.stringify(ok));
    assert.equal(ok.previous_content, 'print()');
    assert.equal(ok.stable, true);
    const same = (await post('/v1/editor', { op: 'set', code: 'print(1)' })).json;
    assert.equal(same.strategy, 'already-present');
  });

  test('clearing is verified even when the page swallows select-all', async () => {
    await open('/navlab/editor-noselectall');
    const r = (await post('/v1/editor', { op: 'set', code: 'new_program()', replace: true })).json;
    assert.equal(r.verified, true, JSON.stringify(r));
    assert.equal((await post('/v1/editor', { op: 'read' })).json.text.trim(), 'new_program()');
  });

  test('an editor that reverts itself after entry is reported, not claimed verified', async () => {
    await open('/navlab/editor-revert');
    const r = (await post('/v1/editor', { op: 'set', code: 'print(42)', replace: true })).json;
    assert.equal(r.verified, false, JSON.stringify(r));
    assert.match(r.mismatch, /changed after entry/);
  });
});

describe('interrupted operations', () => {
  test('a request dropped mid-action and retried with the same key acts once', async () => {
    await open('/navlab/delayed');
    const ctl = new AbortController();
    const first = post('/v1/nav', { op: 'interact', target: { role: 'button', name: 'Check answer' }, idempotency_key: 'retry-1' }, ctl.signal).catch(() => null);
    await new Promise((r) => setTimeout(r, 400));
    ctl.abort(); // the client gives up; the action continues server-side
    await first;
    const retry = (await post('/v1/nav', { op: 'interact', target: { role: 'button', name: 'Check answer' }, idempotency_key: 'retry-1' })).json;
    assert.equal(retry.deduplicated, true, JSON.stringify(retry));
    assert.equal(retry.outcome, 'completed');
    const replay = (await post('/v1/nav', { op: 'interact', target: { role: 'button', name: 'Check answer' }, idempotency_key: 'retry-1' })).json;
    assert.equal(replay.deduplicated, true);
    assert.deepEqual(await clicks(), ['delayed'], 'exactly one click across three requests');
  });
});

describe('fill on a rich code editor', () => {
  test('a covered editor input is written through the verified editor writer; existing code needs replace', async () => {
    await open('/navlab/rich-editor');
    const r = (await post('/v1/nav', { op: 'interact', action: 'fill', value: 'print(2 + 3)', target: { css: '.cm-input' } })).json;
    assert.equal(r.outcome, 'completed', JSON.stringify(r));
    assert.match(r.method, /^editor:/);
    assert.equal((await post('/v1/editor', { op: 'read' })).json.text, 'print(2 + 3)');
    await open('/navlab/rich-editor-filled');
    const kept = (await post('/v1/nav', { op: 'interact', action: 'fill', value: 'print(1)', target: { css: '.cm-input' } })).json;
    assert.equal(kept.outcome, 'blocked', JSON.stringify(kept));
    assert.match(kept.reason, /replace_not_authorized/);
    assert.equal((await post('/v1/editor', { op: 'read' })).json.text, 'old_program()', 'existing code preserved');
    const replaced = (await post('/v1/nav', { op: 'interact', action: 'fill', value: 'print(1)', replace: true, target: { css: '.cm-input' } })).json;
    assert.equal(replaced.outcome, 'completed', JSON.stringify(replaced));
    assert.equal((await post('/v1/editor', { op: 'read' })).json.text, 'print(1)');
  });
});

describe('scroll-only reactions', () => {
  test('a button whose only effect is scrolling the page is verified, not left unknown', async () => {
    await open('/navlab/back-to-top');
    const r = (await post('/v1/nav', { op: 'interact', action: 'click', target: { role: 'button', name: 'Top' } })).json;
    assert.equal(r.outcome, 'completed', JSON.stringify(r));
    assert.match(r.reason, /scrolled/);
  });
});

describe('exercise scoping with fill-in-the-blank blocks', () => {
  test('a blank is filled through its section marker and Run is scoped to its own exercise', async () => {
    await open('/navlab/two-blanks');
    const sec = (await post('/v1/section', { editor_index: 1 })).json;
    assert.equal(sec.editor.type, 'blanks');
    assert.equal(sec.blanks[0].selector, '[data-apex-blank="1-0"]');
    const f = (await post('/v1/nav', { op: 'interact', action: 'fill', value: 'x > 1', target: { css: sec.blanks[0].selector } })).json;
    assert.equal(f.outcome, 'completed', JSON.stringify(f));
    const r = await post('/v1/act', { action: 'click', target: { role: 'button', name: 'Run code' }, scope_editor: 1 });
    assert.equal(r.status, 200, JSON.stringify(r.json));
    const clicks = (await (await fetch(lab + '/navlab/api/state')).json()).clicks;
    assert.deepEqual(clicks, ['run-2:x > 1'], 'the second exercise ran, with its own blank filled');
  });
});

describe('toggles verified on the element that was acted on', () => {
  test('a :not(:checked) target is verified on the ticked box, not on the next match', async () => {
    await open('/navlab/key-points');
    const T = { css: 'main input[name^="summaryCheck"]:not(:checked)' };
    for (let i = 0; i < 2; i++) {
      const r = (await post('/v1/nav', { op: 'interact', action: 'check', target: T })).json;
      assert.equal(r.outcome, 'completed', JSON.stringify(r));
    }
    const done = (await post('/v1/nav', { op: 'interact', action: 'check', target: T, timeout_ms: 3000 })).json;
    assert.notEqual(done.outcome, 'completed', 'nothing left to tick');
    const ok = (await post('/v1/nav', { op: 'interact', action: 'click', target: { role: 'button', name: 'Understood' } })).json;
    assert.equal(ok.outcome, 'completed', JSON.stringify(ok));
    assert.deepEqual((await (await fetch(lab + '/navlab/api/state')).json()).clicks, ['understood']);
  });
});

describe('choices drawn through their labels', () => {
  test('0x0 radio inputs with visible labels are observed as radio controls named by their labels', async () => {
    await open('/navlab/drawn-radios');
    const p = (await post('/v1/observe', {})).json.page;
    const radios = p.controls.filter((c: any) => c.role === 'radio').map((c: any) => c.name);
    assert.deepEqual(radios, ['a and b', 'a or b'], JSON.stringify(p.controls));
  });
});

describe('enabled-only targets', () => {
  test('an option named like an answered question\'s option resolves to the open question', async () => {
    await open('/navlab/two-questions');
    const r = (await post('/v1/nav', { op: 'interact', action: 'check', target: { role: 'radio', name: 'a or b', exact: true, enabled: true } })).json;
    assert.equal(r.outcome, 'completed', JSON.stringify(r));
    const p = (await post('/v1/observe', {})).json.page;
    const checked = p.controls.filter((c: any) => c.role === 'radio' && c.checked).map((c: any) => `${c.name}${c.disabled ? ' (answered)' : ''}`);
    assert.deepEqual(checked.sort(), ['a and b (answered)', 'a or b']);
  });
});

describe('assessment pages are recognised and summarised without acting', () => {
  test('review entry, previous result, and a lecture that only talks about a quiz', async () => {
    await open('/navlab/course/chapter/1/review');
    let i = (await post('/v1/nav', { op: 'inspect' })).json.inspection;
    assert.equal(i.page_kind, 'assessment');
    assert.equal(i.assessment.kind, 'entry');
    assert.equal(i.assessment.questions, 5);
    assert.ok(i.assessment.scored);
    assert.deepEqual(i.assessment.controls.map((c: any) => c.purpose), ['retake', 'results']);
    await open('/navlab/course/chapter/1/review/result');
    i = (await post('/v1/nav', { op: 'inspect' })).json.inspection;
    assert.equal(i.page_kind, 'assessment_result');
    assert.equal(i.assessment.score, '5/5');
    assert.equal(i.assessment.rating, 'PERFECT');
    assert.ok(i.assessment.controls.some((c: any) => c.purpose === 'next_chapter'));
    await open('/navlab/course/chapter/1/lecture/1');
    i = (await post('/v1/nav', { op: 'inspect' })).json.inspection;
    assert.notEqual(i.page_kind, 'assessment');
    assert.deepEqual((await (await fetch(lab + '/navlab/api/state')).json()).clicks, [], 'inspection never clicks');
  });
});
