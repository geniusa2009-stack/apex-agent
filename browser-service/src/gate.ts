// Lesson gates: a screen that will not continue until a checkbox is ticked. Platforms render these as a checkbox —
// often zero-sized, driven by its label — plus a button that stays disabled until the box is checked. Nothing here
// matches any particular wording or URL: the gate is found from structure (an unchecked box that has a visible label
// and shares a container with a disabled button), the box is flipped through a real click on what the learner would
// press, and the button that becomes enabled is the one clicked next. Every step is verified against the page.
import type { Locator, Page } from 'playwright';
import type { BrowserRuntime } from './runtime.ts';
import { ApiError, ms, now } from './util.ts';

type Body = { session?: string; dry_run?: boolean; settle_ms?: number };

type GateState = { checked: boolean | null; disabled: boolean; button: { text: string; disabled: boolean } | null };


type GateShape = {
  checkbox: string | null;
  label: string | null;
  checked: boolean;
  label_text: string;
  dependent: { selector: string; text: string; disabled: boolean } | null;
  candidates: number;
};

const discoverInPage = (tag: string) => {
  const norm = (v: string | null | undefined) => (v ?? '').replace(/\s+/g, ' ').trim();
  const shown = (el: Element) => {
    const r = (el as HTMLElement).getBoundingClientRect();
    if (r.width <= 0 || r.height <= 0) return false;
    // @ts-ignore Chromium's checkVisibility
    if ((el as HTMLElement).checkVisibility && !(el as HTMLElement).checkVisibility({ checkOpacity: true, checkVisibilityCSS: true })) return false;
    return !el.closest('[aria-hidden="true"],[hidden]');
  };
  const disabledBtn = (b: Element) => (b as HTMLButtonElement).disabled === true || b.getAttribute('aria-disabled') === 'true';

  const boxes = Array.from(document.querySelectorAll('input[type=checkbox],[role=checkbox]')) as HTMLElement[];
  const gates: GateShape[] = [];
  for (const box of boxes) {
    const checked = (box as HTMLInputElement).checked === true || box.getAttribute('aria-checked') === 'true';
    const labelEl = ((box as HTMLInputElement).labels?.[0] as HTMLElement | null) ?? (box.closest('label') as HTMLElement | null);
    // A custom checkbox hides the input and paints a label: the label is what a learner clicks, so require one.
    if (!labelEl || !shown(labelEl)) continue;
    let container: HTMLElement | null = labelEl.parentElement;
    let dependent: HTMLElement | null = null;
    for (let depth = 0; container && depth < 6; depth++, container = container.parentElement) {
      const buttons = Array.from(container.querySelectorAll('button,[role=button]')).filter(shown) as HTMLElement[];
      const shut = buttons.filter(disabledBtn);
      if (shut.length > 0) {
        dependent = shut[shut.length - 1]!;
        break;
      }
    }
    if (!container || !dependent) continue;
    const t = `${tag}-${gates.length}`;
    box.setAttribute('data-apex-gate-box', t);
    labelEl.setAttribute('data-apex-gate-label', t);
    dependent.setAttribute('data-apex-gate-button', t);
    gates.push({
      checkbox: `[data-apex-gate-box="${t}"]`,
      label: `[data-apex-gate-label="${t}"]`,
      checked,
      label_text: norm(labelEl.innerText).slice(0, 160),
      dependent: { selector: `[data-apex-gate-button="${t}"]`, text: norm(dependent.innerText).slice(0, 60), disabled: true },
      candidates: boxes.length,
    });
  }
  return gates;
};

/** Read the checkbox state and the buttons around it, so a step is only believed when the page says so. */
const inspectInPage = (t: string) => {
  const box = document.querySelector(`[data-apex-gate-box="${t}"]`) as HTMLInputElement | null;
  const btn = document.querySelector(`[data-apex-gate-button="${t}"]`) as HTMLButtonElement | null;
  const norm = (v: string | null | undefined) => (v ?? '').replace(/\s+/g, ' ').trim();
  return {
    checked: box ? box.checked === true || box.getAttribute('aria-checked') === 'true' : null,
    disabled: box ? box.disabled === true : false,
    button: btn ? { text: norm(btn.innerText).slice(0, 60), disabled: btn.disabled === true || btn.getAttribute('aria-disabled') === 'true' } : null,
  };
};

const sleep = (n: number) => new Promise((r) => setTimeout(r, n));

export async function gate(rt: BrowserRuntime, body: Body) {
  const t0 = now();
  const s = await rt.session(body.session);
  const page: Page = s.page;
  const settle = Math.max(100, Math.min(3000, body.settle_ms ?? 350));
  await page.bringToFront().catch(() => {});
  const before = page.url();

  const tag = 'g' + Math.random().toString(36).slice(2, 8);
  const gates = (await page.evaluate(discoverInPage, tag)) as unknown as GateShape[];
  if (!Array.isArray(gates) || gates.length === 0) {
    return { found: false, reason: 'no unchecked checkbox with a visible label shares a container with a disabled button', url: before, duration_ms: ms(t0) };
  }
  const open = gates.find((g) => !g.checked) ?? gates[0]!;
  const id = (open.checkbox ?? '').match(/"(.*)"/)?.[1] ?? '';
  const state0 = (await page.evaluate(inspectInPage, id)) as unknown as GateState;
  const evidence: Record<string, unknown>[] = [
    { step: 'gate found', label: open.label_text, checked: state0.checked, dependent_button: state0.button, gates_on_page: gates.length, url: before },
  ];
  // A checkbox the platform itself disabled is not something a learner could tick either: the step is settled (or still
  // unavailable) and forcing its state would be faking it. Report that, and let the caller take an enabled route.
  if (state0.disabled) {
    return {
      found: true, actionable: false,
      reason: 'the checkbox is disabled by the platform, so this step is already settled or not yet available; it is reported rather than forced',
      gate: { label: open.label_text, checked: state0.checked, dependent_button: state0.button }, evidence, url: before, duration_ms: ms(t0),
    };
  }
  if (body.dry_run) return { found: true, dry_run: true, gate: { label: open.label_text, checked: state0.checked, dependent_button: state0.button }, evidence, url: before, duration_ms: ms(t0) };
  if (state0.checked) return { found: true, already: true, gate: { label: open.label_text }, evidence, url: before, duration_ms: ms(t0) };

  // Flip the box the way a learner does: on the label it shows. A hit-tested click first, the label's own activation
  // second; the state is then read back and nothing is believed before the page says the box is checked.
  const label = page.locator(open.label!).first();
  const toggles: [string, () => Promise<void>][] = [
    ['label click', async () => void (await label.click({ timeout: 4000 }))],
    ['label activation', async () => void (await label.evaluate((el) => (el as HTMLElement).click()))],
  ];
  let toggled = '';
  for (const [name, run] of toggles) {
    await run().catch(() => {});
    await sleep(settle);
    const st = (await page.evaluate(inspectInPage, id)) as unknown as GateState;
    if (st.checked === true) {
      toggled = name;
      evidence.push({ step: 'checkbox ticked', by: name, checked: st.checked, dependent_button: st.button, url: page.url() });
      break;
    }
    evidence.push({ step: 'checkbox tick failed', by: name, checked: st.checked, dependent_button: st.button });
  }
  if (!toggled) {
    return { found: true, completed: false, reason: 'the checkbox did not change state when its label was activated', evidence, url: page.url(), duration_ms: ms(t0) };
  }

  // The button that was shut now carries the page onward; prefer the shut one from this gate that opened up.
  const afterTick = (await page.evaluate(inspectInPage, id)) as unknown as GateState;
  const btnLoc: Locator | null = open.dependent ? page.locator(open.dependent.selector).first() : null;
  if (!btnLoc || !afterTick.button) {
    return { found: true, completed: false, reason: 'the checkbox is ticked but no dependent button is present', evidence, url: page.url(), duration_ms: ms(t0) };
  }
  if (afterTick.button.disabled) {
    return { found: true, completed: false, reason: 'the dependent button is still disabled after the checkbox was ticked', evidence, url: page.url(), duration_ms: ms(t0) };
  }
  evidence.push({ step: 'button enabled', text: afterTick.button.text, disabled: afterTick.button.disabled });
  try {
    await btnLoc.click({ timeout: 5000 });
  } catch {
    await btnLoc.evaluate((el) => (el as HTMLElement).click());
  }
  // Transitions here are client-side: wait for the URL to move or the page to change, and re-read before reporting.
  let navigated = false;
  for (let i = 0; i < 30; i++) {
    await sleep(300);
    if (page.url() !== before) {
      navigated = true;
      break;
    }
    const gone = await btnLoc.isVisible().catch(() => false);
    const stillShut = await btnLoc.isDisabled().catch(() => false);
    if (!gone || !stillShut) break;
  }
  const after = page.url();
  evidence.push({ step: 'dependent button clicked', text: afterTick.button.text, url_after: after, navigated });
  rt.record({
    at: new Date().toISOString(), action: 'gate', target: afterTick.button.text, strategy: toggled, ok: true,
    detail: navigated ? 'checkbox ticked, dependent button clicked, page navigated' : 'checkbox ticked, dependent button clicked',
    url_before: before, url_after: after, navigated, duration_ms: ms(t0),
  });
  return { found: true, actionable: true, completed: true, navigated, gate: { label: open.label_text, toggled_by: toggled, button: afterTick.button.text }, evidence, url_before: before, url_after: after, duration_ms: ms(t0) };
}

export function gateError(message: string): ApiError {
  return new ApiError(422, 'gate_failed', message);
}
