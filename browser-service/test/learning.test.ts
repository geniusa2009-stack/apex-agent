// Learning by demonstration, under supervision: record → correct → propose → verify (autonomously) → approve →
// reuse after a full restart; invalidation on layout change, rollback, confidence decay, and the safety rules
// (no credentials, no tests/exams, no answers; approvals still enforced).
import assert from 'node:assert/strict';
import { mkdtempSync, readFileSync, writeFileSync } from 'node:fs';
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
    await fetch(lab + '/navlab/api/variant?name=nested-v2'); // the site is redesigned at the same address
    for (let i = 0; i < 2; i++) {
      await call(api, '/v1/navigate', { url: lab + '/navlab/nested', force: true });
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

describe('verified skill execution (course lab)', () => {
  const dir = mkdtempSync(join(tmpdir(), 'apex-learn-cond-'));
  let api = '';
  const C = (p: string) => lab + '/navlab/course' + p;
  const go = (p: string) => call(api, '/v1/navigate', { url: C(p), force: true });
  const NEXT = { role: 'button', css: 'ol > li:has(> button.cur) + li > button' };
  const skillState = async (name: string) => (await learn(api, { op: 'state' })).json.skills.find((s: any) => s.name === name);

  test('a skill learns its pre/postconditions from verified executions', async () => {
    api = await start(dir);
    await go('/chapter/1');
    await new Promise((r) => setTimeout(r, 800)); // the supervisor waits for the list to mark the current chapter
    const d = (await learn(api, { op: 'demo_start', title: 'next chapter', intent: 'open the chapter after the current one' })).json.demo;
    const r = (await call(api, '/v1/nav', { op: 'interact', action: 'click', target: NEXT })).json;
    assert.equal(r.outcome, 'completed', JSON.stringify(r).slice(0, 400));
    assert.equal(r.element.region, 'main:Chapters');
    assert.equal(r.lifecycle.element.name, '2 Basics DONE', 'the resolved element is recorded in the action history');
    await learn(api, { op: 'demo_stop' });
    const sk = (await learn(api, { op: 'propose', demo_id: d.id, name: 'next-chapter' })).json.skill;
    assert.deepEqual(sk.steps[0].pre.paths, ['^/navlab/course/chapter/\\d+$']);
    assert.deepEqual(sk.steps[0].pre.landmarks, ['main:Chapters']);
    assert.equal(sk.steps[0].post.kind, 'navigate');
    assert.equal(sk.steps[0].post.label, true, 'the destination must name the chapter that was clicked');
    await go('/chapter/2'); // no waiting: readiness and the engine wait for the late marker
    const v = (await learn(api, { op: 'verify', skill: sk.id })).json;
    assert.equal(v.verdict, 'verified', JSON.stringify(v.results));
    assert.equal(v.results[0].to, C('/chapter/3'));
    assert.equal((await learn(api, { op: 'approve', skill: sk.id, by: 'claude' })).json.skill.status, 'active');
  });

  test('incident replay: where the selector matches "Log out", the skill refuses and nothing is clicked', async () => {
    await go('/broken');
    const r = (await learn(api, { op: 'run', skill: 'next-chapter' })).json;
    assert.equal(r.ok, false);
    assert.equal(r.verdict, 'refused', JSON.stringify(r));
    assert.deepEqual(await clicks(), []);
    assert.equal((await skillState('next-chapter')).status, 'active', 'a refusal on the wrong page is not the skill\'s failure');
    // the same selector used directly resolves to "Log out": an operator needs approval; autonomous execution never clicks it
    const op = await call(api, '/v1/nav', { op: 'interact', action: 'click', target: NEXT });
    assert.equal(op.status, 409);
    assert.equal(op.json.code, 'approval_required');
    const auto = (await call(api, '/v1/nav', { op: 'interact', action: 'click', target: NEXT, policy: 'autonomous' })).json;
    assert.equal(auto.outcome, 'blocked');
    assert.equal(auto.policy, 'sign_out');
    assert.deepEqual(await clicks(), []);
    const act = (await call(api, '/v1/nav', { op: 'state' })).json.state.actions.at(-1);
    assert.equal(act.element.name, 'Log out');
    assert.equal(act.element.region, 'banner');
    assert.equal(act.verdict, 'blocked');
    assert.ok(act.before.url.endsWith('/broken') && act.after.url.endsWith('/broken'));
  });

  test('readiness and recovery: from a lecture, back to its chapter (late navigation), then on to the next chapter', async () => {
    await go('/chapter/1/lecture/1');
    const d = (await learn(api, { op: 'demo_start', title: 'back to chapter', intent: 'return to the chapter page' })).json.demo;
    assert.equal((await call(api, '/v1/nav', { op: 'interact', action: 'click', target: { role: 'button', name: 'Back to chapters' } })).json.outcome, 'completed');
    await learn(api, { op: 'demo_stop' });
    const sk = (await learn(api, { op: 'propose', demo_id: d.id, name: 'back-to-chapter' })).json.skill;
    await go('/chapter/2/lecture/2');
    assert.equal((await learn(api, { op: 'verify', skill: sk.id })).json.verdict, 'verified');
    await learn(api, { op: 'approve', skill: sk.id, by: 'claude' });
    await go('/chapter/3/lecture/1');
    const r = (await learn(api, { op: 'run', skill: 'next-chapter' })).json;
    assert.equal(r.ok, true, JSON.stringify(r));
    assert.equal(r.recovery, 'back-to-chapter → verified');
    assert.equal(r.results.at(-1).to, C('/chapter/4'));
    assert.deepEqual((await clicks()).slice(-2), ['back-3', 'chapter-4'], 'recovery, then the skill itself');
  });

  test('graded assessments stay outside autonomous execution', async () => {
    await go('/chapter/4');
    const r = (await learn(api, { op: 'run', skill: 'next-chapter' })).json;
    assert.equal(r.verdict, 'blocked', JSON.stringify(r));
    assert.equal(r.results[0].policy, 'assessment');
    const { policyViolation } = await import('../src/semantic.ts');
    const el = { tag: 'a', role: 'link', name: 'الانتقال إلى المراجعة', text: 'الانتقال إلى المراجعة', href: 'https://x.test/chapter/1/review', region: 'main', context: [], in_menu: false };
    assert.equal(policyViolation(el, 'autonomous')?.kind, 'assessment', 'chapter reviews are outside autonomous execution');
    assert.equal(policyViolation(el, 'operator'), null);
    const chapter = { ...el, tag: 'button', role: 'button', name: '2 الحسابات والنصوص CLEAR', text: '2\nالحسابات والنصوص\nCLEAR', href: '' };
    assert.equal(policyViolation(chapter, 'autonomous'), null, '"calculations" (الحسابات) is not "account" (الحساب)');
    assert.equal(policyViolation({ ...chapter, name: 'الحساب', text: 'الحساب' }, 'autonomous')?.kind, 'account');
    assert.equal(policyViolation({ ...chapter, name: 'تسجيل الخروج', text: 'تسجيل الخروج' }, 'operator')?.kind, 'sign_out');
    assert.deepEqual(await clicks(), []);
    assert.equal((await skillState('next-chapter')).status, 'active');
  });

  test('an unexpected transition suspends the skill; re-verification restores it', async () => {
    await fetch(lab + '/navlab/api/variant?name=expired');
    await go('/chapter/3');
    const r = (await learn(api, { op: 'run', skill: 'next-chapter' })).json;
    assert.equal(r.ok, false);
    assert.equal(r.verdict, 'unexpected_transition', JSON.stringify(r));
    const st = await skillState('next-chapter');
    assert.equal(st.status, 'suspended');
    assert.match(st.suspended_reason, /sign-in/);
    assert.equal((await learn(api, { op: 'run', skill: 'next-chapter' })).status, 409, 'a suspended skill is not reused');
    await fetch(lab + '/navlab/api/variant?name=');
    await go('/chapter/1');
    assert.equal((await learn(api, { op: 'verify', skill: 'next-chapter' })).json.verdict, 'verified');
    assert.equal((await learn(api, { op: 'approve', skill: 'next-chapter', by: 'claude' })).json.skill.status, 'active');
  });

  test('a reach-only step (no inspected element) is verified under page-type conditions', async () => {
    await go('/chapter/1');
    assert.equal((await learn(api, { op: 'demo_start', title: 'find the final test entry', intent: 'reach it' })).status, 422, 'a demonstration about a test is refused');
    const d = (await learn(api, { op: 'demo_start', title: 'end of the list', intent: 'bring the last list item into view (reach only)' })).json.demo;
    assert.match((await call(api, '/v1/nav', { op: 'reach', target: { text: 'Final test' } })).json.outcome, /reached|no_action_needed/);
    await learn(api, { op: 'demo_stop' });
    assert.equal((await learn(api, { op: 'propose', demo_id: d.id, name: 'see-last-item' })).status, 422, 'a step naming a test is never learned');
    const d2 = (await learn(api, { op: 'demo_start', title: 'find chapter 4', intent: 'bring chapter 4 into view' })).json.demo;
    await call(api, '/v1/nav', { op: 'reach', target: { text: 'Functions' } });
    await learn(api, { op: 'demo_stop' });
    const sk2 = (await learn(api, { op: 'propose', demo_id: d2.id, name: 'see-chapter-4' })).json.skill;
    await go('/chapter/2');
    const v = (await learn(api, { op: 'verify', skill: sk2.id })).json;
    assert.equal(v.verdict, 'verified', JSON.stringify(v));
    assert.equal(v.skill.steps[0].post.effect, 'visible');
  });

  test('skills approved before conditions existed are suspended until re-verified; their history is kept', async () => {
    const dir2 = mkdtempSync(join(tmpdir(), 'apex-learn-migr-'));
    const old = { id: 'skill_old', name: 'old-back', intent: '', site: lab, url_pattern: '.*', page_kinds: [], semantic: [], failure_patterns: [], recovery: [],
      steps: [{ op: 'interact', target: { role: 'button', name: 'Back to chapters' }, action: 'click', expect_navigation: true }],
      status: 'active', confidence: 0.7, verified_runs: 1, successes: 3, failures: 0, consecutive_failures: 0, evidence: [], version: 1,
      versions: [{ version: 1, at: '2026-01-01T00:00:00.000Z', steps: [], status: 'active', note: 'approved' }], demo_id: 'd', created_at: '', updated_at: '' };
    writeFileSync(join(dir2, 'skills.json'), JSON.stringify({ schema: 1, demos: [], sites: [], corrections: [], skills: [old] }));
    const api2 = await start(dir2);
    let sk = (await learn(api2, { op: 'memory' })).json.skills[0];
    assert.equal(sk.status, 'suspended');
    assert.match(sk.suspended_reason, /re-verification required/);
    assert.equal(sk.successes, 3);
    assert.equal(sk.versions.length, 2, 'history preserved, suspension appended');
    await call(api2, '/v1/navigate', { url: C('/chapter/2/lecture/1'), force: true });
    const v = (await learn(api2, { op: 'verify', skill: 'old-back' })).json;
    assert.equal(v.verdict, 'verified', JSON.stringify(v.results));
    sk = v.skill;
    assert.ok(sk.steps[0].pre && sk.steps[0].post, 'conditions established by the verification');
    assert.equal((await learn(api2, { op: 'approve', skill: 'old-back', by: 'claude' })).json.skill.status, 'active');
  });
});

