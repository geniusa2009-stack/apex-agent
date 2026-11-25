// Level-4 visual grounding: macOS Vision OCR on a viewport screenshot, used only when DOM/a11y resolution finds nothing
// (e.g. canvas-rendered controls). Screenshots are taken on demand, never per action.
import { execFile } from 'node:child_process';
import { existsSync, mkdirSync, unlinkSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { promisify } from 'node:util';
import type { Page } from 'playwright';
import { ApiError, config, ms, now } from './util.ts';

const run = promisify(execFile);
const SRC = new URL('../visual/ocr.swift', import.meta.url).pathname;
let building: Promise<string> | undefined;

export type OcrBox = { text: string; conf: number; x: number; y: number; w: number; h: number; cx: number; cy: number };

async function ocrBinary(): Promise<string> {
  const bin = join(config.artifactsDir, 'bin', 'apex-ocr');
  if (existsSync(bin)) return bin;
  if (process.platform !== 'darwin') throw new ApiError(501, 'ocr_unavailable', 'OCR requires macOS Vision (swiftc)');
  building ??= (async () => {
    mkdirSync(join(config.artifactsDir, 'bin'), { recursive: true });
    await run('swiftc', ['-O', SRC, '-o', bin], { timeout: 180000 });
    return bin;
  })().finally(() => (building = undefined));
  return building;
}

/** OCR the current viewport. Coordinates are returned in CSS pixels of the viewport. */
export async function ocr(page: Page, langs = 'en-US,ar-SA'): Promise<{ boxes: OcrBox[]; duration_ms: number }> {
  const t0 = now();
  const bin = await ocrBinary();
  const vp = (await page.evaluate(() => ({ w: window.innerWidth, h: window.innerHeight }))) as { w: number; h: number };
  const file = join(config.artifactsDir, `ocr-${process.pid}-${Date.now()}.png`);
  mkdirSync(config.artifactsDir, { recursive: true });
  writeFileSync(file, await page.screenshot({ type: 'png' }));
  try {
    const { stdout } = await run(bin, [file, langs], { timeout: 30000, maxBuffer: 8 << 20 });
    const raw = JSON.parse(stdout || '[]') as Omit<OcrBox, 'cx' | 'cy'>[];
    const boxes = raw.map((b) => {
      const x = b.x * vp.w, y = b.y * vp.h, w = b.w * vp.w, h = b.h * vp.h;
      return { text: b.text, conf: Math.round(b.conf * 100) / 100, x: Math.round(x), y: Math.round(y), w: Math.round(w), h: Math.round(h), cx: Math.round(x + w / 2), cy: Math.round(y + h / 2) };
    });
    return { boxes, duration_ms: ms(t0) };
  } finally {
    try {
      unlinkSync(file);
    } catch {}
  }
}

/** Find text on screen (case-insensitive). Exact matches rank before substring matches. */
export async function findText(page: Page, text: string): Promise<{ matches: OcrBox[]; duration_ms: number }> {
  const { boxes, duration_ms } = await ocr(page);
  const want = text.toLowerCase().trim();
  const exact = boxes.filter((b) => b.text.toLowerCase().trim() === want);
  const partial = boxes.filter((b) => b.text.toLowerCase().includes(want) && !exact.includes(b));
  return { matches: [...exact, ...partial].filter((b) => b.conf >= 0.3), duration_ms };
}
