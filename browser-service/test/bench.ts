// Browser performance benchmark against the local lab. Measures end-to-end HTTP API latency
// (client-side) for each operation and writes docs/BENCHMARKS.md. Run: `npm run bench`.
import { writeFileSync } from 'node:fs';
import type { AddressInfo } from 'node:net';
import os from 'node:os';
import { createLab } from '../lab/server.ts';
import { BrowserRuntime } from '../src/runtime.ts';
import { createApp } from '../src/server.ts';
import { quantile } from '../src/util.ts';

const N = Number(process.env.BENCH_N ?? 100);

async function listen(server: import('node:http').Server): Promise<string> {
  await new Promise<void>((r) => server.listen(0, '127.0.0.1', () => r()));
  return `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
}

let api = '';
async function post(path: string, body: unknown): Promise<any> {
  const res = await fetch(api + path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  const j = await res.json();
  if (res.status !== 200) throw new Error(`${path} ${res.status} ${JSON.stringify(j)}`);
  return j;
}

type Row = { name: string; n: number; p50: number; p95: number; p99: number; max: number; note: string };
const rows: Row[] = [];

async function measure(name: string, n: number, fn: (i: number) => Promise<unknown>, note = '', setup?: () => Promise<unknown>) {
  const samples: number[] = [];
  for (let i = 0; i < n; i++) {
    if (setup) await setup();
    const t0 = performance.now();
    await fn(i);
    samples.push(performance.now() - t0);
  }
  samples.sort((a, b) => a - b);
  const r = { name, n, p50: quantile(samples, 0.5), p95: quantile(samples, 0.95), p99: quantile(samples, 0.99), max: Math.round(samples.at(-1)! * 100) / 100, note };
  rows.push(r);
  console.log(JSON.stringify(r));
}

const { server: labServer } = createLab();
const lab = await listen(labServer);

// Cold start: fresh runtime each sample (process launch + first context/page).
await measure('browser cold start (launch + first page)', 5, async () => {
  const r = new BrowserRuntime();
  r.headless = true;
  await r.session();
  await r.close();
}, 'new Chromium process each sample');

const rt = new BrowserRuntime();
rt.headless = true;
const apiServer = createApp(rt);
api = await listen(apiServer);
await post('/v1/navigate', { url: lab + '/' });

await measure('navigate (domcontentloaded, local page)', N, (i) => post('/v1/navigate', { url: lab + (i % 2 ? '/' : '/nav2'), force: true }), 'browser reused');
await measure('navigate skipped (already on URL)', N, () => post('/v1/navigate', { url: lab + '/' }), 'redundant navigation avoided');
await post('/v1/navigate', { url: lab + '/form', force: true });
await measure('observe full (form page)', N, () => post('/v1/observe', { mode: 'full' }), 'DOM/a11y collection');
await measure('observe incremental (unchanged)', N, () => post('/v1/observe', { mode: 'incremental' }), 'mutation-version probe only');
await measure('observe full + aria snapshot', 30, () => post('/v1/observe', { mode: 'full', include_aria: true }), 'Playwright ariaSnapshot');
await measure('act fill by label (+value verification)', N, (i) => post('/v1/act', { action: 'fill', target: { label: 'Full name' }, value: 'User ' + i }));
await measure('act click with expectation (validation errors)', N, () =>
  post('/v1/act', { action: 'click', target: { role: 'button', name: 'Validate form' }, expect: { element_visible: { text: 'Email is invalid' } } }));
await measure('act click delayed element (/dynamic, 400ms appearance)', 20, () =>
  post('/v1/act', { action: 'click', target: { role: 'button', name: 'Load more' }, expect: { text_visible: 'Loaded!' } }),
  'includes the page\'s own 400 ms delay', () => post('/v1/navigate', { url: lab + '/dynamic', force: true }));
await post('/v1/navigate', { url: lab + '/complex', force: true });
await measure('observe full (complex page: 40-row table, 60 links)', N, () => post('/v1/observe', { mode: 'full' }));
await measure('act hover by accessible name only (no role)', N, () => post('/v1/act', { action: 'hover', target: { name: 'View Product 37' } }), 'name to role resolution cost');
await measure('act fill by label in a large page', N, (i) => post('/v1/act', { action: 'fill', target: { label: 'Recipient' }, value: 'R' + i }));
await post('/v1/navigate', { url: lab + '/editor/textarea', force: true });
await measure('editor set + verify (textarea)', 50, (i) => post('/v1/editor', { op: 'set', code: `def solve():\n    return ${i}\n` }));
await post('/v1/navigate', { url: lab + '/editor/monaco', force: true });
await post('/v1/act', { action: 'hover', target: { css: '#container[data-ready="1"]' } });
await measure('editor set + verify (Monaco, clipboard paste)', 30, (i) => post('/v1/editor', { op: 'set', code: `def solve(a):\n    if (a > ${i}):\n        return [a, {"k": (1, 2)}]\n    return []` }));

const browserMetrics = rt.metrics.snapshot();
await rt.close();
apiServer.close();
labServer.close();

const fmt = (v: number) => v.toFixed(1);
const md = [
  '# Browser benchmarks (measured)',
  '',
  `Generated by \`npm run bench\` on ${new Date().toISOString()} — ${os.cpus()[0]?.model ?? 'unknown CPU'}, ${os.platform()} ${os.release()}, Node ${process.version}, headless Chromium (Playwright 1.65.1).`,
  '',
  'Latency is measured client-side around each HTTP call to the browser service (includes JSON/HTTP overhead) against the local deterministic lab (`lab/server.ts`), so network latency of real sites is **not** included.',
  '',
  '| Operation | n | p50 ms | p95 ms | p99 ms | max ms | Note |',
  '|---|---:|---:|---:|---:|---:|---|',
  ...rows.map((r) => `| ${r.name} | ${r.n} | ${fmt(r.p50)} | ${fmt(r.p95)} | ${fmt(r.p99)} | ${fmt(r.max)} | ${r.note} |`),
  '',
  'p95/p99 with n < 20 are not statistically meaningful and are shown for completeness only.',
  '',
  '## Server-side stage timings (same run)',
  '',
  '| Metric | n | p50 ms | p95 ms | p99 ms |',
  '|---|---:|---:|---:|---:|',
  ...browserMetrics.map((m: any) => `| ${m.name} | ${m.count} | ${m.p50_ms} | ${m.p95_ms} | ${m.p99_ms} |`),
  '',
].join('\n');
writeFileSync(new URL('../../docs/' + (process.env.BENCH_OUT ?? 'BENCHMARKS.md'), import.meta.url), md);
console.log('wrote docs/BENCHMARKS.md');
process.exit(0);
