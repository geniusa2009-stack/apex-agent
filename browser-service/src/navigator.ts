// Adaptive navigation engine: reach and operate a target on an unfamiliar page the way a person would.
//
// OBSERVE → CLASSIFY PAGE → DISCOVER TARGET → DETERMINE ACTION → SELECT STRATEGY → EXECUTE → VERIFY → UPDATE → CONTINUE
//
// Nothing is assumed: after every scroll the page is re-inspected and the scroll position of the container that was
// actually scrolled is compared; after three consecutive attempts without progress the cause is diagnosed (wrong
// container, boundary, pointer over a fixed element, wheel not handled, overlay, loading, virtualised list, hidden
// target) and a different strategy is chosen. Coordinates are read fresh immediately before every mouse action.
import type { Frame, Locator, Page } from 'playwright';
import type { BrowserRuntime, Session } from './runtime.ts';
import { findText } from './visual.ts';
import { ApiError, classify, isIrreversible, ms, now } from './util.ts';
import { JsonStore } from './control.ts';
import { setEditor } from './editors.ts';
import { brief, pageState, policyViolation, resolveElement, sameArea } from './semantic.ts';
import type { PageState, Policy, ResolvedElement } from './semantic.ts';

export type TargetSpec = { text?: string; role?: string; name?: string; css?: string; exact?: boolean; pattern?: string; near?: string; enabled?: boolean };
type Box = { x: number; y: number; w: number; h: number };

export type ScrollContainer = {
  id: number; kind: 'document' | 'element'; label: string; box: Box;
  top: number; height: number; client: number; at_top: boolean; at_bottom: boolean; text_len: number; main: boolean;
};

export type Inspection = {
  url: string; title: string; viewport: { w: number; h: number }; page_kind: string;
  containers: ScrollContainer[]; fixed: { label: string; box: Box; position: string }[];
  overlays: { label: string; box: Box; modal: boolean; buttons: string[] }[];
  iframes: { src: string; box: Box; same_origin: boolean }[];
  virtualized: { container: number; rendered: number; declared: number }[];
  loading: boolean; focused: string; nodes: number; text_len: number;
  assessment?: AssessmentInfo;
};
/** What an assessment (review/test) page is: its structure and recorded state, read without acting on it. */
export type AssessmentInfo = { kind: 'entry' | 'result' | 'in_progress'; questions: number | null; score: string | null; rating: string | null; scored: boolean;
  controls: { name: string; role: string; purpose: 'start' | 'retake' | 'results' | 'explanation' | 'next_chapter' | 'home' | 'navigate' | 'other' }[] };

export type Attempt = {
  step: number; phase: string; strategy: string; container?: string; detail: string;
  moved?: boolean; new_content?: boolean; found?: boolean; diagnosis?: string; ms: number;
};

export type Outcome = 'reached' | 'no_action_needed' | 'completed' | 'failed' | 'blocked' | 'not_found' | 'ambiguous' | 'unknown';

export type NavState = {
  phase: string; page: string; page_kind: string; container: string; scroll: { top: number; height: number; client: number } | null;
  strategy: string; target: string; failed_interactions: number; failed_total?: number; recovery: string; outcome: string;
  last_transition: { from: string; to: string; at: string; verified: boolean; how: string } | null;
  task_state: string; history: Attempt[]; updated_at: string;
  actions?: ActionRecord[];
};

/** Lifecycle of one interaction. "unknown" means no reaction was seen yet: never treated as failure. */
export type ActionState = 'pending' | 'verified' | 'failed' | 'unknown';
export type Verdict = 'verified' | 'unexpected_transition' | 'blocked' | 'unknown' | 'failed' | 'refused';
export type ActionRecord = {
  id: string; kind: string; target: string; state: ActionState; started_at: string; settled_at?: string;
  evidence: string; reaction_ms?: number; late?: boolean;
  // the element that really received the action, and the page before/after it
  element?: ResolvedElement; before?: ReturnType<typeof brief>; after?: ReturnType<typeof brief>; verdict?: Verdict; policy?: string;
};
// pre-action snapshots kept for late settling (not persisted: they belong to the live page)
const actionPre = new Map<string, { fp: Fingerprint; local: string; url: string; target: TargetSpec; session: string }>();

const states = new Map<string, NavState>();
let navStore: JsonStore<{ states: Record<string, NavState> }> | undefined;

/** Keep navigation state on disk so the dashboard and the last verified transition survive a restart. */
/** The page a session was last working in (persisted), for re-adopting its tab after a restart. */
export function lastPageOf(sessionId: string): string | undefined {
  const p = states.get(sessionId)?.page;
  return p && /^https?:/.test(p) ? p : undefined;
}

export function persistNavStates(path: string) {
  navStore = new JsonStore(path, { states: {} as Record<string, NavState> });
  for (const [id, st] of Object.entries(navStore.data.states)) if (!states.has(id)) states.set(id, { ...st, phase: 'restored', task_state: 'idle' });
}

function saveStates() {
  if (!navStore) return;
  navStore.data.states = Object.fromEntries(states);
  navStore.save();
}

function stateOf(s: Session): NavState {
  let st = states.get(s.id);
  if (!st) {
    st = { phase: 'idle', page: '', page_kind: '', container: '', scroll: null, strategy: '', target: '', failed_interactions: 0, recovery: '', outcome: '',
      last_transition: null, task_state: 'idle', history: [], updated_at: new Date().toISOString() };
    states.set(s.id, st);
  }
  return st;
}

function update(st: NavState, patch: Partial<NavState>) {
  Object.assign(st, patch, { updated_at: new Date().toISOString() });
  saveStates();
}

function push(st: NavState, a: Attempt) {
  st.history.push(a);
  if (st.history.length > 40) st.history.splice(0, st.history.length - 40);
}

const sleep = (t: number) => new Promise((r) => setTimeout(r, t));

// ---------------- OBSERVE ----------------

/** In-page inspection. Scroll containers are tagged with data-apex-sc so later steps address the same element. */
function inspectInPage(): Omit<Inspection, 'page_kind'> {
  const vw = window.innerWidth, vh = window.innerHeight;
  const box = (r: DOMRect) => ({ x: Math.round(r.x), y: Math.round(r.y), w: Math.round(r.width), h: Math.round(r.height) });
  const label = (el: Element) => {
    const h = el as HTMLElement;
    const aria = h.getAttribute('aria-label') || h.id || (typeof h.className === 'string' ? h.className.split(/\s+/).slice(0, 2).join('.') : '');
    return `${el.tagName.toLowerCase()}${aria ? `[${aria.slice(0, 40)}]` : ''}`;
  };
  const se = (document.scrollingElement || document.documentElement) as HTMLElement;
  const containers: ScrollContainer[] = [];
  const docCanScroll = se.scrollHeight > window.innerHeight + 4 && getComputedStyle(document.body).overflowY !== 'hidden' && getComputedStyle(se).overflowY !== 'hidden';
  containers.push({ id: 0, kind: 'document', label: 'document', box: { x: 0, y: 0, w: vw, h: vh }, top: Math.round(window.scrollY), height: se.scrollHeight, client: window.innerHeight,
    at_top: window.scrollY <= 1, at_bottom: !docCanScroll || window.scrollY + window.innerHeight >= se.scrollHeight - 2, text_len: (document.body?.innerText || '').length, main: true });
  let next = 1;
  document.querySelectorAll('[data-apex-sc]').forEach((e) => (next = Math.max(next, Number(e.getAttribute('data-apex-sc')) + 1)));
  const all = document.querySelectorAll('body *');
  const fixed: Inspection['fixed'] = [];
  const overlays: Inspection['overlays'] = [];
  for (let i = 0; i < all.length && i < 8000; i++) {
    const el = all[i] as HTMLElement;
    const cs = getComputedStyle(el);
    if (cs.display === 'none' || cs.visibility === 'hidden') continue;
    const r = el.getBoundingClientRect();
    if (r.width < 2 || r.height < 2) continue;
    if ((cs.overflowY === 'auto' || cs.overflowY === 'scroll' || cs.overflowY === 'overlay') && el.scrollHeight > el.clientHeight + 4 && el.clientHeight > 40) {
      let id = Number(el.getAttribute('data-apex-sc'));
      if (!id) {
        id = next++;
        el.setAttribute('data-apex-sc', String(id));
      }
      const vis = Math.max(0, Math.min(r.bottom, vh) - Math.max(r.top, 0)) * Math.max(0, Math.min(r.right, vw) - Math.max(r.left, 0));
      if (vis <= 0) continue;
      containers.push({ id, kind: 'element', label: label(el), box: box(r), top: Math.round(el.scrollTop), height: el.scrollHeight, client: el.clientHeight,
        at_top: el.scrollTop <= 1, at_bottom: el.scrollTop + el.clientHeight >= el.scrollHeight - 2, text_len: (el.innerText || '').length,
        main: !!el.closest('main,[role=main],article') || !!el.querySelector('main,[role=main],article,h1,h2') });
    }
    if (cs.position === 'fixed' || cs.position === 'sticky') {
      const isModal = el.getAttribute('aria-modal') === 'true' || (el.getAttribute('role') === 'dialog' && r.width * r.height > vw * vh * 0.1);
      const covers = r.width * r.height > vw * vh * 0.4 && Number(cs.zIndex || 0) >= 1;
      if (isModal || (cs.position === 'fixed' && covers)) {
        const buttons = Array.from(el.querySelectorAll('button,[role=button],a')).map((b) => ((b as HTMLElement).innerText || b.getAttribute('aria-label') || '').trim()).filter(Boolean).slice(0, 8);
        overlays.push({ label: label(el), box: box(r), modal: isModal, buttons });
      } else if (r.top < vh && r.bottom > 0) {
        fixed.push({ label: label(el), box: box(r), position: cs.position });
      }
    }
  }
  // dialogs that are not positioned (native <dialog open>) also block interaction
  for (const d of Array.from(document.querySelectorAll('dialog[open],[role=dialog][aria-modal=true]'))) {
    const r = d.getBoundingClientRect();
    if (r.width > 0 && !overlays.some((o) => o.label === label(d))) {
      overlays.push({ label: label(d), box: box(r), modal: true, buttons: Array.from(d.querySelectorAll('button,[role=button]')).map((b) => (b as HTMLElement).innerText.trim()).filter(Boolean).slice(0, 8) });
    }
  }
  const iframes = Array.from(document.querySelectorAll('iframe')).map((f) => {
    let same = false;
    try {
      same = !!(f as HTMLIFrameElement).contentDocument;
    } catch {}
    return { src: (f as HTMLIFrameElement).src.slice(0, 200), box: box(f.getBoundingClientRect()), same_origin: same };
  });
  // Virtualised list: a scroll container whose declared size (aria-rowcount/setsize, or a tall spacer) far exceeds what is rendered.
  const virtualized: Inspection['virtualized'] = [];
  for (const c of containers) {
    if (c.kind !== 'element') continue;
    const el = document.querySelector(`[data-apex-sc="${c.id}"]`) as HTMLElement | null;
    if (!el) continue;
    const declared = Number(el.getAttribute('aria-rowcount') || el.querySelector('[aria-rowcount]')?.getAttribute('aria-rowcount') || el.querySelector('[aria-setsize]')?.getAttribute('aria-setsize') || 0);
    const rendered = el.querySelectorAll('[role=row],[role=option],[role=listitem],li').length;
    if ((declared && rendered && declared > rendered * 2) || (rendered > 0 && el.scrollHeight > 20 * el.clientHeight && (el.innerText || '').length < 4000)) virtualized.push({ container: c.id, rendered, declared });
  }
  const busy = !!document.querySelector('[aria-busy=true],[role=progressbar],.spinner,.loading') || document.readyState !== 'complete';
  const f = document.activeElement as HTMLElement | null;
  return {
    url: location.href, title: document.title, viewport: { w: vw, h: vh }, containers, fixed, overlays, iframes, virtualized, loading: busy,
    focused: f && f !== document.body ? label(f) : '', nodes: document.getElementsByTagName('*').length, text_len: (document.body?.innerText || '').length,
  };
}

const completionRe = /\b(lesson|chapter|course|section) (complete|completed|finished|cleared)\b|\bcongratulations\b|\bwell done\b|クリア|完了|おめでとう|أكملت|تم إكمال|أحسنت|مبروك/i;

export async function inspect(page: Page): Promise<Inspection> {
  const raw = await page.evaluate(inspectInPage);
  const text = await page.evaluate(() => (document.body?.innerText || '').slice(0, 20000)).catch(() => '');
  const editors = await page.locator('.monaco-editor,.cm-editor,.CodeMirror,.ace_editor,textarea').filter({ visible: true }).count().catch(() => 0);
  const password = await page.locator('input[type=password]').filter({ visible: true }).count().catch(() => 0);
  // Dropdown listbox options are controls, not answer choices. Radios and standalone answer options still classify as questions.
  const options = await page.locator('input[type=radio],[role=radio],[role=option]').evaluateAll(elements => elements.filter(el => el.matches('input[type=radio],[role=radio]') || !el.closest('[role=listbox],select')).length).catch(() => 0);
  let kind = 'content';
  const path = new URL(raw.url).pathname;
  const assessment = await readAssessment(page, path).catch(() => undefined);
  if (password > 0 || /\/(login|log-in|signin|sign-in|sign_in|auth)(\/|\?|$)/i.test(path + '/')) kind = 'login';
  else if (assessment) kind = assessment.kind === 'result' ? 'assessment_result' : 'assessment';
  else if (raw.overlays.some((o) => o.modal)) kind = 'dialog';
  else if (editors > 0) kind = 'exercise';
  else if (options > 1) kind = 'question';
  else if (completionRe.test(text)) kind = 'completion';
  else if (raw.loading) kind = 'loading';
  return { ...raw, page_kind: kind, ...(assessment && kind.startsWith('assessment') ? { assessment } : {}) };
}

const assessPathRe = /\/(review|test|exam|quiz|assessment)(\/|$)/i;
const assessHeadingRe = /^(مراجعة|اختبار|امتحان|review|test|exam|quiz|テスト|試験|復習)\b|اختبار صغير|mini[- ]?test/i;

/** Recognise a review/test page by its address or its headings (not by lesson dialogue) and summarise it. */
async function readAssessment(page: Page, path: string): Promise<AssessmentInfo | undefined> {
  const r = await page.evaluate(() => {
    const vis = (e: Element) => e.getClientRects().length > 0;
    const headings = Array.from(document.querySelectorAll('h1,h2,h3')).filter(vis).map((h) => (h as HTMLElement).innerText.trim()).filter(Boolean);
    const text = (document.body?.innerText || '').slice(0, 8000);
    const controls = Array.from(document.querySelectorAll('button,a[href],[role=button]')).filter(vis)
      .filter((e) => !e.closest('header,[role=banner],nav'))
      .map((e) => ({ name: ((e as HTMLElement).innerText || e.getAttribute('aria-label') || '').replace(/\s+/g, ' ').trim().slice(0, 60), role: e.tagName === 'A' ? 'link' : 'button' }))
      .filter((c) => c.name);
    return { headings, text, controls };
  });
  const byHeading = r.headings.some((h) => assessHeadingRe.test(h));
  if (!assessPathRe.test(path) && !byHeading) return undefined;
  const result = /\/results?(\/|$)/i.test(path) || r.headings.some((h) => /^(النتائج|results?|結果)$/i.test(h));
  const counts = [...r.text.matchAll(/(\d+)\s*(?:س|Q|問)(?![\p{L}])/gu)].map((m) => Number(m[1]));
  const score = r.text.match(/(\d+)\s*(?:س|Q|問)?\s*\/\s*(\d+)\s*(?:س|Q|問)?/u);
  const rating = r.text.match(/\b(PERFECT|CLEAR|GOOD|FAILED)\b/);
  const purpose = (n: string): AssessmentInfo['controls'][number]['purpose'] =>
    /من البداية|start over|restart|retake|try again|retry|أعد/i.test(n) ? 'retake' : /^ابدأ|^start|begin/i.test(n) ? 'start' : /نتائج|result/i.test(n) ? 'results'
      : /الشرح|explanation/i.test(n) ? 'explanation' : /الفصل التالي|next chapter/i.test(n) ? 'next_chapter' : /الصفحة الرئيسية|home/i.test(n) ? 'home'
      : /التالي|السابق|next|previous|back/i.test(n) ? 'navigate' : 'other';
  const controls = r.controls.map((c) => ({ ...c, purpose: purpose(c.name) })).slice(0, 30);
  const inProgress = !result && controls.some((c) => c.purpose === 'navigate') && !controls.some((c) => c.purpose === 'start' || c.purpose === 'retake');
  return { kind: result ? 'result' : inProgress ? 'in_progress' : 'entry', questions: counts.length ? Math.max(...counts) : score ? Number(score[2]) : null,
    score: result && score ? `${score[1]}/${score[2]}` : null, rating: result && rating ? rating[1] : null, scored: /صحيحة|correct|score|نقاط|الألماس|diamond/i.test(r.text) || !!score, controls };
}

// ---------------- DISCOVER ----------------

/** The page's real window size. In CDP mode (the user's own browser) Playwright has no viewport size, so it must be
 *  read from the page; a fixed fallback made visible controls near the bottom look off-screen. */
async function realViewport(page: Page): Promise<{ width: number; height: number }> {
  const v = page.viewportSize();
  if (v) return v;
  return page.evaluate(() => ({ width: window.innerWidth, height: window.innerHeight })).catch(() => ({ width: 1280, height: 720 }));
}

type Found = {
  locator: Locator; frame: Frame; matches: number; visible: boolean; box: Box | null; in_viewport: boolean;
  obscured_by: string; disabled: boolean; owner: number; hidden_by: string; desc: string;
};

function candidates(frame: Frame, t: TargetSpec): Locator[] {
  const out: Locator[] = [];
  // A CSS selector is authoritative: the other fields only narrow it. Never fall back to "any button" (role alone)
  // when the selector matches nothing — that is how an unrelated control gets clicked.
  if (t.css) return [t.text ? frame.locator(t.css).filter({ hasText: t.text }) : frame.locator(t.css)];
  // enabled: skip controls the page has disabled (a disabled "Next", or an answered question's options)
  const st = t.enabled ? { disabled: false } : {};
  if (t.pattern) {
    const re = new RegExp(t.pattern, 'iu');
    out.push(frame.getByRole('button', { name: re, includeHidden: true, ...st }), frame.getByRole('link', { name: re, includeHidden: true, ...st }));
  }
  if (t.role) out.push(frame.getByRole(t.role as Parameters<Frame['getByRole']>[0], t.name ? { name: t.name, exact: !!t.exact, includeHidden: true, ...st } : { includeHidden: true, ...st }));
  if (t.text) out.push(frame.getByText(t.text, { exact: !!t.exact }));
  if (!t.role && t.name) out.push(frame.getByRole('button', { name: t.name, exact: !!t.exact, includeHidden: true }), frame.getByRole('link', { name: t.name, exact: !!t.exact, includeHidden: true }));
  return out;
}

/** Locate the target in the page and its same-origin frames; describe visibility, obstruction and its scroll owner. */
async function discover(page: Page, t: TargetSpec): Promise<Found | null> {
  for (const frame of page.frames()) {
    for (const loc of candidates(frame, t)) {
      const n = await loc.count().catch(() => 0);
      if (n === 0) continue;
      // Prefer a visible match; with several, prefer the one inside the viewport. With `near`, the match closest to
      // that anchor wins (a page with one "Run" per exercise: the Run that belongs to this exercise's editor).
      let pick = loc.first();
      let best = -Infinity;
      const anchor = t.near ? await frame.locator(t.near).first().boundingBox().catch(() => null) : null;
      if (t.near && !anchor) continue;
      for (let i = 0; i < Math.min(n, 20); i++) {
        const c = loc.nth(i);
        const vis = await c.isVisible().catch(() => false);
        const b = vis || anchor ? await c.boundingBox().catch(() => null) : null;
        const vp = (await realViewport(page));
        let score = (vis ? 2 : 0) + (b && b.y >= 0 && b.y + b.height <= vp.height ? 1 : 0);
        if (anchor && b) {
          // distance in page space; a control below its anchor (Run under the editor) is preferred over one above it
          const dy = b.y - (anchor.y + anchor.height);
          score = 10 - (Math.abs(dy) + Math.abs(b.x + b.width / 2 - (anchor.x + anchor.width / 2)) * 0.2 + (dy < -anchor.height ? 400 : 0)) / 100;
        }
        if (score > best) {
          best = score;
          pick = c;
        }
      }
      const info = await pick
        .evaluate((el) => {
          const self = el as HTMLElement;
          const sr = self.getBoundingClientRect();
          const scs = getComputedStyle(self);
          // A visually hidden native control (custom-styled checkbox/radio) is operated through its visible label.
          const lab = (self as HTMLInputElement).labels?.[0] as HTMLElement | undefined;
          const lr = lab?.getBoundingClientRect();
          const proxy = !!lab && !!lr && lr.width > 0 && lr.height > 0 && (sr.width < 2 || sr.height < 2 || Number(scs.opacity) === 0);
          const h = proxy ? lab! : self;
          const r = h.getBoundingClientRect();
          const cs = getComputedStyle(h);
          let hidden = '';
          const inClosedDetails = !!h.closest('details:not([open])') && !h.closest('summary');
          const cv = (h as HTMLElement & { checkVisibility?: (o: object) => boolean }).checkVisibility?.({ checkVisibilityCSS: true, contentVisibilityAuto: true });
          if (inClosedDetails || cv === false || cs.display === 'none' || cs.visibility === 'hidden' || r.width === 0 || r.height === 0) {
            const det = h.closest('details:not([open])');
            if (det) hidden = 'closed <details>';
            else {
              let p: HTMLElement | null = h;
              while (p && !hidden) {
                if (p.id && document.querySelector(`[aria-controls~="${p.id}"][aria-expanded="false"]`)) hidden = 'collapsed panel';
                p = p.parentElement;
              }
            }
            hidden ||= 'not rendered visibly';
          }
          const owner = h.closest('[data-apex-sc]');
          let obscured = '';
          if (!hidden && r.top >= 0 && r.bottom <= window.innerHeight && r.left >= 0 && r.right <= window.innerWidth) {
            const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
            if (hit && hit !== h && !h.contains(hit) && !hit.contains(h)) {
              const lab = hit.closest('label');
              if (!(lab && (lab.control === h || lab.contains(h)))) obscured = `${hit.tagName.toLowerCase()}${hit.id ? '#' + hit.id : ''}${(hit.getAttribute('class') || '') ? '.' + (hit.getAttribute('class') || '').split(/\s+/)[0] : ''}`;
            }
          }
          const disabled = (self as HTMLButtonElement).disabled === true || self.getAttribute('aria-disabled') === 'true';
          return { proxy, rect: { x: r.x, y: r.y, w: r.width, h: r.height }, hidden, owner: owner ? Number(owner.getAttribute('data-apex-sc')) : 0, obscured, disabled, desc: `${h.tagName.toLowerCase()} "${(h.innerText || h.getAttribute('aria-label') || '').trim().slice(0, 60)}"` };
        })
        .catch(() => null);
      if (!info) continue;
      const bb = info.proxy ? null : await pick.boundingBox().catch(() => null);
      const box = info.proxy ? { x: info.rect.x, y: info.rect.y, width: info.rect.w, height: info.rect.h } : bb;
      const vp = (await realViewport(page));
      const inView = !!box && box.y >= 0 && box.y + box.height <= vp.height && box.x >= 0 && box.x + box.width <= vp.width;
      return { locator: pick, frame, matches: n, visible: !info.hidden, box: box ? { x: box.x, y: box.y, w: box.width, h: box.height } : null, in_viewport: inView,
        obscured_by: info.obscured, disabled: info.disabled, owner: frame === page.mainFrame() ? info.owner : 0, hidden_by: info.hidden, desc: info.desc };
    }
  }
  return null;
}

// ---------------- EXECUTE: scrolling ----------------

type ScrollMethod = 'wheel' | 'dom' | 'keyboard';

/** A point inside the container's visible box that is not covered by a fixed/sticky element. */
async function pointerPoint(page: Page, c: ScrollContainer): Promise<{ x: number; y: number } | null> {
  return page.evaluate(
    ({ id, b }) => {
      const owner = id === 0 ? document.documentElement : document.querySelector(`[data-apex-sc="${id}"]`);
      const vw = window.innerWidth, vh = window.innerHeight;
      const x0 = Math.max(0, b.x), y0 = Math.max(0, b.y), x1 = Math.min(vw, b.x + b.w), y1 = Math.min(vh, b.y + b.h);
      for (const fy of [0.5, 0.35, 0.65, 0.2, 0.8]) {
        for (const fx of [0.5, 0.3, 0.7]) {
          const x = x0 + (x1 - x0) * fx, y = y0 + (y1 - y0) * fy;
          const hit = document.elementFromPoint(x, y);
          if (!hit || !owner) continue;
          if (id === 0) {
            let p: Element | null = hit, insideOther = false, fixed = false;
            while (p) {
              const cs = getComputedStyle(p);
              if (cs.position === 'fixed' || cs.position === 'sticky') fixed = true;
              if (p.hasAttribute('data-apex-sc')) insideOther = true;
              p = p.parentElement;
            }
            if (!fixed && !insideOther) return { x, y };
          } else if (owner.contains(hit)) return { x, y };
        }
      }
      return null;
    },
    { id: c.id, b: c.box },
  );
}

async function readContainer(page: Page, id: number): Promise<{ top: number; height: number; client: number } | null> {
  return page
    .evaluate((id) => {
      if (id === 0) {
        const se = (document.scrollingElement || document.documentElement) as HTMLElement;
        return { top: Math.round(window.scrollY), height: se.scrollHeight, client: window.innerHeight };
      }
      const el = document.querySelector(`[data-apex-sc="${id}"]`) as HTMLElement | null;
      return el ? { top: Math.round(el.scrollTop), height: el.scrollHeight, client: el.clientHeight } : null;
    }, id)
    .catch(() => null);
}

async function scrollOnce(page: Page, c: ScrollContainer, method: ScrollMethod, dy: number): Promise<string> {
  if (method === 'wheel') {
    const p = await pointerPoint(page, c);
    if (!p) return 'no uncovered point inside the container for the pointer';
    await page.mouse.move(p.x, p.y);
    await page.mouse.wheel(0, dy);
    return `wheel ${dy}px at (${Math.round(p.x)},${Math.round(p.y)})`;
  }
  if (method === 'dom') {
    await page.evaluate(
      ({ id, dy }) => {
        if (id === 0) window.scrollBy({ top: dy, behavior: 'instant' as ScrollBehavior });
        else (document.querySelector(`[data-apex-sc="${id}"]`) as HTMLElement | null)?.scrollBy({ top: dy, behavior: 'instant' as ScrollBehavior });
      },
      { id: c.id, dy },
    );
    return `scrollBy ${dy}px`;
  }
  // keyboard: move focus into the region (temporarily focusable, restored after), then PageDown.
  const focused = await page.evaluate((id) => {
    const el = (id === 0 ? document.body : document.querySelector(`[data-apex-sc="${id}"]`)) as HTMLElement | null;
    if (!el) return false;
    const had = el.hasAttribute('tabindex');
    if (!had) el.setAttribute('tabindex', '-1');
    el.focus({ preventScroll: true });
    if (!had) setTimeout(() => el.removeAttribute('tabindex'), 0);
    return document.activeElement === el || id === 0;
  }, c.id);
  if (!focused) return 'could not move keyboard focus into the region';
  await page.keyboard.press(dy > 0 ? 'PageDown' : 'PageUp');
  return `focus region + ${dy > 0 ? 'PageDown' : 'PageUp'}`;
}

/** Wait until the page stops changing (node count and container height stable), bounded. */
async function settle(page: Page, maxMs = 2000): Promise<void> {
  const t0 = now();
  let last = '';
  let same = 0;
  while (ms(t0) < maxMs) {
    const sig = await page
      .evaluate(() => `${document.getElementsByTagName('*').length}:${(document.scrollingElement || document.documentElement).scrollHeight}:${!!document.querySelector('[aria-busy=true]')}`)
      .catch(() => 'navigating');
    if (sig === last && !sig.endsWith('true')) {
      if (++same >= 2) return;
    } else same = 0;
    last = sig;
    await sleep(120);
  }
}

/** Rank containers for a target that is not in the DOM yet: main content first, then size; exclude exhausted ones. */
function rankContainers(insp: Inspection, exhausted: Set<number>): ScrollContainer[] {
  return insp.containers
    .filter((c) => !exhausted.has(c.id) && !(c.kind === 'document' && c.at_top && c.at_bottom))
    .sort((a, b) => {
      const va = insp.virtualized.some((v) => v.container === a.id) ? 1 : 0, vb = insp.virtualized.some((v) => v.container === b.id) ? 1 : 0;
      if (va !== vb) return vb - va;
      if (a.main !== b.main) return a.main ? -1 : 1;
      return b.box.w * b.box.h - a.box.w * a.box.h;
    });
}

// ---------------- REACH (the state machine for one target) ----------------

export type ReachResult = {
  outcome: Outcome; reason: string; target: string; found?: Found | null; via: string; steps: number; attempts: Attempt[];
  container: string; diagnoses: string[]; duration_ms: number; visual?: { x: number; y: number; text: string };
};

const dismissRe = /^(close|dismiss|not now|no thanks|later|maybe later|skip|cancel|reject( all| non-essential)?|decline|×|✕|x|閉じる|キャンセル|後で|إغلاق|لاحقا|لاحقاً|رفض|تخطي)$/i;

async function dismissOverlay(page: Page, insp: Inspection): Promise<string> {
  await page.keyboard.press('Escape');
  await settle(page, 600);
  const after = await inspect(page);
  if (after.overlays.length < insp.overlays.length) return 'Escape closed the overlay';
  for (const o of after.overlays) {
    for (const b of o.buttons) {
      if (dismissRe.test(b.trim()) && !isIrreversible(b)) {
        const loc = page.getByRole('button', { name: b, exact: true }).first();
        if (await loc.isVisible().catch(() => false)) {
          await loc.click({ timeout: 3000 });
          await settle(page, 800);
          return `pressed "${b}" on the overlay`;
        }
      }
    }
  }
  return '';
}

async function revealHidden(f: Found): Promise<string> {
  return f.locator
    .evaluate((el) => {
      const det = (el as HTMLElement).closest('details:not([open])') as HTMLDetailsElement | null;
      if (det) {
        const sum = det.querySelector('summary') as HTMLElement | null;
        if (sum) {
          sum.setAttribute('data-apex-reveal', '1');
          return 'summary';
        }
      }
      let p: HTMLElement | null = el as HTMLElement;
      while (p) {
        if (p.id) {
          const ctl = document.querySelector(`[aria-controls~="${p.id}"][aria-expanded="false"]`) as HTMLElement | null;
          if (ctl) {
            ctl.setAttribute('data-apex-reveal', '1');
            return 'expander';
          }
        }
        p = p.parentElement;
      }
      return '';
    })
    .catch(() => '');
}

export async function reach(page: Page, t: TargetSpec, opts: { timeout_ms?: number; max_steps?: number; visual?: boolean; st?: NavState } = {}): Promise<ReachResult> {
  const t0 = now();
  const timeout = Math.min(opts.timeout_ms ?? 30000, 120000);
  const maxSteps = Math.min(opts.max_steps ?? 90, 300);
  const desc = t.name ?? t.text ?? t.css ?? t.role ?? '?';
  const attempts: Attempt[] = [];
  const diagnoses: string[] = [];
  const exhausted = new Set<number>();
  const methodsTried = new Map<number, Set<ScrollMethod>>();
  let method: ScrollMethod = 'wheel';
  let container: ScrollContainer | undefined;
  // Search downward first; a region that did not start at its top is searched upward once before it counts as explored.
  const dirOf = new Map<number, 1 | -1>();
  const startTop = new Map<number, number>();
  let noProgress = 0;
  let step = 0;
  let lastUrl = page.url();
  let lastNodes = -1;
  let overlayTries = 0, revealTries = 0, clearTries = 0, contentWaits = 0;
  const st = opts.st;
  const log = (a: Omit<Attempt, 'step' | 'ms'>) => {
    const full = { ...a, step, ms: ms(t0) };
    attempts.push(full);
    if (st) {
      push(st, full);
      update(st, { phase: a.phase, strategy: a.strategy, container: a.container ?? st.container, recovery: a.diagnosis ?? st.recovery });
    }
  };
  const done = (outcome: Outcome, reason: string, f: Found | null, via: string, extra: Partial<ReachResult> = {}): ReachResult => ({
    outcome, reason, target: desc, found: f, via, steps: step, attempts, container: container?.label ?? (f?.owner ? `container#${f.owner}` : 'document'), diagnoses, duration_ms: ms(t0), ...extra,
  });

  while (step < maxSteps && ms(t0) < timeout) {
    // OBSERVE + CLASSIFY
    const insp = await inspect(page).catch(async () => {
      await page.waitForLoadState('domcontentloaded', { timeout: 5000 }).catch(() => {});
      return inspect(page);
    });
    if (st) update(st, { page: insp.url, page_kind: insp.page_kind, target: desc });
    if (/^(about:blank|chrome:\/\/newtab|chrome-error:)/.test(insp.url)) {
      log({ phase: 'observe', strategy: 'blank_tab', detail: insp.url, diagnosis: 'the tab is blank' });
      return done('not_found', `the tab is blank (${insp.url}); open a page first`, null, 'none');
    }
    if (insp.page_kind === 'login') {
      log({ phase: 'observe', strategy: 'sign_in_wall', detail: insp.url, diagnosis: 'sign-in required (left to the user)' });
      // A sign-in wall: the target cannot be on this page, and signing in is the user's to do. Stop at once.
      return done('blocked', `the page asks for sign-in (${insp.url}); sign-in is left to the user`, null, 'none');
    }
    if (insp.url !== lastUrl) {
      diagnoses.push(`unexpected navigation ${lastUrl} → ${insp.url}; re-observing`);
      lastUrl = insp.url;
      exhausted.clear();
      container = undefined;
    }
    // DISCOVER
    const f = await discover(page, t);
    if (f && f.visible && f.in_viewport && !f.obscured_by) {
      return done(step === 0 ? 'no_action_needed' : 'reached', step === 0 ? 'target already visible and unobstructed' : 'target visible and unobstructed', f, attempts.at(-1)?.strategy ?? 'none');
    }
    step++;
    // DETERMINE + SELECT + EXECUTE
    if (insp.overlays.some((o) => o.modal) && overlayTries < 2 && (!f || f.obscured_by || noProgress >= 1)) {
      overlayTries++;
      const how = await dismissOverlay(page, insp);
      log({ phase: 'recover', strategy: 'dismiss_overlay', detail: how || 'no safe dismiss control', diagnosis: 'a modal overlay captures interaction' });
      diagnoses.push(`overlay: ${insp.overlays.map((o) => o.label).join(', ')} → ${how || 'not dismissed'}`);
      if (!how) return done('blocked', `a modal overlay blocks the page and has no safe dismiss control (${insp.overlays[0]?.buttons.join(' | ')})`, f, 'dismiss_overlay');
      continue;
    }
    if (f && !f.visible) {
      if (revealTries++ >= 2) return done('blocked', `target exists but stays hidden (${f.hidden_by})`, f, 'reveal');
      // A control that is hidden right now may simply not be shown yet (async UI): give it a moment first.
      if (await f.locator.waitFor({ state: 'visible', timeout: 3000 }).then(() => true).catch(() => false)) {
        log({ phase: 'wait', strategy: 'wait_until_visible', detail: 'the control became visible', diagnosis: 'target was not shown yet' });
        continue;
      }
      const kind = await revealHidden(f);
      if (!kind) {
        log({ phase: 'recover', strategy: 'reveal', detail: `hidden by ${f.hidden_by}; no expander found`, diagnosis: 'target hidden' });
        return done('blocked', `target exists but is hidden (${f.hidden_by}) and no visible control reveals it`, f, 'reveal');
      }
      const ctl = f.frame.locator('[data-apex-reveal="1"]').first();
      const r = await reach(page, { css: '[data-apex-reveal="1"]' }, { timeout_ms: 8000, max_steps: 20 });
      if (r.found) await ctl.click({ timeout: 3000 }).catch(async () => {
        const b = await ctl.boundingBox();
        if (b) await page.mouse.click(b.x + b.width / 2, b.y + b.height / 2);
      });
      await f.frame.evaluate(() => document.querySelectorAll('[data-apex-reveal]').forEach((e) => e.removeAttribute('data-apex-reveal'))).catch(() => {});
      await settle(page, 800);
      log({ phase: 'recover', strategy: 'reveal', detail: `opened the ${kind} that hides the target`, diagnosis: `hidden by ${f.hidden_by}` });
      continue;
    }
    if (f && f.visible && !f.in_viewport) {
      const before = f.box;
      await f.locator.scrollIntoViewIfNeeded({ timeout: 4000 }).catch(() => {});
      await settle(page, 800);
      const after = await f.locator.boundingBox().catch(() => null);
      const moved = !!after && !!before && Math.abs(after.y - before.y) > 2;
      log({ phase: 'scroll', strategy: 'scroll_into_view', container: f.owner ? `container#${f.owner}` : 'document', detail: `target at y=${Math.round(before?.y ?? -1)} → ${Math.round(after?.y ?? -1)}`, moved, found: true });
      if (!moved) {
        noProgress++;
        // scrollIntoView had no effect (scroll hijacking): fall back to scrolling its owner incrementally.
        container = insp.containers.find((c) => c.id === f.owner) ?? insp.containers[0];
        const dir = (before?.y ?? 0) < 0 ? -1 : 1;
        const m: ScrollMethod = noProgress >= 3 ? 'keyboard' : noProgress >= 2 ? 'dom' : 'wheel';
        const d = await scrollOnce(page, container, m, dir * Math.round(container.client * 0.8));
        log({ phase: 'recover', strategy: `owner_${m}`, container: container.label, detail: d, diagnosis: 'scrollIntoView did not move the target' });
        await settle(page);
      } else noProgress = 0;
      continue;
    }
    if (f && f.obscured_by) {
      if (clearTries++ >= 3) return done('blocked', `target stays obscured by ${f.obscured_by}`, f, 'clear_obstruction');
      // Move the target to the middle of its scroll owner, away from sticky headers/footers.
      await f.locator.evaluate((el) => el.scrollIntoView({ block: 'center', behavior: 'instant' as ScrollBehavior })).catch(() => {});
      await settle(page, 600);
      const again = await discover(page, t);
      log({ phase: 'recover', strategy: 'clear_obstruction', detail: `obscured by ${f.obscured_by}; centred the target`, moved: true, found: !!again, diagnosis: `target obscured by ${f.obscured_by}` });
      if (again && again.obscured_by) {
        // still covered: nudge the owner so the target clears the obstruction
        const owner = insp.containers.find((c) => c.id === again.owner) ?? insp.containers[0];
        await scrollOnce(page, owner, 'dom', clearTries % 2 ? -Math.round(owner.client * 0.25) : Math.round(owner.client * 0.25));
        await settle(page, 400);
      }
      continue;
    }
    // Not in the DOM yet: search by scrolling the most relevant container incrementally.
    if (insp.loading && noProgress >= 1) {
      await page.waitForLoadState('load', { timeout: 4000 }).catch(() => {});
      await settle(page, 2000);
      log({ phase: 'wait', strategy: 'wait_for_loading', detail: 'page reports loading; waiting before scrolling again', diagnosis: 'loading' });
    }
    const ranked = rankContainers(insp, exhausted);
    if (!container || exhausted.has(container.id) || !insp.containers.some((c) => c.id === container!.id)) container = ranked[0];
    else container = insp.containers.find((c) => c.id === container!.id) ?? ranked[0];
    if (!container && contentWaits < 4 && !attempts.some((a) => a.moved) && (insp.loading || attempts.length === 0 || insp.nodes !== lastNodes || insp.nodes < 150)) {
      // Nothing can scroll yet: a freshly opened page may still be mounting its content. Wait (bounded) and look again
      // before concluding the target is absent.
      contentWaits++;
      lastNodes = insp.nodes;
      await page.waitForLoadState('load', { timeout: 5000 }).catch(() => {});
      // A near-empty page is an application shell that is still fetching its content: a stable DOM is not "ready".
      await sleep(insp.nodes < 150 ? 1500 : 300);
      await settle(page, 2500);
      exhausted.clear();
      log({ phase: 'wait', strategy: 'wait_for_content', detail: `no scrollable region yet (${insp.nodes} nodes, loading=${insp.loading}); waiting for the page to mount`, diagnosis: 'page content not mounted yet' });
      continue;
    }
    if (!container) {
      // Every container is at its boundary and the DOM has no match: last resort is what is drawn on screen.
      if (opts.visual !== false && (t.text || t.name)) {
        const v = await visualLocate(page, t.text ?? t.name!);
        log({ phase: 'discover', strategy: 'visual', detail: v ? `OCR found "${v.text}" at (${v.x},${v.y})` : 'not on screen either', found: !!v });
        if (v) return done('reached', 'found only visually (no DOM element); coordinates from a fresh screenshot', null, 'visual', { visual: v });
      }
      return done('not_found', 'every scrollable region was explored to its boundary; the target is not on this page', null, 'search_scroll');
    }
    const before = await readContainer(page, container.id);
    if (!startTop.has(container.id)) startTop.set(container.id, before?.top ?? 0);
    const dir = dirOf.get(container.id) ?? 1;
    const dy = dir * Math.round(container.client * (insp.virtualized.some((v) => v.container === container!.id) ? 0.9 : 0.8));
    const detail = await scrollOnce(page, container, method, dy);
    await settle(page);
    const after = await readContainer(page, container.id);
    const moved = !!before && !!after && after.top !== before.top;
    const grew = !!before && !!after && after.height > before.height;
    if (st && after) update(st, { scroll: after, container: container.label });
    log({ phase: 'scroll', strategy: `search_${method}`, container: container.label, detail: `${detail}; top ${before?.top} → ${after?.top}, height ${before?.height} → ${after?.height}`, moved, new_content: grew });
    if (moved || grew) {
      noProgress = 0;
      continue;
    }
    noProgress++;
    // At the edge already: give late content one short chance to arrive, then diagnose now instead of spending two
    // more scroll attempts on a region that cannot move (each boundary used to cost three wasted scrolls).
    if (noProgress < 3 && after) {
      const d = dirOf.get(container.id) ?? 1;
      const atEdge = d === 1 ? after.top + after.client >= after.height - 2 : after.top <= 1;
      if (atEdge) {
        await sleep(600);
        const again = await readContainer(page, container.id);
        if (again && again.height === after.height && again.top === after.top) noProgress = 3;
      }
    }
    if (noProgress < 3) continue;
    // Three consecutive attempts without movement: diagnose, then change strategy.
    noProgress = 0;
    const cur = await readContainer(page, container.id);
    const curDir = dirOf.get(container.id) ?? 1;
    const atBoundary = !!cur && (curDir === 1 ? cur.top + cur.client >= cur.height - 2 : cur.top <= 1);
    const tried = methodsTried.get(container.id) ?? new Set<ScrollMethod>();
    tried.add(method);
    methodsTried.set(container.id, tried);
    let diagnosis: string;
    if (atBoundary && curDir === 1 && (startTop.get(container.id) ?? 0) > 1) {
      diagnosis = `${container.label} reached its bottom without the target; the part above the starting point (${startTop.get(container.id)}px) is searched next`;
      dirOf.set(container.id, -1);
      method = 'wheel';
      // The region between the start and the bottom is already explored: return to the start in one move.
      await page.evaluate(({ id, top }) => {
        if (id === 0) window.scrollTo({ top, behavior: 'instant' as ScrollBehavior });
        else (document.querySelector(`[data-apex-sc="${id}"]`) as HTMLElement | null)?.scrollTo({ top, behavior: 'instant' as ScrollBehavior });
      }, { id: container.id, top: startTop.get(container.id) ?? 0 });
      await settle(page, 800);
    } else if (atBoundary) {
      diagnosis = `${container.label} is at its ${curDir === 1 ? 'bottom' : 'top'} boundary (top ${cur?.top}, height ${cur?.height}) and no new content appeared`;
      exhausted.add(container.id);
      method = 'wheel';
    } else if (method === 'wheel') {
      const p = await pointerPoint(page, container);
      diagnosis = p ? `wheel events over ${container.label} did not move it (the page does not handle wheel there)` : `the pointer has no uncovered point inside ${container.label}`;
      method = 'dom';
    } else if (method === 'dom') {
      diagnosis = `programmatic scrolling of ${container.label} is ignored; moving keyboard focus into the region`;
      method = 'keyboard';
    } else {
      diagnosis = `${container.label} does not respond to wheel, DOM or keyboard scrolling; trying another region`;
      exhausted.add(container.id);
      method = 'wheel';
    }
    if (!atBoundary && insp.overlays.length) diagnosis += `; overlay present: ${insp.overlays.map((o) => o.label).join(', ')}`;
    if (insp.iframes.length && !atBoundary) diagnosis += `; ${insp.iframes.length} iframe(s) on the page`;
    diagnoses.push(diagnosis);
    log({ phase: 'diagnose', strategy: `switch_to_${method}`, container: container.label, detail: 'three consecutive scrolls without movement', diagnosis });
  }
  const f = await discover(page, t).catch(() => null);
  return done(f ? 'unknown' : 'not_found', step >= maxSteps ? 'step budget exhausted' : 'time budget exhausted', f, attempts.at(-1)?.strategy ?? 'none');
}

async function visualLocate(page: Page, text: string): Promise<{ x: number; y: number; text: string } | null> {
  try {
    const r = await findText(page, text);
    const m = r.matches[0];
    return m ? { x: m.cx, y: m.cy, text: m.text } : null;
  } catch {
    return null;
  }
}

// ---------------- INTERACT ----------------

export type InteractAction = 'click' | 'check' | 'uncheck' | 'select' | 'expand' | 'tab' | 'fill';

type Fingerprint = { url: string; nodes: number; text: number; hash: number; scroll?: number };
async function fingerprint(page: Page): Promise<Fingerprint> {
  return page
    .evaluate(() => {
      // text plus selection state: choosing an option often changes only a hidden input's checked state or aria flags
      const sel = Array.from(document.querySelectorAll('input:checked,[aria-checked=true],[aria-selected=true],[aria-pressed=true]'))
        .map((e) => (e as HTMLInputElement).id || (e as HTMLInputElement).name + '=' + (e as HTMLInputElement).value || e.tagName).join('|');
      const t = (document.body?.innerText || '') + '\u0000' + sel;
      let h = 0;
      for (let i = 0; i < t.length; i += 7) h = (h * 31 + t.charCodeAt(i)) | 0;
      for (let i = 0; i < sel.length; i++) h = (h * 31 + sel.charCodeAt(i)) | 0;
      // scroll position of the window and every scrolled container: a control whose only effect is to move the
      // page (back to top, jump to section) is a visible reaction too
      let scroll = window.scrollY;
      const all = document.getElementsByTagName('*');
      for (let i = 0; i < all.length; i++) {
        const top = (all[i] as HTMLElement).scrollTop;
        if (top) scroll += top;
      }
      return { url: location.href, nodes: all.length, text: t.length, hash: h, scroll: Math.round(scroll) };
    })
    .catch(() => ({ url: page.url(), nodes: -1, text: -1, hash: 0 }));
}

/** The target's own UI state: classes and ARIA/data state of it and three ancestors, plus a linked input's checked
 *  state. A selection that only toggles a class (a highlighted option) changes this even when the text does not. */
async function localState(loc: Locator): Promise<string> {
  return loc.evaluate((el) => {
    const parts: string[] = [];
    for (let n: Element | null = el, i = 0; n && i < 4; i++, n = n.parentElement) {
      const h = n as HTMLElement;
      parts.push(`${h.className}|${['aria-selected', 'aria-checked', 'aria-pressed', 'aria-expanded', 'aria-current', 'data-state', 'data-selected'].map((a) => h.getAttribute(a) ?? '').join(',')}`);
      const ctl = (h.tagName === 'LABEL' ? (h as HTMLLabelElement).control : null) as HTMLInputElement | null;
      if (ctl) parts.push(`ctl:${ctl.checked}`);
    }
    return parts.join('/');
  }, undefined, { timeout: 1000 }).catch(() => 'detached');
}

/** Wait for the page to react to an action: a change of URL, text, selection state, node count, or the target's own
 *  state, within `appearMs`; then wait until DOM mutations go quiet. A late reaction is still a reaction. */
async function awaitReaction(page: Page, loc: Locator | null, fp0: Fingerprint, local0: string, appearMs: number): Promise<{ changed: boolean; first_ms: number; fp: Fingerprint; effect: string }> {
  const t0 = now();
  let fp = fp0;
  while (ms(t0) < appearMs) {
    await sleep(100);
    fp = await fingerprint(page);
    let effect = '';
    if (fp.url !== fp0.url) effect = `navigated to ${fp.url}`;
    else if (fp.hash !== fp0.hash || fp.nodes !== fp0.nodes) effect = 'page changed';
    else if (loc && (await localState(loc)) !== local0) effect = 'target state changed';
    else if (fp.scroll !== undefined && fp0.scroll !== undefined && Math.abs(fp.scroll - fp0.scroll) > 40) effect = `page scrolled ${fp0.scroll} → ${fp.scroll}px`;
    if (effect) {
      const first = ms(t0);
      // let the reaction finish: mutation counter stable for 300 ms (bounded)
      let last = -1, stableSince = now();
      const q0 = now();
      while (ms(q0) < 3000) {
        const v = await page.evaluate(() => (window as unknown as { __apexObs?: { v: number } }).__apexObs?.v ?? 0).catch(() => -2);
        if (v !== last) { last = v; stableSince = now(); }
        else if (ms(stableSince) >= 300) break;
        await sleep(100);
      }
      return { changed: true, first_ms: Math.round(first), fp: await fingerprint(page), effect };
    }
  }
  return { changed: false, first_ms: -1, fp, effect: 'no visible reaction yet' };
}

function beginAction(st: NavState | undefined, kind: string, target: string): ActionRecord {
  const a: ActionRecord = { id: `act_${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}`, kind, target, state: 'pending', started_at: new Date().toISOString(), evidence: '' };
  if (st) {
    st.actions = [...(st.actions ?? []), a].slice(-30);
    update(st, {});
  }
  return a;
}

function settleAction(st: NavState | undefined, a: ActionRecord, state: ActionState, evidence: string, reaction_ms?: number) {
  Object.assign(a, { state, evidence: evidence.slice(0, 300), settled_at: new Date().toISOString(), ...(reaction_ms !== undefined && reaction_ms >= 0 ? { reaction_ms } : {}) });
  if (st) update(st, {});
}

/** Arm a one-shot capture listener so we know whether a click actually reached the element. */
async function armClickProbe(loc: Locator): Promise<string> {
  const token = `apx${Math.random().toString(36).slice(2, 9)}`;
  await loc.evaluate((el, tok) => {
    (window as any)[tok] = false;
    el.addEventListener('click', () => ((window as any)[tok] = true), { capture: true, once: true });
  }, token).catch(() => {});
  return token;
}

async function probeHit(page: Page, frame: Frame, token: string): Promise<boolean> {
  return Promise.race([
    (frame ?? page.mainFrame()).evaluate((tok) => (window as any)[tok] === true, token).catch(() => false),
    new Promise<boolean>((r) => setTimeout(() => r(false), 1500)),
  ]);
}

type ElState = { checked: boolean | null; expanded: string | null; selected: string | null; open: boolean | null; value: string | null };
const readState = (el: Element): ElState => {
  const h = el as HTMLInputElement;
  const ctl = (el.tagName === 'LABEL' ? (el as HTMLLabelElement).control : null) as HTMLInputElement | null;
  const box = ctl ?? h;
  const checked = 'checked' in box && (box.type === 'checkbox' || box.type === 'radio') ? box.checked : box.getAttribute('aria-checked') !== null ? box.getAttribute('aria-checked') === 'true' : null;
  const det = el.closest('details');
  return { checked, expanded: h.getAttribute('aria-expanded'), selected: h.getAttribute('aria-selected'), open: det ? det.open : null, value: 'value' in h ? String(h.value) : null };
};
/** The state of the very element an action targeted (a selector like :not(:checked) stops matching once it acts). */
async function pinnedState(h: import('playwright').ElementHandle | null, loc: Locator): Promise<ElState> {
  if (!h) return elementState(loc);
  return h.evaluate(readState).catch(() => ({ checked: null, expanded: null, selected: null, open: null, value: null }));
}
async function elementState(loc: Locator): Promise<ElState> {
  return loc
    .evaluate((el) => {
      const h = el as HTMLInputElement;
      const ctl = (el.tagName === 'LABEL' ? (el as HTMLLabelElement).control : null) as HTMLInputElement | null;
      const box = ctl ?? h;
      const checked = 'checked' in box && (box.type === 'checkbox' || box.type === 'radio') ? box.checked : box.getAttribute('aria-checked') !== null ? box.getAttribute('aria-checked') === 'true' : null;
      const det = el.closest('details');
      return { checked, expanded: h.getAttribute('aria-expanded'), selected: h.getAttribute('aria-selected'), open: det ? det.open : null, value: 'value' in h ? String(h.value) : null };
    }, undefined, { timeout: 1500 })
    .catch(() => ({ checked: null, expanded: null, selected: null, open: null, value: null }));
}

export type InteractResult = {
  outcome: Outcome; reason: string; target: string; action: InteractAction; method: string; methods_tried: { method: string; delivered: boolean; effect: string; error?: string }[];
  lifecycle?: ActionRecord;
  reach: Omit<ReachResult, 'found'>; transition: { from: string; to: string; navigated: boolean; changed: boolean }; duration_ms: number;
  element?: ResolvedElement; before?: PageState; after?: PageState; policy?: string;
};
type InteractOpts = { value?: string; approved?: boolean; timeout_ms?: number; st?: NavState; verify_ms?: number; session?: string; replace?: boolean; policy?: Policy; area?: string };
type InteractCtx = { element?: ResolvedElement; policy?: string };

/** Check the element that will really receive the action: permitted interaction area, then policy. */
function gate(el: ResolvedElement | undefined, action: InteractAction, opts: InteractOpts, ctx: InteractCtx): string {
  ctx.element = el;
  if (!el) return opts.policy === 'autonomous' ? 'policy: the target element could not be inspected, so it is not used autonomously' : '';
  if (opts.area && !sameArea(el.region, opts.area)) return `outside the permitted interaction area: "${el.name}" is in ${el.region}; this step may act only in ${opts.area}`;
  const v = policyViolation(el, opts.policy ?? 'operator');
  if (!v || (action === 'fill' && v.kind !== 'account')) return '';
  ctx.policy = v.kind;
  if (v.approvable) {
    if (opts.approved) return '';
    throw new ApiError(409, 'approval_required', `${v.reason}; approval required`, { element: el });
  }
  return `policy (${v.kind}): ${v.reason}; outside autonomous execution`;
}

const verdictOf = (o: Outcome): Verdict => (o === 'completed' || o === 'no_action_needed' || o === 'reached' ? 'verified' : o === 'unknown' ? 'unknown' : o === 'blocked' ? 'blocked' : 'failed');

/** Interact, recording the resolved element and the page state before and after in the action history. */
export async function interact(page: Page, t: TargetSpec, action: InteractAction, opts: InteractOpts = {}): Promise<InteractResult> {
  const ctx: InteractCtx = {};
  const before = await pageState(page).catch(() => undefined);
  const r = await interactCore(page, t, action, opts, ctx);
  const after = await pageState(page).catch(() => undefined);
  Object.assign(r, { element: ctx.element, before, after, ...(ctx.policy ? { policy: ctx.policy } : {}) });
  if (r.lifecycle) {
    Object.assign(r.lifecycle, { element: ctx.element, before: brief(before), after: brief(after), verdict: verdictOf(r.outcome), ...(ctx.policy ? { policy: ctx.policy } : {}) });
    if (opts.st) update(opts.st, {});
  }
  return r;
}

/** Attach a verdict (or other evidence) to a recorded action, e.g. after a skill checked its postcondition. */
export function annotateAction(s: Session, id: string, patch: Partial<ActionRecord>) {
  const st = stateOf(s);
  const a = (st.actions ?? []).find((x) => x.id === id);
  if (a) {
    Object.assign(a, patch);
    update(st, {});
  }
}

const RICH_EDITORS: [string, string][] = [['ace', '.ace_editor'], ['monaco', '.monaco-editor'], ['codemirror6', '.cm-editor'], ['codemirror5', '.CodeMirror']];

/** The rich code editor that is, or contains, the first element matching `css` (null when it is not inside one). */
async function codeEditorAt(page: Page, css: string): Promise<{ type: string; index: number } | null> {
  const h = await page.locator(css).first().elementHandle({ timeout: 1500 }).catch(() => null);
  if (!h) return null;
  try {
    for (const [type, sel] of RICH_EDITORS) {
      const eds = page.locator(sel).filter({ visible: true });
      const n = await eds.count().catch(() => 0);
      for (let i = 0; i < n; i++) {
        if (await eds.nth(i).evaluate((e, x) => e === x || e.contains(x as Node), h).catch(() => false)) return { type, index: i };
      }
    }
    return null;
  } finally {
    await h.dispose().catch(() => {});
  }
}

async function fillCodeEditor(page: Page, ed: { type: string; index: number }, value: string, o: { st?: NavState; replace?: boolean; desc: string; t0: number; refuse?: string }): Promise<InteractResult> {
  const fp0 = await fingerprint(page);
  const lifecycle = beginAction(o.st, 'fill', o.desc);
  let outcome: Outcome = 'failed', reason = '', method = 'none';
  try {
    if (o.refuse) throw new ApiError(403, 'refused', o.refuse);
    const r = await setEditor(page, value, ed, { replace: o.replace });
    method = `editor:${r.strategy}`;
    outcome = r.verified ? 'completed' : r.locked ? 'blocked' : 'failed';
    reason = r.verified ? `${ed.type} editor holds the value (verified by read-back${r.replaced ? '; previous content replaced' : ''})` : r.locked ? 'the editor is read-only' : `editor content did not verify: ${r.mismatch ?? ''}`;
  } catch (e) {
    const code = (e as ApiError).code;
    outcome = code === 'replace_not_authorized' || code === 'refused' ? 'blocked' : 'failed';
    reason = `${code ?? 'error'}: ${(e as Error).message}`.slice(0, 300);
  }
  settleAction(o.st, lifecycle, outcome === 'completed' ? 'verified' : 'failed', reason);
  const fp1 = await fingerprint(page);
  return {
    lifecycle, outcome, reason, target: o.desc, action: 'fill', method, methods_tried: [{ method, delivered: outcome === 'completed', effect: reason }],
    reach: { outcome: 'reached', reason: `${ed.type} code editor #${ed.index}` } as InteractResult['reach'],
    transition: { from: fp0.url, to: fp1.url, navigated: fp1.url !== fp0.url, changed: fp1.url !== fp0.url || fp1.hash !== fp0.hash }, duration_ms: ms(o.t0),
  };
}

async function interactCore(page: Page, t: TargetSpec, action: InteractAction, opts: InteractOpts, ctx: InteractCtx): Promise<InteractResult> {
  const t0 = now();
  const desc = t.name ?? t.text ?? t.css ?? '?';
  // A code editor (Ace, Monaco, CodeMirror) keeps a hidden input under its rendered text layer, so a plain fill is
  // always "obscured": write through the verified editor writer instead (existing code is preserved unless
  // replacement is authorized).
  if (action === 'fill' && t.css && opts.value !== undefined) {
    const ed = await codeEditorAt(page, t.css);
    if (ed) {
      const why = gate(await resolveElement(page.locator(t.css).first()).catch(() => undefined), action, opts, ctx);
      if (why) return fillCodeEditor(page, ed, opts.value, { ...opts, desc, t0, refuse: why });
      return fillCodeEditor(page, ed, opts.value, { ...opts, desc, t0 });
    }
  }
  if (!opts.approved && (action === 'click' || action === 'tab') && isIrreversible(desc)) throw new ApiError(409, 'approval_required', `"${desc}" looks irreversible; approval required`);
  const r = await reach(page, t, { timeout_ms: opts.timeout_ms ?? 30000, st: opts.st });
  const { found, ...reachOut } = r;
  const fp0 = await fingerprint(page);
  const lifecycle = beginAction(opts.st, action, desc);
  const appearMs = Math.max(500, Math.min(opts.verify_ms ?? 4000, 30000));
  let reactionMs: number | undefined;
  const res = (outcome: Outcome, reason: string, method: string, tried: InteractResult['methods_tried'], fp1?: Fingerprint): InteractResult => {
    settleAction(opts.st, lifecycle, outcome === 'completed' || outcome === 'no_action_needed' ? 'verified' : outcome === 'unknown' ? 'unknown' : 'failed', reason, reactionMs);
    return {
    lifecycle, outcome, reason, target: desc, action, method, methods_tried: tried, reach: reachOut,
    transition: { from: fp0.url, to: fp1?.url ?? fp0.url, navigated: !!fp1 && fp1.url !== fp0.url, changed: !!fp1 && (fp1.url !== fp0.url || fp1.hash !== fp0.hash || fp1.nodes !== fp0.nodes) }, duration_ms: ms(t0),
    };
  };
  if (r.outcome === 'not_found' || r.outcome === 'blocked' || r.outcome === 'unknown') return res(r.outcome, r.reason, 'none', []);
  if (r.via === 'visual' && r.visual) {
    if (opts.policy === 'autonomous') return res('blocked', 'policy: an OCR-only target cannot be inspected, so it is not clicked autonomously', 'none', []);
    // Only on-screen: verify what is under the fresh coordinates, then use a real mouse click.
    const fresh = await visualLocate(page, t.text ?? t.name ?? '');
    if (!fresh) return res('failed', 'the visual target disappeared before the click', 'visual', []);
    await page.mouse.click(fresh.x, fresh.y);
    await settle(page, 1500);
    const fp1 = await fingerprint(page);
    const changed = fp1.url !== fp0.url || fp1.hash !== fp0.hash;
    return res(changed ? 'completed' : 'unknown', changed ? 'clicked at fresh OCR coordinates; the page changed' : 'clicked at fresh OCR coordinates; no visible change', 'visual', [{ method: 'visual', delivered: true, effect: changed ? 'page changed' : 'none' }], fp1);
  }
  if (!found) return res('not_found', 'target vanished after reaching it', 'none', []);
  if (found.disabled) return res('blocked', 'the element is disabled on the page', 'none', []);
  const loc = found.locator;
  // pin the resolved element: its state after the action is read from it, not from a re-resolved selector
  const pin = await loc.elementHandle({ timeout: 1500 }).catch(() => null);
  const refusal = gate(await resolveElement(loc).catch(() => undefined), action, opts, ctx);
  if (refusal) return res('blocked', refusal, 'none', []);
  const s0 = await elementState(loc);
  const local0 = await localState(loc);
  actionPre.set(lifecycle.id, { fp: fp0, local: local0, url: fp0.url, target: t, session: opts.session ?? 'default' });
  if (actionPre.size > 60) actionPre.delete(actionPre.keys().next().value as string);
  // Already in the desired state: nothing to do (never toggle it back).
  if (action === 'check' && s0.checked === true) return res('no_action_needed', 'already checked', 'none', []);
  if (action === 'uncheck' && s0.checked === false) return res('no_action_needed', 'already unchecked', 'none', []);
  if (action === 'expand' && (s0.expanded === 'true' || s0.open === true)) return res('no_action_needed', 'already expanded', 'none', []);
  if (action === 'tab' && s0.selected === 'true') return res('no_action_needed', 'tab already selected', 'none', []);
  if (action === 'fill') {
    // Fill a text input and verify its value; on mismatch clear it and type through the keyboard instead.
    if (opts.value === undefined) throw new ApiError(422, 'invalid_request', 'value is required for fill');
    const want = opts.value;
    const tried: InteractResult['methods_tried'] = [];
    const readVal = () => loc.inputValue({ timeout: 1500 }).catch(() => null);
    if ((await readVal()) === want) return res('no_action_needed', 'the input already holds this value', 'none', []);
    for (const [name, run] of [
      ['fill', () => loc.fill(want, { timeout: 3000 })],
      ['keyboard', async () => { await loc.click({ timeout: 3000 }); await page.keyboard.press(`${process.platform === 'darwin' ? 'Meta' : 'Control'}+A`); await page.keyboard.press('Backspace'); await page.keyboard.insertText(want); }],
    ] as [string, () => Promise<void>][]) {
      let err = '';
      try { await run(); } catch (e) { err = (e as Error).message.split('\n')[0].slice(0, 200); }
      const got = await readVal();
      tried.push({ method: name, delivered: !err, effect: `value=${JSON.stringify(got)}`, ...(err ? { error: err } : {}) });
      if (got === want) return res('completed', `input holds ${JSON.stringify(want)} (verified)`, name, tried, await fingerprint(page));
    }
    return res('failed', 'the input did not take the value', tried.at(-1)?.method ?? 'none', tried, await fingerprint(page));
  }
  if (action === 'select') {
    if (!opts.value) throw new ApiError(422, 'invalid_request', 'value is required for select');
    try {
      await loc.selectOption({ label: opts.value }, { timeout: 3000 }).catch(() => loc.selectOption(opts.value!, { timeout: 3000 }));
      const s1 = await elementState(loc);
      return res(s1.value !== s0.value ? 'completed' : 'unknown', `value ${s0.value} → ${s1.value}`, 'selectOption', [{ method: 'selectOption', delivered: true, effect: `value ${s1.value}` }], await fingerprint(page));
    } catch {
      // custom dropdown: open it, then choose the option by its visible text
      await loc.click({ timeout: 3000 }).catch(() => {});
      await settle(page, 600);
      const opt = await interact(page, { role: 'option', name: opts.value }, 'click', { approved: opts.approved, timeout_ms: 8000 }).catch(() => null);
      const ok = opt?.outcome === 'completed';
      return res(ok ? 'completed' : 'failed', ok ? 'chose the option in a custom dropdown' : 'could not choose the option', 'custom-dropdown', [{ method: 'custom-dropdown', delivered: ok, effect: opt?.reason ?? 'none' }], await fingerprint(page));
    }
  }
  const verify = async (): Promise<{ ok: boolean; effect: string; fp: Fingerprint }> => {
    if (action === 'check' || action === 'uncheck') {
      // poll the state itself: a slow re-render must not read as a failed toggle
      const want = action === 'check';
      const t1 = now();
      let st1 = await pinnedState(pin, loc);
      while (st1.checked !== want && ms(t1) < appearMs) { await sleep(100); st1 = await pinnedState(pin, loc); }
      reactionMs = Math.round(ms(t1));
      return { ok: st1.checked === want, effect: `checked=${st1.checked}`, fp: await fingerprint(page) };
    }
    const rx = await awaitReaction(page, loc, fp0, local0, appearMs);
    if (rx.changed) reactionMs = rx.first_ms;
    const fp = rx.fp;
    // After a navigation the clicked element is gone: the new page is the evidence, not the old element.
    if (fp.url !== fp0.url) return { ok: action === 'click' || action === 'tab' || action === 'expand', effect: `navigated to ${fp.url}`, fp };
    const s1 = await pinnedState(pin, loc);
    switch (action) {
      case 'expand': return { ok: s1.expanded === 'true' || s1.open === true || fp.hash !== fp0.hash, effect: `expanded=${s1.expanded} open=${s1.open}`, fp };
      case 'tab': return { ok: s1.selected === 'true' || fp.hash !== fp0.hash, effect: `selected=${s1.selected}`, fp };
      default: {
        const changed = rx.changed || s1.checked !== s0.checked || s1.expanded !== s0.expanded;
        return { ok: changed, effect: changed ? rx.effect : `no visible reaction within ${appearMs} ms`, fp };
      }
    }
  };
  const isToggle = action === 'check' || action === 'uncheck';
  // Is anything here clickable at all? A link, button, ARIA role, handler, focusable element or pointer cursor on the
  // element or up to three ancestors. Locked lesson cards are plain text in a plain box: they get one real click to be
  // sure, and when nothing changes they are reported as blocked instead of being retried with timeouts.
  const interactive = await loc.evaluate((el) => {
    // inside a label (of a hidden radio/checkbox), link, button or interactive role at any depth
    if (el.closest('a[href],button,label,summary,[role=button],[role=link],[role=radio],[role=option],[role=checkbox],[role=tab],[role=menuitem],[onclick]')) return true;
    for (let n: Element | null = el, i = 0; n && i < 4; i++, n = n.parentElement) {
      const h = n as HTMLElement;
      if (h.matches('a[href],button,input,select,textarea,summary,label,[role=button],[role=link],[role=tab],[role=checkbox],[role=radio],[role=menuitem],[role=option],[role=switch],[onclick]')) return true;
      if (h.tabIndex >= 0 && h.hasAttribute('tabindex')) return true;
      if (getComputedStyle(h).cursor === 'pointer') return true;
    }
    return false;
  }, undefined, { timeout: 1500 }).catch(() => true);
  if (!interactive && action === 'click') {
    const b = await loc.boundingBox().catch(() => null);
    if (b) await page.mouse.click(b.x + b.width / 2, b.y + b.height / 2);
    const rx = await awaitReaction(page, loc, fp0, local0, Math.min(appearMs, 1500));
    const v = rx.fp;
    if (rx.changed) { reactionMs = rx.first_ms; return res('completed', `clicked a plain element; ${rx.effect}`, 'mouse', [{ method: 'mouse', delivered: true, effect: rx.effect }], v); }
    return res('blocked', 'the element is not an interactive control (no link, button, role, handler or pointer cursor) and a real click changed nothing: likely locked or display-only', 'mouse',
      [{ method: 'mouse', delivered: true, effect: 'no visible change' }], v);
  }
  const methods: { name: string; run: () => Promise<void> }[] = [
    { name: 'locator', run: () => loc.click({ timeout: 3000 }) },
    {
      name: 'mouse',
      run: async () => {
        // Fresh coordinates; try points inside the box until one hits the element itself.
        await loc.scrollIntoViewIfNeeded({ timeout: 2000 }).catch(() => {});
        const b = await loc.boundingBox();
        if (!b) throw new Error('no bounding box');
        const pts = [[0.5, 0.5], [0.25, 0.5], [0.75, 0.5], [0.5, 0.25], [0.5, 0.75]];
        for (const [fx, fy] of pts) {
          const x = b.x + b.width * fx, y = b.y + b.height * fy;
          const hits = await loc.evaluate((el, p) => {
            const hit = document.elementFromPoint(p.x, p.y);
            // the element itself, its content, its label, or its own card (an ancestor up to three levels) counts as a hit
            let anc: Element | null = el.parentElement, near = false;
            for (let i = 0; anc && i < 3; i++, anc = anc.parentElement) if (anc === hit) near = true;
            return !!hit && (el === hit || el.contains(hit) || near || (hit.closest('label') as HTMLLabelElement | null)?.control === el);
          }, { x, y }).catch(() => false);
          if (hits) {
            await page.mouse.click(x, y);
            return;
          }
        }
        coveredBy = await loc.evaluate((el) => {
          const r = el.getBoundingClientRect();
          const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2) as HTMLElement | null;
          if (!hit) return 'nothing (outside the viewport)';
          const cls = (hit.getAttribute('class') || '').split(/\s+/).slice(0, 2).join('.');
          const lockish = /lock|disable|inactive|overlay|mask/i.test(cls + ' ' + (hit.getAttribute('aria-label') || '')) || getComputedStyle(hit).cursor === 'not-allowed';
          return `${hit.tagName.toLowerCase()}${cls ? '.' + cls : ''}${lockish ? ' (looks like a lock/overlay)' : ''}`;
        }).catch(() => 'another element');
        throw new Error(`every point of the element is covered by ${coveredBy}`);
      },
    },
    {
      name: 'label',
      run: async () => {
        const lab = loc.locator('xpath=ancestor::label').or(found.frame.locator(`label[for="${(await loc.getAttribute('id')) ?? '__none__'}"]`)).first();
        if (!(await lab.count())) throw new Error('no label');
        await lab.click({ timeout: 3000 });
      },
    },
    { name: 'keyboard', run: async () => { await loc.focus({ timeout: 2000 }); await page.keyboard.press(isToggle ? 'Space' : 'Enter'); } },
  ];
  const tried: InteractResult['methods_tried'] = [];
  let coveredBy = '';
  for (const m of methods) {
    if (m.name === 'label' && !isToggle) continue;
    const token = await armClickProbe(loc);
    let err = '';
    try {
      await m.run();
    } catch (e) {
      err = (e as Error).message.split('\n')[0].slice(0, 200);
    }
    const delivered = !err && (await probeHit(page, found.frame, token));
    const v = err ? { ok: false, effect: 'not executed', fp: fp0 } : await verify();
    tried.push({ method: m.name, delivered: delivered || v.ok, effect: v.effect, ...(err ? { error: err } : {}) });
    if (opts.st) update(opts.st, { strategy: `interact_${m.name}`, failed_interactions: opts.st.failed_interactions + (v.ok ? 0 : 1), failed_total: (opts.st.failed_total ?? 0) + (v.ok ? 0 : 1) });
    if (v.ok) {
      if (opts.st && (v.fp.url !== fp0.url || v.fp.hash !== fp0.hash)) update(opts.st, { last_transition: { from: fp0.url, to: v.fp.url, at: new Date().toISOString(), verified: true, how: `${action} ${desc} via ${m.name}` } });
      return res('completed', `${action} verified: ${v.effect}`, m.name, tried, v.fp);
    }
    // The click reached the element but nothing visible happened: pressing again could repeat a real action
    // (e.g. skip a question), so stop with "unknown" instead of trying another method.
    if (delivered && !isToggle && action === 'click') return res('unknown', `the click reached the element; no reaction within ${appearMs} ms yet (pending: settle the action later; not a failure)`, m.name, tried, v.fp);
  }
  if (coveredBy && !tried.some((x) => x.delivered)) {
    // Nothing could reach the element: the page itself keeps it covered (typically a locked lesson). Report the block.
    return res('blocked', `the page keeps the element covered by ${coveredBy}; no click reached it`, 'none', tried, await fingerprint(page));
  }
  return res('failed', `no interaction method produced the expected effect (${tried.map((x) => `${x.method}: ${x.error ?? x.effect}`).join('; ')})`, tried.at(-1)?.method ?? 'none', tried, await fingerprint(page));
}

// ---------------- ADVANCE (find the forward control and verify the transition) ----------------

// Whole-label match. Padding is whitespace/punctuation/symbols only (Unicode-aware: Arabic letters are letters, so an
// Arabic label must match as a whole, not by containing a forward word). Starting something (a review, a test, a
// restart) is never "forward": no start/begin words here.
const forwardRe = /^[\s\p{P}\p{S}]*((go|continue|move on|proceed) to (the )?)?(next|continue|next (question|lesson|exercise|page|chapter|step|section)|go to next|proceed|review|summary|次へ|次の(問題|レッスン|章|ページ)|つぎへ|続ける|進む|التالي|التالى|استمر|متابعة|(الانتقال|انتقل) إلى [^\n]{1,40}|الدرس التالي|السؤال التالي)[\s\p{P}\p{S}]*$/iu;
// Restarting or resetting is never forward either (it can discard progress).
const restartRe = /\b(restart|start over|start again|from the (beginning|start)|reset|retry|try again|redo)\b|من البداية|من جديد|أعد|إعادة|اعادة|やり直|最初から/i;
// Going back is never "forward".
const backRe = /\b(back|previous|return)\b|السابق|العودة|الرجوع|ارجع|戻る|前へ/i;

// The same vocabulary as a single pattern, for the bounded search in advance.
const forwardPattern = '^[\\s\\p{P}\\p{S}]*((go|continue|move on|proceed) to (the )?)?(next|continue|next (question|lesson|exercise|page|chapter|step|section)|go to next|proceed|review|summary|次へ|次の(問題|レッスン|章|ページ)|つぎへ|続ける|進む|التالي|التالى|استمر|متابعة|(الانتقال|انتقل) إلى [^\\n]{1,40}|الدرس التالي|السؤال التالي)[\\s\\p{P}\\p{S}]*$';

// Advancing never starts or submits a test: those controls are left to the user.
const assessmentRe = /\b(test|exam|quiz|assessment)\b|テスト|試験|اختبار|امتحان/i;

export async function discoverForward(page: Page): Promise<{ name: string; role: string }[]> {
  const out: { name: string; role: string }[] = [];
  for (const role of ['button', 'link'] as const) {
    const all = page.getByRole(role);
    const n = Math.min(await all.count().catch(() => 0), 200);
    for (let i = 0; i < n; i++) {
      const name = ((await all.nth(i).getAttribute('aria-label').catch(() => null)) ?? (await all.nth(i).innerText().catch(() => ''))).trim();
      if (!name || !forwardRe.test(name) || backRe.test(name) || restartRe.test(name) || assessmentRe.test(name) || isIrreversible(name) || out.some((o) => o.name === name)) continue;
      // A forward control the page has disabled (e.g. "Next" until an in-lesson question is answered) is not a way
      // forward; another enabled route (e.g. "go to the next lesson") is taken instead.
      const disabled = await all.nth(i).evaluate((el) => (el as HTMLButtonElement).disabled === true || el.getAttribute('aria-disabled') === 'true', undefined, { timeout: 1000 }).catch(() => false);
      if (!disabled) out.push({ name, role });
    }
  }
  return out;
}

// ---------------- listeners (learning) ----------------

/** What a recorder learns from one engine operation: the context before it, the request, and the observed result. */
export type NavEvent = {
  session: string; op: string; body: Record<string, unknown>; out: Record<string, unknown>;
  url_before: string; url_after: string; context: { page_kind: string; containers: string[]; fixed: string[]; overlays: string[]; editors: number } | null;
};
export type NavListener = { wants(session: string): boolean; record(e: NavEvent): void };
export const navListeners: NavListener[] = [];

// ---------------- HTTP op ----------------

type Body = { session?: string; replace?: boolean; policy?: Policy; area?: string; op: 'inspect' | 'reach' | 'interact' | 'advance' | 'state' | 'describe' | 'settle'; nth?: number; action_id?: string; verify_ms?: number; target?: TargetSpec; action?: InteractAction; value?: string; approved?: boolean; timeout_ms?: number; visual?: boolean; task_state?: string };

export async function nav(rt: BrowserRuntime, body: Body) {
  const s = await rt.session(body.session);
  const st = stateOf(s);
  if (body.op === 'state') return { state: st };
  if (body.op === 'settle') {
    // Re-check an action whose reaction was not seen yet. Only evidence changes its state; time alone never fails it.
    const a = (st.actions ?? []).find((x) => x.id === body.action_id);
    if (!a) throw new ApiError(404, 'no_action', `no action ${body.action_id}`);
    const pre = actionPre.get(a.id);
    if (a.state === 'verified' || a.state === 'failed' || !pre) return { action: a, state: st };
    const page = s.page;
    let loc: Locator | null = null;
    if (page.url() === pre.url) {
      const f = await discover(page, pre.target).catch(() => null);
      loc = f?.locator ?? null;
    }
    const rx = await awaitReaction(page, loc, pre.fp, pre.local, Math.max(500, Math.min(body.timeout_ms ?? 5000, 30000)));
    if (rx.changed) settleAction(st, a, 'verified', `late reaction: ${rx.effect}`, Math.round(Date.now() - Date.parse(a.started_at)));
    if (rx.changed) a.late = true;
    return { action: a, state: st };
  }
  if (body.op === 'describe') {
    // Diagnostics: what an element really is (tag, classes, attributes, ancestors, markup) — read-only.
    const t = body.target ?? {};
    const out: Record<string, unknown>[] = [];
    for (const frame of s.page.frames()) {
      for (const loc of candidates(frame, t)) {
        const n = Math.min(await loc.count().catch(() => 0), 8);
        for (let i = 0; i < n && out.length < 8; i++) {
          const d = await loc.nth(i).evaluate((el) => {
            const h = el as HTMLElement;
            const r = h.getBoundingClientRect();
            const cs = getComputedStyle(h);
            const chain: string[] = [];
            for (let p: HTMLElement | null = h; p && chain.length < 7; p = p.parentElement) chain.push(`${p.tagName.toLowerCase()}${p.id ? '#' + p.id : ''}${typeof p.className === 'string' && p.className ? '.' + p.className.trim().split(/\s+/).slice(0, 3).join('.') : ''}`);
            const attrs: Record<string, string> = {};
            for (const a of Array.from(h.attributes).slice(0, 16)) attrs[a.name] = a.value.slice(0, 120);
            const inputs = Array.from(h.querySelectorAll('textarea,input,[contenteditable],.ace_editor,.monaco-editor,.CodeMirror,.cm-editor')).slice(0, 8)
              .map((x) => `${x.tagName.toLowerCase()}${typeof (x as HTMLElement).className === 'string' && (x as HTMLElement).className ? '.' + (x as HTMLElement).className.trim().split(/\s+/).slice(0, 3).join('.') : ''}${x.getAttribute('contenteditable') ? '[contenteditable]' : ''}${(x as HTMLInputElement).readOnly ? '[readonly]' : ''}`);
            return { tag: h.tagName.toLowerCase(), attrs, chain, box: { x: Math.round(r.x), y: Math.round(r.y), w: Math.round(r.width), h: Math.round(r.height) },
              display: cs.display, visibility: cs.visibility, pointer_events: cs.pointerEvents, text: (h.innerText || '').slice(0, 300), inputs, html: h.outerHTML.slice(0, 1200) };
          }).catch((e) => ({ error: String(e).slice(0, 200) }));
          out.push({ frame: frame === s.page.mainFrame() ? 'main' : frame.url(), index: i, ...d });
        }
      }
    }
    return { url: s.page.url(), matches: out };
  }
  if (body.op === 'inspect') {
    const insp = await inspect(s.page);
    update(st, { page: insp.url, page_kind: insp.page_kind, phase: 'observe' });
    return { inspection: insp, state: st };
  }
  const t = body.target ?? {};
  if (body.op !== 'advance' && !t.text && !t.name && !t.css && !t.role && !t.pattern) throw new ApiError(422, 'invalid_request', 'target needs text, name, role, css or pattern');
  return rt.enqueue(s, async () => {
    rt.current = { action: `nav.${body.op}`, strategy: '', wait: '', startedAt: Date.now() };
    const t0 = now();
    // Per-operation fields start fresh, so the dashboard never shows a previous operation's strategy or failures.
    update(st, { task_state: body.task_state ?? 'running', outcome: '', recovery: '', strategy: '', target: JSON.stringify(t).slice(0, 120), failed_interactions: 0 });
    const listening = navListeners.filter((l) => l.wants(s.id));
    const urlAtStart = s.page.url();
    let context: NavEvent['context'] = null;
    if (listening.length) {
      const i = await inspect(s.page).catch(() => null);
      if (i) context = { page_kind: i.page_kind, containers: i.containers.map((c) => c.label), fixed: i.fixed.map((f) => f.label), overlays: i.overlays.map((o) => o.label), editors: 0 };
      if (context) context.editors = await s.page.locator('.monaco-editor,.cm-editor,.CodeMirror,.ace_editor,textarea').count().catch(() => 0);
    }
    try {
      const exec = async (): Promise<Record<string, unknown>> => {
        const page = s.page;
        const urlBefore = page.url();
        let out: Record<string, unknown>;
        if (body.op === 'reach') {
          const r = await reach(page, t, { timeout_ms: body.timeout_ms, visual: body.visual, st });
          const { found, ...rest } = r;
          out = { ...rest, box: found?.box ?? null, matches: found?.matches ?? 0, element: found?.desc ?? '', obscured_by: found?.obscured_by ?? '', disabled: found?.disabled ?? false };
          update(st, { outcome: r.outcome, phase: 'verify' });
        } else if (body.op === 'interact') {
          const r = await interact(page, t, body.action ?? 'click', { value: body.value, approved: body.approved, timeout_ms: body.timeout_ms, st, verify_ms: body.verify_ms, session: s.id, replace: body.replace === true, policy: body.policy, area: body.area });
          out = r;
          update(st, { outcome: r.outcome, phase: 'verify' });
        } else {
          // advance: discover forward controls (no fixed selector), reach the best one, click, verify the transition.
          const here = await inspect(page).catch(() => null);
          if (here?.page_kind === 'login') {
            update(st, { outcome: 'blocked', phase: 'verify' });
            return { outcome: 'blocked', reason: `the page asks for sign-in (${here.url}); sign-in is left to the user`, candidates: [] };
          }
          let cands = await discoverForward(page);
          if (cands.length === 0) {
            // Forward controls often sit at the end of a lazily rendered or nested region: one bounded search for any of them.
            const r = await reach(page, { pattern: forwardPattern, enabled: true }, { timeout_ms: Math.min(body.timeout_ms ?? 30000, 30000), visual: false, st });
            if (r.outcome === 'reached' || r.outcome === 'no_action_needed') cands = await discoverForward(page);
          }
          if (cands.length === 0) {
            update(st, { outcome: 'not_found', phase: 'verify' });
            out = { outcome: 'not_found', reason: 'no forward control (next/continue) on this page', candidates: [] };
          } else {
            const c = cands[0];
            const r = await interact(page, { role: c.role, name: c.name, exact: true }, 'click', { approved: body.approved, timeout_ms: body.timeout_ms, st, policy: body.policy, area: body.area });
            out = { ...r, candidates: cands };
            update(st, { outcome: r.outcome, phase: 'verify' });
          }
        }
        rt.record({ at: new Date().toISOString(), action: `nav.${body.op}`, target: JSON.stringify(t).slice(0, 120), strategy: st.strategy, ok: ['reached', 'completed', 'no_action_needed'].includes(String(out.outcome)),
          detail: String(out.reason ?? '').slice(0, 300), url_before: urlBefore, url_after: page.url(), navigated: page.url() !== urlBefore, duration_ms: ms(t0) });
        return out;
      };
      let out: Record<string, unknown>;
      try {
        out = await exec();
      } catch (err) {
        // Crash recovery: a crashed tab or a lost browser connection is recovered (same session, last URL) and the
        // operation runs once more. An approval request or a real failure is passed through unchanged.
        const e = classify(err);
        if (!['page_crashed', 'browser_disconnected'].includes(e.code)) throw err;
        update(st, { recovery: `recovered from ${e.code}; retrying once`, phase: 'recover' });
        s.crashed = true;
        await rt.session(s.id);
        out = { ...(await exec()), recovered_from: e.code };
      }
      rt.metrics.observe(`nav.${body.op}`, ms(t0), ['reached', 'completed', 'no_action_needed'].includes(String(out.outcome)));
      for (const l of listening) {
        try {
          l.record({ session: s.id, op: body.op, body: body as unknown as Record<string, unknown>, out, url_before: urlAtStart, url_after: s.page.url(), context });
        } catch {}
      }
      const sc = st.history.at(-1);
      if (sc?.container) update(st, { container: sc.container });
      const cur = await inspect(s.page).catch(() => null);
      if (cur) {
        const c = cur.containers.find((x) => x.label === st.container) ?? cur.containers[0];
        update(st, { page: cur.url, page_kind: cur.page_kind, scroll: c ? { top: c.top, height: c.height, client: c.client } : st.scroll });
      }
      return { ...out, state: st };
    } finally {
      update(st, { task_state: body.task_state ?? 'idle' });
      rt.current = undefined;
      rt.lastActionMs = ms(t0);
    }
  });
}
