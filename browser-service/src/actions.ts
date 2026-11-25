// Navigation, observation, verified actions and code-editor submission.
import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import type { Page } from 'playwright';
import { setEditor, pickEditor, readEditor } from './editors.ts';
import { collectPage, diffStates, probeVersion } from './observe.ts';
import type { PageState } from './observe.ts';
import { resolveTarget } from './resolve.ts';
import type { Target } from './resolve.ts';
import type { BrowserRuntime, Session } from './runtime.ts';
import { ApiError, checkUrl, classify, config, isCredential, isIrreversible, ms, now } from './util.ts';

type Expect = { url_contains?: string; text_visible?: string; element_visible?: Target; element_hidden?: Target; navigation?: boolean; value_equals?: string };

export type ActRequest = {
  session?: string; action: string; target?: Target; value?: string; expect?: Expect; timeout_ms?: number;
  approved?: boolean; idempotency_key?: string;
};

function track<T>(rt: BrowserRuntime, action: string, fn: () => Promise<T>): Promise<T> {
  rt.current = { action, strategy: '', wait: '', startedAt: Date.now() };
  const t0 = now();
  return fn().finally(() => {
    rt.lastActionMs = ms(t0);
    rt.current = undefined;
  });
}

// ---------------- Navigation ----------------

export async function navigate(rt: BrowserRuntime, body: { session?: string; url: string; wait_until?: 'commit' | 'domcontentloaded' | 'load' | 'networkidle'; timeout_ms?: number; force?: boolean }) {
  const url = checkUrl(body.url).toString();
  const s = await rt.session(body.session);
  return rt.enqueue(s, () =>
    track(rt, 'navigate', async () => {
      const t0 = now();
      // Avoid redundant navigation when already on the page and it is usable.
      if (!body.force && s.page.url() === url && !s.crashed) {
        rt.metrics.observe('navigate.skipped', ms(t0));
        return { ok: true, url, title: await s.page.title(), status: null, navigated: false, duration_ms: ms(t0), note: 'already on this URL' };
      }
      const waitUntil = body.wait_until ?? 'domcontentloaded'; // usable page; networkidle only when explicitly requested
      rt.current!.wait = waitUntil;
      try {
        const resp = await s.page.goto(url, { waitUntil, timeout: body.timeout_ms ?? config.timeouts.navigate });
        s.lastUrl = s.page.url();
        s.cache = {};
        const d = ms(t0);
        rt.metrics.observe('navigate', d);
        return { ok: true, url: s.page.url(), title: await s.page.title(), status: resp?.status() ?? null, navigated: true, wait_until: waitUntil, duration_ms: d };
      } catch (err) {
        rt.metrics.observe('navigate', ms(t0), false);
        rt.lastError = (err as Error).message.split('\n')[0];
        throw classify(err);
      }
    }),
  );
}

// ---------------- Observation ----------------

export async function observe(rt: BrowserRuntime, body: { session?: string; mode?: 'full' | 'incremental'; max_text?: number; include_aria?: boolean }) {
  const s = await rt.session(body.session);
  const t0 = now();
  const max = Math.min(body.max_text ?? 20000, 200000);
  const prev = s.cache.state;
  try {
    if (body.mode === 'incremental' && prev) {
      const v = await probeVersion(s.page);
      if (v.url === prev.url && v.version === prev.version && v.nav === prev.nav) {
        rt.metrics.observe('observe.unchanged', ms(t0));
        return { mode: 'incremental', changed: false, page: summary(prev), duration_ms: ms(t0) };
      }
    }
    const state = (await s.page.evaluate(collectPage, max)) as PageState;
    let aria: string | undefined;
    if (body.include_aria) aria = (await s.page.locator('body').ariaSnapshot({ timeout: config.timeouts.observe })).slice(0, 30000);
    s.cache = { state, at: Date.now() };
    const d = ms(t0);
    if (body.mode === 'incremental' && prev) {
      rt.metrics.observe('observe.incremental', d);
      return { mode: 'incremental', changed: true, diff: diffStates(prev, state), page: state, aria, duration_ms: d };
    }
    rt.metrics.observe('observe.full', d);
    return { mode: 'full', changed: true, page: state, aria, duration_ms: d };
  } catch (err) {
    rt.metrics.observe('observe.full', ms(t0), false);
    throw classify(err);
  }
}

function summary(p: PageState) {
  return { url: p.url, title: p.title, errors: p.errors, success: p.success, loading: p.loading, controls: p.controls.length, editors: p.editors };
}

// ---------------- Actions ----------------

const NEEDS_TARGET = new Set(['click', 'fill', 'type', 'select', 'check', 'uncheck', 'hover', 'focus']);

async function waitForSettle(page: Page, before: { url: string; version: number }, timeout: number): Promise<'navigated' | 'dom-changed' | 'no-change'> {
  // Event-driven: resolve on main-frame navigation or the first DOM mutation; no fixed sleeps.
  const nav = page.waitForURL((u) => u.toString() !== before.url, { timeout, waitUntil: 'commit' }).then(() => 'navigated' as const);
  const dom = page
    .waitForFunction((v) => ((window as any).__apexObs?.v ?? v) !== v, before.version, { timeout, polling: 'raf' })
    .then(() => 'dom-changed' as const);
  try {
    return await Promise.any([nav, dom]);
  } catch {
    return 'no-change';
  } finally {
    nav.catch(() => {});
    dom.catch(() => {});
  }
}

async function verifyExpect(page: Page, exp: Expect, timeout: number): Promise<{ ok: boolean; detail: string }> {
  const checks: string[] = [];
  try {
    if (exp.url_contains) {
      await page.waitForURL((u) => u.toString().includes(exp.url_contains!), { timeout, waitUntil: 'commit' });
      checks.push(`url contains "${exp.url_contains}"`);
    }
    if (exp.text_visible) {
      await page.getByText(exp.text_visible).filter({ visible: true }).first().waitFor({ state: 'visible', timeout });
      checks.push(`text "${exp.text_visible}" visible`);
    }
    if (exp.element_visible) {
      const r = (await waitResolve(page, exp.element_visible, timeout)).locator;
      await r.waitFor({ state: 'visible', timeout });
      checks.push('expected element visible');
    }
    if (exp.element_hidden) {
      const r = await resolveTarget(page, exp.element_hidden).catch(() => null);
      if (r) await r.locator.waitFor({ state: 'hidden', timeout });
      checks.push('element hidden');
    }
    return { ok: true, detail: checks.join('; ') || 'action completed' };
  } catch (err) {
    return { ok: false, detail: `expectation not met: ${(err as Error).message.split('\n')[0]}` };
  }
}

async function waitResolve(page: Page, t: Target, timeout: number) {
  const deadline = Date.now() + timeout;
  for (;;) {
    try {
      return await resolveTarget(page, t);
    } catch (err) {
      if (!(err instanceof ApiError) || err.code !== 'not_found' || Date.now() > deadline) throw err;
      // Event-driven retry: wait for the next DOM mutation rather than sleeping.
      const v = await page.evaluate(() => (window as any).__apexObs?.v ?? 0);
      await page.waitForFunction((x) => ((window as any).__apexObs?.v ?? x) !== x, v, { timeout: Math.max(50, deadline - Date.now()), polling: 'raf' }).catch(() => {});
    }
  }
}

async function visibleErrors(page: Page): Promise<string[]> {
  return page
    .evaluate(() => {
      const out: string[] = [];
      for (const el of Array.from(document.querySelectorAll('[role=alert],.error,.invalid-feedback,.field-error,[aria-invalid=true]'))) {
        const e = el as HTMLElement;
        // @ts-ignore
        if (e.checkVisibility && !e.checkVisibility()) continue;
        const t = (e.innerText || e.getAttribute('aria-label') || '').trim();
        if (t) out.push(t.slice(0, 200));
      }
      return out.slice(0, 10);
    })
    .catch(() => []);
}

export async function act(rt: BrowserRuntime, req: ActRequest) {
  if (!req.action) throw new ApiError(422, 'invalid_request', 'action is required');
  const s = await rt.session(req.session);
  if (req.idempotency_key && s.done.has(req.idempotency_key)) {
    return { ...s.done.get(req.idempotency_key)!, deduplicated: true };
  }
  return rt.enqueue(s, () => track(rt, req.action, () => doAct(rt, s, req)));
}

async function doAct(rt: BrowserRuntime, s: Session, req: ActRequest) {
  const page = s.page;
  const timeout = req.timeout_ms ?? config.timeouts.action;
  const timings: Record<string, number> = {};
  const t0 = now();
  // Re-check inside the queue: an identical request may have completed while this one waited.
  if (req.idempotency_key && s.done.has(req.idempotency_key)) return { ...s.done.get(req.idempotency_key)!, deduplicated: true };

  let resolved: Awaited<ReturnType<typeof resolveTarget>> | undefined;
  if (NEEDS_TARGET.has(req.action) || (req.target && req.action !== 'scroll')) {
    if (!req.target) throw new ApiError(422, 'invalid_request', `action ${req.action} needs a target`);
    const tr = now();
    // Waits (event-driven) for a delayed element to appear, then requires a unique visible match.
    resolved = await waitResolve(page, req.target, Math.min(req.timeout_ms ?? config.timeouts.resolve, config.timeouts.resolve));
    timings.resolve_ms = ms(tr);
    rt.metrics.observe('resolve', timings.resolve_ms);
    rt.current!.strategy = resolved.strategy;
  }

  // Safety gates (defence in depth; the Go agent applies the same policy).
  const label = [req.target?.name, req.target?.label, req.target?.text, req.target?.placeholder].filter(Boolean).join(' ');
  if ((req.action === 'fill' || req.action === 'type') && resolved) {
    const meta = await resolved.locator.evaluate((el) => `${el.getAttribute('type')} ${el.getAttribute('name')} ${el.getAttribute('autocomplete')} ${el.getAttribute('aria-label')}`);
    if (isCredential(label) || isCredential(meta)) throw new ApiError(403, 'credentials_refused', 'APEX never types passwords, OTPs or other credentials. Please enter them yourself in the visible browser window.');
  }
  if ((req.action === 'click' || req.action === 'press') && !req.approved) {
    let visibleLabel = label;
    if (resolved) visibleLabel += ' ' + (await resolved.locator.evaluate((el) => (el as HTMLElement).innerText || (el as HTMLInputElement).value || el.getAttribute('aria-label') || '').catch(() => ''));
    if (isIrreversible(visibleLabel)) throw new ApiError(409, 'approval_required', `"${visibleLabel.trim()}" looks irreversible; explicit user approval is required`);
  }

  const before = { url: page.url(), version: (await probeVersion(page).catch(() => ({ version: -1 }))).version };
  const ta = now();
  const doIt = async () => {
    const loc = resolved?.locator;
    switch (req.action) {
      case 'click': await loc!.click({ timeout }); break;
      case 'fill': await loc!.fill(req.value ?? '', { timeout }); break;
      case 'type': await loc!.pressSequentially(req.value ?? '', { timeout }); break;
      case 'press': if (loc) await loc.press(req.value ?? 'Enter', { timeout }); else await page.keyboard.press(req.value ?? 'Enter'); break;
      case 'select': await loc!.selectOption({ label: req.value ?? '' }, { timeout }).catch(() => loc!.selectOption(req.value ?? '', { timeout })); break;
      case 'check': await loc!.check({ timeout }); break;
      case 'uncheck': await loc!.uncheck({ timeout }); break;
      case 'hover': await loc!.hover({ timeout }); break;
      case 'focus': await loc!.focus({ timeout }); break;
      case 'scroll': if (loc) await loc.scrollIntoViewIfNeeded({ timeout }); else await page.mouse.wheel(0, Number(req.value ?? 600)); break;
      default: throw new ApiError(422, 'invalid_request', `unknown action ${req.action}`);
    }
  };
  try {
    await doIt();
  } catch (err) {
    const e = classify(err);
    if (e.code !== 'stale_element' || !req.target) {
      rt.metrics.observe(`action.${req.action}`, ms(ta), false);
      rt.lastError = e.message;
      throw e;
    }
    // Stale element: the DOM was re-rendered between resolution and action. Re-resolve once with a fresh locator.
    resolved = await resolveTarget(page, req.target);
    rt.current!.strategy = resolved.strategy + ' (re-resolved after stale element)';
    await doIt();
  }
  timings.action_ms = ms(ta);
  rt.metrics.observe(`action.${req.action}`, timings.action_ms);

  // Wait for the outcome (event-driven).
  const tw = now();
  rt.current!.wait = req.expect ? 'expectation' : 'navigation-or-dom-change';
  let settle: string = 'expectation';
  let verification = { ok: true, detail: 'action completed' };
  if (req.expect && Object.keys(req.expect).length > 0) {
    verification = await verifyExpect(page, req.expect, req.timeout_ms ?? config.timeouts.expect);
  } else if (req.action === 'click' || req.action === 'press') {
    settle = await waitForSettle(page, before, config.timeouts.settle);
    if (settle === 'navigated') await page.waitForLoadState('domcontentloaded', { timeout: config.timeouts.navigate }).catch(() => {});
    verification.detail = settle === 'no-change' ? 'click performed; no navigation or DOM change observed' : `click performed; ${settle}`;
  }
  timings.wait_ms = ms(tw);
  rt.metrics.observe('wait', timings.wait_ms);

  // Verify the action itself where possible.
  const tv = now();
  if (resolved && (req.action === 'fill' || req.action === 'type')) {
    const v = await resolved.locator.inputValue().catch(() => null);
    const okVal = v === null || (req.action === 'fill' ? v === (req.value ?? '') : v.endsWith(req.value ?? ''));
    if (!okVal) verification = { ok: false, detail: `field value mismatch after ${req.action}` };
    else if (!req.expect) verification.detail = `value entered and verified`;
  }
  if (resolved && (req.action === 'check' || req.action === 'uncheck')) {
    const c = await resolved.locator.isChecked().catch(() => null);
    if (c !== null && c !== (req.action === 'check')) verification = { ok: false, detail: 'checkbox state did not change' };
  }
  timings.verify_ms = ms(tv);
  rt.metrics.observe('verify', timings.verify_ms);

  // Observation cache is kept: the mutation counter tells incremental observation what changed.
  const result = {
    ok: true, action: req.action, locator: resolved?.strategy ?? null, verified: verification.ok, verification_detail: verification.detail,
    settle, url_before: before.url, url_after: page.url(), navigated: before.url !== page.url(), errors_after: await visibleErrors(page),
    timings, duration_ms: ms(t0),
  };
  rt.metrics.observe('act.total', result.duration_ms, verification.ok);
  if (req.idempotency_key) s.done.set(req.idempotency_key, result);
  if (s.done.size > 5000) s.done.delete(s.done.keys().next().value!);
  return result;
}

// ---------------- Editors ----------------

export async function editor(rt: BrowserRuntime, body: { session?: string; op: string; code?: string; editor?: { type?: string; index?: number };
  submit_target?: Target; result_expect?: Expect; approved?: boolean; idempotency_key?: string }) {
  const s = await rt.session(body.session);
  const page = s.page;
  if (body.op === 'detect') {
    const st = (await page.evaluate(collectPage, 1000)) as PageState;
    return { editors: st.editors };
  }
  if (body.op === 'read') {
    const ed = await pickEditor(page, body.editor);
    return { editor: ed, ...(await readEditor(page, ed)) };
  }
  if (body.op !== 'set' && body.op !== 'submit') throw new ApiError(422, 'invalid_request', 'op must be detect|read|set|submit');
  if (typeof body.code !== 'string') throw new ApiError(422, 'invalid_request', 'code is required');
  if (body.idempotency_key && s.done.has(body.idempotency_key)) return { ...s.done.get(body.idempotency_key)!, deduplicated: true };
  return rt.enqueue(s, () =>
    track(rt, `editor.${body.op}`, async () => {
      const t0 = now();
      const set = await setEditor(page, body.code!, body.editor);
      rt.metrics.observe('editor.set', set.duration_ms, set.verified);
      if (body.op === 'set') return { ...set };
      // Submission flow: entered code must be verified before submitting.
      if (!set.verified) return { ...set, submitted: false, outcome: 'not_submitted', detail: 'entered code could not be verified; not submitting' };
      if (!body.submit_target) throw new ApiError(422, 'invalid_request', 'submit_target is required for op=submit');
      const before = { url: page.url(), version: (await probeVersion(page)).version };
      const sub = await resolveTarget(page, body.submit_target);
      if (!body.approved && isIrreversible(`${body.submit_target.name ?? ''} ${body.submit_target.text ?? ''}`))
        throw new ApiError(409, 'approval_required', 'submit control looks irreversible; approval required');
      await sub.locator.click({ timeout: config.timeouts.action });
      let verification = { ok: true, detail: '' };
      if (body.result_expect) verification = await verifyExpect(page, body.result_expect, config.timeouts.expect);
      else {
        const settle = await waitForSettle(page, before, config.timeouts.expect);
        verification.detail = settle;
      }
      const st = (await page.evaluate(collectPage, 4000)) as PageState;
      const outcome = st.errors.length > 0 ? 'error' : st.success.length > 0 ? 'success' : verification.ok ? 'unknown' : 'no_result';
      const result = { ...set, submitted: true, submit_locator: sub.strategy, outcome, result_verified: verification.ok, detail: verification.detail,
        visible_errors: st.errors, visible_success: st.success, duration_ms: ms(t0) };
      if (body.idempotency_key) s.done.set(body.idempotency_key, result);
      return result;
    }),
  );
}

// ---------------- Screenshot ----------------

export async function screenshot(rt: BrowserRuntime, body: { session?: string; full_page?: boolean }) {
  const s = await rt.session(body.session);
  const t0 = now();
  mkdirSync(config.artifactsDir, { recursive: true });
  const path = join(config.artifactsDir, `shot-${Date.now()}.png`);
  await s.page.screenshot({ path, fullPage: !!body.full_page });
  rt.metrics.observe('screenshot', ms(t0));
  return { path, url: s.page.url(), duration_ms: ms(t0) };
}
