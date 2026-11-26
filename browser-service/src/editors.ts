// Code editor adapters: Monaco, CodeMirror 5/6, textarea, contenteditable.
// Content is entered through normal user input (focus, select-all, paste/insert) and then verified.
import type { Locator, Page } from 'playwright';
import type { Editor } from './observe.ts';
import { ApiError, ms, now } from './util.ts';

const SELECTORS: Record<Editor['type'], string> = {
  monaco: '.monaco-editor',
  codemirror6: '.cm-editor',
  codemirror5: '.CodeMirror',
  ace: '.ace_editor',
  // static code with fill-in inputs (outermost code block only)
  blanks: '.ace_static_highlight:has(input[type="text"]), pre:has(input[type="text"]):not(.ace_static_highlight *), code:has(input[type="text"]):not(pre *):not(.ace_static_highlight *)',
  textarea: 'textarea:not(.monaco-editor textarea):not(.CodeMirror textarea):not(.cm-editor textarea):not(.ace_editor textarea)',
  contenteditable: '[contenteditable=""]:not(.cm-content):not(.ace_editor *),[contenteditable="true"]:not(.cm-content):not(.ace_editor *)',
};

const MOD = process.platform === 'darwin' ? 'Meta' : 'Control';

/** The program of a fill-in-the-blank block, with each input shown as ⟦its value⟧ (or ⟦____⟧ when empty). */
export function blankCodeText(el: Element): string {
  const clone = el.cloneNode(true) as HTMLElement;
  const live = Array.from(el.querySelectorAll('input'));
  Array.from(clone.querySelectorAll('input')).forEach((inp, i) => {
    const v = (live[i] as HTMLInputElement | undefined)?.value ?? '';
    inp.replaceWith(document.createTextNode(`⟦${v || '____'}⟧`));
  });
  clone.querySelectorAll('.ace_gutter, .ace_gutter-cell').forEach((g) => g.remove());
  clone.querySelectorAll('.ace_line, div, br').forEach((n) => n.after(document.createTextNode('\n')));
  return (clone.textContent ?? '').split('\n').map((l) => l.replace(/\s+$/, '')).join('\n').replace(/\n{2,}/g, '\n').trim();
}

export async function detectEditors(page: Page): Promise<Editor[]> {
  const found: Editor[] = [];
  for (const type of Object.keys(SELECTORS) as Editor['type'][]) {
    const loc = page.locator(SELECTORS[type]).filter({ visible: true });
    const n = await loc.count();
    for (let i = 0; i < n; i++) found.push({ type, index: i, name: (await loc.nth(i).getAttribute('aria-label')) ?? '' });
  }
  return found;
}

function locate(page: Page, ed: Editor): Locator {
  return page.locator(SELECTORS[ed.type]).filter({ visible: true }).nth(ed.index);
}

/** Choose the editor: explicit type/index, else the first detected (preferring rich editors). */
export async function pickEditor(page: Page, want?: { type?: string; index?: number }): Promise<Editor> {
  const eds = await detectEditors(page);
  if (eds.length === 0) throw new ApiError(404, 'no_editor', 'no visible code editor found on the page');
  if (want?.type) {
    const e = eds.find((x) => x.type === want.type && (want.index === undefined || x.index === want.index));
    if (!e) throw new ApiError(404, 'no_editor', `no visible ${want.type} editor`);
    return e;
  }
  return eds[0];
}

/** Normalise editor text for comparison (Monaco renders spaces as NBSP; trailing whitespace is irrelevant). */
export function normalise(s: string): string {
  return s.replace(/ /g, ' ').replace(/\r\n/g, '\n').split('\n').map((l) => l.replace(/\s+$/, '')).join('\n').replace(/\n+$/, '');
}

/** Read editor content. Uses the editor's own public API exposed on the page (the visible document), else visible text. */
export async function readEditor(page: Page, ed: Editor): Promise<{ text: string; method: string }> {
  const loc = locate(page, ed);
  switch (ed.type) {
    case 'textarea':
      return { text: await loc.inputValue(), method: 'inputValue' };
    case 'contenteditable':
      return { text: await loc.innerText(), method: 'innerText' };
    case 'blanks':
      return { text: await loc.evaluate(blankCodeText), method: 'static-code-with-inputs' };
    case 'codemirror5': {
      const v = await loc.evaluate((el) => {
        // @ts-ignore CodeMirror 5 attaches its public instance to the wrapper element
        const cm = (el as any).CodeMirror;
        return cm && typeof cm.getValue === 'function' ? cm.getValue() : null;
      });
      if (v !== null) return { text: v, method: 'CodeMirror#getValue' };
      return { text: await loc.locator('.CodeMirror-code').innerText(), method: 'visible-lines' };
    }
    case 'codemirror6': {
      return { text: await loc.locator('.cm-content').innerText(), method: 'visible-lines' };
    }
    case 'ace': {
      // @ts-ignore Ace attaches its public instance to the container element
      const v = await loc.evaluate((el: any) => (el.env?.editor && typeof el.env.editor.getValue === 'function' ? el.env.editor.getValue() : null));
      if (v !== null) return { text: v, method: 'ace#getValue' };
      return { text: await loc.locator('.ace_text-layer').innerText(), method: 'visible-lines' };
    }
    case 'monaco': {
      const v = await page.evaluate((index) => {
        // @ts-ignore public Monaco API, when the page exposes it
        const m = (window as any).monaco;
        if (!m?.editor?.getEditors) return null;
        const eds = m.editor.getEditors();
        return eds[index] ? eds[index].getValue() : null;
      }, ed.index);
      if (v !== null) return { text: v, method: 'monaco.editor#getValue' };
      return { text: await loc.locator('.view-lines').innerText(), method: 'visible-lines (partial for long files)' };
    }
  }
}

async function focusEditor(page: Page, ed: Editor): Promise<void> {
  const loc = locate(page, ed);
  const inner = ed.type === 'monaco' ? loc.locator('.view-lines') : ed.type === 'codemirror5' ? loc.locator('.CodeMirror-lines') : ed.type === 'codemirror6' ? loc.locator('.cm-content') : ed.type === 'ace' ? loc.locator('.ace_content') : loc;
  await inner.click({ timeout: 5000 });
}

/** A controlled textarea can append to its own state on fill: select everything and delete it first. */
async function clearTextarea(page: Page, loc: Locator): Promise<void> {
  await loc.click({ timeout: 5000 }).catch(() => {});
  await page.keyboard.press(`${MOD}+A`);
  await page.keyboard.press('Backspace');
  await loc.fill('');
}

async function clearAll(page: Page, ed?: Editor): Promise<void> {
  await page.keyboard.press(`${MOD}+A`);
  await page.keyboard.press('Backspace');
  if (!ed) return;
  // Verify the editor is really empty: in the user's own Chrome (CDP) a select-all shortcut can be dropped, and new
  // code would then be typed in front of the old program. Fall back to caret movement + shift-selection.
  const empty = async () => normalise((await readEditor(page, ed).catch(() => ({ text: 'x' }))).text) === '';
  if (await empty()) return;
  for (const keys of [[`${MOD}+ArrowUp`, 'Home', `Shift+${MOD}+ArrowDown`, 'Shift+End', 'Delete'], ['Control+Home', 'Shift+Control+End', 'Delete']]) {
    for (const k of keys) await page.keyboard.press(k);
    if (await empty()) return;
  }
}

async function paste(page: Page, code: string): Promise<boolean> {
  const ok = await page.evaluate(async (text) => {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      return false;
    }
  }, code);
  if (!ok) return false;
  await page.keyboard.press(`${MOD}+V`);
  return true;
}

export type SetResult = { editor: Editor; verified: boolean; strategy: string; attempts: string[]; read_method: string; duration_ms: number; mismatch?: string; locked?: boolean;
  previous_content?: string; replaced?: boolean; stable?: boolean };

/**
 * Enter code: confirm ready → enter via the least-transforming user input → verify → change strategy on mismatch.
 * Strategies: textarea.fill; rich editors: clipboard paste, then keyboard.insertText.
 */
export async function setEditor(page: Page, code: string, want?: { type?: string; index?: number }, opts: { replace?: boolean } = {}): Promise<SetResult> {
  const t0 = now();
  const ed = await pickEditor(page, want);
  if (ed.type === 'blanks') throw new ApiError(422, 'blanks_editor', 'this exercise is fill-in-the-blank: fill each blank (browser.nav interact action=fill) instead of replacing the program');
  const loc = locate(page, ed);
  await loc.waitFor({ state: 'visible', timeout: 5000 });
  const attempts: string[] = [];
  const target = normalise(code);
  // Ace marks its hidden input read-only whenever the editor is locked, and a locked editor silently never changes:
  // report it instead of burning the fill timeout on an element that cannot accept input.
  if (ed.type === 'ace') {
    // @ts-ignore Ace attaches its public instance to the container element
    const locked = await loc.evaluate((el: any) => (el.env?.editor && typeof el.env.editor.getReadOnly === 'function' ? !!el.env.editor.getReadOnly() : false));
    if (locked) return { editor: ed, verified: false, strategy: 'none', attempts: ['locked: editor is read-only'], read_method: 'ace#getReadOnly', duration_ms: ms(t0), locked: true };
  }
  // Preserve what is already in the editor unless replacing it was explicitly authorized. The previous content is
  // returned with every replacement so it can be restored.
  const before = (await readEditor(page, ed).catch(() => ({ text: '', method: '' }))).text;
  if (normalise(before) === target) return { editor: ed, verified: true, strategy: 'already-present', attempts: ['content already equals the code'], read_method: 'read', duration_ms: ms(t0), previous_content: before, replaced: false, stable: true };
  if (normalise(before) !== '' && !opts.replace) {
    throw new ApiError(409, 'replace_not_authorized', 'the editor already holds content; pass replace: true to replace it (its current content is returned)', { current: before.slice(0, 20000) });
  }
  // Some editors rebuild their own value from input events and drop a multi-line fill down to its last line, so a
  // textarea falls back to real keyboard input (insertText, then per-line typing with Enter).
  const typeLines = async () => {
    const lines = code.split('\n');
    for (let i = 0; i < lines.length; i++) {
      if (i > 0) await page.keyboard.press('Enter');
      if (lines[i]) await page.keyboard.type(lines[i]);
    }
    return true;
  };
  const strategies: [string, () => Promise<boolean>][] =
    ed.type === 'ace'
      ? [
          ['clipboard-paste', async () => (await focusEditor(page, ed), await clearAll(page, ed), paste(page, code))],
          ['insert-text', async () => (await focusEditor(page, ed), await clearAll(page, ed), await page.keyboard.insertText(code), true)],
          ['type-lines', async () => (await focusEditor(page, ed), await clearAll(page, ed), await typeLines(), true)],
        ]
      : ed.type === 'textarea'
      ? [
          ['fill', async () => (await clearTextarea(page, loc), await loc.fill(code), true)],
          ['insert-text', async () => (await clearTextarea(page, loc), await loc.focus(), await page.keyboard.insertText(code), true)],
          ['type-lines', async () => (await clearTextarea(page, loc), await loc.focus(), await typeLines(), true)],
        ]
      : [
          ['clipboard-paste', async () => (await focusEditor(page, ed), await clearAll(page, ed), paste(page, code))],
          ['insert-text', async () => (await focusEditor(page, ed), await clearAll(page, ed), await page.keyboard.insertText(code), true)],
        ];
  let last = { text: '', method: '' };
  for (const [name, run] of strategies) {
    const applied = await run();
    if (!applied) {
      attempts.push(`${name}: unavailable`);
      continue;
    }
    last = await readEditor(page, ed);
    const ok = normalise(last.text) === target;
    attempts.push(`${name}: ${ok ? 'verified' : 'mismatch'}`);
    if (ok) {
      // Content integrity: the page must not re-render or revert the editor right after the entry.
      await new Promise((r) => setTimeout(r, 400));
      const again = await readEditor(page, ed).catch(() => ({ text: '', method: '' }));
      const stable = normalise(again.text) === target;
      if (!stable) {
        attempts.push(`${name}: content changed after entry`);
        return { editor: ed, verified: false, strategy: name, attempts, read_method: again.method, duration_ms: ms(t0), mismatch: 'content changed after entry (page re-rendered or reverted): ' + firstDiff(normalise(again.text), target), previous_content: before, replaced: true, stable: false };
      }
      return { editor: ed, verified: true, strategy: name, attempts, read_method: last.method, duration_ms: ms(t0), previous_content: before, replaced: normalise(before) !== '', stable: true };
    }
  }
  return { editor: ed, verified: false, strategy: 'none', attempts, read_method: last.method, duration_ms: ms(t0), mismatch: firstDiff(normalise(last.text), target), previous_content: before };
}

function firstDiff(a: string, b: string): string {
  const al = a.split('\n');
  const bl = b.split('\n');
  for (let i = 0; i < Math.max(al.length, bl.length); i++) {
    if (al[i] !== bl[i]) return `line ${i + 1}: got ${JSON.stringify(al[i] ?? null)} expected ${JSON.stringify(bl[i] ?? null)}`;
  }
  return '';
}
