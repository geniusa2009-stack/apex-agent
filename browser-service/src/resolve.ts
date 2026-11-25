// Hierarchical, evidence-grounded element resolution with Playwright Locators (never retained handles).
//   L1  role+name / label / placeholder / test-id      (deterministic accessible locators)
//   L2  within-region / table-row relationships          (DOM-grounded relationships)
//   L3  observation refs + name scan with region/row context (context-aware, same algorithm as observation)
//   L4  visual text (OCR) — see visual.ts, used by the caller when DOM resolution finds nothing
//   L5  LLM choice among observed refs — Go autopilot, only for ambiguous situations
import { randomUUID } from 'node:crypto';
import type { Locator, Page } from 'playwright';
import { collectPage } from './observe.ts';
import type { Descriptor, MarkResult } from './observe.ts';
import { ApiError } from './util.ts';

export type Target = {
  ref?: string; role?: string; name?: string; label?: string; placeholder?: string; text?: string;
  test_id?: string; css?: string; exact?: boolean; nth?: number; within?: string; row?: string; visual?: boolean;
};

export type Resolved = { locator: Locator; strategy: string; matches: number; level: number; token?: string };

type AriaRole = Parameters<Page['getByRole']>[0];

/** Per-session cache: which strategy last resolved a given target on a given path (invalidated on failure). */
export class LocatorCache {
  private m = new Map<string, string>();
  hits = 0;
  misses = 0;
  key(page: Page, t: Target): string {
    let path = '';
    try {
      path = new URL(page.url()).pathname;
    } catch {}
    return `${path}|${JSON.stringify(t)}`;
  }
  get(k: string) {
    const v = this.m.get(k);
    v ? this.hits++ : this.misses++;
    return v;
  }
  set(k: string, strategy: string) {
    this.m.set(k, strategy);
    if (this.m.size > 2000) this.m.delete(this.m.keys().next().value!);
  }
  invalidate(k: string) {
    this.m.delete(k);
  }
}

function scope(page: Page, t: Target): Page | Locator {
  if (t.row) return page.getByRole('row').filter({ hasText: t.row }).or(page.locator('li').filter({ hasText: t.row }));
  if (t.within) {
    const w = t.within;
    return page
      .getByRole('region', { name: w })
      .or(page.getByRole('dialog', { name: w }))
      .or(page.getByRole('form', { name: w }))
      .or(page.getByRole('navigation', { name: w }))
      .or(page.locator('section,form,fieldset,aside,article,dialog,[role=region]').filter({ has: page.getByRole('heading', { name: w }) }));
  }
  return page;
}

function candidates(page: Page, t: Target): { strategy: string; loc: Locator; level: number }[] {
  const exact = t.exact ?? false;
  const root = scope(page, t);
  const lvl = t.within || t.row ? 2 : 1;
  const ctx = t.within ? ` within "${t.within}"` : t.row ? ` in row "${t.row}"` : '';
  const out: { strategy: string; loc: Locator; level: number }[] = [];
  if (t.role) out.push({ strategy: `role(${t.role}${t.name ? `, "${t.name}"` : ''})${ctx}`, loc: root.getByRole(t.role as AriaRole, t.name ? { name: t.name, exact } : {}), level: lvl });
  if (t.label) out.push({ strategy: `label("${t.label}")${ctx}`, loc: root.getByLabel(t.label, { exact }), level: lvl });
  if (t.name && !t.role) out.push({ strategy: `label("${t.name}")${ctx}`, loc: root.getByLabel(t.name, { exact }), level: lvl });
  if (t.placeholder) out.push({ strategy: `placeholder("${t.placeholder}")${ctx}`, loc: root.getByPlaceholder(t.placeholder, { exact }), level: lvl });
  if (t.text) out.push({ strategy: `text("${t.text}")${ctx}`, loc: root.getByText(t.text, { exact }), level: lvl });
  if (t.test_id) out.push({ strategy: `test-id("${t.test_id}")`, loc: page.getByTestId(t.test_id), level: 1 });
  if (t.css) out.push({ strategy: `css(${t.css})`, loc: page.locator(t.css), level: 1 });
  return out;
}

async function describe(loc: Locator, n: number): Promise<string[]> {
  const out: string[] = [];
  for (let i = 0; i < Math.min(n, 5); i++) {
    try {
      out.push(
        await loc.nth(i).evaluate((el) => {
          const e = el as HTMLElement;
          const region = e.closest('section,form,dialog,nav,aside,[role=region],tr');
          const ctx = region ? ` in ${region.tagName.toLowerCase()} "${((region as HTMLElement).getAttribute('aria-label') || (region as HTMLElement).innerText || '').trim().slice(0, 40)}"` : '';
          return `<${e.tagName.toLowerCase()}> "${(e.innerText || e.getAttribute('aria-label') || (e as HTMLInputElement).value || '').trim().slice(0, 60)}"${ctx}`;
        }, undefined, { timeout: 1000 }),
      );
    } catch {
      /* changed while describing */
    }
  }
  return out;
}

/** Tag the element matching a descriptor using the SAME scan as observation; returns a locator for the tag. */
export async function markElement(page: Page, spec: { role?: string; name: string; nth?: number; exact: boolean; within?: string; row?: string }): Promise<{ res: MarkResult; locator?: Locator; token: string }> {
  const token = randomUUID().slice(0, 12);
  const res = (await page.evaluate(collectPage, { maxText: 0, maxControls: 0, mark: { ...spec, token } })) as unknown as MarkResult;
  return { res, token, locator: res.marked ? page.locator(`[data-apex-t="${token}"]`) : undefined };
}

export async function clearMark(page: Page, token?: string): Promise<void> {
  if (!token) return;
  await page.evaluate((t) => document.querySelector(`[data-apex-t="${t}"]`)?.removeAttribute('data-apex-t'), token).catch(() => {});
}

/**
 * Resolve a target to exactly one visible element. Ambiguity is an error unless `nth` is explicit:
 * we never act on an element merely because a weak selector matched it.
 */
export async function resolveTarget(page: Page, t: Target, refs?: Map<string, Descriptor>, cache?: LocatorCache): Promise<Resolved> {
  // L3a: an observation ref → descriptor → re-located with the identical scan (verifies identity).
  if (t.ref) {
    const d = refs?.get(t.ref);
    if (!d) throw new ApiError(404, 'unknown_ref', `ref ${t.ref} is not from the latest observation; observe the page again`);
    const m = await markElement(page, { role: d.role, name: d.name, nth: d.nth, exact: true });
    if (!m.locator) throw new ApiError(409, 'stale_element', `element ${t.ref} (${d.role} "${d.name}") is no longer on the page; re-observe`, { candidates: m.res.candidates });
    return { locator: m.locator, strategy: `ref ${t.ref} → ${d.role} "${d.name}"${d.nth ? ` #${d.nth + 1}` : ''}`, matches: 1, level: 3, token: m.token };
  }
  const key = cache?.key(page, t);
  const cached = key ? cache!.get(key) : undefined;

  // L3b: name without role → one in-page scan (role inferred) instead of probing many roles.
  const nameScan = async (): Promise<Resolved | undefined> => {
    if (!t.name || t.role) return undefined;
    const m = await markElement(page, { name: t.name, nth: t.nth, exact: t.exact ?? false, within: t.within, row: t.row });
    if (m.locator) return { locator: m.locator, strategy: `name("${t.name}")${t.within ? ` within "${t.within}"` : ''}${t.row ? ` in row "${t.row}"` : ''} → ${m.res.candidates[t.nth ?? 0]?.role ?? ''}`, matches: m.res.found, level: t.within || t.row ? 2 : 3, token: m.token };
    if (m.res.found > 1)
      throw new ApiError(409, 'ambiguous', `${m.res.found} visible elements are named "${t.name}"; refusing to guess (add within/row, a role, or nth)`, {
        candidates: m.res.candidates.map((c) => `${c.role} "${c.name}"${c.region ? ` in ${c.region}` : ''}${c.row ? ` row "${c.row}"` : ''}`),
      });
    return undefined;
  };

  const cands = candidates(page, t);
  // Try the cached strategy first (cheap), falling back to the full order.
  const ordered = cached ? [...cands.filter((c) => c.strategy === cached), ...cands.filter((c) => c.strategy !== cached)] : cands;
  if (cached === '__namescan') {
    const r = await nameScan();
    if (r) return r;
    cache!.invalidate(key!);
  }
  const tried: string[] = [];
  for (const c of ordered) {
    const loc = c.loc.filter({ visible: true });
    let n = await loc.count();
    tried.push(`${c.strategy}=${n}`);
    if (n === 0) continue;
    if (n === 1) {
      if (key) cache!.set(key, c.strategy);
      return { locator: loc.first(), strategy: c.strategy, matches: 1, level: c.level };
    }
    if (t.nth !== undefined) {
      if (t.nth >= n) throw new ApiError(404, 'not_found', `nth=${t.nth} but only ${n} matches for ${c.strategy}`);
      return { locator: loc.nth(t.nth), strategy: `${c.strategy}[nth=${t.nth}]`, matches: n, level: c.level };
    }
    if (!t.exact && (t.name || t.text || t.label)) {
      const ex = candidates(page, { ...t, exact: true }).find((x) => x.strategy === c.strategy)?.loc.filter({ visible: true });
      if (ex && (n = await ex.count()) === 1) return { locator: ex.first(), strategy: `${c.strategy} exact`, matches: 1, level: c.level };
    }
    throw new ApiError(409, 'ambiguous', `${n} visible elements match ${c.strategy}; refusing to guess (pass within/row, nth or a more specific target)`, {
      candidates: await describe(loc, n),
    });
  }
  const r = await nameScan();
  if (r) {
    if (key) cache!.set(key, '__namescan');
    return r;
  }
  if (key) cache!.invalidate(key);
  throw new ApiError(404, 'not_found', `no visible element matches the target (${tried.join(', ') || 'name scan'})`, { tried });
}
