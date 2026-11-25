// Lightweight, visible-only page observation with mutation-versioned caching.
import type { Page } from 'playwright';

/** Installed in every page via context.addInitScript: counts DOM mutations so callers can detect change cheaply. */
export const MUTATION_COUNTER = `(() => {
  if (window.__apexObs) return;
  const s = { v: 0, nav: Date.now() };
  Object.defineProperty(window, '__apexObs', { value: s, enumerable: false });
  const start = () => {
    try { new MutationObserver(() => { s.v++; }).observe(document, { subtree: true, childList: true, attributes: true, characterData: true }); } catch (e) {}
  };
  start();
})();`;

export type Control = {
  role: string; name: string; tag: string; type?: string; label?: string; placeholder?: string; testId?: string;
  disabled?: boolean; checked?: boolean; required?: boolean; invalid?: boolean; value?: string; href?: string; options?: string[];
};

export type Editor = { type: 'monaco' | 'codemirror6' | 'codemirror5' | 'textarea' | 'contenteditable'; index: number; name: string };

export type PageState = {
  url: string; title: string; readyState: string; version: number; nav: number;
  text: string; headings: string[]; controls: Control[]; forms: number;
  errors: string[]; loading: string[]; success: string[]; editors: Editor[];
  truncated: boolean;
};

/**
 * Runs inside the page. Collects ONLY what a user can see: hidden elements, password values and
 * non-rendered content are excluded. No application JS state is read.
 */
export function collectPage(maxText: number): PageState {
  const vis = (el: Element): boolean => {
    const e = el as HTMLElement;
    // @ts-ignore checkVisibility is available in Chromium
    if (e.checkVisibility && !e.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true })) return false;
    const r = e.getBoundingClientRect();
    return r.width > 0 && r.height > 0;
  };
  const txt = (s: string | null | undefined) => (s ?? '').replace(/\s+/g, ' ').trim();
  const byId = (id: string) => document.getElementById(id);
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
    if (tag === 'button') return 'button';
    if (tag === 'a' && el.hasAttribute('href')) return 'link';
    if (tag === 'select') return 'combobox';
    if (tag === 'textarea') return 'textbox';
    if (/^h[1-6]$/.test(tag)) return 'heading';
    if (tag === 'input') {
      if (['button', 'submit', 'reset', 'image'].includes(type)) return 'button';
      if (type === 'checkbox') return 'checkbox';
      if (type === 'radio') return 'radio';
      if (type === 'search') return 'searchbox';
      if (type === 'range') return 'slider';
      return 'textbox';
    }
    return '';
  };
  const accName = (el: Element): string => {
    const al = el.getAttribute('aria-label');
    if (al) return txt(al);
    const lb = el.getAttribute('aria-labelledby');
    if (lb) return txt(lb.split(/\s+/).map((i) => (byId(i) as HTMLElement | null)?.innerText ?? '').join(' '));
    const lab = labelFor(el);
    if (lab) return lab;
    const tag = el.tagName.toLowerCase();
    if (tag === 'input') {
      const t = (el.getAttribute('type') ?? '').toLowerCase();
      if (['button', 'submit', 'reset'].includes(t)) return txt((el as HTMLInputElement).value);
      return txt(el.getAttribute('placeholder') ?? el.getAttribute('title') ?? '');
    }
    if (tag === 'img') return txt(el.getAttribute('alt'));
    return txt((el as HTMLElement).innerText ?? el.textContent).slice(0, 120) || txt(el.getAttribute('title'));
  };

  const controls: Control[] = [];
  const sel = 'a[href],button,input,select,textarea,[role=button],[role=link],[role=tab],[role=menuitem],[role=checkbox],[role=radio],[role=switch],[role=combobox],[role=textbox],[role=option],summary';
  for (const el of Array.from(document.querySelectorAll(sel))) {
    if (controls.length >= 200) break;
    if ((el as HTMLInputElement).type === 'hidden' || !vis(el)) continue;
    const role = el.getAttribute('role') ?? implicitRole(el);
    const c: Control = { role, name: accName(el), tag: el.tagName.toLowerCase() };
    const type = el.getAttribute('type');
    if (type) c.type = type;
    const lab = labelFor(el);
    if (lab) c.label = lab;
    const ph = el.getAttribute('placeholder');
    if (ph) c.placeholder = ph;
    const tid = el.getAttribute('data-testid');
    if (tid) c.testId = tid;
    if ((el as HTMLButtonElement).disabled || el.getAttribute('aria-disabled') === 'true') c.disabled = true;
    if ((el as HTMLInputElement).required || el.getAttribute('aria-required') === 'true') c.required = true;
    if (el.getAttribute('aria-invalid') === 'true') c.invalid = true;
    if (type === 'checkbox' || type === 'radio') c.checked = (el as HTMLInputElement).checked;
    const isSensitive = type === 'password' || /pass|otp|cvv|token|secret/i.test(`${el.getAttribute('name')} ${el.getAttribute('autocomplete')} ${c.name}`);
    if ((c.tag === 'input' || c.tag === 'textarea') && !isSensitive && type !== 'checkbox' && type !== 'radio') {
      const v = (el as HTMLInputElement).value;
      if (v) c.value = v.slice(0, 200);
    }
    if (c.tag === 'a') c.href = (el as HTMLAnchorElement).href;
    if (c.tag === 'select') c.options = Array.from((el as HTMLSelectElement).options).slice(0, 30).map((o) => txt(o.text));
    controls.push(c);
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
  const errors = collectText('[role=alert],[aria-live=assertive],.error,.errors,.invalid-feedback,.field-error,.alert-danger,[class*="error-message"],[data-error]');
  for (const el of Array.from(document.querySelectorAll('[aria-invalid=true]'))) {
    if (vis(el)) errors.push(`invalid field: ${accName(el)}`);
  }
  const loading = collectText('[aria-busy=true],[role=progressbar],.spinner,.loading,[class*="spinner"],[class*="loading"]', 5);
  const success = collectText('[role=status],.success,.alert-success,[class*="success"],[data-success]', 5);

  const editors: Editor[] = [];
  const push = (type: Editor['type'], list: Element[]) =>
    list.filter(vis).forEach((el, index) => editors.push({ type, index, name: accName(el) || el.getAttribute('aria-label') || '' }));
  push('monaco', Array.from(document.querySelectorAll('.monaco-editor')));
  push('codemirror6', Array.from(document.querySelectorAll('.cm-editor')));
  push('codemirror5', Array.from(document.querySelectorAll('.CodeMirror')));
  push('textarea', Array.from(document.querySelectorAll('textarea')).filter((t) => !t.closest('.monaco-editor,.CodeMirror,.cm-editor')));
  push('contenteditable', Array.from(document.querySelectorAll('[contenteditable=""],[contenteditable=true]')).filter((t) => !t.closest('.monaco-editor,.CodeMirror,.cm-editor')));

  const root = (document.querySelector('main,[role=main],article') as HTMLElement | null) ?? document.body;
  let text = root ? root.innerText ?? '' : '';
  text = text.replace(/\n{3,}/g, '\n\n').trim();
  const truncated = text.length > maxText;
  // @ts-ignore injected by MUTATION_COUNTER
  const obs = (window as any).__apexObs ?? { v: -1, nav: 0 };
  return {
    url: location.href, title: document.title, readyState: document.readyState, version: obs.v, nav: obs.nav,
    text: text.slice(0, maxText), headings: collectText('h1,h2,h3', 15), controls, forms: document.forms.length,
    errors: errors.slice(0, 10), loading, success, editors, truncated,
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
  const key = (c: Control) => `${c.role}|${c.name}|${c.tag}`;
  const pk = new Set(prev.controls.map(key));
  const nk = new Set(next.controls.map(key));
  const prevLines = new Set(prev.text.split('\n'));
  return {
    url_changed: prev.url !== next.url,
    title_changed: prev.title !== next.title,
    controls_added: next.controls.filter((c) => !pk.has(key(c))),
    controls_removed: prev.controls.filter((c) => !nk.has(key(c))).map((c) => ({ role: c.role, name: c.name })),
    new_text: next.text.split('\n').filter((l) => l.trim() && !prevLines.has(l)).slice(0, 50),
    errors: next.errors,
    success: next.success,
    loading: next.loading,
  };
}
