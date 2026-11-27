// Progressive, visible-only page observation.
// Level 0: mutation-version probe (≈1 ms) → Level 1: structured DOM/a11y snapshot with element refs →
// Level 2: targeted region/table extraction → Level 3: OCR (visual.ts) → Level 4: LLM (Go side, only when needed).
import type { Page } from 'playwright';

/** Installed in every page via context.addInitScript: counts DOM mutations so callers can detect change cheaply. */
export const MUTATION_COUNTER = `(() => {
  if (window.__apexObs) return;
  const s = { v: 0, nav: Date.now() };
  Object.defineProperty(window, '__apexObs', { value: s, enumerable: false });
  try { new MutationObserver(() => { s.v++; }).observe(document, { subtree: true, childList: true, attributes: true, characterData: true }); } catch (e) {}
})();`;

/** Stable description of an element, enough to re-find it with Playwright locators and to verify identity before acting. */
export type Descriptor = {
  ref: string; role: string; name: string; nth: number; tag: string; type?: string;
  label?: string; placeholder?: string; testId?: string; region?: string; row?: string; text?: string; href?: string;
};

export type Control = Descriptor & {
  disabled?: boolean; checked?: boolean; required?: boolean; invalid?: boolean; value?: string; options?: string[]; expanded?: boolean;
};

export type Editor = { type: 'monaco' | 'codemirror6' | 'codemirror5' | 'ace' | 'textarea' | 'contenteditable' | 'blanks'; index: number; name: string; locked?: boolean };
export type Region = { role: string; name: string; controls: number };
export type Table = { name: string; headers: string[]; rows: string[][]; total_rows: number };
export type Dialog = { name: string; text: string; buttons: string[] };

export type PageState = {
  url: string; title: string; readyState: string; version: number; nav: number;
  page_type: string; state: string; lang: string;
  text: string; headings: string[]; controls: Control[]; regions: Region[]; tables: Table[]; dialogs: Dialog[]; menus: string[][];
  forms: number; errors: string[]; loading: string[]; success: string[]; editors: Editor[]; focused: string | null;
  code_blocks: number; truncated: boolean;
};

/**
 * Runs inside the page. Collects ONLY what a user can see: hidden elements, password values and
 * non-rendered content are excluded. No application JS state, cookies or storage are read.
 */
export type MarkSpec = { role?: string; name: string; nth?: number; exact: boolean; token: string; within?: string; row?: string };
export type MarkResult = { found: number; marked: boolean; candidates: { role: string; name: string; region?: string; row?: string }[] };

export function collectPage(opts: { maxText: number; maxControls: number; mark?: MarkSpec }): PageState {
  const vis = (el: Element): boolean => {
    const e = el as HTMLElement;
    // @ts-ignore checkVisibility is available in Chromium
    if (e.checkVisibility && !e.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true })) return false;
    const r = e.getBoundingClientRect();
    return r.width > 0 && r.height > 0;
  };
  const txt = (s: string | null | undefined) => (s ?? '').replace(/\s+/g, ' ').trim();
  const labelFor = (el: Element): string => {
    const id = el.getAttribute('id');
    if (id) {
      const l = document.querySelector(`label[for="${CSS.escape(id)}"]`);
      if (l) return txt((l as HTMLElement).innerText);
    }
    const wrap = el.closest('label');
    return wrap ? txt((wrap as HTMLElement).innerText) : '';
  };
  const implicitRole = (el: Element): string => {
    const tag = el.tagName.toLowerCase();
    const type = (el.getAttribute('type') ?? 'text').toLowerCase();
    if (tag === 'button' || tag === 'summary') return 'button';
    if (tag === 'a' && el.hasAttribute('href')) return 'link';
    if (tag === 'select') return el.hasAttribute('multiple') ? 'listbox' : 'combobox';
    if (tag === 'textarea') return 'textbox';
    if (/^h[1-6]$/.test(tag)) return 'heading';
    if (tag === 'input') {
      if (['button', 'submit', 'reset', 'image'].includes(type)) return 'button';
      if (type === 'checkbox') return 'checkbox';
      if (type === 'radio') return 'radio';
      if (type === 'search') return 'searchbox';
      if (type === 'range') return 'slider';
      if (type === 'file') return 'button';
      return 'textbox';
    }
    if (tag === 'nav') return 'navigation';
    if (tag === 'main') return 'main';
    if (tag === 'aside') return 'complementary';
    if (tag === 'header') return 'banner';
    if (tag === 'footer') return 'contentinfo';
    if (tag === 'form') return 'form';
    if (tag === 'dialog') return 'dialog';
    if (tag === 'section' && (el.hasAttribute('aria-label') || el.hasAttribute('aria-labelledby'))) return 'region';
    return '';
  };
  const roleOf = (el: Element) => el.getAttribute('role') ?? implicitRole(el);
  const accName = (el: Element): string => {
    const al = el.getAttribute('aria-label');
    if (al) return txt(al);
    const lb = el.getAttribute('aria-labelledby');
    if (lb) return txt(lb.split(/\s+/).map((i) => (document.getElementById(i) as HTMLElement | null)?.innerText ?? '').join(' '));
    const tag = el.tagName.toLowerCase();
    if (['input', 'select', 'textarea'].includes(tag)) {
      const lab = labelFor(el);
      if (lab) return lab;
      const t = (el.getAttribute('type') ?? '').toLowerCase();
      if (['button', 'submit', 'reset'].includes(t)) return txt((el as HTMLInputElement).value);
      return txt(el.getAttribute('title') ?? el.getAttribute('placeholder') ?? '');
    }
    if (tag === 'img') return txt(el.getAttribute('alt'));
    const own = txt((el as HTMLElement).innerText ?? el.textContent);
    if (own) return own.slice(0, 120);
    const img = el.querySelector('img[alt]');
    return txt(img?.getAttribute('alt') ?? el.getAttribute('title') ?? '');
  };
  const regionCache = new Map<Element, string>();
  const rowCache = new Map<Element, string>();
  const regionOf = (el: Element): string => {
    const r = el.parentElement?.closest('dialog,[role=dialog],[aria-modal=true],form[aria-label],section[aria-label],section[aria-labelledby],[role=region],nav,aside,header,footer,main,[role=navigation],[role=tabpanel],fieldset');
    if (!r) return '';
    const hit = regionCache.get(r);
    if (hit !== undefined) return hit;
    const v = regionName(r);
    regionCache.set(r, v);
    return v;
  };
  // Landmark names come only from aria-label/labelledby/legend/heading (never the landmark's full innerText).
  const landmarkName = (r: Element): string => {
    const al = r.getAttribute('aria-label');
    if (al) return txt(al);
    const lb = r.getAttribute('aria-labelledby');
    if (lb) return txt(lb.split(/\s+/).map((i) => document.getElementById(i)?.textContent ?? '').join(' '));
    return '';
  };
  const regionName = (r: Element): string => {
    const name = landmarkName(r);
    const legend = r.tagName === 'FIELDSET' ? txt(r.querySelector('legend')?.textContent) : '';
    const heading = !name || name.length > 60 ? txt(r.querySelector('h1,h2,h3,h4')?.textContent) : '';
    return `${roleOf(r) || r.tagName.toLowerCase()}${legend || (name.length <= 60 ? name : heading) ? ':' + (legend || (name.length <= 60 ? name : heading)) : ''}`;
  };
  const rowOf = (el: Element): string => {
    const tr = el.closest('tr,[role=row],li');
    if (!tr || tr === el) return '';
    const hit = rowCache.get(tr);
    if (hit !== undefined) return hit;
    const v = rowText(tr);
    rowCache.set(tr, v);
    return v;
  };
  const rowText = (tr: Element): string => {
    const cells = Array.from(tr.querySelectorAll('td,th,[role=cell],[role=gridcell]')).slice(0, 3).map((c) => txt((c as HTMLElement).innerText)).filter(Boolean);
    return (cells.length ? cells.join(' | ') : txt((tr as HTMLElement).innerText)).slice(0, 100);
  };

  // ---- controls with refs ----
  const controls: Control[] = [];
  const counts = new Map<string, number>();
  const sel = 'a[href],button,input,select,textarea,summary,[role=button],[role=link],[role=tab],[role=menuitem],[role=checkbox],[role=radio],[role=switch],[role=combobox],[role=textbox],[role=option],[role=searchbox],[contenteditable=true]';
  const mark = opts.mark;
  const markHits: { el: Element; role: string; name: string; region?: string; row?: string }[] = [];
  const norm = (x: string) => x.toLowerCase().replace(/\s+/g, ' ').trim();
  // A radio/checkbox drawn by CSS keeps its real input at 0x0: its visible label is the control a user clicks.
  const drawnChoice = (el: Element): boolean => {
    const inp = el as HTMLInputElement;
    if (inp.type !== 'radio' && inp.type !== 'checkbox') return false;
    const lab = inp.labels?.[0];
    return !!lab && vis(lab);
  };
  for (const el of Array.from(document.querySelectorAll(sel))) {
    if ((el as HTMLInputElement).type === 'hidden' || (!vis(el) && !drawnChoice(el))) continue;
    const role = roleOf(el) || 'generic';
    const name = accName(el);
    if (mark) {
      const want = norm(mark.name);
      const have = norm(name);
      const nameOk = mark.exact ? have === want : have === want || (want.length >= 3 && have.includes(want));
      if (nameOk && (!mark.role || mark.role === role)) {
        const region = regionOf(el);
        const row = rowOf(el);
        if ((!mark.within || norm(region).includes(norm(mark.within))) && (!mark.row || norm(row).includes(norm(mark.row)))) markHits.push({ el, role, name, region, row });
      }
      continue;
    }
    const key = `${role}\u0000${name}`;
    const nth = counts.get(key) ?? 0;
    counts.set(key, nth + 1);
    if (controls.length >= opts.maxControls) continue; // keep counting nth for correctness
    const c: Control = { ref: `e${controls.length + 1}`, role, name, nth, tag: el.tagName.toLowerCase() };
    const type = el.getAttribute('type');
    if (type) c.type = type;
    const lab = labelFor(el);
    if (lab && lab !== name) c.label = lab;
    const ph = el.getAttribute('placeholder');
    if (ph) c.placeholder = ph;
    const tid = el.getAttribute('data-testid');
    if (tid) c.testId = tid;
    const region = regionOf(el);
    if (region) c.region = region;
    const row = rowOf(el);
    if (row && row !== name) c.row = row;
    if ((el as HTMLButtonElement).disabled || el.getAttribute('aria-disabled') === 'true') c.disabled = true;
    if ((el as HTMLInputElement).required || el.getAttribute('aria-required') === 'true') c.required = true;
    if (el.getAttribute('aria-invalid') === 'true') c.invalid = true;
    if (el.hasAttribute('aria-expanded')) c.expanded = el.getAttribute('aria-expanded') === 'true';
    if (type === 'checkbox' || type === 'radio') c.checked = (el as HTMLInputElement).checked;
    const sensitive = type === 'password' || /pass|otp|cvv|token|secret/i.test(`${el.getAttribute('name')} ${el.getAttribute('autocomplete')} ${name}`);
    if ((c.tag === 'input' || c.tag === 'textarea') && !sensitive && type !== 'checkbox' && type !== 'radio' && type !== 'file') {
      const v = (el as HTMLInputElement).value;
      if (v) c.value = v.slice(0, 200);
    }
    if (c.tag === 'a') c.href = (el as HTMLAnchorElement).href;
    if (c.tag === 'select') {
      c.options = Array.from((el as HTMLSelectElement).options).slice(0, 30).map((o) => txt(o.text));
      c.value = txt((el as HTMLSelectElement).selectedOptions[0]?.text);
    }
    controls.push(c);
  }

  if (mark) {
    // Prefer exact name matches over substring matches.
    const exact = markHits.filter((h) => norm(h.name) === norm(mark.name));
    const hits = exact.length > 0 ? exact : markHits;
    const pick = mark.nth !== undefined ? hits[mark.nth] : hits.length === 1 ? hits[0] : undefined;
    if (pick) pick.el.setAttribute('data-apex-t', mark.token);
    const res: MarkResult = { found: hits.length, marked: !!pick, candidates: hits.slice(0, 6).map((h) => ({ role: h.role, name: h.name.slice(0, 60), region: h.region || undefined, row: h.row || undefined })) };
    // @ts-ignore mark mode returns a MarkResult through the same function
    return res;
  }
  const collectText = (selector: string, limit = 10): string[] => {
    const out: string[] = [];
    for (const el of Array.from(document.querySelectorAll(selector))) {
      if (out.length >= limit) break;
      if (!vis(el)) continue;
      const t = txt((el as HTMLElement).innerText);
      if (t && !out.includes(t)) out.push(t.slice(0, 300));
    }
    return out;
  };

  // ---- regions / landmarks ----
  const regions: Region[] = [];
  for (const el of Array.from(document.querySelectorAll('header,nav,main,aside,footer,form,dialog,section[aria-label],section[aria-labelledby],[role=region],[role=navigation],[role=dialog],[role=search],[role=tabpanel]'))) {
    if (regions.length >= 25 || !vis(el)) continue;
    regions.push({ role: roleOf(el) || el.tagName.toLowerCase(), name: (landmarkName(el) || txt(el.querySelector('h1,h2,h3,legend')?.textContent)).slice(0, 60), controls: el.querySelectorAll(sel).length });
  }

  // ---- tables ----
  const tables: Table[] = [];
  for (const t of Array.from(document.querySelectorAll('table,[role=table],[role=grid]'))) {
    if (tables.length >= 5 || !vis(t)) continue;
    const headers = Array.from(t.querySelectorAll('th,[role=columnheader]')).map((h) => txt((h as HTMLElement).innerText)).slice(0, 12);
    const bodyRows = Array.from(t.querySelectorAll('tr,[role=row]')).filter((r) => r.querySelector('td,[role=cell],[role=gridcell]'));
    tables.push({
      name: txt(t.querySelector('caption')?.textContent) || accName(t).slice(0, 60),
      headers,
      rows: bodyRows.slice(0, 25).map((r) => Array.from(r.querySelectorAll('td,[role=cell],[role=gridcell]')).slice(0, 8).map((c) => txt((c as HTMLElement).innerText).slice(0, 60))),
      total_rows: bodyRows.length,
    });
  }

  // ---- dialogs & menus ----
  const dialogs: Dialog[] = [];
  for (const d of Array.from(document.querySelectorAll('dialog[open],[role=dialog],[role=alertdialog],[aria-modal=true]'))) {
    if (!vis(d) || dialogs.length >= 3) continue;
    dialogs.push({
      name: (landmarkName(d) || txt(d.querySelector('h1,h2,h3')?.textContent)).slice(0, 80),
      text: txt((d as HTMLElement).innerText).slice(0, 400),
      buttons: Array.from(d.querySelectorAll('button,[role=button],a[href]')).filter(vis).map(accName).slice(0, 8),
    });
  }
  const menus = Array.from(document.querySelectorAll('[role=menu],[role=listbox]')).filter(vis).slice(0, 3)
    .map((m) => Array.from(m.querySelectorAll('[role=menuitem],[role=option]')).filter(vis).map(accName).slice(0, 20));

  const errors = collectText('[role=alert],[aria-live=assertive],.error,.errors,.invalid-feedback,.field-error,.alert-danger,[class*="error-message"],[data-error]');
  for (const el of Array.from(document.querySelectorAll('[aria-invalid=true]'))) if (vis(el)) errors.push(`invalid field: ${accName(el)}`);
  const loading = collectText('[aria-busy=true],[role=progressbar],.spinner,.loading,[class*="spinner"],[class*="loading"]', 5);
  const success = collectText('[role=status],.success,.alert-success,[class*="success"],[data-success]', 5);

  // Editor surfaces need their own visibility test: highlight-over-input widgets (react-simple-code-editor style)
  // keep the real textarea transparent on top of a rendered <pre>, so opacity must not disqualify it.
  const visEditor = (el: Element): boolean => {
    const e = el as HTMLElement;
    // @ts-ignore checkVisibility is available in Chromium
    if (e.checkVisibility && !e.checkVisibility()) return false;
    const r = e.getBoundingClientRect();
    return r.width > 0 && r.height > 0;
  };
  const editors: Editor[] = [];
  const push = (type: Editor['type'], list: Element[]) =>
    list.filter(visEditor).forEach((el, index) => {
      const e: Editor = { type, index, name: accName(el) || el.getAttribute('aria-label') || '' };
      if (type === 'blanks') {
        // the platform disables the blanks once the exercise is done: still an exercise, but locked
        const inputs = Array.from(el.querySelectorAll('input[type="text"], input:not([type])')) as HTMLInputElement[];
        e.locked = inputs.length > 0 && inputs.every((i) => i.disabled || i.readOnly);
      }
      if (type === 'ace') {
        // Ace keeps a read-only hidden textarea: the platform locks the whole editor this way after an attempt.
        // @ts-ignore Ace attaches its public instance to the container element
        const ed = (el as any).env?.editor;
        if (ed && typeof ed.getReadOnly === 'function') e.locked = !!ed.getReadOnly();
      }
      editors.push(e);
    });
  push('monaco', Array.from(document.querySelectorAll('.monaco-editor')));
  push('codemirror6', Array.from(document.querySelectorAll('.cm-editor')));
  push('codemirror5', Array.from(document.querySelectorAll('.CodeMirror')));
  push('ace', Array.from(document.querySelectorAll('.ace_editor')));
  push('textarea', Array.from(document.querySelectorAll('textarea')).filter((t) => !t.closest('.monaco-editor,.CodeMirror,.cm-editor,.ace_editor')));
  push('contenteditable', Array.from(document.querySelectorAll('[contenteditable=""],[contenteditable=true]')).filter((t) => !t.closest('.monaco-editor,.CodeMirror,.cm-editor,.ace_editor')));
  // Fill-in-the-blank exercises render the program statically (highlighted code, <pre>, <code>) with text inputs in
  // the lines. They are exercises with an editing surface too; listed last so earlier editor indexes do not move.
  push('blanks', Array.from(document.querySelectorAll('.ace_static_highlight, pre, code')).filter((b) =>
    !b.closest('.monaco-editor,.CodeMirror,.cm-editor,.ace_editor') && !b.parentElement?.closest('.ace_static_highlight, pre, code') &&
    b.querySelector('input[type="text"], input:not([type])') !== null));

  const root = (document.querySelector('main,[role=main],article') as HTMLElement | null) ?? document.body;
  let text = root ? root.innerText ?? '' : '';
  text = text.replace(/\n{3,}/g, '\n\n').trim();
  const headings = collectText('h1,h2,h3', 20);
  const codeBlocks = Array.from(document.querySelectorAll('pre,code')).filter(vis).length;

  // ---- page type and state (heuristic understanding of the page's purpose) ----
  const hasPassword = !!Array.from(document.querySelectorAll('input[type=password]')).find(vis);
  const searchBox = controls.some((c) => c.role === 'searchbox' || /search|بحث/i.test(`${c.name} ${c.placeholder ?? ''}`));
  const lower = `${document.title} ${headings.join(' ')}`.toLowerCase();
  let page_type = 'content';
  if (hasPassword) page_type = 'login';
  else if (/\b(404|not found|page not found|500|internal server error|access denied|forbidden)\b/.test(lower)) page_type = 'error';
  else if (editors.length > 0) page_type = 'code_editor';
  else if (tables.length > 0 && tables[0].total_rows >= 5) page_type = 'listing';
  else if (codeBlocks >= 2 && headings.length >= 2) page_type = 'documentation';
  else if (document.forms.length > 0 && controls.filter((c) => c.role === 'textbox' || c.role === 'combobox').length >= 2) page_type = 'form';
  else if (searchBox && controls.filter((c) => c.role === 'link').length > 10) page_type = 'search_or_navigation';
  let state = 'ready';
  if (document.readyState !== 'complete') state = 'loading';
  if (loading.length) state = 'loading';
  if (dialogs.length) state = /\b(confirm|are you sure|delete|هل أنت متأكد|تأكيد)\b/i.test(dialogs.map((d) => d.text).join(' ')) ? 'confirmation' : 'dialog_open';
  if (errors.length) state = 'error';
  else if (success.length && state === 'ready') state = 'success';

  const truncated = text.length > opts.maxText;
  // @ts-ignore injected by MUTATION_COUNTER
  const obs = (window as any).__apexObs ?? { v: -1, nav: 0 };
  const active = document.activeElement && document.activeElement !== document.body ? accName(document.activeElement).slice(0, 60) || document.activeElement.tagName.toLowerCase() : null;
  return {
    url: location.href, title: document.title, readyState: document.readyState, version: obs.v, nav: obs.nav,
    page_type, state, lang: document.documentElement.lang || '',
    text: text.slice(0, opts.maxText), headings, controls, regions, tables, dialogs, menus, forms: document.forms.length,
    errors: errors.slice(0, 10), loading, success, editors, focused: active, code_blocks: codeBlocks, truncated,
  };
}

/** Cheap version probe used to skip re-observation when nothing changed. */
export async function probeVersion(page: Page): Promise<{ url: string; version: number; nav: number }> {
  return page.evaluate(() => {
    // @ts-ignore injected
    const o = (window as any).__apexObs ?? { v: -1, nav: 0 };
    return { url: location.href, version: o.v, nav: o.nav };
  });
}

export type ObservationCache = { state?: PageState; at?: number };

export function diffStates(prev: PageState, next: PageState): Record<string, unknown> {
  const key = (c: Control) => `${c.role}|${c.name}|${c.nth}`;
  const pk = new Set(prev.controls.map(key));
  const nk = new Set(next.controls.map(key));
  const prevLines = new Set(prev.text.split('\n'));
  return {
    url_changed: prev.url !== next.url,
    title_changed: prev.title !== next.title,
    state_changed: prev.state !== next.state ? `${prev.state} → ${next.state}` : null,
    controls_added: next.controls.filter((c) => !pk.has(key(c))).slice(0, 30),
    controls_removed: prev.controls.filter((c) => !nk.has(key(c))).map((c) => ({ role: c.role, name: c.name })).slice(0, 30),
    new_text: next.text.split('\n').filter((l) => l.trim() && !prevLines.has(l)).slice(0, 50),
    dialogs: next.dialogs,
    errors: next.errors,
    success: next.success,
    loading: next.loading,
  };
}

/** Relevance score of a control for a focus/objective (used to keep compact views small but useful). */
export function controlScore(c: Control, focusTerms: string[]): number {
  const roleW: Record<string, number> = { textbox: 3, searchbox: 3.5, combobox: 3, button: 3, checkbox: 2.5, radio: 2.5, tab: 2.5, menuitem: 2.5, option: 2, switch: 2.5, link: 1.2 };
  let s = roleW[c.role] ?? 1;
  const reg = (c.region ?? '').split(':')[0];
  if (['main', 'dialog', 'form', 'region', 'search', 'tabpanel', 'fieldset'].includes(reg)) s += 1;
  if (['complementary', 'contentinfo'].includes(reg)) s -= 0.7;
  if (c.disabled) s -= 1;
  const hay = `${c.name} ${c.label ?? ''} ${c.placeholder ?? ''} ${c.row ?? ''} ${c.region ?? ''} ${c.href ?? ''}`.toLowerCase();
  for (const t of focusTerms) if (t.length > 1 && hay.includes(t)) s += 3;
  return s;
}

/** Compact text rendering of a page for LLM prompts (bounded size, refs for grounding, relevance-ranked controls). */
export function compact(p: PageState, maxControls = 80, maxText = 2500, focus = ''): string {
  const terms = focus.toLowerCase().split(/[^\p{L}\p{N}_.-]+/u).filter((t) => t.length > 2);
  const lines: string[] = [];
  lines.push(`URL: ${p.url}`, `Title: ${p.title}`, `Type: ${p.page_type}; State: ${p.state}`);
  if (p.headings.length) lines.push(`Headings: ${p.headings.slice(0, 12).join(' | ')}`);
  if (p.dialogs.length) lines.push(`Dialogs: ${p.dialogs.map((d) => `${d.name}: ${d.text.slice(0, 160)} [${d.buttons.join(', ')}]`).join(' || ')}`);
  if (p.errors.length) lines.push(`Errors: ${p.errors.join(' | ')}`);
  if (p.success.length) lines.push(`Success: ${p.success.join(' | ')}`);
  // Fold repetitive row/list controls (e.g. "Edit Product 0..39") into a summary, keeping 2 examples per pattern,
  // unless they match the focus terms.
  const groups = new Map<string, number>();
  const folded: string[] = [];
  const kept = p.controls.filter((c) => {
    if (!c.row) return true;
    if (terms.length && controlScore(c, terms) >= 4) return true;
    const pattern = `${c.region ?? ''}|${c.role}|${c.name.replace(/\d+/g, '#')}`;
    const n = (groups.get(pattern) ?? 0) + 1;
    groups.set(pattern, n);
    return n <= 2;
  });
  for (const [pattern, n] of groups) if (n > 2) {
    const [region, role, name] = pattern.split('|');
    folded.push(`  … ${n - 2} more ${role}s like "${name}" (one per table row${region ? ` in ${region}` : ''}; target them with row="<row text>")`);
  }
  const ranked = kept.map((c, i) => ({ c, i, s: controlScore(c, terms) })).sort((a, b) => b.s - a.s || a.i - b.i).slice(0, maxControls).sort((a, b) => a.i - b.i);
  lines.push(`Controls (${ranked.length} of ${p.controls.length}, most relevant):`);
  for (const { c } of ranked) {
    const extra = [c.region && `in ${c.region}`, c.row && `row "${c.row}"`, c.value && `value="${c.value}"`, c.disabled && 'disabled', c.expanded !== undefined && `expanded=${c.expanded}`, c.href && !c.href.startsWith('javascript') && `→ ${c.href.replace(/^https?:\/\/[^/]+/, '')}`].filter(Boolean).join(', ');
    lines.push(`  [${c.ref}] ${c.role} "${c.name}"${extra ? ` (${extra})` : ''}`);
  }
  lines.push(...folded);
  for (const t of p.tables.slice(0, 2)) lines.push(`Table ${t.name}: ${t.headers.join(' | ')}; ${t.total_rows} rows; first: ${t.rows.slice(0, 3).map((r) => r.join(' | ')).join(' / ')}`);
  lines.push(`Visible text: ${p.text.slice(0, maxText)}`);
  return lines.join('\n');
}
