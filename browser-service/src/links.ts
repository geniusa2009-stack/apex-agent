// Link and control discovery: the page's own navigation, read as data. The agent decides where to go from what the
// page actually offers (next lesson, chapter list, review, exercise cards) instead of relying on one hard-coded label.
import type { BrowserRuntime } from './runtime.ts';
import { ms, now } from './util.ts';

type Body = { session?: string; pattern?: string; origin_only?: boolean; limit?: number; include_buttons?: boolean };

export async function links(rt: BrowserRuntime, body: Body) {
  const t0 = now();
  const s = await rt.session(body.session);
  const limit = Math.max(1, Math.min(500, body.limit ?? 200));
  const pattern = (body.pattern ?? '').slice(0, 300);
  const found = await s.page.evaluate(
    ({ limit, pattern, originOnly, includeButtons }) => {
      const norm = (v: string | null | undefined) => (v ?? '').replace(/\s+/g, ' ').trim();
      const visible = (el: Element) => {
        const r = (el as HTMLElement).getBoundingClientRect();
        if (r.width <= 0 || r.height <= 0) return false;
        // @ts-ignore Chromium's checkVisibility
        if ((el as HTMLElement).checkVisibility && !(el as HTMLElement).checkVisibility({ checkOpacity: true, checkVisibilityCSS: true })) return false;
        return !el.closest('[aria-hidden="true"],[hidden]');
      };
      let re: RegExp | null = null;
      if (pattern) {
        try {
          re = new RegExp(pattern, 'i');
        } catch {
          re = null;
        }
      }
      const items: Record<string, unknown>[] = [];
      const anchors = Array.from(document.querySelectorAll('a[href]')) as HTMLAnchorElement[];
      for (const a of anchors) {
        if (!visible(a)) continue;
        const text = norm(a.innerText || a.getAttribute('aria-label'));
        if (!text && !a.getAttribute('href')) continue;
        if (re && !re.test(text) && !re.test(a.href)) continue;
        if (originOnly && new URL(a.href).origin !== location.origin) continue;
        const r = a.getBoundingClientRect();
        items.push({ kind: 'link', text: text.slice(0, 160), href: a.href, in_view: r.top >= 0 && r.bottom <= innerHeight, y: Math.round(r.top + scrollY) });
        if (items.length >= limit) break;
      }
      if (includeButtons) {
        const buttons = Array.from(document.querySelectorAll('button,[role=button]')) as HTMLElement[];
        for (const b of buttons) {
          if (!visible(b)) continue;
          const text = norm(b.innerText || b.getAttribute('aria-label'));
          if (!text) continue;
          if (re && !re.test(text)) continue;
          const disabled = (b as HTMLButtonElement).disabled === true || b.getAttribute('aria-disabled') === 'true';
          if (disabled) continue;
          items.push({ kind: 'button', text: text.slice(0, 160), disabled: false });
          if (items.length >= limit) break;
        }
      }
      return { items, url: location.href, title: document.title };
    },
    { limit, pattern, originOnly: body.origin_only !== false, includeButtons: body.include_buttons !== false },
  );
  rt.metrics.observe('links', ms(t0));
  return { ...found, count: found.items.length, duration_ms: ms(t0) };
}
