// APEX browser service: localhost-only HTTP API over a persistent Playwright runtime.
import { createServer } from 'node:http';
import type { IncomingMessage, Server, ServerResponse } from 'node:http';
import { act, editor, extract, history, navigate, observe, screenshot, tabs, visualOp } from './actions.ts';
import { section } from './section.ts';
import { prepare } from './prepare.ts';
import { links } from './links.ts';
import { gate } from './gate.ts';
import { quiz } from './quiz.ts';
import { lastPageOf, nav, persistNavStates } from './navigator.ts';
import { Learning, learn } from './learning.ts';
import { StagehandAdvisor } from './stagehand-advisor.ts';
import { ActionLog, Controller, JsonStore, acquireProcessLock, cdpPort, foreignCdpClients } from './control.ts';
import type { Lease, ProcessLock } from './control.ts';
import { join } from 'node:path';
import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { BrowserRuntime } from './runtime.ts';
import { ApiError, classify, config } from './util.ts';

async function readJson(req: IncomingMessage): Promise<any> {
  const chunks: Buffer[] = [];
  let size = 0;
  for await (const c of req) {
    size += (c as Buffer).length;
    if (size > 8 << 20) throw new ApiError(413, 'too_large', 'request body too large');
    chunks.push(c as Buffer);
  }
  if (chunks.length === 0) return {};
  try {
    return JSON.parse(Buffer.concat(chunks).toString('utf8'));
  } catch {
    throw new ApiError(400, 'invalid_json', 'request body must be JSON');
  }
}

function send(res: ServerResponse, status: number, body: unknown) {
  res.writeHead(status, { 'Content-Type': 'application/json; charset=utf-8' });
  res.end(JSON.stringify(body));
}

// Requests that only read state are open to any local caller; everything else needs the controller lease when one is held.
function readOnly(key: string, body: any): boolean {
  if (key.startsWith('GET ')) return true;
  if (['POST /v1/observe', 'POST /v1/extract', 'POST /v1/section', 'POST /v1/links', 'POST /v1/visual', 'POST /v1/screenshot', 'POST /v1/activity', 'POST /v1/lease'].includes(key)) return true;
  if (key === 'POST /v1/nav') return body?.op === 'state' || body?.op === 'inspect' || body?.op === 'describe';
  if (key === 'POST /v1/learn') return ['state', 'memory', 'explain'].includes(body?.op);
  if (key === 'POST /v1/editor') return body?.op === 'detect' || body?.op === 'read';
  if (key === 'POST /v1/control') return body?.op === 'stop' || body?.op === 'pause'; // an emergency stop is never locked out
  if (key === 'POST /v1/gate') return body?.dry_run === true;
  return false;
}

export type AppOptions = { stateDir?: string; processLock?: ProcessLock; advisor?: StagehandAdvisor };

export function createApp(rt: BrowserRuntime, opts: AppOptions = {}): Server {
  // Persistent state is opt-in: the service entrypoint passes <artifacts>/state; an embedded or test app gets its own
  // temporary directory so it can never replay another run's recorded actions.
  const stateDir = opts.stateDir ?? mkdtempSync(join(tmpdir(), 'apex-browser-state-'));
  const leaseStore = new JsonStore<{ lease: Lease | null }>(join(stateDir, 'lease.json'), { lease: null });
  const controller = new Controller(undefined, (l) => {
    leaseStore.data.lease = l ?? null;
    leaseStore.save(true);
  });
  // A lease survives a service restart until it expires, so a crash does not open the browser to other callers.
  if (leaseStore.data.lease && leaseStore.data.lease.expires_at > Date.now()) controller.lease = leaseStore.data.lease;
  const actions = new ActionLog(join(stateDir, 'actions.json'));
  const inflight = new Map<string, Promise<unknown>>();
  persistNavStates(join(stateDir, 'nav.json'));
  const learning = new Learning(rt, stateDir);
  const advisor = opts.advisor ?? new StagehandAdvisor();
  rt.lastPageOf ??= lastPageOf;
  let foreign: { at: number; clients: { pid: number; command: string }[] } = { at: 0, clients: [] };
  const foreignClients = () => {
    if (!rt.cdpUrl) return [];
    if (Date.now() - foreign.at > 5000) foreign = { at: Date.now(), clients: foreignCdpClients(rt.cdpUrl) };
    return foreign.clients;
  };
  const controlStatus = () => ({ lease: controller.status(), process_lock: opts.processLock ? { path: opts.processLock.path, key: opts.processLock.key } : null,
    foreign_cdp_clients: foreignClients(), persisted_actions: actions.store.data.actions.length, state_dir: stateDir });
  const routes: Record<string, (body: any, signal?: AbortSignal) => Promise<unknown>> = {
    'POST /v1/navigate': (b) => navigate(rt, b),
    'POST /v1/observe': (b) => observe(rt, b),
    'POST /v1/act': (b) => act(rt, b),
    'POST /v1/editor': (b) => editor(rt, b),
    'POST /v1/screenshot': (b) => screenshot(rt, b),
    'POST /v1/history': (b) => history(rt, b),
    'POST /v1/tabs': (b) => tabs(rt, b),
    'POST /v1/extract': (b) => extract(rt, b),
    'POST /v1/section': (b) => section(rt, b),
    'POST /v1/prepare': (b) => prepare(rt, b),
    'POST /v1/links': (b) => links(rt, b),
    'POST /v1/gate': (b) => gate(rt, b),
    'POST /v1/quiz': (b) => quiz(rt, b),
    'POST /v1/advisor': (b, signal) => advisor.call(rt, b, signal),
    'POST /v1/nav': (b) => nav(rt, b),
    'GET /v1/nav': () => nav(rt, { op: 'state' }),
    'POST /v1/learn': (b) => learn(rt, learning, b),
    'GET /v1/learn': () => learn(rt, learning, { op: 'state' }),
    'GET /v1/activity': async () => ({ entries: rt.activity.slice(-50).reverse(), current: rt.current ?? null }),
    'POST /v1/activity': async () => ({ entries: rt.activity.slice(-50).reverse(), current: rt.current ?? null }),
    'POST /v1/visual': (b) => visualOp(rt, b),
    'GET /v1/health': async () => ({ ...(await rt.status()), control: controlStatus() }),
    'GET /v1/lease': async () => controlStatus(),
    'POST /v1/lease': async (b) => {
      switch (b.op) {
        case 'acquire': {
          if (!b.owner) throw new ApiError(422, 'invalid_request', 'owner is required');
          const l = controller.acquire(String(b.owner).slice(0, 120), b.ttl_ms, b.token, Number.isInteger(b.pid) && b.pid > 0 ? b.pid : undefined);
          return { token: l.token, owner: l.owner, expires_at: new Date(l.expires_at).toISOString(), renewals: l.renewals };
        }
        case 'release': return { released: controller.release(String(b.token ?? '')) };
        case 'status': return controlStatus();
        default: throw new ApiError(422, 'invalid_request', 'op must be acquire|release|status');
      }
    },
    'GET /v1/metrics': async () => ({ metrics: rt.metrics.snapshot() }),
    'POST /v1/control': async (b) => {
      switch (b.op) {
        case 'pause': rt.pause(); break;
        case 'resume': rt.resume(); break;
        case 'stop': rt.stop(); break;
        case 'recover': await rt.healthCheck(); await rt.session(b.session); break;
        case 'disconnect': await rt.disconnect(); break;
        case 'reconnect': await rt.reconnect(); break;
        case 'crash': // test hook for recovery benchmarks; disabled unless BROWSER_TEST_HOOKS=1
          if (process.env.BROWSER_TEST_HOOKS !== '1') throw new ApiError(403, 'forbidden', 'test hooks are disabled');
          await rt.crashBrowser();
          break;
        default: throw new ApiError(422, 'invalid_request', 'op must be pause|resume|stop|recover|disconnect|reconnect');
      }
      return { ok: true, ...(await rt.status()) };
    },
  };
  return createServer(async (req, res) => {
    // Only same-machine, non-browser callers: reject requests carrying a browser Origin.
    if (req.headers.origin) return send(res, 403, { code: 'forbidden_origin', message: 'browser-origin requests are not accepted' });
    // DNS-rebinding protection: only loopback host names.
    const host = (req.headers.host ?? '').replace(/:\d+$/, '').replace(/^\[|\]$/g, '').toLowerCase();
    if (host && !['127.0.0.1', 'localhost', '::1'].includes(host)) return send(res, 421, { code: 'forbidden_host', message: 'loopback host names only' });
    const key = `${req.method} ${(req.url ?? '').split('?')[0]}`;
    const handler = routes[key];
    if (!handler) return send(res, 404, { code: 'not_found', message: `unknown route ${key}` });
    try {
      const body = req.method === 'POST' ? await readJson(req) : {};
      const requestAbort = new AbortController();
      res.once('close', () => { if (!res.writableEnded) requestAbort.abort(); });
      if (!readOnly(key, body)) {
        controller.check((req.headers['x-apex-lease'] as string | undefined) ?? body.lease);
        delete body.lease;
        // A replayed idempotency key returns the recorded result, even across a crash or restart: never act twice.
        const ik = typeof body.idempotency_key === 'string' && body.idempotency_key ? `${key}|${body.idempotency_key}` : '';
        const prior = ik ? actions.get(ik) : undefined;
        if (prior) return send(res, 200, { ...(prior.result as object), deduplicated: true, replayed_from: prior.at });
        // The same key while the first request is still running (a client that timed out and retried, or a
        // connection that dropped mid-action): wait for that run instead of acting a second time.
        const running = ik ? inflight.get(ik) : undefined;
        if (running) return send(res, 200, { ...((await running) as object), deduplicated: true, in_flight: true });
        const p = handler(body, requestAbort.signal);
        if (ik) inflight.set(ik, p.catch(() => ({ outcome: 'failed', reason: 'the original request failed' })));
        try {
          const result = await p;
          if (ik) actions.put(ik, key, result);
          return send(res, 200, result);
        } finally {
          if (ik) inflight.delete(ik);
        }
      }
      send(res, 200, await handler(body, requestAbort.signal));
    } catch (err) {
      const e = classify(err);
      if (e.status >= 500) rt.lastError = e.message;
      send(res, e.status, { code: e.code, message: e.message, details: e.details });
    }
  });
}

// Entrypoint when run directly: `node src/server.ts`.
if (import.meta.url === `file://${process.argv[1]}`) {
  const rt = new BrowserRuntime();
  // Only one browser service may attach to a given Chrome: a second one would race on the same signed-in tabs.
  let lock: ProcessLock | undefined;
  if (rt.cdpUrl && process.env.BROWSER_ALLOW_SHARED_CDP !== '1') {
    try {
      lock = acquireProcessLock(`cdp-${new URL(rt.cdpUrl).hostname}-${cdpPort(rt.cdpUrl)}`);
      process.on('exit', () => lock?.release());
    } catch (e) {
      console.error(JSON.stringify({ msg: 'refusing to start: the browser is already controlled', error: (e as Error).message }));
      process.exit(3);
    }
    const others = foreignCdpClients(rt.cdpUrl);
    if (others.length) console.error(JSON.stringify({ msg: 'warning: other processes are connected to the same Chrome', clients: others }));
  }
  rt.startHealthChecks();
  const server = createApp(rt, { processLock: lock, stateDir: join(config.artifactsDir, 'state') });
  server.listen(config.port, config.host, () => {
    console.log(JSON.stringify({ msg: 'APEX browser service listening', host: config.host, port: config.port, headless: config.headless, mode: rt.mode }));
  });
  const shutdown = async () => {
    lock?.release();
    server.close();
    await rt.close();
    process.exit(0);
  };
  process.on('SIGINT', shutdown);
  process.on('SIGTERM', shutdown);
  // Launch eagerly so the first action does not pay the startup cost.
  rt.ensureBrowser().catch((e) => console.error(JSON.stringify({ msg: 'initial browser launch failed', error: String(e) })));
}
