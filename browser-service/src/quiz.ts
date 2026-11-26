// Assessments: reading a test question and selecting an answer through the platform's own controls. The reader and
// the chooser only ever describe what the page shows — the question text, the options with their real labels, which
// one is currently selected, and the button that moves on. Nothing here decides what the right answer is.
import type { Page } from 'playwright';
import type { BrowserRuntime } from './runtime.ts';
import { ApiError, ms, now } from './util.ts';

type Body = { session?: string; op?: 'state' | 'choose' | 'advance' | 'start'; option?: string; index?: number; settle_ms?: number };

const sleep = (n: number) => new Promise((r) => setTimeout(r, n));

const READ = (tag: string) => {
  const norm = (v: string | null | undefined) => (v ?? '').replace(/\s+/g, ' ').trim();
  const shown = (el: Element) => {
    const r = (el as HTMLElement).getBoundingClientRect();
    if (r.width <= 0 || r.height <= 0) return false;
    // @ts-ignore Chromium's checkVisibility
    if ((el as HTMLElement).checkVisibility && !(el as HTMLElement).checkVisibility({ checkOpacity: true, checkVisibilityCSS: true })) return false;
    return !el.closest('[aria-hidden="true"],[hidden]');
  };
  const radios = Array.from(document.querySelectorAll('input[type=radio]')) as HTMLInputElement[];
  const options = radios.map((r, i) => {
    const label = (r.labels?.[0] as HTMLElement | null) ?? (r.closest('label') as HTMLElement | null);
    if (label) label.setAttribute('data-apex-quiz-option', `${tag}-${i}`);
    r.setAttribute('data-apex-quiz-input', `${tag}-${i}`);
    const raw = norm(label?.innerText || r.getAttribute('label') || '');
    const m = raw.match(/^\s*(\d+)\s*([\s\S]*)$/);
    return {
      index: i, label: raw, text: m ? m[2]!.trim() : raw, number: m ? Number(m[1]) : null,
      selected: r.checked === true, disabled: r.disabled === true,
      selector: `[data-apex-quiz-option="${tag}-${i}"]`, input: `[data-apex-quiz-input="${tag}-${i}"]`,
    };
  });
  const buttons = Array.from(document.querySelectorAll('button,[role=button]')).filter(shown) as HTMLElement[];
  const byText = (re: RegExp) => buttons.find((b) => re.test(norm(b.innerText)));
  for (const [name, b] of [
    ['advance', byText(/^(السؤال التالي|التالي|إجابة|تأكيد|أرسل|إرسال|عرض النتائج|إنهاء|انهاء)$/i)],
    ['start', byText(/^(ابدأ|بدء|start)$/i)],
  ] as [string, HTMLElement | undefined][]) {
    if (b) b.setAttribute('data-apex-quiz-button', name);
  }
  // The question is the text between the progress marker and the first option.
  const main = (document.querySelector('main') ?? document.body) as HTMLElement;
  let question = '';
  const lines = (main.innerText || '').split('\n').map((l) => l.trim()).filter(Boolean);
  const marker = lines.findIndex((l) => /^(?:سؤال|question)\s*\d+/i.test(l));
  const firstOption = options.length > 0 ? lines.findIndex((l) => norm(l).startsWith(String(options[0]!.number ?? ''))) : -1;
  if (marker >= 0) question = lines.slice(marker, firstOption > marker ? firstOption : marker + 4).join('\n');
  const progress = (main.innerText || '').match(/(?:سؤال|question)\s*(\d+)\s*(?:من|\/|of)\s*(\d+)/i);
  const hasEditor = !!document.querySelector('.ace_editor,.monaco-editor,.cm-editor,textarea[aria-label]');
  const resultText = norm(main.innerText).slice(0, 400);
  return {
    options, question, has_editor: hasEditor,
    progress: progress ? { current: Number(progress[1]), total: Number(progress[2]) } : null,
    buttons: {
      advance: !!document.querySelector('[data-apex-quiz-button="advance"]'),
      start: !!document.querySelector('[data-apex-quiz-button="start"]'),
      advance_text: norm(document.querySelector('[data-apex-quiz-button="advance"]')?.textContent || ''),
      start_text: norm(document.querySelector('[data-apex-quiz-button="start"]')?.textContent || ''),
    },
    text: resultText,
    url: location.href,
  };
};

export async function quiz(rt: BrowserRuntime, body: Body) {
  const t0 = now();
  const s = await rt.session(body.session);
  const page: Page = s.page;
  const settle = Math.max(100, Math.min(3000, body.settle_ms ?? 300));
  const op = body.op ?? 'state';
  const tag = 'q' + Math.random().toString(36).slice(2, 8);
  const read = async () => (await page.evaluate(READ, tag)) as any;

  if (op === 'state') {
    const st = await read();
    return { ...st, duration_ms: ms(t0) };
  }

  if (op === 'start' || op === 'advance') {
    const btn = page.locator(`[data-apex-quiz-button="${op}"]`).first();
    if ((await btn.count()) === 0) throw new ApiError(404, 'not_found', `no ${op} control is visible on this screen`);
    if (await btn.isDisabled()) throw new ApiError(409, 'disabled', `the ${op} control is disabled`);
    const before = (await read()).text;
    try {
      await btn.click({ timeout: 5000 });
    } catch {
      await btn.evaluate((el) => (el as HTMLElement).click());
    }
    await sleep(settle);
    const after = await read();
    const changed = after.text !== before || (after.question || '') !== '';
    rt.record({ at: new Date().toISOString(), action: op, target: op, strategy: 'quiz', ok: changed, detail: changed ? 'screen advanced' : 'no visible change', url_before: page.url(), url_after: page.url(), navigated: false, duration_ms: ms(t0) });
    return { op, changed, state: after, duration_ms: ms(t0) };
  }

  // choose: pick one option through its own label, then read the selection back — a click is not a selection until the
  // platform's control says so.
  const st = await read();
  if (!st.options?.length) throw new ApiError(404, 'not_found', 'this screen shows no answer options');
  const want = String(body.option ?? '').trim();
  let target = typeof body.index === 'number' ? st.options[body.index] : undefined;
  if (!target && want) {
    const matches = st.options.filter((o: any) => o.text === want || o.label === want);
    target = matches.length === 1 ? matches[0] : undefined;
    if (!target) throw new ApiError(matches.length > 1 ? 409 : 404, matches.length > 1 ? 'ambiguous' : 'not_found', `no single option matches "${want}"`);
  }
  if (!target) throw new ApiError(422, 'invalid_request', 'choose needs an option text or index');
  if (target.disabled) throw new ApiError(409, 'disabled', 'that option is disabled');
  const label = page.locator(target.selector).first();
  const attempts: string[] = [];
  for (const [name, run] of [
    ['label click', async () => void (await label.click({ timeout: 4000 }))],
    ['label activation', async () => void (await label.evaluate((el) => (el as HTMLElement).click()))],
    ['input click', async () => void (await page.locator(target.input).first().click({ timeout: 2000, force: true }))],
  ] as [string, () => Promise<void>][]) {
    await run().catch(() => {});
    await sleep(settle);
    const now = await read();
    const picked = (now.options ?? []).find((o: any) => o.index === target.index);
    const anySelected = (now.options ?? []).some((o: any) => o.selected);
    attempts.push(`${name}: ${picked?.selected ? 'selected' : anySelected ? 'other selected' : 'not selected'}`);
    if (picked?.selected) {
      rt.record({ at: new Date().toISOString(), action: 'choose', target: target.text, strategy: name, ok: true, detail: 'option selected and verified', url_before: page.url(), url_after: page.url(), navigated: false, duration_ms: ms(t0) });
      return { op: 'choose', verified: true, chosen: { index: target.index, text: target.text }, attempts, state: now, duration_ms: ms(t0) };
    }
  }
  rt.record({ at: new Date().toISOString(), action: 'choose', target: target.text, strategy: attempts.join('; '), ok: false, detail: 'selection could not be verified', url_before: page.url(), url_after: page.url(), navigated: false, duration_ms: ms(t0) });
  return { op: 'choose', verified: false, chosen: { index: target.index, text: target.text }, attempts, state: await read(), duration_ms: ms(t0) };
}
