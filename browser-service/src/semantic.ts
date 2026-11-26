// Semantic grounding for actions: what an element really is and where it lives, what a page is, what autonomous
// execution may touch, and when a page is ready to act on.
//
// - resolveElement: the control that will actually receive the action (role, accessible name, text, destination,
//   enclosing landmark and labelled context), read from the live DOM right before acting.
// - pageState: URL, title, the visible landmarks (banner, navigation:Breadcrumb, main:…, dialog …) and the text that
//   names the page (breadcrumb, headings, aria-current, title) — used for pre/postconditions and action records.
// - policyViolation: sign-out and destructive controls need approval from an operator; in autonomous execution
//   (learned skills, forward discovery) sign-out, account management, header menus, destructive, progress-reset and
//   assessment controls are never touched.
// - waitReady: verified readiness instead of fixed delays — the URL is stable, the DOM is quiet, the page is of the
//   expected type and its required landmarks are present.
import type { Locator, Page } from 'playwright';
import { isIrreversible } from './util.ts';

export type ResolvedElement = { tag: string; role: string; name: string; text: string; href: string; region: string; context: string[]; in_menu: boolean };
export type PageState = { url: string; title: string; landmarks: string[]; landmark_text: string; login: boolean };
export type Policy = 'operator' | 'autonomous';

const LANDMARKS: [string, string][] = [
  ['dialog', 'dialog,[role=dialog],[role=alertdialog]'],
  ['menu', '[role=menu],[role=menubar]'],
  ['banner', 'header,[role=banner]'],
  ['navigation', 'nav,[role=navigation]'],
  ['main', 'main,[role=main]'],
  ['complementary', 'aside,[role=complementary]'],
  ['contentinfo', 'footer,[role=contentinfo]'],
];

export async function resolveElement(loc: Locator): Promise<ResolvedElement> {
  return loc.evaluate((el, LM) => {
    const byId = (id: string) => (document.getElementById(id)?.textContent ?? '').trim();
    const labelOf = (n: Element) => ((n.getAttribute('aria-label') || (n.getAttribute('aria-labelledby') || '').split(/\s+/).filter(Boolean).map(byId).join(' ')) || '').replace(/\s+/g, ' ').trim().slice(0, 40);
    const ctl = (el.closest('a[href],button,[role=button],[role=link],[role=menuitem],[role=tab],[role=option],[role=checkbox],[role=radio],input,select,textarea,summary,label') ?? el) as HTMLElement;
    const tag = ctl.tagName.toLowerCase();
    const role = ctl.getAttribute('role') || (tag === 'a' && ctl.getAttribute('href') ? 'link' : tag === 'button' ? 'button' : tag === 'input' ? (ctl as HTMLInputElement).type || 'textbox' : tag === 'select' ? 'combobox' : tag === 'textarea' ? 'textbox' : tag);
    const alt = Array.from(ctl.querySelectorAll('img[alt]')).map((i) => (i as HTMLImageElement).alt).join(' ');
    const text = (ctl.innerText || '').trim().slice(0, 300);
    const name = (labelOf(ctl) || text || alt || ctl.getAttribute('title') || (ctl as HTMLInputElement).value || '').replace(/\s+/g, ' ').trim().slice(0, 160);
    const a = ctl.closest('a[href]') as HTMLAnchorElement | null;
    let region = 'document';
    const context: string[] = [];
    let inMenu = false;
    for (let n: Element | null = ctl.parentElement; n; n = n.parentElement) {
      if (n.matches('[role=menu],[role=menubar],[role=listbox],[popover]')) inMenu = true;
      if (region === 'document') {
        for (const [k, sel] of LM) {
          if (n.matches(sel)) {
            const l = labelOf(n);
            region = l ? `${k}:${l}` : k;
            break;
          }
        }
      }
      const l = n.getAttribute('aria-label');
      if (l && context.length < 4) context.push(l.slice(0, 40));
    }
    return { tag, role, name, text, href: a ? a.href : '', region, context, in_menu: inMenu };
  }, LANDMARKS, { timeout: 2000 });
}

export async function pageState(page: Page): Promise<PageState> {
  return page.evaluate((LM) => {
    const byId = (id: string) => (document.getElementById(id)?.textContent ?? '').trim();
    const labelOf = (n: Element) => ((n.getAttribute('aria-label') || (n.getAttribute('aria-labelledby') || '').split(/\s+/).filter(Boolean).map(byId).join(' ')) || '').replace(/\s+/g, ' ').trim().slice(0, 40);
    const visible = (n: Element) => n.getClientRects().length > 0 && getComputedStyle(n).visibility !== 'hidden';
    const landmarks = new Set<string>();
    for (const [k, sel] of LM) for (const n of Array.from(document.querySelectorAll(sel))) if (visible(n)) landmarks.add(labelOf(n) ? `${k}:${labelOf(n)}` : k);
    const naming = [
      ...Array.from(document.querySelectorAll('nav[aria-label*="readcrumb" i],[aria-label*="breadcrumb" i]')),
      ...Array.from(document.querySelectorAll('h1,h2,h3')).slice(0, 12),
      ...Array.from(document.querySelectorAll('[aria-current]:not([aria-current="false"])')),
    ].filter(visible).map((n) => ((n as HTMLElement).innerText || '').replace(/\s+/g, ' ').trim()).filter(Boolean);
    const login = Array.from(document.querySelectorAll('input[type=password]')).some(visible);
    return { url: location.href, title: document.title, landmarks: [...landmarks].slice(0, 20), landmark_text: [...naming, document.title].join(' | ').slice(0, 3000), login };
  }, LANDMARKS);
}

/** A short form of a page state for action records. */
export const brief = (p?: PageState) => (p ? { url: p.url, title: p.title.slice(0, 80), landmarks: p.landmarks, naming: p.landmark_text.slice(0, 160), login: p.login } : undefined);

// Arabic terms are matched as whole words (\b does not work for Arabic): الحساب is "account" but الحسابات is
// "calculations", a chapter title.
const AR = (words: string) => new RegExp(`(?:^|[\\s\\p{P}\\p{S}])(?:${words})(?=$|[\\s\\p{P}\\p{S}])`, 'u');
const SIGNOUT = /\b(log ?out|sign ?out|log ?off)\b|ログアウト/i;
const SIGNOUT_AR = AR('تسجيل الخروج|خروج|الخروج');
const ACCOUNT = /\b(account|profile|settings|preferences|password|billing|subscription|my page)\b|マイページ|設定/i;
const ACCOUNT_AR = AR('الحساب|حسابي|حسابك|الملف الشخصي|الإعدادات|كلمة المرور');
const RESET = /\b(restart|reset|retry|try again|start over|redo)\b|ابدأ من البداية|أعد المحاولة|إعادة المحاولة|إعادة التعيين|إعادة البدء|من البداية|やり直/i;
// chapter reviews are quizzes too (QUREO: مراجعة pages hold graded questions and a start-over control)
const ASSESSMENT = /\b(test|exam|quiz|assessment|review)\b|テスト|試験|اختبار|امتحان|مراجعة/i;

export type Violation = { kind: 'sign_out' | 'destructive' | 'account' | 'reset' | 'assessment'; reason: string; approvable: boolean };

/** What the resolved element may not be used for under this policy (null = allowed). */
export function policyViolation(el: ResolvedElement, policy: Policy): Violation | null {
  const label = `${el.name} ${el.text}`.slice(0, 500);
  let path = '';
  try {
    path = el.href ? new URL(el.href).pathname : '';
  } catch {}
  const op = policy === 'operator';
  if (SIGNOUT.test(label) || SIGNOUT_AR.test(label) || /log-?out|sign-?out|logoff/i.test(path)) return { kind: 'sign_out', reason: `"${el.name}" signs out`, approvable: op };
  if (isIrreversible(label)) return { kind: 'destructive', reason: `"${el.name}" looks irreversible`, approvable: op };
  if (op) return null;
  if (ACCOUNT.test(label) || ACCOUNT_AR.test(label) || /account|profile|settings|password/i.test(path)) return { kind: 'account', reason: `"${el.name}" is account management`, approvable: false };
  if (el.region.startsWith('banner') && (el.role !== 'link' || el.in_menu)) return { kind: 'account', reason: `"${el.name}" is a header control (account and menus are outside autonomous execution)`, approvable: false };
  if (RESET.test(label)) return { kind: 'reset', reason: `"${el.name}" could reset progress`, approvable: false };
  if (ASSESSMENT.test(label) || ASSESSMENT.test(path)) return { kind: 'assessment', reason: `"${el.name}" leads to a graded assessment`, approvable: false };
  return null;
}

/** The words that name what an element leads to: the longest line that is not a number or a status badge. */
export function primaryLabel(el: Pick<ResolvedElement, 'name' | 'text'>): string {
  const lines = (el.text || el.name).split('\n').map((l) => l.trim()).filter((l) => l.length >= 2 && !/^\d+$/.test(l) && !/^(perfect|clear|done|new|completed|locked|start|\d+%)$/i.test(l));
  return lines.sort((a, b) => b.length - a.length)[0] ?? '';
}

export function sameUrl(a: string, b: string): boolean {
  try {
    const x = new URL(a), y = new URL(b);
    return x.origin === y.origin && x.pathname.replace(/\/$/, '') === y.pathname.replace(/\/$/, '') && x.search === y.search;
  } catch {
    return a === b;
  }
}

/** Two regions are the same interaction area: same landmark kind, and the same label when one was recorded. */
export function sameArea(region: string, area: string): boolean {
  const [k1, l1 = ''] = region.split(/:(.*)/s);
  const [k2, l2 = ''] = area.split(/:(.*)/s);
  return k1 === k2 && (!l2 || l1 === l2);
}

export type Readiness = { ready: boolean; reason: '' | 'sign_in' | 'wrong_page' | 'missing_landmark' | 'not_stable'; waited_ms: number; state: PageState | null };

/**
 * Wait until the page can be acted on: URL unchanged and DOM quiet across a 300 ms window, the page of an expected
 * type (path patterns) and every required landmark present. A page that settles on the wrong type is reported after
 * 1.5 s; a sign-in page at once.
 */
export async function waitReady(page: Page, want: { paths?: string[]; landmarks?: string[]; present?: () => Promise<boolean>; presentMs?: number }, timeoutMs = 8000): Promise<Readiness> {
  const t0 = Date.now();
  const obs = () => page.evaluate(() => (window as unknown as { __apexObs?: { v: number } }).__apexObs?.v ?? 0).catch(() => -1);
  let wrongSince = 0;
  let last: PageState | null = null;
  let reason: Readiness['reason'] = 'not_stable';
  while (Date.now() - t0 < timeoutMs) {
    const u1 = page.url();
    const v1 = await obs();
    await new Promise((r) => setTimeout(r, 300));
    const u2 = page.url();
    const v2 = await obs();
    last = await pageState(page).catch(() => null);
    if (!last) continue;
    const stable = u1 === u2 && v1 === v2 && last.url === u2;
    if (last.login) return { ready: false, reason: 'sign_in', waited_ms: Date.now() - t0, state: last };
    let path = '';
    try {
      path = new URL(u2).pathname;
    } catch {}
    const pathOk = !want.paths?.length || want.paths.some((p) => new RegExp(p).test(path));
    const lmOk = (want.landmarks ?? []).every((lm) => last!.landmarks.some((x) => sameArea(x, lm)));
    // the target itself: a control rendered late (a list that marks its current item after loading) is waited for;
    // one that is not in the DOM yet after presentMs is left to the engine's search (lazy and virtualised lists)
    const targetOk = !want.present || Date.now() - t0 >= (want.presentMs ?? 3000) || (await want.present().catch(() => false));
    if (stable && pathOk && lmOk && targetOk) return { ready: true, reason: '', waited_ms: Date.now() - t0, state: last };
    reason = !stable ? 'not_stable' : !pathOk ? 'wrong_page' : 'missing_landmark';
    if (stable && !pathOk) {
      wrongSince ||= Date.now();
      if (Date.now() - wrongSince >= 1500) break;
    } else wrongSince = 0;
  }
  return { ready: false, reason, waited_ms: Date.now() - t0, state: last };
}
