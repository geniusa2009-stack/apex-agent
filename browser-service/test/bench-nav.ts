// Navigation benchmark: latency p50/p95 per scenario, plus CPU and memory of the browser service and its Chromium.
// Run: npm run bench:nav   (headless Chromium on the deterministic lab; no network)
import { execFileSync } from 'node:child_process';
import { mkdtempSync } from 'node:fs';
import type { AddressInfo } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createLab } from '../lab/server.ts';
import { BrowserRuntime } from '../src/runtime.ts';
import { createApp } from '../src/server.ts';

const N = Number(process.env.N ?? 7);
const lab0 = createLab();
await new Promise<void>((r) => lab0.server.listen(0, '127.0.0.1', () => r()));
const lab = `http://127.0.0.1:${(lab0.server.address() as AddressInfo).port}`;
const rt = new BrowserRuntime();
rt.headless = true;
const app = createApp(rt, { stateDir: mkdtempSync(join(tmpdir(), 'apex-bench-')) });
await new Promise<void>((r) => app.listen(0, '127.0.0.1', () => r()));
const api = `http://127.0.0.1:${(app.address() as AddressInfo).port}`;
const post = async (p: string, b: unknown) => (await fetch(api + p, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify(b) })).json() as Promise<any>;

/** RSS (MB) and cumulative CPU seconds of a process tree (macOS/Linux ps). */
function tree(root: number): { rssMB: number; cpuS: number; procs: number } {
  const rows = execFileSync('ps', ['-axo', 'pid=,ppid=,rss=,time='], { encoding: 'utf8' }).trim().split('\n').map((l) => l.trim().split(/\s+/));
  const kids = new Map<number, number[]>();
  for (const [pid, ppid] of rows) kids.set(Number(ppid), [...(kids.get(Number(ppid)) ?? []), Number(pid)]);
  const want = new Set<number>([root]);
  const stack = [root];
  while (stack.length) for (const k of kids.get(stack.pop()!) ?? []) if (!want.has(k)) want.add(k), stack.push(k);
  let rss = 0, cpu = 0;
  for (const [pid, , r, t] of rows) {
    if (!want.has(Number(pid))) continue;
    rss += Number(r);
    const parts = t.split(/[:-]/).map(Number);
    cpu += parts.length === 3 ? parts[0] * 60 + parts[1] + parts[2] / 100 : parts.length === 2 ? parts[0] * 60 + parts[1] : 0;
  }
  return { rssMB: rss / 1024, cpuS: cpu, procs: want.size };
}

const scen: [string, string, any][] = [
  ['document scroll + click', '/navlab/long', { op: 'interact', target: { role: 'button', name: 'Reach me' } }],
  ['nested lazy container + click', '/navlab/nested', { op: 'interact', target: { role: 'button', name: 'Open exercise' } }],
  ['wheel trap (3 failures → recovery)', '/navlab/wheel-trap', { op: 'interact', target: { role: 'button', name: 'Finish reading' } }],
  ['overlay dismiss + click', '/navlab/overlay', { op: 'interact', target: { role: 'button', name: 'Behind button' } }],
  ['delayed reaction (2.5 s) verified', '/navlab/delayed', { op: 'interact', target: { role: 'button', name: 'Check answer' } }],
  ['selection-only (class) verified', '/navlab/selection-only', { op: 'interact', target: { text: 'Option B', exact: true } }],
  ['late control (1.5 s) waited for', '/navlab/late-control', { op: 'interact', target: { role: 'button', name: 'Submit step' } }],
  ['editor set with replace + integrity', '/navlab/editor-starter', { _editor: true }],
  ['virtualised row 734', '/navlab/virtual', { op: 'interact', target: { role: 'button', name: 'Record 734', exact: true }, timeout_ms: 60000 }],
  ['long page: target absent', '/navlab/long', { op: 'reach', target: { text: 'Nonexistent control' }, visual: false }],
  ['sign-in wall → blocked', '/navlab/login', { op: 'reach', target: { text: 'Lesson 3' } }],
];
const q = (a: number[], p: number) => [...a].sort((x, y) => x - y)[Math.min(a.length - 1, Math.floor(p * a.length))];
await post('/v1/navigate', { url: lab + '/navlab/long', force: true }); // warm up the browser
const browserRoot = process.pid;
const start = tree(browserRoot);
const cpu0 = process.cpuUsage();
const t0 = performance.now();
let peak = start.rssMB;
console.log(`| scenario | runs | p50 ms | p95 ms | outcomes |\n|---|---|---|---|---|`);
for (const [name, path, body] of scen) {
  const ts: number[] = [];
  const outs = new Set<string>();
  for (let i = 0; i < N; i++) {
    await post('/v1/navigate', { url: lab + path, force: true });
    const s = performance.now();
    const r = body._editor ? await post('/v1/editor', { op: 'set', code: `print(${i})`, replace: true }) : await post('/v1/nav', body);
    ts.push(performance.now() - s);
    outs.add(String(r.outcome ?? (r.verified ? 'verified' : r.code ?? 'unverified')));
    peak = Math.max(peak, tree(browserRoot).rssMB);
  }
  console.log(`| ${name} | ${N} | ${Math.round(q(ts, 0.5))} | ${Math.round(q(ts, 0.95))} | ${[...outs].join(', ')} |`);
}
const wall = (performance.now() - t0) / 1000;
const end = tree(browserRoot);
const svc = process.cpuUsage(cpu0);
console.log(`\nwall ${wall.toFixed(1)} s · service process CPU ${((svc.user + svc.system) / 1e6).toFixed(1)} s (${(((svc.user + svc.system) / 1e6 / wall) * 100).toFixed(0)}% of one core)` +
  ` · service + Chromium CPU ${(end.cpuS - start.cpuS).toFixed(1)} s (${(((end.cpuS - start.cpuS) / wall) * 100).toFixed(0)}% of one core)` +
  ` · RSS service + Chromium start ${start.rssMB.toFixed(0)} MB, end ${end.rssMB.toFixed(0)} MB, peak ${peak.toFixed(0)} MB (${end.procs} processes)` +
  ` · service heap ${(process.memoryUsage().heapUsed / 1048576).toFixed(0)} MB`);
await rt.close();
process.exit(0);
