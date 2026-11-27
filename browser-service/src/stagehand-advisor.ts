// Opt-in Stagehand observer. It receives a minimal inert mirror of safe visible controls; APEX remains the
// only client of the real browser. Model selectors are resolved on the mirror only, never on the real page.
import { createHash, randomUUID } from 'node:crypto';
import { spawn, execFileSync } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { collectPage } from './observe.ts';
import type { Page } from 'playwright';
const snapshot = (page: Page, opts: {maxText:number;maxControls:number}): Promise<PageState> => page.evaluate(collectPage,opts);
import type { Control, PageState } from './observe.ts';
import { clearMark, resolveTarget } from './resolve.ts';
import { pageState, policyViolation, resolveElement } from './semantic.ts';
import type { ResolvedElement } from './semantic.ts';
import { inspect } from './navigator.ts';
import { ApiError, checkUrl } from './util.ts';
import type { BrowserRuntime } from './runtime.ts';

export type MirrorInput = { objective: string; html: string; refs: string[]; timeout_ms: number; profile?: string };
export type Selection = { refs: string[]; model: string; calls: number; sdk: string; duration_ms: number; usage?: unknown };
export type Selector = (input: MirrorInput, signal: AbortSignal) => Promise<Selection>;
type Proposal = { session: string; url: string; hash: string; control: Control; element: ResolvedElement; expires: number };
const sensitive = /password|secret|token|otp|api.?key|كلمة المرور|رمز التحقق/i;
const esc = (s: string) => s.replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]!));
const redact = (s: string) => s.replace(/\b(?:sk-|ghp_|github_pat_)[\w-]+/g,'[redacted]').slice(0,300);
export function safeControls(state: PageState): Control[] {
  return state.controls.filter(c => (c.role !== 'link' || /^https?:\/\//i.test(c.href ?? '')) && !c.disabled && ['button','link','tab','checkbox','radio'].includes(c.role) && c.name && !sensitive.test(c.name) && !policyViolation({tag:c.tag,role:c.role,name:c.name,text:c.text ?? c.name,href:c.href ?? '',region:c.region ?? 'document',context:[],in_menu:false},'autonomous')).slice(0,80);
}
export function mirrorHTML(controls: Control[]): string {
  // No live page HTML, URL query, input values, cookies, arbitrary attributes, scripts or remote resources.
  return '<!doctype html><html><meta charset="utf-8"><title>APEX observed controls</title><main>' + controls.map(c => `<section aria-label="${esc(redact([c.region,c.row].filter(Boolean).join(' / ')))}"><button role="${esc(c.role)}">⟦${esc(c.ref)}⟧ ${esc(redact(c.name))}</button></section>`).join('') + '</main></html>';
}
export function fingerprint(state: PageState): string {
  return createHash('sha256').update(JSON.stringify([state.url,state.headings,state.controls.map(c => [c.ref,c.role,c.name,c.href,c.disabled,c.checked,c.expanded,c.region,c.row])])).digest('hex');
}

export function runStagehand(input: MirrorInput, signal: AbortSignal): Promise<Selection> {
  if (signal.aborted) return Promise.reject(new ApiError(504,'advisor_timeout','Stagehand cancelled; no action was taken'));
  const profile = mkdtempSync(join(tmpdir(),'apex-stagehand-mirror-'));
  return new Promise((resolve,reject) => {
    const child = spawn(process.execPath, [fileURLToPath(new URL('./stagehand-worker.ts',import.meta.url))], { detached: true, stdio:['pipe','pipe','pipe'], env: { PATH:process.env.PATH, HOME:process.env.HOME, TMPDIR:process.env.TMPDIR, OLLAMA_BASE_URL:process.env.OLLAMA_BASE_URL, APEX_STAGEHAND_MODEL:process.env.APEX_STAGEHAND_MODEL, PLAYWRIGHT_BROWSERS_PATH:process.env.PLAYWRIGHT_BROWSERS_PATH } });
    let output = '', settled = false;
    const kill = () => {
      if (child.pid) { try { process.kill(-child.pid,'SIGKILL'); } catch {} }
      // Stagehand launches Chrome in its own process group. Clean ONLY the fresh profile this request created.
      const ownBrowsers = () => {
        try { return execFileSync('/bin/ps',['-axo','pid=,args='],{encoding:'utf8',timeout:2000,maxBuffer:4*1024*1024}).split('\n').filter(line=>line.includes('--user-data-dir='+profile+' ') || line.trimEnd().endsWith('--user-data-dir='+profile)).map(line=>Number(line.trim().split(/\s+/)[0])).filter(pid=>Number.isInteger(pid)&&pid>1); } catch { return null; }
      };
      for (const pid of ownBrowsers() ?? []) { try { process.kill(-pid,'SIGKILL'); } catch { try { process.kill(pid,'SIGKILL'); } catch {} } }
      // If process inspection is unavailable, keep the directory rather than deleting potentially in-use files.
      const remaining = ownBrowsers();
      if (remaining && remaining.length===0) rmSync(profile,{recursive:true,force:true});
    };
    const finish = (error?: Error, value?: Selection) => { if (settled) return; settled = true; clearTimeout(timer); signal.removeEventListener('abort',abort); kill(); error ? reject(error) : resolve(value!); };
    const abort = () => finish(new ApiError(504,'advisor_timeout','Stagehand cancelled or deadline exceeded; no action was taken'));
    const timer = setTimeout(abort,input.timeout_ms);
    signal.addEventListener('abort',abort,{once:true});
    child.on('error',() => finish(new ApiError(503,'advisor_unavailable','could not start Stagehand worker')));
    child.stdin.on('error',() => {});
    child.stdout.on('data',chunk => { output += chunk; if (output.length > 100000) finish(new ApiError(502,'invalid_advice','worker output exceeded limit')); });
    child.stderr.on('data',() => {}); // SDK errors may contain page/provider data: do not log them.
    child.on('close',() => {
      try {
        const line = output.split('\n').find(x => x.startsWith('APEX_RESULT '));
        const result = JSON.parse(line?.slice(12) ?? '{}');
        if (!Array.isArray(result.refs) || result.refs.some((r: unknown) => typeof r !== 'string' || !input.refs.includes(r))) throw new Error();
        finish(undefined,result);
      } catch { finish(new ApiError(502,'advisor_unavailable','Stagehand inference failed; no action was taken')); }
    });
    if (signal.aborted) return abort();
    child.stdin.end(JSON.stringify({...input,profile}));
  });
}

export class StagehandAdvisor {
  private proposals = new Map<string,Proposal>();
  private choose: Selector;
  constructor(choose: Selector = runStagehand) { this.choose = choose; }
  async call(rt: BrowserRuntime, b: {op?:string; objective?:string; session?:string; token?:string; expected_url?:string; expected_text?:string; timeout_ms?:number}, signal?: AbortSignal) {
    if (b.op === 'status') return { enabled:process.env.APEX_STAGEHAND_ENABLED === '1',sdk:'4.5.0',mode:'isolated-mirror',model:process.env.APEX_STAGEHAND_MODEL || 'qwen2.5-coder:3b',live_verified:false };
    if (process.env.APEX_STAGEHAND_ENABLED !== '1') throw new ApiError(409,'advisor_disabled','enable APEX_STAGEHAND_ENABLED=1 explicitly');
    if (!['suggest','execute'].includes(b.op ?? '')) throw new ApiError(422,'invalid_request','op must be status|suggest|execute');
    if (b.timeout_ms !== undefined && (!Number.isFinite(b.timeout_ms) || b.timeout_ms < 100 || b.timeout_ms > 90000)) throw new ApiError(422,'invalid_request','timeout_ms must be 100..90000');
    if (b.op === 'suggest' && (typeof b.objective !== 'string' || !b.objective.trim() || b.objective.length > 1000 || sensitive.test(b.objective))) throw new ApiError(422,'invalid_request','a non-sensitive objective of 1..1000 characters is required');
    const cancelled = () => { if (signal?.aborted) throw new ApiError(499,'cancelled','request cancelled; no new action will be sent'); };
    cancelled();
    const s = await rt.session(b.session);
    return rt.enqueue(s,async () => {
      cancelled();
      const started = performance.now();
      const before = await pageState(s.page);
      const kind = (await inspect(s.page)).page_kind;
      if (before.login || /assessment|login/.test(kind) || /\/(review|test|exam|quiz|assessment)(\/|$)/i.test(new URL(s.page.url()).pathname)) throw new ApiError(403,'restricted_page','sign-in and assessment pages are excluded');
      const state = await snapshot(s.page,{maxText:0,maxControls:250});
      if (b.op === 'suggest') {
        const allowed = safeControls(state);
        if (!allowed.length) return {outcome:'blocked',reason:'no permitted visible controls',proposals:[]};
        const controller = new AbortController();
        const abort = () => controller.abort();
        signal?.addEventListener('abort',abort,{once:true});
        if (signal?.aborted) controller.abort();
        const monitor = setInterval(() => { if (rt.stopped) controller.abort(); },100);
        let selected: Selection;
        try { selected = await this.choose({objective:b.objective!,html:mirrorHTML(allowed),refs:allowed.map(c => c.ref),timeout_ms:b.timeout_ms ?? 60000},controller.signal); }
        finally { clearInterval(monitor); signal?.removeEventListener('abort',abort); }
        cancelled();
        if (rt.stopped) throw new ApiError(423,'stopped','stopped during observation; no action was taken');
        if (fingerprint(await snapshot(s.page,{maxText:0,maxControls:250})) !== fingerprint(state)) throw new ApiError(409,'stale_advice','page changed during inference; re-observe, do not act');
        const refs = [...new Set(selected.refs)];
        // Multiple suggestions are ambiguity, never permission to choose the first.
        if (refs.length !== 1) return {outcome:refs.length ? 'ambiguous':'not_found',proposals:[],metrics:selected};
        const control = allowed.find(c => c.ref === refs[0]);
        if (!control) throw new ApiError(502,'invalid_advice','model selected an unobserved control');
        const refsMap = new Map(state.controls.map(c => [c.ref,c]));
        const resolved = await resolveTarget(s.page,{ref:control.ref},refsMap);
        let element: ResolvedElement;
        try { element = await resolveElement(resolved.locator); } finally { await clearMark(s.page,resolved.token); }
        if (element.href) checkUrl(element.href);
        const violation = policyViolation(element,'autonomous');
        if (violation) throw new ApiError(403,'blocked_action',violation.reason);
        for (const [key,p] of this.proposals) if (p.expires < Date.now()) this.proposals.delete(key);
        if (this.proposals.size >= 100) this.proposals.delete(this.proposals.keys().next().value!);
        const token = randomUUID();
        this.proposals.set(token,{session:s.id,url:state.url,hash:fingerprint(state),control,element,expires:Date.now()+60000});
        rt.record({at:new Date().toISOString(),action:'advisor.suggest',target:element.name,strategy:'stagehand-mirror',ok:true,detail:'proposal only; not executed',url_before:state.url,url_after:state.url,navigated:false,duration_ms:performance.now()-started});
        return {outcome:'proposed',token,element,metrics:selected,expires_in_ms:60000};
      }
      const p = this.proposals.get(b.token ?? '');
      if (!p || p.expires < Date.now() || p.session !== s.id) throw new ApiError(409,'expired_proposal','proposal missing, consumed, expired or belongs to another session');
      if (!b.expected_url && !b.expected_text) throw new ApiError(422,'postcondition_required','expected_url or newly visible expected_text is required');
      if (b.expected_url && (!/^https?:\/\//.test(b.expected_url) || b.expected_url === state.url)) throw new ApiError(422,'invalid_postcondition','expected_url must be an absolute different destination');
      if (b.expected_text && (b.expected_text.length > 300 || (await s.page.locator('body').innerText()).includes(b.expected_text))) throw new ApiError(422,'invalid_postcondition','expected_text must be new, not already visible');
      if (state.url !== p.url || fingerprint(state) !== p.hash) { this.proposals.delete(b.token!); throw new ApiError(409,'stale_advice','page changed; generate a fresh proposal'); }
      const resolved = await resolveTarget(s.page,{ref:p.control.ref},new Map(state.controls.map(c=>[c.ref,c])));
      try {
        const element = await resolveElement(resolved.locator);
        if (JSON.stringify(element) !== JSON.stringify(p.element)) throw new ApiError(409,'stale_advice','resolved element identity changed');
        if (element.href) checkUrl(element.href);
        const violation = policyViolation(element,'autonomous');
        if (violation) throw new ApiError(403,'blocked_action',violation.reason);
        await resolved.locator.click({trial:true,timeout:3000});
        cancelled();
        // Consumed BEFORE sending a click: an uncertain response must never cause an automatic duplicate click.
        this.proposals.delete(b.token!);
        let outcome = 'unknown';
        try {
          await resolved.locator.click({timeout:3000});
          await s.page.waitForFunction(({url,text}) => (!url || location.href === url) && (!text || (document.body?.innerText ?? '').includes(text)),{url:b.expected_url,text:b.expected_text},{timeout:Math.min(b.timeout_ms ?? 5000,15000)});
          const ready = await pageState(s.page);
          const finalInspection = await inspect(s.page);
          if (!ready.login && !finalInspection.loading && !/login|error|assessment/.test(finalInspection.page_kind)) outcome = 'verified';
        } catch { if (s.page.url() !== p.url && (!b.expected_url || s.page.url() !== b.expected_url)) outcome = 'unexpected_transition'; }
        const after = await pageState(s.page);
        const evidence = {element,before,after,expected_url:b.expected_url,expected_text:b.expected_text};
        rt.record({at:new Date().toISOString(),action:'advisor.execute',target:element.name,strategy:'stagehand-grounded-playwright',ok:outcome==='verified',detail:outcome,url_before:p.url,url_after:after.url,navigated:p.url!==after.url,duration_ms:performance.now()-started});
        return {outcome,verified:outcome==='verified',evidence};
      } finally { await clearMark(s.page,resolved.token); }
    });
  }
}
