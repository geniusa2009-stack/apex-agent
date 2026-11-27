// Navigation, observation, verified actions, tabs, extraction, visual fallback and code-editor submission.
import { retryOnNavigation } from './util.ts';
import { existsSync, mkdirSync, realpathSync } from 'node:fs';
import { isAbsolute, join, sep } from 'node:path';
import type { Locator, Page } from 'playwright';
import { setEditor, pickEditor, readEditor } from './editors.ts';
import { collectPage, compact, diffStates, probeVersion } from './observe.ts';
import type { PageState } from './observe.ts';
import { clearMark, resolveTarget } from './resolve.ts';
import type { Resolved, Target } from './resolve.ts';
import type { BrowserRuntime, Session } from './runtime.ts';
import { ApiError, checkUrl, classify, config, isCredential, isIrreversible, ms, now } from './util.ts';
import { findText, ocr } from './visual.ts';

type Expect = { url_contains?: string; text_visible?: string; element_visible?: Target; element_hidden?: Target; navigation?: boolean };

export type ActRequest = {
  session?: string; action: string; target?: Target; value?: string; files?: string[]; expect?: Expect; timeout_ms?: number;
  approved?: boolean; idempotency_key?: string; allow_download?: boolean; follow_new_tab?: boolean; visual_fallback?: boolean;
  /** Click the control inside the section that owns this editor: one page can hold several exercises with identical labels. */
  scope_editor?: number;
};

type CollectOpts = { maxText: number; maxControls: number };
/** Typed wrapper: page.evaluate(collectPage, opts). */
export function snapshot(page: Page, opts: CollectOpts): Promise<PageState> {
  return page.evaluate(collectPage as (o: CollectOpts) => PageState, opts);
}

function track<T>(rt: BrowserRuntime, action: string, fn: () => Promise<T>): Promise<T> {
  rt.current = { action, strategy: '', wait: '', startedAt: Date.now() };
  const t0 = now();
  return fn().finally(() => {
    rt.lastActionMs = ms(t0);
    rt.current = undefined;
  });
}

// ---------------- Navigation & history ----------------

export async function navigate(rt: BrowserRuntime, body: { session?: string; url: string; wait_until?: 'commit' | 'domcontentloaded' | 'load' | 'networkidle'; timeout_ms?: number; force?: boolean; new_tab?: boolean }) {
  const url = checkUrl(body.url).toString();
  const s = await rt.session(body.session);
  return rt.enqueue(s, () =>
    track(rt, 'navigate', async () => {
      const t0 = now();
      if (body.new_tab) await rt.openTab(s);
      // Avoid redundant navigation when already on the page and it is usable.
      if (!body.force && !body.new_tab && s.page.url() === url && !s.crashed) {
        rt.metrics.observe('navigate.skipped', ms(t0));
        return { ok: true, url, title: await s.page.title(), status: null, navigated: false, tab: s.active, duration_ms: ms(t0), note: 'already on this URL' };
      }
      const waitUntil = body.wait_until ?? 'domcontentloaded'; // usable page; networkidle only when explicitly requested
      rt.current!.wait = waitUntil;
      try {
        const resp = await s.page.goto(url, { waitUntil, timeout: body.timeout_ms ?? config.timeouts.navigate });
        s.cache = {};
        s.refs = new Map();
        const d = ms(t0);
        rt.metrics.observe('navigate', d);
        return { ok: true, url: s.page.url(), title: await s.page.title(), status: resp?.status() ?? null, navigated: true, tab: s.active, wait_until: waitUntil, duration_ms: d };
      } catch (err) {
        rt.metrics.observe('navigate', ms(t0), false);
        rt.lastError = (err as Error).message.split('\n')[0];
        throw classify(err);
      }
    }),
  );
}

export async function history(rt: BrowserRuntime, body: { session?: string; op: 'back' | 'forward' | 'reload' }) {
  const s = await rt.session(body.session);
  return rt.enqueue(s, () =>
    track(rt, body.op, async () => {
      const t0 = now();
      const before = s.page.url();
      const opts = { waitUntil: 'domcontentloaded' as const, timeout: config.timeouts.navigate };
      if (body.op === 'back') await s.page.goBack(opts);
      else if (body.op === 'forward') await s.page.goForward(opts);
      else if (body.op === 'reload') await s.page.reload(opts);
      else throw new ApiError(422, 'invalid_request', 'op must be back|forward|reload');
      s.cache = {};
      s.refs = new Map();
      rt.metrics.observe(`history.${body.op}`, ms(t0));
      return { ok: true, op: body.op, url_before: before, url: s.page.url(), title: await s.page.title(), changed: before !== s.page.url(), duration_ms: ms(t0) };
    }),
  );
}

export async function tabs(rt: BrowserRuntime, body: { session?: string; op: 'list' | 'open' | 'switch' | 'close'; url?: string; index?: number; url_contains?: string }) {
  const s = await rt.session(body.session);
  if (body.op === 'list') return { tabs: await rt.tabs(s), active: s.active };
  return rt.enqueue(s, async () => {
    if (body.op === 'open') await rt.openTab(s, body.url ? checkUrl(body.url).toString() : undefined);
    else if (body.op === 'switch') {
      let idx = body.index;
      if (idx === undefined && body.url_contains) {
        idx = s.pages.findIndex((p) => p.url().includes(body.url_contains!));
        if (idx < 0 && rt.cdpUrl) {
          // In the user's own browser (CDP), an explicitly requested open tab is adopted into the session.
          const other = s.context.pages().find((p) => !s.pages.includes(p) && p.url().includes(body.url_contains!));
          if (other) {
            rt.addPage(s, other);
            idx = s.pages.indexOf(other);
          }
        }
        if (idx < 0) throw new ApiError(404, 'no_tab', `no open tab whose URL contains "${body.url_contains}"`);
      }
      rt.switchTab(s, idx ?? -1);
    } else if (body.op === 'close') await rt.closeTab(s, body.index ?? s.active);
    else throw new ApiError(422, 'invalid_request', 'op must be list|open|switch|close');
    return { tabs: await rt.tabs(s), active: s.active };
  });
}

// ---------------- Observation ----------------

export async function observe(rt: BrowserRuntime, body: { session?: string; mode?: 'full' | 'incremental' | 'compact'; max_text?: number; max_controls?: number; include_aria?: boolean; focus?: string }) {
  const s = await rt.session(body.session);
  const t0 = now();
  const max = Math.min(body.max_text ?? 20000, 200000);
  const prev = s.cache.state;
  const read = async () => {
    if ((body.mode === 'incremental' || body.mode === 'compact') && prev) {
      const v = await probeVersion(s.page);
      if (v.url === prev.url && v.version === prev.version && v.nav === prev.nav) {
        rt.metrics.observe('observe.unchanged', ms(t0));
        if (body.mode === 'compact') return { mode: 'compact', changed: false, text: compact(prev, body.max_controls ?? 80, 2500, body.focus), page: summary(prev), tab: s.active, duration_ms: ms(t0) };
        return { mode: 'incremental', changed: false, page: summary(prev), duration_ms: ms(t0) };
      }
    }
    // Compact mode collects everything and ranks afterwards; max_controls limits what is displayed.
    const state = await snapshot(s.page, { maxText: max, maxControls: body.mode === 'compact' ? 600 : Math.min(body.max_controls ?? 250, 600) });
    s.refs = new Map(state.controls.map((c) => [c.ref, c]));
    let aria: string | undefined;
    if (body.include_aria) aria = (await s.page.locator('body').ariaSnapshot({ timeout: config.timeouts.observe })).slice(0, 30000);
    s.cache = { state, at: Date.now() };
    const d = ms(t0);
    const tabList = s.pages.length > 1 ? await rt.tabs(s) : undefined;
    if (body.mode === 'compact') {
      rt.metrics.observe('observe.compact', d);
      return { mode: 'compact', changed: true, diff: prev && prev.url === state.url ? diffStates(prev, state) : undefined, text: compact(state, body.max_controls ?? 80, 2500, body.focus), page: summary(state), tabs: tabList, tab: s.active, duration_ms: d };
    }
    if (body.mode === 'incremental' && prev) {
      rt.metrics.observe('observe.incremental', d);
      return { mode: 'incremental', changed: true, diff: diffStates(prev, state), page: state, tabs: tabList, aria, duration_ms: d };
    }
    rt.metrics.observe('observe.full', d);
    return { mode: 'full', changed: true, page: state, tabs: tabList, tab: s.active, aria, duration_ms: d };
  };
  try {
    // A navigation in flight destroys the execution context mid-read: retry until the page settles.
    return await retryOnNavigation(read, () => s.page.waitForLoadState('domcontentloaded', { timeout: 5000 }).then(() => {}).catch(() => {}));
  } catch (err) {
    rt.metrics.observe('observe.full', ms(t0), false);
    throw classify(err);
  }
}

function summary(p: PageState) {
  return { url: p.url, title: p.title, page_type: p.page_type, state: p.state, errors: p.errors, success: p.success, loading: p.loading, dialogs: p.dialogs, controls: p.controls.length, editors: p.editors };
}

/** Targeted extraction: one region (by name/heading), one table, or text around a phrase. */
export async function extract(rt: BrowserRuntime, body: { session?: string; within?: string; table?: number; contains?: string; max_text?: number }) {
  const s = await rt.session(body.session);
  const t0 = now();
  const res = await s.page.evaluate(({ within, table, contains, max }) => {
    const txt = (x: string | null | undefined) => (x ?? '').replace(/\s+/g, ' ').trim();
    // @ts-ignore
    const vis = (e: Element) => (e as any).checkVisibility?.({ checkVisibilityCSS: true }) !== false && (e as HTMLElement).getBoundingClientRect().height > 0;
    if (table !== undefined && table !== null) {
      const t = Array.from(document.querySelectorAll('table,[role=table],[role=grid]')).filter(vis)[table];
      if (!t) return { found: false } as Record<string, unknown>;
      const headers = Array.from(t.querySelectorAll('th,[role=columnheader]')).map((h) => txt((h as HTMLElement).innerText));
      const rows = Array.from(t.querySelectorAll('tr,[role=row]')).filter((r) => r.querySelector('td,[role=cell],[role=gridcell]'))
        .map((r) => Array.from(r.querySelectorAll('td,[role=cell],[role=gridcell]')).map((c) => txt((c as HTMLElement).innerText)));
      return { found: true, kind: 'table', headers, rows: rows.slice(0, 500), total_rows: rows.length };
    }
    if (within) {
      const w = within.toLowerCase();
      const regions = Array.from(document.querySelectorAll('section,form,fieldset,aside,article,nav,dialog,[role=region],[role=dialog]')).filter(vis);
      const match = regions.find((r) => (r.getAttribute('aria-label') ?? '').toLowerCase().includes(w))
        ?? regions.find((r) => Array.from(r.querySelectorAll(':scope > h1,:scope > h2,:scope > h3,:scope > h4,:scope > legend')).some((h) => txt(h.textContent).toLowerCase().includes(w)));
      if (match) return { found: true, kind: 'region', text: txt((match as HTMLElement).innerText).slice(0, max) };
      // Documentation pages: a heading followed by content until the next heading of the same or higher level.
      const heads = Array.from(document.querySelectorAll('h1,h2,h3,h4')).filter(vis);
      const h = heads.find((x) => txt(x.textContent).toLowerCase().includes(w));
      if (!h) return { found: false };
      const level = Number(h.tagName[1]);
      const parts: string[] = [txt(h.textContent)];
      for (let n = h.nextElementSibling; n; n = n.nextElementSibling) {
        if (/^H[1-6]$/.test(n.tagName) && Number(n.tagName[1]) <= level) break;
        if (vis(n)) parts.push((n as HTMLElement).innerText.trim());
      }
      return { found: true, kind: 'section', text: parts.join('\n').slice(0, max) };
    }
    if (contains) {
      const body = (document.body as HTMLElement).innerText;
      const i = body.toLowerCase().indexOf(contains.toLowerCase());
      if (i < 0) return { found: false };
      return { found: true, kind: 'context', text: body.slice(Math.max(0, i - 300), i + 1200) };
    }
    return { found: false };
  }, { within: body.within, table: body.table, contains: body.contains, max: Math.min(body.max_text ?? 8000, 60000) });
  rt.metrics.observe('extract', ms(t0));
  if (!res.found) throw new ApiError(404, 'not_found', 'nothing matched the extraction request');
  return { ...res, url: s.page.url(), duration_ms: ms(t0) };
}

// ---------------- Waiting & verification ----------------

async function waitForSettle(page: Page, before: { url: string; version: number }, timeout: number): Promise<'navigated' | 'dom-changed' | 'no-change'> {
  // Event-driven: resolve on main-frame navigation or the first DOM mutation; no fixed sleeps.
  const nav = page.waitForURL((u) => u.toString() !== before.url, { timeout, waitUntil: 'commit' }).then(() => 'navigated' as const);
  const dom = page.waitForFunction((v) => ((window as any).__apexObs?.v ?? v) !== v, before.version, { timeout, polling: 'raf' }).then(() => 'dom-changed' as const);
  try {
    return await Promise.any([nav, dom]);
  } catch {
    return 'no-change';
  } finally {
    nav.catch(() => {});
    dom.catch(() => {});
  }
}

async function verifyExpect(s: Session, exp: Expect, timeout: number): Promise<{ ok: boolean; detail: string }> {
  const page = s.page;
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
      const r = await waitResolve(s, exp.element_visible, timeout);
      await r.locator.waitFor({ state: 'visible', timeout });
      await clearMark(page, r.token);
      checks.push('expected element visible');
    }
    if (exp.element_hidden) {
      const r = await resolveTarget(page, exp.element_hidden, s.refs).catch(() => null);
      if (r) await r.locator.waitFor({ state: 'hidden', timeout });
      checks.push('element hidden');
    }
    return { ok: true, detail: checks.join('; ') || 'action completed' };
  } catch (err) {
    return { ok: false, detail: `expectation not met: ${(err as Error).message.split('\n')[0]}` };
  }
}

async function waitResolve(s: Session, t: Target, timeout: number): Promise<Resolved> {
  const page = s.page;
  const deadline = Date.now() + timeout;
  for (;;) {
    try {
      return await resolveTarget(page, t, s.refs, s.locators);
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

function uploadRoots(): string[] {
  return (process.env.BROWSER_UPLOAD_ROOTS ?? '').split(':').filter(Boolean).map((r) => {
    try {
      return realpathSync(r);
    } catch {
      return r;
    }
  });
}

function checkUploads(files: string[] | undefined): string[] {
  if (!files?.length) throw new ApiError(422, 'invalid_request', 'upload needs files');
  const roots = uploadRoots();
  if (roots.length === 0) throw new ApiError(403, 'upload_disabled', 'no upload roots configured (BROWSER_UPLOAD_ROOTS)');
  return files.map((f) => {
    if (!isAbsolute(f) || !existsSync(f)) throw new ApiError(422, 'invalid_request', `file not found: ${f}`);
    const real = realpathSync(f);
    if (!roots.some((r) => real === r || real.startsWith(r + sep))) throw new ApiError(403, 'upload_denied', `${f} is outside the permitted workspace`);
    return real;
  });
}

// ---------------- Actions ----------------

const NEEDS_TARGET = new Set(['click', 'dblclick', 'fill', 'type', 'select', 'check', 'uncheck', 'hover', 'focus', 'upload', 'select_text', 'read_text']);

export async function act(rt: BrowserRuntime, req: ActRequest) {
  if (!req.action) throw new ApiError(422, 'invalid_request', 'action is required');
  const s = await rt.session(req.session);
  if (req.idempotency_key && s.done.has(req.idempotency_key)) return { ...s.done.get(req.idempotency_key)!, deduplicated: true };
  return rt.enqueue(s, () => track(rt, req.action, () => doAct(rt, s, req)));
}

function descriptorTarget(s: Session, ref: string): Target {
  const d = s.refs.get(ref);
  return d ? { role: d.role, name: d.name, exact: true, nth: d.nth } : {};
}

/**
 * Re-target a click to the control that belongs to the given editor's section. A review page renders several
 * exercises at once with identical button labels ("Run", "Try again"), so the label alone picks the wrong one.
 * The matching element is tagged and clicked through a css target, so Playwright still performs a real click.
 */
async function scopeToEditor(page: Page, editorIndex: number, target: Target): Promise<Target> {
  const label = (target.name ?? target.text ?? '').toString();
  if (!label) return target;
  const token = await page.evaluate(({ idx, label, role }) => {
    const norm = (v: string | null | undefined) => (v ?? '').toLowerCase().replace(/\s+/g, ' ').trim();
    const want = norm(label);
    // Ace and the other rich editors keep a textarea inside themselves: counting both would shift every index.
    const primary = (el: Element) => {
      const owner = el.closest('.ace_editor,.monaco-editor,.CodeMirror,.cm-editor');
      return !owner || owner === el;
    };
    const shown = (e: Element) => (e as HTMLElement).getBoundingClientRect().height > 0;
    // Same order as the section read (and observations): live editors first, then fill-in-the-blank code blocks —
    // otherwise an exercise index that counts blank blocks points past the list and the scope is silently lost.
    const blankBlocks = Array.from(document.querySelectorAll('.ace_static_highlight, pre, code')).filter((b) =>
      shown(b) && !b.closest('.monaco-editor,.CodeMirror,.cm-editor,.ace_editor') && !b.parentElement?.closest('.ace_static_highlight, pre, code') &&
      b.querySelector('input[type="text"], input:not([type])') !== null);
    const editors = [...Array.from(document.querySelectorAll('.ace_editor,.monaco-editor,.CodeMirror,.cm-editor,textarea'))
      .filter((e) => primary(e) && shown(e)), ...blankBlocks];
    const editor = editors[idx];
    if (!editor) return '';
    const nameOf = (el: Element) => norm(el.textContent || el.getAttribute('aria-label') || (el as HTMLInputElement).value);
    // A collapsed hint panel can hold a hidden twin of the same control: only a control the user can see counts.
    const usable = (el: Element) => {
      const e = el as HTMLElement;
      const r = e.getBoundingClientRect();
      if (r.width <= 0 || r.height <= 0) return false;
      // @ts-ignore Chromium's checkVisibility
      if (e.checkVisibility && !e.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true })) return false;
      return !el.closest('[aria-hidden="true"],[hidden]');
    };
    let node: Element | null = editor;
    for (let depth = 0; node && depth < 24; depth++, node = node.parentElement) {
      const hit = Array.from(node.querySelectorAll('button,a,[role=button],[role=link],input[type=button]')).find((el) => {
        if (nameOf(el) !== want || !usable(el)) return false;
        return !role || (el.getAttribute('role') ?? el.tagName.toLowerCase()) === role;
      });
      if (hit) {
        const t = 'apex-' + Math.random().toString(36).slice(2);
        hit.setAttribute('data-apex-scope', t);
        return t;
      }
    }
    return '';
  }, { idx: editorIndex, label, role: target.role ?? '' }).catch(() => '');
  return token ? { css: `[data-apex-scope="${token}"]` } : target;
}

async function doAct(rt: BrowserRuntime, s: Session, req: ActRequest) {
  const page = s.page;
  const timeout = req.timeout_ms ?? config.timeouts.action;
  const timings: Record<string, number> = {};
  const t0 = now();
  if (req.idempotency_key && s.done.has(req.idempotency_key)) return { ...s.done.get(req.idempotency_key)!, deduplicated: true };

  let resolved: Resolved | undefined;
  let visual: { x: number; y: number; text: string } | undefined;
  let target = req.target;
  if (typeof req.scope_editor === 'number' && target) target = await scopeToEditor(page, req.scope_editor, target);
  if (NEEDS_TARGET.has(req.action) || (target && req.action !== 'scroll')) {
    if (!target) throw new ApiError(422, 'invalid_request', `action ${req.action} needs a target`);
    const tr = now();
    try {
      if (target.visual) throw new ApiError(404, 'not_found', 'visual target requested');
      resolved = await waitResolve(s, target, Math.min(req.timeout_ms ?? config.timeouts.resolve, config.timeouts.resolve));
    } catch (err) {
      // Level 4: visual fallback for clicks when the DOM has no matching control (canvas, image-only buttons).
      const label = target.name ?? target.text;
      if (!(err instanceof ApiError) || err.code !== 'not_found' || req.action !== 'click' || !label || req.visual_fallback === false) throw err;
      const found = await findText(page, label).catch(() => ({ matches: [] as { cx: number; cy: number; text: string }[], duration_ms: 0 }));
      const exact = found.matches.filter((m) => m.text.toLowerCase().trim() === label.toLowerCase().trim());
      const pick = exact.length === 1 ? exact[0] : found.matches.length === 1 ? found.matches[0] : undefined;
      if (!pick)
        throw new ApiError(found.matches.length > 1 ? 409 : 404, found.matches.length > 1 ? 'ambiguous' : 'not_found',
          `${(err as ApiError).message}; visual search found ${found.matches.length} match(es)`, { visual: found.matches.slice(0, 5) });
      visual = { x: pick.cx, y: pick.cy, text: pick.text };
    }
    timings.resolve_ms = ms(tr);
    rt.metrics.observe('resolve', timings.resolve_ms);
    rt.current!.strategy = resolved?.strategy ?? `visual-ocr("${visual!.text}")`;
  }

  try {
    // Pre-action target verification: what exactly are we about to act on?
    let targetInfo: Record<string, string> | undefined;
    if (resolved) {
      targetInfo = await resolved.locator.evaluate((el) => ({
        tag: el.tagName.toLowerCase(), type: el.getAttribute('type') ?? '', name: el.getAttribute('name') ?? '', autocomplete: el.getAttribute('autocomplete') ?? '',
        aria: el.getAttribute('aria-label') ?? '', text: ((el as HTMLElement).innerText || (el as HTMLInputElement).value || '').trim().slice(0, 80),
      }), undefined, { timeout: 2000 });
    }
    // Safety gates (defence in depth; the Go agent applies the same policy).
    const label = [req.target?.name, req.target?.label, req.target?.text, req.target?.placeholder, targetInfo?.text, targetInfo?.aria, visual?.text].filter(Boolean).join(' ');
    if (req.action === 'fill' || req.action === 'type') {
      const meta = `${targetInfo?.type} ${targetInfo?.name} ${targetInfo?.autocomplete} ${targetInfo?.aria}`;
      if (isCredential(label) || isCredential(meta) || targetInfo?.type === 'password')
        throw new ApiError(403, 'credentials_refused', 'APEX never types passwords, OTPs or other credentials. Please enter them yourself in the visible browser window.');
    }
    if ((req.action === 'click' || req.action === 'dblclick' || req.action === 'press') && !req.approved && isIrreversible(label))
      throw new ApiError(409, 'approval_required', `"${label.trim()}" looks irreversible; explicit user approval is required`);
    const files = req.action === 'upload' ? checkUploads(req.files) : undefined;

    s.dialogPolicy = req.approved ? 'accept' : 'dismiss';
    s.allowDownload = !!req.allow_download;
    const dialogsBefore = s.dialogs.length;
    const downloadsBefore = s.downloads.length;
    const tabsBefore = s.pages.length;
    const before = { url: page.url(), version: (await probeVersion(page).catch(() => ({ version: -1 }))).version };
    const ta = now();
    let readText: string | undefined;
    let clickStrategy = '';
    // A covered, animating or zero-size overlay target defeats Playwright's hit-tested click (it waits for the point
    // to be stable and unobstructed). The page's own control can still be activated directly; refuse a disabled or
    // invisible one, so this fallback never presses something a learner could not press.
    const alternateClick = async (loc: Locator) => {
      const domClick = async () =>
        loc.evaluate((el: Element) => {
          const e = el as HTMLElement & { disabled?: boolean };
          const r = e.getBoundingClientRect();
          // @ts-ignore Chromium's checkVisibility
          const seen = e.checkVisibility ? e.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true }) : r.width > 0 && r.height > 0;
          if (!seen || r.width <= 0 || r.height <= 0) throw new Error('target is not visible');
          if (e.disabled === true || e.getAttribute('aria-disabled') === 'true') throw new Error('target is disabled');
          e.click();
        });
      const labelClick = async () =>
        loc.evaluate((el: Element) => {
          const input = el as HTMLInputElement;
          if (!['radio', 'checkbox'].includes(String(input.type))) throw new Error('not a choice input');
          if (input.disabled) throw new Error('choice input is disabled');
          const label = input.labels?.[0] ?? document.querySelector(`label[for="${CSS.escape(input.id)}"]`);
          if (!label) throw new Error('no label for this choice');
          (label as HTMLElement).click();
        });
      const attempts: string[] = [];
      for (const [name, run] of [
        ['dom-click', domClick],
        ['label-click', labelClick],
      ] as [string, () => Promise<void>][]) {
        try {
          await run();
          clickStrategy = name;
          return true;
        } catch (err) {
          attempts.push(`${name}: ${(err as Error).message.split('\n')[0].slice(0, 120)}`);
        }
      }
      clickStrategy = 'none';
      return false;
    };
    const doIt = async () => {
      const loc = resolved?.locator;
      switch (req.action) {
        case 'click':
          if (visual) await page.mouse.click(visual.x, visual.y);
          else
            await loc!.click({ timeout }).catch(async (err) => {
              if (!(await alternateClick(loc!))) throw err;
            });
          break;
        case 'dblclick': await loc!.dblclick({ timeout }); break;
        case 'fill': await loc!.fill(req.value ?? '', { timeout }); break;
        case 'type': await loc!.pressSequentially(req.value ?? '', { timeout }); break;
        case 'press': if (loc) await loc.press(req.value ?? 'Enter', { timeout }); else await page.keyboard.press(req.value ?? 'Enter'); break;
        case 'select': await loc!.selectOption({ label: req.value ?? '' }, { timeout }).catch(() => loc!.selectOption(req.value ?? '', { timeout })); break;
        case 'check': await loc!.check({ timeout }); break;
        case 'uncheck': await loc!.uncheck({ timeout }); break;
        case 'hover': await loc!.hover({ timeout }); break;
        case 'focus': await loc!.focus({ timeout }); break;
        case 'upload': await loc!.setInputFiles(files!, { timeout }); break;
        case 'select_text': await loc!.selectText({ timeout }); readText = await page.evaluate(() => window.getSelection()?.toString() ?? ''); break;
        case 'read_text': readText = await loc!.innerText({ timeout }); break;
        case 'scroll': if (loc) await loc.scrollIntoViewIfNeeded({ timeout }); else await page.mouse.wheel(0, Number(req.value ?? 600)); break;
        default: throw new ApiError(422, 'invalid_request', `unknown action ${req.action}`);
      }
    };
    try {
      await doIt();
    } catch (err) {
      const e = classify(err);
      if (e.code !== 'stale_element' || !req.target || visual) {
        rt.metrics.observe(`action.${req.action}`, ms(ta), false);
        rt.lastError = e.message;
        throw e;
      }
      // Stale element: the DOM re-rendered between resolution and action. Re-resolve once with a fresh locator.
      await clearMark(page, resolved?.token);
      const t2: Target = req.target.ref ? { ...descriptorTarget(s, req.target.ref) } : req.target;
      resolved = await resolveTarget(page, t2, s.refs, s.locators);
      rt.current!.strategy = resolved.strategy + ' (re-resolved after stale element)';
      await doIt();
    }
    timings.action_ms = ms(ta);
    rt.metrics.observe(`action.${req.action}`, timings.action_ms);
    if (clickStrategy && clickStrategy !== 'none') rt.current!.strategy = `${rt.current!.strategy ?? ''} → ${clickStrategy}`.trim();

    // Wait for the outcome (event-driven).
    const tw = now();
    rt.current!.wait = req.expect ? 'expectation' : 'navigation-or-dom-change';
    let settle = 'expectation';
    let verification = { ok: true, detail: 'action completed' };
    if (req.expect && Object.keys(req.expect).length > 0) {
      verification = await verifyExpect(s, req.expect, req.timeout_ms ?? config.timeouts.expect);
    } else if (['click', 'dblclick', 'press', 'select', 'check', 'uncheck'].includes(req.action)) {
      settle = await waitForSettle(page, before, config.timeouts.settle);
      if (settle === 'navigated') await page.waitForLoadState('domcontentloaded', { timeout: config.timeouts.navigate }).catch(() => {});
      verification.detail = settle === 'no-change' ? `${req.action} performed; no navigation or DOM change observed` : `${req.action} performed; ${settle}`;
    }
    timings.wait_ms = ms(tw);
    rt.metrics.observe('wait', timings.wait_ms);

    const tv = now();
    if (resolved && (req.action === 'fill' || req.action === 'type')) {
      const v = await resolved.locator.inputValue().catch(() => null);
      const okVal = v === null || (req.action === 'fill' ? v === (req.value ?? '') : v.endsWith(req.value ?? ''));
      if (!okVal) verification = { ok: false, detail: `field value mismatch after ${req.action}` };
      else if (!req.expect) verification.detail = 'value entered and verified';
    }
    if (resolved && (req.action === 'check' || req.action === 'uncheck')) {
      const c = await resolved.locator.isChecked().catch(() => null);
      if (c !== null && c !== (req.action === 'check')) verification = { ok: false, detail: 'checkbox state did not change' };
    }
    if (resolved && req.action === 'upload') {
      const n = await resolved.locator.evaluate((el) => (el as HTMLInputElement).files?.length ?? 0).catch(() => 0);
      verification = n === files!.length ? { ok: true, detail: `${n} file(s) attached` } : { ok: false, detail: `expected ${files!.length} file(s), input has ${n}` };
    }
    timings.verify_ms = ms(tv);
    rt.metrics.observe('verify', timings.verify_ms);

    // New tab opened by this action → follow it (default) so the workflow continues where the user would look.
    let newTab: number | undefined;
    if (s.pages.length > tabsBefore) {
      newTab = s.pages.length - 1;
      if (req.follow_new_tab !== false) {
        rt.switchTab(s, newTab);
        await s.page.waitForLoadState('domcontentloaded', { timeout: config.timeouts.navigate }).catch(() => {});
      }
    }
    const result = {
      ok: true, action: req.action, locator: resolved?.strategy ?? (visual ? `visual-ocr("${visual.text}") at ${visual.x},${visual.y}` : null),
      level: resolved?.level ?? (visual ? 4 : null),
      target: targetInfo ? { tag: targetInfo.tag, text: targetInfo.text || targetInfo.aria } : visual ? { tag: 'visual', text: visual.text } : undefined,
      verified: verification.ok, verification_detail: verification.detail, settle,
      // Which interaction actually landed: a plain click, a direct DOM activation, or the choice label.
      strategy: [resolved?.strategy, clickStrategy && clickStrategy !== 'none' ? clickStrategy : ''].filter(Boolean).join(' → ') || null,
      url_before: before.url, url_after: s.page.url(), navigated: before.url !== s.page.url(), new_tab: newTab, tab: s.active,
      dialogs: s.dialogs.slice(dialogsBefore), downloads: s.downloads.slice(downloadsBefore), text: readText,
      errors_after: await visibleErrors(s.page), timings, duration_ms: ms(t0),
    };
    rt.metrics.observe('act.total', result.duration_ms, verification.ok);
    rt.record({
      at: new Date().toISOString(), action: req.action,
      target: String(result.target?.text ?? target?.name ?? target?.text ?? visual?.text ?? ''),
      strategy: result.strategy, ok: verification.ok && (settle !== 'no-change' || !['click', 'dblclick', 'press'].includes(req.action)),
      detail: verification.detail, url_before: result.url_before, url_after: result.url_after, navigated: result.navigated, duration_ms: result.duration_ms,
    });
    if (req.idempotency_key) s.done.set(req.idempotency_key, result);
    if (s.done.size > 5000) s.done.delete(s.done.keys().next().value!);
    return result;
  } finally {
    await clearMark(page, resolved?.token);
    s.allowDownload = false;
    s.dialogPolicy = 'dismiss';
  }
}

// ---------------- Visual ----------------

export async function visualOp(rt: BrowserRuntime, body: { session?: string; op: 'ocr' | 'find_text'; text?: string }) {
  const s = await rt.session(body.session);
  const t0 = now();
  if (body.op === 'ocr') {
    const r = await ocr(s.page);
    rt.metrics.observe('visual.ocr', ms(t0));
    return { boxes: r.boxes.slice(0, 300), duration_ms: r.duration_ms };
  }
  if (body.op === 'find_text') {
    if (!body.text) throw new ApiError(422, 'invalid_request', 'text is required');
    const r = await findText(s.page, body.text);
    rt.metrics.observe('visual.find_text', ms(t0));
    return { matches: r.matches, duration_ms: r.duration_ms };
  }
  throw new ApiError(422, 'invalid_request', 'op must be ocr|find_text');
}

// ---------------- Editors ----------------

export async function editor(rt: BrowserRuntime, body: { session?: string; op: string; code?: string; editor?: { type?: string; index?: number }; replace?: boolean;
  submit_target?: Target; result_expect?: Expect; approved?: boolean; idempotency_key?: string }) {
  const s = await rt.session(body.session);
  const page = s.page;
  if (body.op === 'detect') {
    const st = await snapshot(page, { maxText: 0, maxControls: 0 });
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
      const set = await setEditor(page, body.code!, body.editor, { replace: body.replace === true });
      rt.metrics.observe('editor.set', set.duration_ms, set.verified);
      if (body.op === 'set') return { ...set };
      if (!set.verified) return { ...set, submitted: false, outcome: 'not_submitted', detail: 'entered code could not be verified; not submitting' };
      if (!body.submit_target) throw new ApiError(422, 'invalid_request', 'submit_target is required for op=submit');
      const before = { url: page.url(), version: (await probeVersion(page)).version };
      const sub = await resolveTarget(page, body.submit_target, s.refs, s.locators);
      try {
        if (!body.approved && isIrreversible(`${body.submit_target.name ?? ''} ${body.submit_target.text ?? ''}`))
          throw new ApiError(409, 'approval_required', 'submit control looks irreversible; approval required');
        await sub.locator.click({ timeout: config.timeouts.action });
      } finally {
        await clearMark(page, sub.token);
      }
      let verification = { ok: true, detail: '' };
      if (body.result_expect) verification = await verifyExpect(s, body.result_expect, config.timeouts.expect);
      else verification.detail = await waitForSettle(page, before, config.timeouts.expect);
      const st = await snapshot(page, { maxText: 4000, maxControls: 50 });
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
