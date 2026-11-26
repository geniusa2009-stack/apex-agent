// APEX browser service: localhost-only HTTP API over a persistent Playwright runtime.
import { createServer } from 'node:http';
import type { IncomingMessage, Server, ServerResponse } from 'node:http';
import { act, editor, extract, history, navigate, observe, screenshot, tabs, visualOp } from './actions.ts';
import { section } from './section.ts';
import { prepare } from './prepare.ts';
import { links } from './links.ts';
import { gate } from './gate.ts';
import { quiz } from './quiz.ts';
import { nav } from './navigator.ts';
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

export function createApp(rt: BrowserRuntime): Server {
  const routes: Record<string, (body: any) => Promise<unknown>> = {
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
    'POST /v1/nav': (b) => nav(rt, b),
    'GET /v1/nav': () => nav(rt, { op: 'state' }),
    'GET /v1/activity': async () => ({ entries: rt.activity.slice(-50).reverse(), current: rt.current ?? null }),
    'POST /v1/activity': async () => ({ entries: rt.activity.slice(-50).reverse(), current: rt.current ?? null }),
    'POST /v1/visual': (b) => visualOp(rt, b),
    'GET /v1/health': async () => rt.status(),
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
      send(res, 200, await handler(body));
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
  rt.startHealthChecks();
  const server = createApp(rt);
  server.listen(config.port, config.host, () => {
    console.log(JSON.stringify({ msg: 'APEX browser service listening', host: config.host, port: config.port, headless: config.headless, mode: rt.mode }));
  });
  const shutdown = async () => {
    server.close();
    await rt.close();
    process.exit(0);
  };
  process.on('SIGINT', shutdown);
  process.on('SIGTERM', shutdown);
  // Launch eagerly so the first action does not pay the startup cost.
  rt.ensureBrowser().catch((e) => console.error(JSON.stringify({ msg: 'initial browser launch failed', error: String(e) })));
}
