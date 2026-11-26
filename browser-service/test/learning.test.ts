// Learning by demonstration, under supervision: record → correct → propose → verify (autonomously) → approve →
// reuse after a full restart; invalidation on layout change, rollback, confidence decay, and the safety rules
// (no credentials, no tests/exams, no answers; approvals still enforced).
import assert from 'node:assert/strict';
import { mkdtempSync, readFileSync } from 'node:fs';
import type { AddressInfo } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { after, before, beforeEach, describe, test } from 'node:test';
import { createLab } from '../lab/server.ts';
import { effectiveConfidence } from '../src/learning.ts';
import type { Skill } from '../src/learning.ts';
import { BrowserRuntime } from '../src/runtime.ts';
import { createApp } from '../src/server.ts';

let lab = '';
const runtimes: BrowserRuntime[] = [];
const servers: import('node:http').Server[] = [];
async function listen(server: import('node:http').Server): Promise<string> {
  await new Promise<void>((r) => server.listen(0, '127.0.0.1', () => r()));
  servers.push(server);
  return `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
}
async function start(stateDir: string): Promise<string> {
  const rt = new BrowserRuntime();
  rt.headless = true;
  runtimes.push(rt);
  return listen(createApp(rt, { stateDir }));
}
const call = async (api: string, path: string, body: unknown) => {
  const r = await fetch(api + path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  return { status: r.status, json: (await r.json()) as any };
};
const learn = (api: string, body: unknown) => call(api, '/v1/learn', body);
const clicks = async (): Promise<string[]> => (await (await fetch(lab + '/navlab/api/state')).json()).clicks;

before(async () => {
  lab = await listen(createLab().server);
});
after(async () => {
  for (const rt of runtimes) await rt.close();
  for (const s of servers) s.closeAllConnections?.(), s.close();
});
beforeEach(async () => {
  await fetch(lab + '/navlab/api/reset');
});

describe('learning pipeline', () => {
  const stateDir = mkdtempSync(join(tmpdir(), 'apex-learn-'));
  let skillId = '';

  test('demonstration with a corrected recognition → proposed → verified autonomously → approved', async () => {
    const api = await start(stateDir);
    await call(api, '/v1/navigate', { url: lab + '/navlab/nested', force: true });
    const d = (await learn(api, { op: 'demo_start', title: 'Open the exercise in a lesson panel', intent: 'reach and open the exercise that mounts at the end of the nested lesson panel' })).json.demo;
    // the operator first names the control wrongly: recorded as a failed step
    const wrong = (await call(api, '/v1/nav', { op: 'reach', target: { text: 'Open the exercise now' }, visual: false, timeout_ms: 15000 })).json;
    assert.equal(wrong.outcome, 'not_found');
    const why = (await learn(api, { op: 'explain' })).json;
    assert.ok(why.causes.length > 0 && why.suggestions.length > 0, JSON.stringify(why));
    // the supervisor corrects the element recognition
    await learn(api, { op: 'correct', demo_id: d.id, index: 0, by: 'claude', note: 'the control is a button labelled "Open exercise"', step: { op: 'interact', target: { role: 'button', name: 'Open exercise' }, action: 'click' } });
    const stopped = (await learn(api, { op: 'demo_stop' })).json.demo;
    assert.equal(stopped.steps.length, 1);
    assert.equal(stopped.steps[0].correction.by, 'claude');
    const sk = (await learn(api, { op: 'propose', demo_id: d.id, name: 'open-nested-exercise' })).json.skill;
    assert.equal(sk.status, 'proposed');
    assert.deepEqual(sk.steps[0].target, { role: 'button', name: 'Open exercise' }, 'the corrected recognition is what is learned');
    assert.ok(sk.failure_patterns.some((f: string) => /not_found/.test(f)), 'the failed recognition is kept as failure knowledge');
    // not approvable before an independent verification
    assert.equal((await learn(api, { op: 'approve', skill: sk.id })).status, 409);
    await call(api, '/v1/navigate', { url: lab + '/navlab/nested', force: true });
    const v = (await learn(api, { op: 'verify', skill: sk.id })).json;
    assert.equal(v.skill.status, 'verified', JSON.stringify(v.results));
    assert.deepEqual(await clicks(), ['nested'], 'the agent executed it on its own');
    const ok = (await learn(api, { op: 'approve', skill: sk.id, by: 'claude', note: 'verified on the lab' })).json.skill;
    assert.equal(ok.status, 'active');
    skillId = sk.id;
  });

  test('after a complete restart the learned skill is reused without another demonstration', async () => {
    const api = await start(stateDir); // a new runtime, a new browser, the same memory on disk
    const st = (await learn(api, { op: 'state' })).json;
    assert.ok(st.skills.some((s: any) => s.id === skillId && s.status === 'active'), JSON.stringify(st.skills));
    await call(api, '/v1/navigate', { url: lab + '/navlab/nested', force: true });
    const r = (await learn(api, { op: 'run', skill: 'open-nested-exercise' })).json;
    assert.equal(r.ok, true, JSON.stringify(r));
    assert.deepEqual(await clicks(), ['nested']);
    assert.ok(r.skill.confidence > 0.6, 'confidence grows with successful reuse');
    const mem = JSON.parse(readFileSync(join(stateDir, 'skills.json'), 'utf8'));
    assert.ok(mem.sites.some((s: any) => s.origin === lab && s.pages.length > 0), 'website layout knowledge persisted');
  });

  test('a layout change invalidates the skill; edit, re-verify, rollback', async () => {
    const api = await start(stateDir);
    for (let i = 0; i < 2; i++) {
      await call(api, '/v1/navigate', { url: lab + '/navlab/nested-v2', force: true });
      const r = (await learn(api, { op: 'run', skill: skillId })).json;
      assert.equal(r.ok, false);
    }
    let sk = (await learn(api, { op: 'memory' })).json.skills.find((s: any) => s.id === skillId);
    assert.equal(sk.status, 'invalidated');
    assert.ok(sk.confidence < 0.6);
    assert.equal((await learn(api, { op: 'run', skill: skillId })).status, 409, 'an invalidated skill is not reused');
    sk = (await learn(api, { op: 'edit', skill: skillId, by: 'claude', note: 'the control was renamed', steps: [{ op: 'interact', target: { role: 'button', name: 'Start exercise' }, action: 'click' }] })).json.skill;
    assert.equal(sk.status, 'proposed');
    assert.equal(sk.version, 2);
    await call(api, '/v1/navigate', { url: lab + '/navlab/nested-v2', force: true });
    assert.equal((await learn(api, { op: 'verify', skill: skillId })).json.skill.status, 'verified');
    assert.equal((await learn(api, { op: 'approve', skill: skillId, by: 'claude' })).json.skill.status, 'active');
    const rb = (await learn(api, { op: 'rollback', skill: skillId, version: 1, by: 'claude' })).json.skill;
    assert.equal(rb.status, 'proposed', 'a rollback must be verified again before reuse');
    assert.deepEqual(rb.steps[0].target, { role: 'button', name: 'Open exercise' });
  });
});

describe('safety and approvals', () => {
  test('credentials, sign-in pages, tests and answers are never learned', async () => {
    const dir = mkdtempSync(join(tmpdir(), 'apex-learn-safe-'));
    const api = await start(dir);
    assert.equal((await learn(api, { op: 'demo_start', title: 'take the chapter test', intent: 'answer the exam' })).status, 422);
    await call(api, '/v1/navigate', { url: lab + '/navlab/login', force: true });
    const d = (await learn(api, { op: 'demo_start', title: 'sign in', intent: 'fill the form' })).json.demo;
    await call(api, '/v1/nav', { op: 'interact', action: 'fill', value: 'hunter2-secret', target: { css: 'input[type=password]' } });
    await learn(api, { op: 'demo_stop' });
    assert.equal((await learn(api, { op: 'propose', demo_id: d.id })).status, 422);
    assert.ok(!readFileSync(join(dir, 'skills.json'), 'utf8').includes('hunter2'), 'the password value was never written');
    await call(api, '/v1/navigate', { url: lab + '/navlab/test-gate', force: true });
    const t = (await learn(api, { op: 'demo_start', title: 'chapter end', intent: 'continue' })).json.demo;
    await call(api, '/v1/nav', { op: 'reach', target: { role: 'button', name: 'Start test' } });
    const ts = (await learn(api, { op: 'demo_stop' })).json.demo;
    assert.match(ts.steps[0].excluded, /assessment/);
    await call(api, '/v1/navigate', { url: lab + '/navlab/disabled-next', force: true });
    const q = (await learn(api, { op: 'demo_start', title: 'question', intent: 'pick B' })).json.demo;
    await call(api, '/v1/nav', { op: 'interact', target: { text: 'B', exact: true } });
    const qs = (await learn(api, { op: 'demo_stop' })).json.demo;
    assert.match(qs.steps[0].excluded, /answers are never learned/);
    assert.equal(qs.steps[0].step.target.text, undefined, 'the chosen answer is not stored');
    assert.equal((await learn(api, { op: 'correct', demo_id: q.id, index: 0, note: 'x', step: { op: 'interact', target: { role: 'button', name: 'Start test' } } })).status, 422);
  });

  test('a learned irreversible step still requires approval when executed', async () => {
    const dir = mkdtempSync(join(tmpdir(), 'apex-learn-appr-'));
    const api = await start(dir);
    await call(api, '/v1/navigate', { url: lab + '/navlab/long', force: true });
    const d = (await learn(api, { op: 'demo_start', title: 'reach', intent: 'reach the end' })).json.demo;
    await call(api, '/v1/nav', { op: 'interact', target: { role: 'button', name: 'Reach me' } });
    await learn(api, { op: 'demo_stop' });
    const sk = (await learn(api, { op: 'propose', demo_id: d.id, name: 'danger' })).json.skill;
    await learn(api, { op: 'edit', skill: sk.id, steps: [{ op: 'interact', target: { role: 'button', name: 'Delete account' }, action: 'click' }], note: 'test' });
    await call(api, '/v1/navigate', { url: lab + '/irreversible', force: true });
    const v = await learn(api, { op: 'verify', skill: sk.id });
    assert.equal(v.status, 409, JSON.stringify(v.json));
    assert.equal(v.json.code, 'approval_required');
  });

  test('confidence decays without recent success', () => {
    const sk = { confidence: 0.8, last_success_at: new Date(Date.now() - 30 * 86400000).toISOString() } as Skill;
    assert.ok(Math.abs(effectiveConfidence(sk) - 0.4) < 0.01, String(effectiveConfidence(sk)));
  });
});
