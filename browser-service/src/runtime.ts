// Persistent browser runtime: one Chromium process (or CDP attachment), reusable contexts/pages, health checks and recovery.
import { chromium } from 'playwright';
import type { Browser, BrowserContext, Page } from 'playwright';
import { MUTATION_COUNTER } from './observe.ts';
import type { ObservationCache } from './observe.ts';
import { ApiError, Metrics, config, ms, now } from './util.ts';

export type Session = {
  id: string;
  context: BrowserContext;
  page: Page;
  lastUrl: string;
  crashed: boolean;
  queue: Promise<unknown>;
  pending: number;
  cache: ObservationCache;
  done: Map<string, Record<string, unknown>>; // idempotency results
};

export type Activity = { action: string; strategy: string; wait: string; startedAt: number };

export class BrowserRuntime {
  browser?: Browser;
  mode: 'launch' | 'cdp' = config.cdpUrl ? 'cdp' : 'launch';
  sessions = new Map<string, Session>();
  metrics = new Metrics();
  recoveries = 0;
  launches = 0;
  lastError = '';
  paused = false;
  stopped = false;
  current?: Activity;
  lastActionMs = 0;
  startedAt = Date.now();
  private starting?: Promise<Browser>;
  private healthTimer?: NodeJS.Timeout;
  private resumeWaiters: (() => void)[] = [];
  headless = config.headless;
  cdpUrl = config.cdpUrl;

  /** Return a connected browser, launching/attaching (or recovering) once. Concurrent callers share the same start. */
  async ensureBrowser(): Promise<Browser> {
    if (this.browser?.isConnected()) return this.browser;
    if (this.starting) return this.starting;
    this.starting = this.start().finally(() => (this.starting = undefined));
    return this.starting;
  }

  private async start(): Promise<Browser> {
    const wasRunning = this.launches > 0;
    let lastErr: unknown;
    for (let attempt = 0; attempt < 4; attempt++) {
      const t0 = now();
      try {
        const b = this.cdpUrl
          ? await chromium.connectOverCDP(this.cdpUrl, { timeout: 10000 })
          : await chromium.launch({ headless: this.headless, args: ['--disable-dev-shm-usage'] });
        this.metrics.observe(this.cdpUrl ? 'browser.cdp_connect' : 'browser.startup', ms(t0));
        this.launches++;
        b.on('disconnected', () => {
          if (this.browser === b) {
            this.browser = undefined;
            this.lastError = 'browser disconnected';
            for (const s of this.sessions.values()) s.crashed = true;
          }
        });
        this.browser = b;
        if (wasRunning) {
          this.recoveries++;
          await this.restoreSessions();
        }
        return b;
      } catch (err) {
        lastErr = err;
        this.lastError = err instanceof Error ? err.message.split('\n')[0] : String(err);
        // bounded exponential backoff between launch/attach attempts
        await new Promise((r) => setTimeout(r, 200 * 2 ** attempt));
      }
    }
    throw new ApiError(503, 'browser_disconnected', `could not start/attach browser: ${this.lastError}`, { cause: String(lastErr) });
  }

  private async newContext(b: Browser): Promise<BrowserContext> {
    // In CDP mode reuse the user's default context (visible), otherwise an isolated one.
    const ctx = this.cdpUrl && b.contexts().length > 0 ? b.contexts()[0] : await b.newContext({ viewport: { width: 1280, height: 860 } });
    await ctx.addInitScript(MUTATION_COUNTER);
    try {
      await ctx.grantPermissions(['clipboard-read', 'clipboard-write']);
    } catch {
      /* not supported in some CDP contexts */
    }
    return ctx;
  }

  private async newPage(s: Pick<Session, 'context'>): Promise<Page> {
    const page = await s.context.newPage();
    return page;
  }

  private wirePage(s: Session): void {
    s.page.on('crash', () => {
      s.crashed = true;
      this.lastError = `page crashed in session ${s.id}`;
    });
    s.page.on('framenavigated', (f) => {
      if (f === s.page.mainFrame()) {
        s.cache = {};
        if (f.url() !== 'about:blank') s.lastUrl = f.url();
      }
    });
  }

  /** After a crash/disconnect, recreate contexts/pages and return to the last known URL. */
  private async restoreSessions(): Promise<void> {
    const b = this.browser!;
    for (const s of this.sessions.values()) {
      const t0 = now();
      s.context = await this.newContext(b);
      s.page = await this.newPage(s);
      this.wirePage(s);
      s.crashed = false;
      s.cache = {};
      if (s.lastUrl) {
        try {
          await s.page.goto(s.lastUrl, { waitUntil: 'domcontentloaded', timeout: config.timeouts.navigate });
        } catch (err) {
          this.lastError = `restore navigation failed: ${(err as Error).message.split('\n')[0]}`;
        }
      }
      this.metrics.observe('browser.recovery', ms(t0));
    }
  }

  /** Get (or create) a healthy session. Recovers crashed pages transparently. */
  async session(id = 'default'): Promise<Session> {
    const b = await this.ensureBrowser();
    let s = this.sessions.get(id);
    if (!s) {
      const context = await this.newContext(b);
      const page = await context.newPage();
      s = { id, context, page, lastUrl: '', crashed: false, queue: Promise.resolve(), pending: 0, cache: {}, done: new Map() };
      this.wirePage(s);
      this.sessions.set(id, s);
      return s;
    }
    if (s.crashed || s.page.isClosed()) {
      const t0 = now();
      try {
        await Promise.race([s.page.close().catch(() => {}), new Promise((r) => setTimeout(r, 2000))]);
        s.page = await this.newPage(s);
      } catch {
        s.context = await this.newContext(b);
        s.page = await this.newPage(s);
      }
      this.wirePage(s);
      s.crashed = false;
      s.cache = {};
      this.recoveries++;
      if (s.lastUrl) await s.page.goto(s.lastUrl, { waitUntil: 'domcontentloaded', timeout: config.timeouts.navigate }).catch(() => {});
      this.metrics.observe('browser.recovery', ms(t0));
    }
    return s;
  }

  /** Run a state-changing operation through the session's sequential queue. */
  enqueue<T>(s: Session, fn: () => Promise<T>): Promise<T> {
    if (this.stopped) return Promise.reject(new ApiError(423, 'stopped', 'browser actions are stopped (emergency stop); resume to continue'));
    s.pending++;
    const run = async () => {
      await this.waitIfPaused();
      if (this.stopped) throw new ApiError(423, 'stopped', 'browser actions are stopped');
      return fn();
    };
    const p = s.queue.then(run, run);
    s.queue = p.catch(() => {}).finally(() => s.pending--);
    return p;
  }

  private waitIfPaused(): Promise<void> {
    if (!this.paused) return Promise.resolve();
    return new Promise((r) => this.resumeWaiters.push(r));
  }

  pause(): void {
    this.paused = true;
  }

  resume(): void {
    this.paused = false;
    this.stopped = false;
    const w = this.resumeWaiters.splice(0);
    w.forEach((r) => r());
  }

  stop(): void {
    this.stopped = true;
    // Release paused waiters so they observe the stop and reject.
    const w = this.resumeWaiters.splice(0);
    w.forEach((r) => r());
  }

  startHealthChecks(): void {
    if (this.healthTimer) return;
    this.healthTimer = setInterval(() => void this.healthCheck(), config.healthIntervalMs);
    this.healthTimer.unref();
  }

  /** Probe the browser and pages; proactively recover a disconnected browser when sessions exist. */
  async healthCheck(): Promise<Record<string, unknown>> {
    const result: Record<string, unknown> = { connected: !!this.browser?.isConnected() };
    if (!this.browser?.isConnected() && this.sessions.size > 0 && !this.starting) {
      try {
        await this.ensureBrowser();
        result.recovered = true;
      } catch (err) {
        result.error = (err as Error).message;
      }
    }
    for (const s of this.sessions.values()) {
      if (s.crashed || s.page.isClosed()) continue;
      try {
        await s.page.evaluate(() => 1, undefined);
      } catch {
        s.crashed = true;
      }
    }
    return result;
  }

  async status(): Promise<Record<string, unknown>> {
    const def = this.sessions.get('default');
    let title = '';
    let url = '';
    if (def && !def.crashed && !def.page.isClosed()) {
      url = def.page.url();
      title = await Promise.race([def.page.title().catch(() => ''), new Promise<string>((r) => setTimeout(() => r(''), 300))]);
    }
    return {
      connected: !!this.browser?.isConnected(),
      mode: this.mode,
      headless: this.headless,
      browser_version: this.browser?.version() ?? null,
      sessions: [...this.sessions.values()].map((s) => ({ id: s.id, url: s.crashed ? s.lastUrl : s.page.url(), pending: s.pending, crashed: s.crashed })),
      current_url: url,
      title,
      current_action: this.current?.action ?? null,
      current_strategy: this.current?.strategy ?? null,
      current_wait: this.current?.wait ?? null,
      last_action_ms: this.lastActionMs,
      last_error: this.lastError || null,
      launches: this.launches,
      recoveries: this.recoveries,
      paused: this.paused,
      stopped: this.stopped,
      uptime_s: Math.round((Date.now() - this.startedAt) / 1000),
    };
  }

  async close(): Promise<void> {
    if (this.healthTimer) clearInterval(this.healthTimer);
    const b = this.browser;
    this.browser = undefined;
    this.sessions.clear();
    if (b) await (this.cdpUrl ? b.close().catch(() => {}) : b.close().catch(() => {}));
  }

  /** Test hook: crash the whole browser process via the official CDP Browser.crash command. */
  async crashBrowser(): Promise<void> {
    const b = this.browser;
    if (!b) return;
    const gone = new Promise<void>((r) => b.once('disconnected', () => r()));
    const cdp = await b.newBrowserCDPSession();
    void cdp.send('Browser.crash').catch(() => {}); // never resolves: the process dies
    await Promise.race([gone, new Promise((r) => setTimeout(r, 5000))]);
  }

  /** Test hook: crash one page's renderer via CDP Page.crash. */
  async crashPage(id = 'default'): Promise<void> {
    const s = this.sessions.get(id);
    if (!s) return;
    const crashed = new Promise<void>((r) => s.page.once('crash', () => r()));
    const cdp = await s.context.newCDPSession(s.page);
    void cdp.send('Page.crash').catch(() => {});
    await Promise.race([crashed, new Promise((r) => setTimeout(r, 5000))]);
  }
}
