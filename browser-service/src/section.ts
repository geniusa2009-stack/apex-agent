// One exercise per section: a review page renders several exercises at once, each with its own statement, editor and
// controls. This reads a single section (the one that owns a given editor) so solving never mixes two exercises.
import type { Page } from 'playwright';
import type { BrowserRuntime } from './runtime.ts';
import { ApiError, ms, now } from './util.ts';

export type SectionState = {
  url: string; title: string; text: string;
  controls: { role: string; name: string; disabled?: boolean }[];
  blanks: { index: number; value: string; placeholder: string; selector?: string }[];
  editor: { index: number; type: string; text: string; locked: boolean; value_source: string };
  found: boolean;
};

export async function section(rt: BrowserRuntime, body: { session?: string; editor_index?: number; max_text?: number }): Promise<SectionState> {
  const s = await rt.session(body.session);
  const t0 = now();
  const index = body.editor_index ?? 0;
  const max = Math.min(body.max_text ?? 8000, 40000);
  const read = async () => {
    const page = s.page;
    const scoped = await page.evaluate(({ idx, max }) => {
      const norm = (v: string | null | undefined) => (v ?? '').replace(/[ \t]+/g, ' ').trim();
      const vis = (el: Element): boolean => {
        const e = el as HTMLElement;
        // @ts-ignore Chromium's checkVisibility
        if (e.checkVisibility && !e.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true })) return false;
        const r = e.getBoundingClientRect();
        return r.width > 0 && r.height > 0;
      };
      // Ace and the other rich editors keep a textarea inside themselves: counting both would shift every index.
      const primary = (el: Element) => {
        const owner = el.closest('.ace_editor,.monaco-editor,.CodeMirror,.cm-editor');
        return !owner || owner === el;
      };
      // Live editors first (document order), then fill-in-the-blank code blocks, matching the order in observations.
      const blankBlocks = Array.from(document.querySelectorAll('.ace_static_highlight, pre, code')).filter((b) =>
        vis(b) && !b.closest('.monaco-editor,.CodeMirror,.cm-editor,.ace_editor') && !b.parentElement?.closest('.ace_static_highlight, pre, code') &&
        b.querySelector('input[type="text"], input:not([type])') !== null);
      const editors = [...Array.from(document.querySelectorAll('.ace_editor,.monaco-editor,.CodeMirror,.cm-editor,textarea')).filter((e) => primary(e) && vis(e)), ...blankBlocks];
      const editor = editors[idx] as any;
      if (!editor) return { found: false };
      const runLike = /تشغيل|run|execute|check|実行|判定|تحقق/i;
      const isRunControl = (el: Element) => {
        const label = norm(el.textContent || el.getAttribute('aria-label'));
        return !!label && runLike.test(label) && label.length <= 40;
      };
      // The section is the LARGEST ancestor that still holds exactly this one editor: it carries the statement,
      // the editor, its execution control and its result area, and stops before the next exercise begins.
      const holdsThisEditorOnly = (el: Element) => {
        const inside = editors.filter((e) => el.contains(e)).length;
        return inside === 1 && el.contains(editor);
      };
      let node: Element | null = editor.parentElement;
      let root: Element | null = null;
      for (let depth = 0; node && depth < 24; depth++, node = node.parentElement) {
        if (!holdsThisEditorOnly(node)) break;
        const hasRun = Array.from(node.querySelectorAll('button,a,[role=button],input[type=button]')).some(isRunControl);
        if (hasRun) root = node;
      }
      if (!root) root = editor.closest('section,article,li,div') ?? editor.parentElement ?? editor;
      const text = norm((root as HTMLElement).innerText ?? '').replace(/\n{3,}/g, '\n\n').slice(0, max);
      const controls = Array.from((root as Element).querySelectorAll('button,a,[role=button],[role=link],input[type=button],select,[role=checkbox],[role=radio]'))
        .filter(vis)
        .slice(0, 60)
        .map((el) => {
          const label = norm(el.textContent || el.getAttribute('aria-label') || (el as HTMLInputElement).value);
          const role = el.getAttribute('role') ?? (el.tagName.toLowerCase() === 'a' ? 'link' : el.tagName.toLowerCase() === 'select' ? 'combobox' : 'button');
          const disabled = (el as HTMLButtonElement).disabled === true || el.getAttribute('aria-disabled') === 'true';
          return { role, name: label, ...(disabled ? { disabled: true } : {}) };
        })
        .filter((c) => c.name);
      const cls = String(editor.className ?? '');
      const isBlanks = blankBlocks.includes(editor);
      const type = isBlanks ? 'blanks' : editor.env?.editor ? 'ace' : cls.includes('monaco') ? 'monaco' : cls.includes('CodeMirror') ? 'codemirror5' : cls.includes('cm-editor') ? 'codemirror6' : editor.tagName.toLowerCase() === 'textarea' ? 'textarea' : 'contenteditable';
      // Fill-in-the-blank exercises render text inputs inside the code area; report them so the agent can decide.
      // A blank block's own inputs (not other fields of the section); each is tagged so it can be filled exactly —
      // a page-wide "first textbox" is the hidden input of whatever editor comes first (often a locked example).
      const blanks = Array.from(((isBlanks ? editor : root) as Element).querySelectorAll('input[type="text"],input:not([type])'))
        .filter((el) => vis(el))
        .slice(0, 20)
        .map((el, index) => {
          const inp = el as HTMLInputElement;
          const mark = `${idx}-${index}`;
          inp.setAttribute('data-apex-blank', mark);
          return { index, value: inp.value, placeholder: inp.getAttribute('placeholder') ?? '', selector: `[data-apex-blank="${mark}"]`, ...(inp.disabled || inp.readOnly ? { disabled: true } : {}) };
        });
      const ed = editor.env?.editor;
      const blankText = (): string => {
        const clone = (editor as HTMLElement).cloneNode(true) as HTMLElement;
        const live = Array.from((editor as HTMLElement).querySelectorAll('input'));
        Array.from(clone.querySelectorAll('input')).forEach((inp, i) => inp.replaceWith(document.createTextNode(`⟦${(live[i] as HTMLInputElement | undefined)?.value || '____'}⟧`)));
        clone.querySelectorAll('.ace_gutter, .ace_gutter-cell').forEach((g) => g.remove());
        clone.querySelectorAll('.ace_line, div, br').forEach((n) => n.after(document.createTextNode('\n')));
        return (clone.textContent ?? '').split('\n').map((l) => l.replace(/\s+$/, '')).join('\n').replace(/\n{2,}/g, '\n').trim();
      };
      const value = isBlanks ? blankText() : ed && typeof ed.getValue === 'function' ? String(ed.getValue()) : String((editor as HTMLTextAreaElement).value ?? '');
      const locked = isBlanks ? blanks.length > 0 && blanks.every((b) => (b as { disabled?: boolean }).disabled) : !!(ed && typeof ed.getReadOnly === 'function' && ed.getReadOnly());
      const source = isBlanks ? 'static-code-with-inputs' : ed && typeof ed.getValue === 'function' ? 'ace#getValue' : 'value';
      // The exercise's own "example: result" panel, read from its container: the panel header plus the value it shows.
      // Reading that element keeps the panel's value apart from whatever follows it on the page (the hint list), so
      // the expected result is not padded with unrelated text.
      const examplePanel = (): string => {
        const btn = Array.from((root as Element).querySelectorAll('button,[role=button]'))
          .find((el) => /النتيجة|النتيجه|الناتج|example\s*[:：]\s*(?:output|result)|sample\s+(?:output|result)/i.test(norm(el.textContent || '')));
        if (!btn) return '';
        const label = norm(btn.textContent || '');
        for (let n: Element | null = btn, i = 0; n && i < 5; i++, n = n.parentElement) {
          const t = norm((n as HTMLElement).innerText || '');
          if (t.length > label.length + 2) return t.slice(0, 2000);
        }
        return '';
      };
      return { found: true, text, controls, value, locked, source, type, blanks, example_text: examplePanel() };
    }, { idx: index, max });
    if (!scoped.found) throw new ApiError(404, 'no_editor', `no visible editor at index ${index}`);
    return {
      url: s.page.url(), title: await s.page.title(), text: scoped.text ?? '',
      controls: scoped.controls ?? [],
      blanks: scoped.blanks ?? [],
      editor: { index, type: scoped.type ?? 'textarea', text: scoped.value ?? '', locked: !!scoped.locked, value_source: scoped.source ?? '' },
      example_text: scoped.example_text ?? '',
      found: true, duration_ms: ms(t0),
    };
  };
  // A navigation in flight destroys the context mid-read: retry until the page settles.
  for (let attempt = 1; ; attempt++) {
    try {
      return await read();
    } catch (err) {
      const retryable = /Execution context was destroyed|most likely because of a navigation|Cannot find context/i.test(String((err as Error)?.message ?? err));
      if (attempt >= 4 || !retryable) throw err;
      await s.page.waitForLoadState('domcontentloaded', { timeout: 5000 }).catch(() => {});
    }
  }
}
