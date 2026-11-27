// Learning by demonstration, under supervision.
//
// Observe → Understand → Demonstrate → Execute → Verify → Learn → Persist
//
// A supervisor (Claude or a person) starts a demonstration; every navigation-engine operation in that session is
// recorded with its context (page kind, scroll containers, fixed bars, overlays, editors), the intended action and the
// observed result. The supervisor can correct a step (e.g. the element was recognised wrongly) and explain it. A
// demonstration becomes a PROPOSED skill; the agent then executes it on its own (no supervisor input) — only an
// independently verified skill can be APPROVED, and only an approved (active) skill is reused. Skills are versioned,
// persist across restarts, decay in confidence without recent success, are invalidated when the site layout changes,
// and can be rolled back.
//
// Never learned: passwords, tokens or any credential values; steps on sign-in pages; anything on a test/exam page or
// naming one; and answers (option choices or typed values) on question pages. Approval requirements are enforced at
// execution time exactly as for any other action (irreversible controls still return approval_required).
import { join } from 'node:path';
import { JsonStore } from './control.ts';
import { annotateAction, nav, navListeners } from './navigator.ts';
import type { InteractAction, NavEvent, TargetSpec, Verdict } from './navigator.ts';
import { pageState, primaryLabel, sameUrl, waitReady } from './semantic.ts';
import type { PageState, ResolvedElement } from './semantic.ts';
import type { BrowserRuntime } from './runtime.ts';
import { ApiError, isCredential } from './util.ts';

/** Where a step may run: page types (path patterns), landmarks that must be present, and the interaction area. */
export type Pre = { paths: string[]; landmarks: string[]; region?: string };
/** What the step must achieve: arrive on a page type (and the clicked link's target, or a page named by the clicked
 *  control), or stay and produce an effect. Learned from verified executions; enforced on reuse. */
export type Post = { kind: 'navigate' | 'stay'; paths?: string[]; href_match?: boolean; label?: boolean; effect?: 'dialog_opened' | 'dialog_closed' | 'scrolled' | 'value' | 'visible' | 'changed' };
export type Step = { op: 'reach' | 'interact' | 'advance'; target?: TargetSpec; action?: InteractAction; value?: string; replace?: boolean; expect_navigation?: boolean; pre?: Pre; post?: Post };

export type DemoStep = {
  at: string; url: string; page_kind: string; step: Step; intent?: string;
  observed: { outcome: string; reason: string; strategy: string; attempts: number; diagnoses: string[]; navigated: boolean; element?: string; lifecycle?: string; conditions?: { pre: Pre; post: Post } };
  correction?: { step?: Step; note: string; by: string; at: string };
  excluded?: string;
};

export type Demo = {
  id: string; title: string; intent: string; site: string; session: string; started_at: string; ended_at?: string;
  status: 'recording' | 'done'; steps: DemoStep[]; notes: { at: string; by: string; note: string }[];
};

export type SkillStatus = 'proposed' | 'verified' | 'active' | 'rejected' | 'invalidated' | 'suspended';
export type Evidence = { at: string; kind: 'verify' | 'run'; ok: boolean; detail: string; url: string; verdict?: Verdict; recovery?: string };
export type SkillVersion = { version: number; at: string; steps: Step[]; status: SkillStatus; note: string };

export type Skill = {
  id: string; name: string; intent: string; site: string; url_pattern: string; page_kinds: string[];
  steps: Step[]; semantic: string[]; failure_patterns: string[]; recovery: string[];
  status: SkillStatus; confidence: number; verified_runs: number; successes: number; failures: number; consecutive_failures: number;
  last_success_at?: string; evidence: Evidence[]; version: number; versions: SkillVersion[];
  demo_id: string; approved_by?: string; rejected_reason?: string; suspended_reason?: string; created_at: string; updated_at: string;
};

type Exec = { ok: boolean; verdict: Verdict; detail: string; url: string; layoutChange: boolean; suspend: string; wrongPage: boolean; results: Record<string, unknown>[]; learned: { pre: Pre; post: Post }[] };

export type SiteProfile = { origin: string; pages: { path_pattern: string; page_kind: string; containers: string[]; fixed: string[]; overlays: string[]; editors: number; forward: string[]; seen: number; updated_at: string }[] };

type Memory = { schema: 1; demos: Demo[]; skills: Skill[]; sites: SiteProfile[]; corrections: { at: string; by: string; skill?: string; demo?: string; note: string }[] };

const HALF_LIFE_DAYS = Number(process.env.APEX_SKILL_HALF_LIFE_DAYS ?? 30);
const INVALIDATE_AFTER = 2;
const assessmentRe = /\b(test|exam|quiz|assessment)\b|テスト|試験|اختبار|امتحان/i;
const sensitiveRe = /pass(word|code)?|otp|one[- ]time|token|secret|api[ _-]?key|credential|كلمة المرور|رمز التحقق|パスワード/i;
const id = (p: string) => `${p}_${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}`;
const iso = () => new Date().toISOString();

function pathPattern(url: string): string {
  try {
    const u = new URL(url);
    return '^' + u.pathname.replace(/[.*+?^${}()|[\]\\]/g, '\\$&').replace(/\d+/g, '\\d+') + '$';
  } catch {
    return '.*';
  }
}
const pathOf = (url: string) => {
  try {
    return new URL(url).pathname;
  } catch {
    return '';
  }
};
const hasDialog = (p?: PageState | null) => !!p?.landmarks.some((l) => l.startsWith('dialog'));
const union = (a: string[] = [], b: string[] = []) => [...new Set([...a, ...b])].slice(0, 12);

/** The conditions one successful execution of a step shows: where it ran and what it achieved. */
const resolvedOf = (o: Record<string, any>): ResolvedElement | undefined => (o.element && typeof o.element === 'object' ? (o.element as ResolvedElement) : undefined);

function observeConditions(st: Step, o: Record<string, any>, before: PageState | null | undefined, after: PageState | null | undefined, urlBefore: string, urlAfter: string): { pre: Pre; post: Post } {
  const el = resolvedOf(o);
  const pre: Pre = { paths: [pathPattern(urlBefore)], landmarks: el && el.region !== 'document' ? [el.region] : [], ...(el ? { region: el.region } : {}) };
  if (!sameUrl(urlBefore, urlAfter)) {
    const post: Post = { kind: 'navigate', paths: [pathPattern(urlAfter)] };
    if (el?.href && sameUrl(el.href, urlAfter)) post.href_match = true;
    else if (el && !el.href) {
      const l = primaryLabel(el);
      if (l && after?.landmark_text.includes(l)) post.label = true;
    }
    return { pre, post };
  }
  const effect: Post['effect'] = st.op === 'reach' ? 'visible' : st.action === 'fill' ? 'value' : hasDialog(after) && !hasDialog(before) ? 'dialog_opened'
    : hasDialog(before) && !hasDialog(after) ? 'dialog_closed' : /scrolled/.test(String(o.reason ?? '')) ? 'scrolled' : 'changed';
  return { pre, post: { kind: 'stay', effect } };
}

/** Is the step's target in the DOM yet (readiness, not visibility)? */
async function targetPresent(page: import('playwright').Page, t: TargetSpec): Promise<boolean> {
  const n = t.css ? await page.locator(t.css).count()
    : t.role ? await page.getByRole(t.role as Parameters<import('playwright').Page['getByRole']>[0], t.name ? { name: t.name, exact: !!t.exact, includeHidden: true } : { includeHidden: true }).count()
    : t.text ? await page.getByText(t.text, { exact: !!t.exact }).count()
    : t.pattern ? await page.getByRole('button', { name: new RegExp(t.pattern, 'iu'), includeHidden: true }).or(page.getByRole('link', { name: new RegExp(t.pattern, 'iu'), includeHidden: true })).count()
    : 1;
  return n > 0;
}

/** Did the step achieve what it is for? Only an independently observed intended outcome counts as verified. */
function checkPost(post: Post | undefined, o: Record<string, any>, before: PageState | null, after: PageState | null, urlBefore: string, urlAfter: string, mode: 'verify' | 'run'): { verdict: Verdict; why: string; widen?: boolean } {
  const outcome = String(o.outcome ?? '');
  const reason = String(o.reason ?? '');
  if (outcome === 'blocked') return { verdict: 'blocked', why: reason };
  if (outcome === 'unknown') return { verdict: 'unknown', why: `no observable reaction, so the intended outcome is not verified (${reason})` };
  if (!['completed', 'reached', 'no_action_needed'].includes(outcome)) return { verdict: 'failed', why: reason };
  const navigated = !sameUrl(urlBefore, urlAfter);
  if (after?.login && !before?.login) return { verdict: 'unexpected_transition', why: `landed on a sign-in page (${urlAfter})` };
  if (!post) return { verdict: 'verified', why: '' };
  const el = resolvedOf(o);
  if (post.kind === 'navigate') {
    if (!navigated) return outcome === 'no_action_needed' ? { verdict: 'verified', why: '' } : { verdict: 'failed', why: 'expected to arrive on another page; the page did not change' };
    if (post.href_match && el?.href && !sameUrl(el.href, urlAfter)) return { verdict: 'unexpected_transition', why: `the link leads to ${el.href} but the page is ${urlAfter}` };
    if (post.label) {
      const l = el ? primaryLabel(el) : '';
      if (!l || !after?.landmark_text.includes(l)) return { verdict: 'unexpected_transition', why: `the destination does not name "${l}", the control that was clicked` };
    }
    if (!(post.paths ?? []).some((p) => new RegExp(p).test(pathOf(urlAfter)))) {
      if (mode === 'verify') return { verdict: 'verified', why: '', widen: true };
      return { verdict: 'unexpected_transition', why: `arrived on ${pathOf(urlAfter)}, which is not the expected page type (${(post.paths ?? []).join(' or ')})` };
    }
    return { verdict: 'verified', why: '' };
  }
  if (navigated) return { verdict: 'unexpected_transition', why: `expected to stay on the page; navigated to ${urlAfter}` };
  if (post.effect === 'dialog_opened' && !hasDialog(after)) return { verdict: 'failed', why: 'the expected dialog did not open' };
  if (post.effect === 'dialog_closed' && hasDialog(after)) return { verdict: 'failed', why: 'the dialog is still open' };
  if (post.effect === 'scrolled' && outcome !== 'no_action_needed' && !/scrolled/.test(reason)) return { verdict: 'failed', why: 'expected the page to scroll' };
  return { verdict: 'verified', why: '' };
}

const originOf = (url: string) => {
  try {
    return new URL(url).origin;
  } catch {
    return '';
  }
};

/** Confidence after decay: halves every HALF_LIFE_DAYS without a success. */
export function effectiveConfidence(sk: Skill, now = Date.now()): number {
  const since = sk.last_success_at ? (now - Date.parse(sk.last_success_at)) / 86400000 : 0;
  return Math.round(sk.confidence * Math.pow(0.5, Math.max(0, since) / HALF_LIFE_DAYS) * 1000) / 1000;
}

/** Why a step must not be learned ("" = learnable). */
export function exclusionReason(e: { url: string; page_kind: string; step: Step }): string {
  const label = `${e.step.target?.name ?? ''} ${e.step.target?.text ?? ''} ${e.step.target?.css ?? ''} ${e.step.target?.pattern ?? ''}`;
  let path = '';
  try {
    path = new URL(e.url).pathname;
  } catch {}
  if (assessmentRe.test(path) || assessmentRe.test(label)) return 'assessment: tests and exams are never learned';
  if (e.page_kind === 'login') return 'sign-in page: never learned';
  if (sensitiveRe.test(label) || (e.step.value !== undefined && (isCredential(label) || sensitiveRe.test(e.step.value)))) return 'credential field or value: never learned';
  if (e.page_kind === 'question' && e.step.op === 'interact') return 'answering a question: answers are never learned';
  return '';
}

export class Learning {
  store: JsonStore<Memory>;
  private active = new Map<string, string>(); // session → demo id
  private silent = new Set<string>(); // sessions currently executing a skill (not recorded)
  lastEvent?: NavEvent;
  private rt: BrowserRuntime;

  constructor(rt: BrowserRuntime, stateDir: string) {
    this.rt = rt;
    this.store = new JsonStore<Memory>(join(stateDir, 'skills.json'), { schema: 1, demos: [], skills: [], sites: [], corrections: [] });
    // a demonstration interrupted by a restart is closed, not resumed silently
    for (const d of this.store.data.demos) if (d.status === 'recording') Object.assign(d, { status: 'done', ended_at: iso() }), d.notes.push({ at: iso(), by: 'system', note: 'closed by a restart' });
    // Skills approved before pre/postconditions were enforced are suspended until a verification establishes them.
    for (const sk of this.store.data.skills) {
      if (sk.status === 'active' && sk.steps.some((st) => !st.pre || !st.post)) {
        const why = 're-verification required: pre/postconditions are now enforced and were not yet established for this skill';
        Object.assign(sk, { status: 'suspended', suspended_reason: why, updated_at: iso() });
        sk.versions.push({ version: sk.version, at: iso(), steps: sk.steps, status: 'suspended', note: why });
      }
    }
    this.store.save(true);
    navListeners.push({ wants: (s) => this.active.has(s) && !this.silent.has(s), record: (e) => this.recordEvent(e) });
    navListeners.push({ wants: () => true, record: (e) => { this.lastEvent = e; this.learnLayout(e); } });
  }

  private get m() {
    return this.store.data;
  }
  private save() {
    this.store.save(true);
  }
  private skill(idOrName: string): Skill {
    const sk = this.m.skills.find((x) => x.id === idOrName || x.name === idOrName);
    if (!sk) throw new ApiError(404, 'no_skill', `no skill ${idOrName}`);
    return sk;
  }
  private demo(idv: string): Demo {
    const d = this.m.demos.find((x) => x.id === idv);
    if (!d) throw new ApiError(404, 'no_demo', `no demonstration ${idv}`);
    return d;
  }

  // ---- Observe / Demonstrate: recording ----
  private recordEvent(e: NavEvent) {
    const d = this.m.demos.find((x) => x.id === this.active.get(e.session));
    if (!d || !['reach', 'interact', 'advance'].includes(e.op)) return;
    const t = (e.body.target as TargetSpec | undefined) ?? undefined;
    const step: Step = { op: e.op as Step['op'], ...(t ? { target: t } : {}), ...(e.body.action ? { action: e.body.action as InteractAction } : {}),
      ...(typeof e.body.value === 'string' ? { value: e.body.value } : {}), ...(e.body.replace === true ? { replace: true } : {}) };
    const o = e.out as Record<string, any>;
    const reach = (o.reach ?? o) as Record<string, any>;
    const navigated = !!o.transition?.navigated || (e.url_before !== e.url_after);
    if (navigated) step.expect_navigation = true;
    const ds: DemoStep = {
      at: iso(), url: e.url_before, page_kind: e.context?.page_kind ?? '', step, intent: typeof e.body.intent === 'string' ? e.body.intent : undefined,
      observed: { outcome: String(o.outcome ?? ''), reason: String(o.reason ?? '').slice(0, 300), strategy: String(o.method ?? reach.via ?? ''), attempts: (reach.attempts ?? []).length,
        diagnoses: (reach.diagnoses ?? []).slice(0, 5), navigated, element: typeof o.element === 'string' ? o.element : o.element?.name, lifecycle: o.lifecycle?.state,
        ...(['completed', 'reached', 'no_action_needed'].includes(String(o.outcome)) ? { conditions: observeConditions(step, o, o.before, o.after, e.url_before, e.url_after) } : {}) },
    };
    const why = exclusionReason({ url: e.url_before, page_kind: ds.page_kind, step });
    if (why) {
      ds.excluded = why;
      delete ds.step.value; // never keep a sensitive or answer value, even in the excluded record
      if (ds.step.target && (why.startsWith('credential') || why.startsWith('answering'))) ds.step.target = { role: ds.step.target.role } as TargetSpec;
    }
    d.steps.push(ds);
    this.save();
  }

  /** Website layout knowledge: what each kind of page on a site looks like (from every observed operation). */
  private learnLayout(e: NavEvent) {
    if (!e.context) return;
    const origin = originOf(e.url_before);
    if (!origin || exclusionReason({ url: e.url_before, page_kind: e.context.page_kind, step: { op: 'reach' } }).startsWith('assessment')) return;
    let site = this.m.sites.find((s) => s.origin === origin);
    if (!site) this.m.sites.push((site = { origin, pages: [] }));
    const pp = pathPattern(e.url_before);
    let pg = site.pages.find((p) => p.path_pattern === pp);
    if (!pg) site.pages.push((pg = { path_pattern: pp, page_kind: e.context.page_kind, containers: [], fixed: [], overlays: [], editors: 0, forward: [], seen: 0, updated_at: iso() }));
    Object.assign(pg, { page_kind: e.context.page_kind, containers: e.context.containers.slice(0, 8), fixed: e.context.fixed.slice(0, 8), overlays: e.context.overlays.slice(0, 4), editors: e.context.editors, seen: pg.seen + 1, updated_at: iso() });
    const fwd = (e.out as any).candidates as { name: string }[] | undefined;
    if (fwd?.length) pg.forward = [...new Set([...pg.forward, ...fwd.map((c) => c.name)])].slice(0, 8);
    if (site.pages.length > 200) site.pages.splice(0, site.pages.length - 200);
    this.store.save();
  }

  // ---- Supervisor operations ----
  startDemo(session: string, title: string, intent: string, url: string): Demo {
    if (this.active.has(session)) throw new ApiError(409, 'demo_active', 'a demonstration is already being recorded in this session');
    if (assessmentRe.test(`${title} ${intent}`)) throw new ApiError(422, 'not_learnable', 'workflows for tests or exams are never learned');
    const d: Demo = { id: id('demo'), title: title.slice(0, 120), intent: intent.slice(0, 300), site: originOf(url), session, started_at: iso(), status: 'recording', steps: [], notes: [] };
    this.m.demos.push(d);
    if (this.m.demos.length > 100) this.m.demos.splice(0, this.m.demos.length - 100);
    this.active.set(session, d.id);
    this.save();
    return d;
  }

  stopDemo(session: string): Demo {
    const did = this.active.get(session);
    if (!did) throw new ApiError(409, 'no_demo', 'no demonstration is being recorded');
    this.active.delete(session);
    const d = this.demo(did);
    Object.assign(d, { status: 'done', ended_at: iso() });
    this.save();
    return d;
  }

  /** Supervisor correction: replace a recorded step (e.g. the wrong element was recognised) and/or explain it. */
  correct(demoId: string, index: number, note: string, by: string, step?: Step): Demo {
    const d = this.demo(demoId);
    const ds = d.steps[index < 0 ? d.steps.length + index : index];
    if (!ds) throw new ApiError(404, 'no_step', `no step ${index}`);
    if (step) {
      const why = exclusionReason({ url: ds.url, page_kind: ds.page_kind, step });
      if (why) throw new ApiError(422, 'not_learnable', why);
    }
    ds.correction = { ...(step ? { step } : {}), note: note.slice(0, 500), by, at: iso() };
    this.m.corrections.push({ at: iso(), by, demo: d.id, note: `step ${index}: ${note}`.slice(0, 500) });
    this.save();
    return d;
  }

  /** Understand → Learn: turn a demonstration into a PROPOSED skill (never active before verification and approval). */
  propose(demoId: string, name: string): Skill {
    const d = this.demo(demoId);
    if (d.status === 'recording') throw new ApiError(409, 'demo_active', 'stop the demonstration first');
    const usable = d.steps.filter((s) => !s.excluded);
    if (usable.length === 0) throw new ApiError(422, 'not_learnable', 'the demonstration has no learnable step' + (d.steps.length ? ` (${d.steps.map((s) => s.excluded).join('; ')})` : ''));
    // Keep the steps that achieved something: corrected steps use the supervisor's version; failed uncorrected
    // steps are kept only as failure knowledge.
    const steps: Step[] = [];
    const failures: string[] = [];
    const recovery: string[] = [];
    const semantic: string[] = [];
    for (const s of usable) {
      const ok = ['completed', 'reached', 'no_action_needed'].includes(s.observed.outcome);
      if (!ok) failures.push(`${s.step.op} ${JSON.stringify(s.step.target ?? {})} → ${s.observed.outcome}: ${s.observed.reason}`.slice(0, 300));
      if (s.correction?.step) steps.push(s.correction.step);
      else if (ok) steps.push({ ...s.step, ...(s.observed.conditions ?? {}) });
      if (s.correction?.note) failures.push(`supervisor: ${s.correction.note}`.slice(0, 300));
      if (ok && s.observed.attempts > 1) recovery.push(`${s.observed.strategy} after ${s.observed.attempts} attempts${s.observed.diagnoses.length ? ` (${s.observed.diagnoses.join('; ')})` : ''}`.slice(0, 300));
      if (s.observed.element) semantic.push(`${JSON.stringify(s.step.target ?? {})} is ${s.observed.element}`.slice(0, 200));
    }
    if (steps.length === 0) throw new ApiError(422, 'not_learnable', 'no step succeeded or was corrected');
    const first = usable[0];
    const sk: Skill = {
      id: id('skill'), name: (name || d.title || 'skill').slice(0, 80), intent: d.intent, site: d.site || originOf(first.url), url_pattern: pathPattern(first.url),
      page_kinds: [...new Set(usable.map((s) => s.page_kind).filter(Boolean))], steps, semantic, failure_patterns: failures, recovery,
      status: 'proposed', confidence: 0.3, verified_runs: 0, successes: 0, failures: 0, consecutive_failures: 0, evidence: [],
      version: 1, versions: [{ version: 1, at: iso(), steps, status: 'proposed', note: `from demonstration ${d.id}` }], demo_id: d.id, created_at: iso(), updated_at: iso(),
    };
    this.m.skills.push(sk);
    this.save();
    return sk;
  }

  /**
   * Execute a skill's steps through the engine under the autonomous policy. Before each step: verified readiness and
   * preconditions (page type, landmarks); the action may only touch an element in the step's interaction area; after
   * it: the postcondition decides the verdict. In "verify" mode (supervised) page types may widen and missing
   * conditions are learned; in "run" mode everything learned is enforced.
   */
  private async execute(session: string, sk: Skill, mode: 'verify' | 'run'): Promise<Exec> {
    const results: Record<string, unknown>[] = [];
    const learned: Exec['learned'] = [];
    const s = await this.rt.session(session);
    const url = s.page.url();
    let layoutChange = false;
    let wrongPage = false;
    const finish = (verdict: Verdict, detail: string, suspend = ''): Exec => ({ ok: verdict === 'verified', verdict, detail: detail.slice(0, 400), url, layoutChange, suspend, wrongPage, results, learned });
    this.silent.add(session);
    try {
      for (const [i, st] of sk.steps.entries()) {
        const ready = await waitReady(s.page, { paths: mode === 'run' ? st.pre?.paths : undefined, landmarks: st.pre?.landmarks, present: st.target ? () => targetPresent(s.page, st.target!) : undefined }, 8000);
        if (!ready.ready) {
          const here = ready.state?.url ?? s.page.url();
          let verdict: Verdict = 'unknown';
          let why = 'the page did not settle (its URL or content kept changing)';
          if (ready.reason === 'sign_in') (verdict = i === 0 ? 'refused' : 'unexpected_transition'), (why = 'a sign-in page is showing; sign-in is left to the user');
          else if (ready.reason === 'wrong_page') (verdict = i === 0 ? 'refused' : 'unexpected_transition'), (why = `precondition: this step runs on ${st.pre?.paths.join(' or ')}, not on ${pathOf(here)}`), (wrongPage = i === 0);
          else if (ready.reason === 'missing_landmark') (verdict = i === 0 ? 'failed' : 'unexpected_transition'), (why = `precondition: required landmark ${st.pre?.landmarks.join(', ')} is missing (page has: ${ready.state?.landmarks.join(', ') || 'none'})`), (layoutChange = i === 0);
          results.push({ step: i, op: st.op, verdict, reason: why, url: here, waited_ms: ready.waited_ms });
          return finish(verdict, `step ${i}: ${why}`, verdict === 'unexpected_transition' ? `step ${i} started outside its precondition after the previous step: ${why}` : '');
        }
        const before = ready.state!;
        const r = (await nav(this.rt, { session, op: st.op, target: st.target, action: st.action, value: st.value, replace: st.replace, policy: 'autonomous', area: st.pre?.region, task_state: `skill ${sk.name}` } as never)) as Record<string, any>;
        // the destination must settle before it is judged (SPAs update breadcrumbs and headings after the URL)
        const settled = await waitReady(s.page, {}, 4000);
        const after = settled.state ?? (await pageState(s.page).catch(() => null));
        const urlAfter = s.page.url();
        let c = checkPost(st.post, r, before, after, before.url, urlAfter, mode);
        if (!st.post && c.verdict === 'verified' && st.expect_navigation && sameUrl(before.url, urlAfter) && r.outcome !== 'no_action_needed') c = { verdict: 'failed', why: 'the expected navigation did not happen' };
        if (r.lifecycle?.id) annotateAction(s, r.lifecycle.id, { verdict: c.verdict });
        const el = resolvedOf(r);
        results.push({ step: i, op: st.op, outcome: r.outcome, verdict: c.verdict, reason: String(c.why || r.reason || '').slice(0, 240), navigated: !sameUrl(before.url, urlAfter), from: before.url, to: urlAfter,
          waited_ms: ready.waited_ms, ...(el ? { element: { role: el.role, name: el.name.slice(0, 80), region: el.region, ...(el.href ? { href: el.href } : {}) } } : {}), ...(r.policy ? { policy: r.policy } : {}) });
        if (c.verdict !== 'verified') {
          layoutChange = r.outcome === 'not_found' || (r.outcome === 'blocked' && /hidden|covered|not an interactive/.test(String(r.reason)));
          const area = /outside the permitted interaction area/.test(String(r.reason));
          const suspend = c.verdict === 'unexpected_transition' ? `postcondition violated at step ${i}: ${c.why}` : area ? `precondition violated at step ${i}: ${r.reason}` : '';
          return finish(c.verdict, `step ${i} (${st.op} ${JSON.stringify(st.target ?? {})}) → ${c.verdict}: ${c.why || r.reason}`, suspend);
        }
        learned.push(observeConditions(st, r, before, after, before.url, urlAfter));
      }
    } finally {
      this.silent.delete(session);
    }
    return finish('verified', 'all steps verified (pre- and postconditions held)');
  }

  /** Update counters and status after an execution. Refusals and policy blocks are not the skill's failure. */
  private account(sk: Skill, r: Exec) {
    if (r.ok) {
      sk.successes++;
      sk.consecutive_failures = 0;
      sk.last_success_at = iso();
    } else if (r.verdict !== 'refused' && !(r.verdict === 'blocked' && !r.suspend && !r.layoutChange)) {
      sk.failures++;
      sk.consecutive_failures++;
      sk.confidence = Math.round(sk.confidence * 0.6 * 1000) / 1000;
      if (r.layoutChange && sk.consecutive_failures >= INVALIDATE_AFTER && sk.status === 'active') {
        sk.status = 'invalidated';
        sk.versions.push({ version: sk.version, at: iso(), steps: sk.steps, status: 'invalidated', note: `invalidated: ${r.detail}`.slice(0, 300) });
      }
    }
    if (r.suspend && (sk.status === 'active' || sk.status === 'verified')) {
      Object.assign(sk, { status: 'suspended', suspended_reason: r.suspend.slice(0, 300) });
      sk.versions.push({ version: sk.version, at: iso(), steps: sk.steps, status: 'suspended', note: `suspended automatically: ${r.suspend}`.slice(0, 300) });
      this.m.corrections.push({ at: iso(), by: 'system', skill: sk.id, note: `suspended: ${r.suspend}`.slice(0, 500) });
    }
  }

  private evidence(sk: Skill, ev: Evidence) {
    sk.evidence = [...sk.evidence, ev].slice(-20);
    sk.updated_at = iso();
  }

  /** Verify: the agent runs the skill on its own; only a verified skill can be approved. A successful verification
   *  establishes (or widens) the steps' pre/postconditions. */
  async verify(session: string, idOrName: string): Promise<{ skill: Skill; verdict: Verdict; results: Record<string, unknown>[] }> {
    const sk = this.skill(idOrName);
    if (sk.status === 'rejected') throw new ApiError(409, 'rejected', 'a rejected skill is not verified again; propose a new one');
    const r = await this.execute(session, sk, 'verify');
    this.evidence(sk, { at: iso(), kind: 'verify', ok: r.ok, detail: r.detail, url: r.url, verdict: r.verdict });
    if (r.ok) {
      sk.steps = sk.steps.map((st, i) => {
        const o = r.learned[i];
        if (!o) return st;
        const pre: Pre = st.pre ? { ...st.pre, paths: union(st.pre.paths, o.pre.paths), region: st.pre.region ?? o.pre.region, landmarks: st.pre.landmarks.length ? st.pre.landmarks : o.pre.landmarks } : o.pre;
        const post: Post = st.post
          ? st.post.kind === 'navigate' && o.post.kind === 'navigate'
            ? { ...st.post, paths: union(st.post.paths, o.post.paths), ...(o.post.label ? { label: true } : {}), ...(o.post.href_match ? { href_match: true } : {}) }
            : st.post
          : o.post;
        return { ...st, pre, post };
      });
      sk.verified_runs++;
      sk.confidence = Math.max(sk.confidence, 0.6);
      if (['proposed', 'invalidated', 'suspended'].includes(sk.status)) Object.assign(sk, { status: 'verified', suspended_reason: undefined });
    }
    this.account(sk, r);
    this.save();
    return { skill: sk, verdict: r.verdict, results: r.results };
  }

  approve(idOrName: string, by: string, note = ''): Skill {
    const sk = this.skill(idOrName);
    if (sk.status !== 'verified') throw new ApiError(409, 'not_verified', `only an independently verified skill can be approved (status: ${sk.status})`);
    sk.status = 'active';
    sk.approved_by = by;
    sk.versions.push({ version: sk.version, at: iso(), steps: sk.steps, status: 'active', note: `approved by ${by}${note ? ': ' + note : ''}` });
    this.m.corrections.push({ at: iso(), by, skill: sk.id, note: `approved${note ? ': ' + note : ''}` });
    sk.updated_at = iso();
    this.save();
    return sk;
  }

  reject(idOrName: string, by: string, reason: string): Skill {
    const sk = this.skill(idOrName);
    Object.assign(sk, { status: 'rejected', rejected_reason: reason.slice(0, 300), updated_at: iso() });
    this.m.corrections.push({ at: iso(), by, skill: sk.id, note: `rejected: ${reason}`.slice(0, 500) });
    this.save();
    return sk;
  }

  remove(idOrName: string): { deleted: string } {
    const sk = this.skill(idOrName);
    this.m.skills = this.m.skills.filter((x) => x !== sk);
    this.save();
    return { deleted: sk.id };
  }

  /** Supervisor edit of a skill's steps: a new version that must be verified again before it is reused. */
  edit(idOrName: string, steps: Step[], by: string, note: string): Skill {
    const sk = this.skill(idOrName);
    for (const st of steps) {
      const why = exclusionReason({ url: sk.site, page_kind: '', step: st });
      if (why) throw new ApiError(422, 'not_learnable', why);
    }
    sk.version++;
    Object.assign(sk, { steps, status: 'proposed', updated_at: iso() });
    sk.versions.push({ version: sk.version, at: iso(), steps, status: 'proposed', note: `edited by ${by}: ${note}`.slice(0, 300) });
    this.save();
    return sk;
  }

  rollback(idOrName: string, version: number, by: string): Skill {
    const sk = this.skill(idOrName);
    const v = sk.versions.find((x) => x.version === version);
    if (!v) throw new ApiError(404, 'no_version', `no version ${version}`);
    sk.version = Math.max(...sk.versions.map((x) => x.version)) + 1;
    Object.assign(sk, { steps: v.steps, status: 'proposed', consecutive_failures: 0, updated_at: iso() });
    sk.versions.push({ version: sk.version, at: iso(), steps: v.steps, status: 'proposed', note: `rollback to v${version} by ${by}; must be verified again` });
    this.save();
    return sk;
  }

  /** Reuse an active skill. On the wrong page type it first tries one recovery: an active skill that runs here and
   *  arrives on a page type this skill starts from. Violated conditions suspend the skill. */
  async run(session: string, idOrName: string): Promise<{ skill: Skill; ok: boolean; verdict: Verdict; detail: string; recovery?: string; results: Record<string, unknown>[] }> {
    const sk = this.skill(idOrName);
    if (sk.status !== 'active') throw new ApiError(409, 'not_active', `only an approved skill is reused (status: ${sk.status}${sk.suspended_reason ? `: ${sk.suspended_reason}` : ''})`);
    let r = await this.execute(session, sk, 'run');
    let recovery: string | undefined;
    if (r.wrongPage) {
      const s = await this.rt.session(session);
      const here = pathOf(s.page.url());
      const want = sk.steps[0]?.pre?.paths ?? [];
      const R = this.m.skills
        .filter((x) => x !== sk && x.status === 'active' && x.steps.length > 0 && x.steps[0].pre?.paths.some((p) => new RegExp(p).test(here))
          && x.steps.at(-1)!.post?.kind === 'navigate' && (x.steps.at(-1)!.post!.paths ?? []).some((p) => want.includes(p)))
        .sort((a, b) => effectiveConfidence(b) - effectiveConfidence(a))[0];
      if (R) {
        const rr = await this.execute(session, R, 'run');
        this.evidence(R, { at: iso(), kind: 'run', ok: rr.ok, detail: rr.detail, url: rr.url, verdict: rr.verdict });
        this.account(R, rr);
        recovery = `${R.name} → ${rr.verdict}`;
        const pre = r.results;
        if (rr.ok) r = await this.execute(session, sk, 'run');
        r.results = [...pre.map((x) => ({ ...x, phase: 'precondition' })), ...rr.results.map((x) => ({ ...x, phase: `recovery via ${R.name}` })), ...(rr.ok ? r.results : [])];
      }
    }
    this.evidence(sk, { at: iso(), kind: 'run', ok: r.ok, detail: r.detail, url: r.url, verdict: r.verdict, ...(recovery ? { recovery } : {}) });
    if (r.ok) sk.confidence = Math.round((sk.confidence + (1 - sk.confidence) * 0.2) * 1000) / 1000;
    this.account(sk, r);
    this.save();
    return { skill: sk, ok: r.ok, verdict: r.verdict, detail: r.detail, ...(recovery ? { recovery } : {}), results: r.results };
  }

  /** Explain the last operation's failure in supervisor terms. */
  explain(): Record<string, unknown> {
    const e = this.lastEvent;
    if (!e) return { explanation: 'no operation observed yet' };
    const o = e.out as Record<string, any>;
    const reach = (o.reach ?? o) as Record<string, any>;
    const attempts = (reach.attempts ?? []) as { strategy: string; detail: string; diagnosis?: string; moved?: boolean }[];
    const outcome = String(o.outcome);
    const causes: string[] = [];
    const tried = attempts.map((a) => a.strategy);
    if (outcome === 'not_found') causes.push((reach.diagnoses ?? []).some((d: string) => /boundary/.test(d)) ? 'every scrollable region was searched to its end: the target is not on this page (or is named differently)' : 'the target was not found');
    if (outcome === 'blocked') causes.push(String(o.reason));
    if (outcome === 'unknown') causes.push('the action was delivered but no reaction was seen yet: settle it later before deciding');
    if (attempts.some((a) => a.moved === false)) causes.push(`${attempts.filter((a) => a.moved === false).length} scroll attempt(s) did not move anything`);
    for (const a of attempts) if (a.diagnosis) causes.push(a.diagnosis);
    const suggestions: string[] = [];
    if (outcome === 'not_found') suggestions.push('check the label with op describe; correct the target (role+name, near, pattern) in the demonstration');
    if (/obscured|covered/.test(JSON.stringify(o))) suggestions.push('the control is covered: dismiss the overlay or target the control near its section');
    if (/disabled/.test(String(o.reason))) suggestions.push('the control is disabled until something else is done first on the page');
    return { op: e.op, target: e.body.target, outcome, strategies_tried: [...new Set(tried)], causes: [...new Set(causes)].slice(0, 8), suggestions, url: e.url_before, page_kind: e.context?.page_kind };
  }

  state(session: string) {
    const did = this.active.get(session);
    return {
      recording: did ? this.m.demos.find((d) => d.id === did) : null,
      last: this.lastEvent ? { op: this.lastEvent.op, target: this.lastEvent.body.target, outcome: (this.lastEvent.out as any).outcome, url: this.lastEvent.url_after } : null,
      skills: this.m.skills.map((s) => ({ id: s.id, name: s.name, status: s.status, version: s.version, confidence: effectiveConfidence(s), successes: s.successes, failures: s.failures, verified_runs: s.verified_runs, site: s.site, intent: s.intent, last_success_at: s.last_success_at,
        last_verdict: s.evidence.at(-1)?.verdict, ...(s.suspended_reason ? { suspended_reason: s.suspended_reason } : {}), conditions: s.steps.every((st) => st.pre && st.post) })),
      demos: this.m.demos.slice(-20).map((d) => ({ id: d.id, title: d.title, status: d.status, steps: d.steps.length, excluded: d.steps.filter((s) => s.excluded).length, corrected: d.steps.filter((s) => s.correction).length, started_at: d.started_at })),
      corrections: this.m.corrections.slice(-20),
      sites: this.m.sites.map((s) => ({ origin: s.origin, pages: s.pages.length })),
    };
  }

  memory() {
    return { ...this.m, skills: this.m.skills.map((s) => ({ ...s, effective_confidence: effectiveConfidence(s) })) };
  }
}

type LearnBody = { session?: string; op: string; title?: string; intent?: string; name?: string; demo_id?: string; skill?: string; index?: number; note?: string; by?: string;
  step?: Step; steps?: Step[]; reason?: string; version?: number };

export async function learn(rt: BrowserRuntime, L: Learning, b: LearnBody) {
  const session = b.session ?? 'default';
  const by = (b.by ?? 'supervisor').slice(0, 60);
  switch (b.op) {
    case 'state': return L.state(session);
    case 'memory': return L.memory();
    case 'explain': return L.explain();
    case 'demo_start': {
      const s = await rt.session(session);
      return { demo: L.startDemo(session, b.title ?? '', b.intent ?? '', s.page.url()) };
    }
    case 'demo_stop': return { demo: L.stopDemo(session) };
    case 'note': {
      const d = L.store.data.demos.find((x) => x.id === b.demo_id);
      if (!d) throw new ApiError(404, 'no_demo', 'no demonstration');
      d.notes.push({ at: iso(), by, note: String(b.note ?? '').slice(0, 500) });
      L.store.save(true);
      return { demo: d };
    }
    case 'correct': return { demo: L.correct(String(b.demo_id), b.index ?? -1, String(b.note ?? ''), by, b.step) };
    case 'propose': return { skill: L.propose(String(b.demo_id), b.name ?? '') };
    case 'verify': return L.verify(session, String(b.skill));
    case 'approve': return { skill: L.approve(String(b.skill), by, b.note ?? '') };
    case 'reject': return { skill: L.reject(String(b.skill), by, b.reason ?? b.note ?? '') };
    case 'delete': return L.remove(String(b.skill));
    case 'edit': return { skill: L.edit(String(b.skill), b.steps ?? [], by, b.note ?? '') };
    case 'rollback': return { skill: L.rollback(String(b.skill), Number(b.version), by) };
    case 'run': return L.run(session, String(b.skill));
    default: throw new ApiError(422, 'invalid_request', 'op must be state|memory|explain|demo_start|demo_stop|note|correct|propose|verify|approve|reject|delete|edit|rollback|run');
  }
}
