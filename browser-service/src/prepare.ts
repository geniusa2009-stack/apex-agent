// Page preparation: QUREO mounts most of a lesson only as the learner reaches it, so a page read from the top sees
// placeholders instead of exercises. Walking the page the way a person would — to the bottom in steps, then over any
// section that stayed empty — is what makes the later reads and clicks address real, visible elements.
import type { Page } from 'playwright';
import type { BrowserRuntime } from './runtime.ts';
import { ms, now } from './util.ts';

type Body = { session?: string; step_px?: number; max_steps?: number; settle_ms?: number };

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

export async function prepare(rt: BrowserRuntime, body: Body) {
  const t0 = now();
  const s = await rt.session(body.session);
  const page: Page = s.page;
  const stepPx = Math.max(120, Math.min(2000, body.step_px ?? 400));
  const maxSteps = Math.max(1, Math.min(200, body.max_steps ?? 120));
  const settleMs = Math.max(0, Math.min(5000, body.settle_ms ?? 250));

  await page.bringToFront().catch(() => {});
  await page.waitForLoadState('domcontentloaded', { timeout: 8000 }).catch(() => {});

  const scrollState = () =>
    page
      .evaluate((step) => {
        const before = window.scrollY;
        window.scrollBy({ top: step, behavior: 'instant' as ScrollBehavior });
        const max = Math.max(0, document.documentElement.scrollHeight - window.innerHeight);
        return { atBottom: window.scrollY + window.innerHeight >= document.documentElement.scrollHeight - 5, bottom: max, moved: window.scrollY !== before };
      }, stepPx)
      .catch(() => ({ atBottom: true, bottom: 0, moved: false }));

  // Start from the top so every section above gets its turn to mount.
  await page.evaluate(() => window.scrollTo({ top: 0, behavior: 'instant' as ScrollBehavior })).catch(() => {});
  let steps = 0;
  for (; steps < maxSteps; steps++) {
    const st = await scrollState();
    await sleep(settleMs);
    if (st.atBottom) break;
    if (!st.moved) break;
  }

  // A section that is still empty and tall enough to hold content is a placeholder that has not mounted yet.
  const emptySections = async (): Promise<number[]> =>
    page
      .evaluate(() =>
        Array.from(document.querySelectorAll('main section, section'))
          .map((sec, i) => ({ i, el: sec as HTMLElement }))
          .filter(({ el }) => {
            const text = (el.innerText ?? '').trim();
            const hasContent = !!el.querySelector('img,pre,code,video,audio,iframe,canvas,input,textarea,button');
            return !text && !hasContent && el.getBoundingClientRect().height > 50;
          })
          .map(({ i }) => i),
      )
      .catch(() => [] as number[]);

  let remounted = 0;
  for (let pass = 0; pass < 2; pass++) {
    const missing = await emptySections();
    if (missing.length === 0) break;
    for (const i of missing) {
      await page
        .evaluate((idx) => {
          const sec = Array.from(document.querySelectorAll('main section, section'))[idx] as HTMLElement | undefined;
          sec?.scrollIntoView({ block: 'center', behavior: 'instant' as ScrollBehavior });
        }, i)
        .catch(() => {});
      await sleep(Math.max(400, settleMs));
      remounted++;
    }
  }

  const editors = await page.locator('.ace_editor,.monaco-editor,.CodeMirror,.cm-editor,textarea[aria-label]').filter({ visible: true }).count().catch(() => 0);
  const after = await emptySections();
  await page.evaluate(() => window.scrollTo({ top: 0, behavior: 'instant' as ScrollBehavior })).catch(() => {});
  return {
    url: page.url(),
    title: await page.title().catch(() => ''),
    scrolled_steps: steps,
    sections_revisited: remounted,
    empty_sections: after.length,
    editors_visible: editors,
    ready: after.length === 0,
    duration_ms: ms(t0),
  };
}
