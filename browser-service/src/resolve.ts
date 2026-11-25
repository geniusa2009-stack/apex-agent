// Robust element resolution with Playwright Locators (never retained element handles).
import type { Locator, Page } from 'playwright';
import { ApiError } from './util.ts';

export type Target = {
  role?: string; name?: string; label?: string; placeholder?: string; text?: string;
  test_id?: string; css?: string; exact?: boolean; nth?: number;
};

export type Resolved = { locator: Locator; strategy: string; matches: number };

type AriaRole = Parameters<Page['getByRole']>[0];

const NAMED_ROLES: AriaRole[] = ['button', 'link', 'textbox', 'searchbox', 'checkbox', 'radio', 'combobox', 'tab', 'menuitem', 'option', 'switch'];

/** Candidate locators in priority order: role+name, label, accessible name (any role), placeholder, text, test id, css. */
function candidates(page: Page, t: Target): { strategy: string; loc: Locator; weak: boolean }[] {
  const exact = t.exact ?? false;
  const out: { strategy: string; loc: Locator; weak: boolean }[] = [];
  if (t.role) out.push({ strategy: `role(${t.role}${t.name ? `, "${t.name}"` : ''})`, loc: page.getByRole(t.role as AriaRole, t.name ? { name: t.name, exact } : {}), weak: !t.name });
  if (t.label) out.push({ strategy: `label("${t.label}")`, loc: page.getByLabel(t.label, { exact }), weak: false });
  if (t.name && !t.role) {
    let any = page.getByRole(NAMED_ROLES[0], { name: t.name, exact });
    for (const r of NAMED_ROLES.slice(1)) any = any.or(page.getByRole(r, { name: t.name, exact }));
    out.push({ strategy: `accessible-name("${t.name}")`, loc: any, weak: false });
    out.push({ strategy: `label("${t.name}")`, loc: page.getByLabel(t.name, { exact }), weak: false });
  }
  if (t.placeholder) out.push({ strategy: `placeholder("${t.placeholder}")`, loc: page.getByPlaceholder(t.placeholder, { exact }), weak: false });
  if (t.text) out.push({ strategy: `text("${t.text}")`, loc: page.getByText(t.text, { exact }), weak: true });
  if (t.test_id) out.push({ strategy: `test-id("${t.test_id}")`, loc: page.getByTestId(t.test_id), weak: false });
  if (t.css) out.push({ strategy: `css(${t.css})`, loc: page.locator(t.css), weak: true });
  return out;
}

async function describe(loc: Locator, n: number): Promise<string[]> {
  const out: string[] = [];
  for (let i = 0; i < Math.min(n, 5); i++) {
    try {
      out.push(
        await loc.nth(i).evaluate((el) => {
          const e = el as HTMLElement;
          return `<${e.tagName.toLowerCase()}> "${(e.innerText || e.getAttribute('aria-label') || (e as HTMLInputElement).value || '').trim().slice(0, 60)}"`;
        }, undefined, { timeout: 1000 }),
      );
    } catch {
      /* element changed while describing */
    }
  }
  return out;
}

/**
 * Resolve a target to exactly one visible element. Ambiguous matches are an error unless `nth`
 * is given explicitly: we never act on an element merely because a weak selector matched it.
 */
export async function resolveTarget(page: Page, t: Target): Promise<Resolved> {
  const cands = candidates(page, t);
  if (cands.length === 0) throw new ApiError(422, 'invalid_target', 'target needs role/name/label/placeholder/text/test_id/css');
  const tried: string[] = [];
  for (const c of cands) {
    const loc = c.loc.filter({ visible: true });
    let n = await loc.count();
    tried.push(`${c.strategy}=${n}`);
    if (n === 0) continue;
    if (n === 1) return { locator: loc.first(), strategy: c.strategy, matches: 1 };
    if (t.nth !== undefined) {
      if (t.nth >= n) throw new ApiError(404, 'not_found', `nth=${t.nth} but only ${n} matches for ${c.strategy}`);
      return { locator: loc.nth(t.nth), strategy: `${c.strategy}[nth=${t.nth}]`, matches: n };
    }
    // Try to disambiguate with an exact match before giving up.
    if (!t.exact && (t.name || t.text || t.label)) {
      const exactLoc = candidates(page, { ...t, exact: true }).find((x) => x.strategy === c.strategy)?.loc.filter({ visible: true });
      if (exactLoc) {
        n = await exactLoc.count();
        if (n === 1) return { locator: exactLoc.first(), strategy: `${c.strategy} exact`, matches: 1 };
      }
    }
    throw new ApiError(409, 'ambiguous', `${n} visible elements match ${c.strategy}; refusing to guess (pass nth or a more specific target)`, {
      candidates: await describe(loc, n),
    });
  }
  throw new ApiError(404, 'not_found', `no visible element matches the target (${tried.join(', ')})`, { tried });
}
