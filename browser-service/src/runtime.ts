// Persistent browser runtime: one Chromium process (or CDP attachment to the user's browser), reusable contexts,
// multiple tabs per session, health checks and recovery.
import { mkdirSync } from 'node:fs';
import { basename, join } from 'node:path';
import { chromium } from 'playwright';
import type { Browser, BrowserContext, Dialog, Download, Page } from 'playwright';
import { MUTATION_COUNTER } from './observe.ts';
import type { Descriptor, ObservationCache } from './observe.ts';
import { LocatorCache } from './resolve.ts';
import { ApiError, Metrics, config, ms, now } from './util.ts';

export type DialogRecord = { type: string; message: string; action: 'accepted' | 'dismissed'; at: number };
export type DownloadRecord = { url: string; filename: string; path?: string; status: 'saved' | 'blocked' | 'failed'; at: number };

export type Session = {
  id: string;
  context: BrowserContext;
  pages: Page[];
  active: number;
  page: Page; // = pages[active]
  lastUrls: string[];
  crashed: boolean;
  queue: Promise<unknown>;
  pending: number;
  cache: ObservationCache;
  refs: Map<string, Descriptor>;
  locators: LocatorCache;
  done: Map<string, Record<string, unknown>>; // idempotency results
  dialogPolicy: 'accept' | 'dismiss';
  dialogs: DialogRecord[];
  allowDownload: boolean;
  downloads: DownloadRecord[];
  restore: { urls: string[]; active: string }; // updated only on navigation/tab changes, never on teardown
};

export const lastUrlOf = (s: Session): string => s.lastUrls[s.active] ?? '';

export type Activity = { action: string; strategy: string; wait: string; startedAt: number };

/** One interaction as it happened: what was pressed, whether it landed, and where the page went. */
export type ActivityEntry = {
  at: string;
  action: string;
  target: string;
  strategy: string | null;
  ok: boolean;
  detail: string;
  url_before: string;
  url_after: string;
  navigated: boolean;
  duration_ms: number;
};

export class BrowserRuntime {
  browser?: Browser;
  mode: 'launch' | 'cdp' = config.cdpUrl ? 'cdp' : 'launch';
  sessions = new Map<string, Session>();
  metrics = new Metrics();
  recoveries = 0;
  launches = 0;
  lastError = '';
  /** The newest interactions, for the dashboard and for explaining an outcome after the fact. */
  activity: ActivityEntry[] = [];
  record(entry: ActivityEntry): void {
    this.activity.push(entry);
    if (this.activity.length > 100) this.activity.splice(0, this.activity.length - 100);
  }

  paused = false;
  stopped = false;
  detached = false; // explicit user disconnect: do not auto-reconnect
  current?: Activity;
  /** Last page a session was working in, from persisted navigation state (set by the server). */
  lastPageOf?: (sessionId: string) => string | undefined;
  lastActionMs = 0;
  startedAt = Date.now();
  private starting?: Promise<Browser>;
  private healthTimer?: NodeJS.Timeout;
  private resumeWaiters: (() => void)[] = [];
  headless = config.headless;
  cdpUrl = config.cdpUrl;

  async ensureBrowser(): Promise<Browser> {
    if (this.detached) throw new ApiError(503, 'browser_detached', 'browser was disconnected by the user; reconnect to continue');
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
        if (wasRunning && this.sessions.size > 0) {
          this.recoveries++;
          await this.restoreSessions();
        }
        return b;
      } catch (err) {
        lastErr = err;
        this.lastError = err instanceof Error ? err.message.split('\n')[0] : String(err);
        await new Promise((r) => setTimeout(r, 200 * 2 ** attempt)); // bounded exponential backoff
      }
    }
    throw new ApiError(503, 'browser_disconnected', `could not start/attach browser: ${this.lastError}`, { cause: String(lastErr) });
  }

  private async newContext(b: Browser): Promise<BrowserContext> {
    // CDP: reuse the user's default (authenticated) context; cookies/tokens are never read by APEX.
    const ctx = this.cdpUrl && b.contexts().length > 0 ? b.contexts()[0] : await b.newContext({ viewport: { width: 1280, height: 860 }, acceptDownloads: true });
    await ctx.addInitScript(MUTATION_COUNTER);
    try {
      await ctx.grantPermissions(['clipboard-read', 'clipboard-write']);
    } catch {
      /* not supported in some CDP contexts */
    }
    return ctx;
  }

  addPage(s: Session, page: Page): void {
    if (s.pages.includes(page)) return;
    s.pages.push(page);
    s.lastUrls.push('');
    page.on('crash', () => {
      s.crashed = true;
      this.lastError = `page crashed in session ${s.id}`;
    });
    page.on('framenavigated', (f) => {
      if (f !== page.mainFrame()) return;
      const i = s.pages.indexOf(page);
      if (page === s.page) {
        s.cache = {};
      }
      if (i >= 0 && f.url() !== 'about:blank') s.lastUrls[i] = f.url();
      this.snapshotRestore(s);
    });
    page.on('dialog', (d: Dialog) => void this.handleDialog(s, d));
    page.on('download', (d: Download) => void this.handleDownload(s, d));
    page.on('close', () => {
      const i = s.pages.indexOf(page);
      if (i < 0) return;
      s.pages.splice(i, 1);
      s.lastUrls.splice(i, 1);
      if (s.pages.length === 0) return;
      if (s.active >= s.pages.length) s.active = s.pages.length - 1;
      s.page = s.pages[s.active];
    });
  }

  snapshotRestore(s: Session): void {
    if (!this.browser?.isConnected() || s.crashed) return;
    const urls = s.pages.map((p) => p.url()).filter((u) => u && u !== 'about:blank');
    if (urls.length) s.restore = { urls, active: s.page?.url() && s.page.url() !== 'about:blank' ? s.page.url() : urls[0] };
  }

  private wireContext(s: Session, ctx: BrowserContext): void {
    // New tabs opened by the page (target=_blank, window.open) join the session.
    ctx.on('page', (p) => {
      if (s.context === ctx) this.addPage(s, p);
    });
  }

  /** Native dialogs (alert/confirm/prompt/beforeunload): dismissed unless the triggering action was approved. */
  private async handleDialog(s: Session, d: Dialog): Promise<void> {
    const accept = d.type() === 'alert' || s.dialogPolicy === 'accept';
    s.dialogs.push({ type: d.type(), message: d.message().slice(0, 300), action: accept ? 'accepted' : 'dismissed', at: Date.now() });
    if (s.dialogs.length > 50) s.dialogs.shift();
    await (accept ? d.accept() : d.dismiss()).catch(() => {});
  }

  /** Downloads are saved only when the current action explicitly allowed them (user-authorised task). */
  private async handleDownload(s: Session, d: Download): Promise<void> {
    const rec: DownloadRecord = { url: d.url(), filename: basename(d.suggestedFilename()).replace(/[^\w.\- ]+/g, '_'), status: 'blocked', at: Date.now() };
    s.downloads.push(rec);
    if (s.downloads.length > 50) s.downloads.shift();
    if (!s.allowDownload) {
      await d.cancel().catch(() => {});
      return;
    }
    try {
      const dir = join(config.artifactsDir, 'downloads');
      mkdirSync(dir, { recursive: true });
      const path = join(dir, `${Date.now()}-${rec.filename}`);
      await d.saveAs(path);
      rec.path = path;
      rec.status = 'saved';
    } catch {
      rec.status = 'failed';
    }
  }

  private async freshSession(id: string, b: Browser): Promise<Session> {
    const context = await this.newContext(b);
    const s: Session = {
      id, context, pages: [], active: 0, page: undefined as unknown as Page, lastUrls: [], crashed: false, queue: Promise.resolve(), pending: 0,
      cache: {}, refs: new Map(), locators: new LocatorCache(), done: new Map(), dialogPolicy: 'dismiss', dialogs: [], allowDownload: false, downloads: [],
      restore: { urls: [], active: '' },
    };
    this.wireContext(s, context);
    // With CDP we are joining the user's authenticated browser. Prefer a
    // visible QUREO lesson tab over the APEX dashboard or a blank tab so a
    // browser task starts on the actual learning page the user opened.
    // We never inspect cookies, storage, or hidden application state.
    // After a restart, the tab this session was last working in (persisted navigation state) wins; then a tab matching
    // BROWSER_ADOPT_TAB_PATTERN (default: a QUREO lesson tab); otherwise a new tab.
    let existing: Page | undefined;
    if (this.cdpUrl) {
      const pages = context.pages();
      // A remembered sign-in page is not worth returning to when a working tab exists (the user signed in elsewhere).
      const remembered = this.lastPageOf?.(id) ?? '';
      const last = /\/(login|log-in|signin|sign-in|sign_in|auth)(\/|\?|#|$)/i.test(remembered.replace(/^https?:\/\/[^/]+/, '') + '/') ? '' : remembered;
      const adopt = new RegExp(process.env.BROWSER_ADOPT_TAB_PATTERN ?? '^https://me-tp\\.qureo\\.education/');
      existing = (last && pages.find((p) => p.url() === last)) || (last && pages.find((p) => p.url().split('#')[0] === last.split('#')[0])) || pages.find((p) => adopt.test(p.url()));
    }
    const page = existing ?? await context.newPage();
    this.addPage(s, page);
    s.page = page;
    s.active = s.pages.indexOf(page);
    return s;
  }

  private async restoreSessions(): Promise<void> {
    const b = this.browser!;
    for (const s of this.sessions.values()) {
      const t0 = now();
      const activeUrl = s.restore.active || lastUrlOf(s);
      const urls = s.restore.urls.length ? s.restore.urls : s.lastUrls.filter(Boolean);
      const keep = s.restore;
      const fresh = await this.freshSession(s.id, b);
      Object.assign(s, { context: fresh.context, pages: fresh.pages, active: 0, page: fresh.page, lastUrls: fresh.lastUrls, crashed: false, cache: {}, refs: new Map(), restore: keep });
      this.wireContext(s, fresh.context);
      // Restore every tab (active one first) so a recoverable crash does not lose the workflow position.
      const order = [activeUrl, ...urls.filter((u) => u !== activeUrl)].filter(Boolean);
      for (let i = 0; i < order.length; i++) {
        try {
          const p = i === 0 ? s.page : await s.context.newPage();
          this.addPage(s, p);
          await p.goto(order[i], { waitUntil: 'domcontentloaded', timeout: config.timeouts.navigate });
        } catch (err) {
          this.lastError = `restore navigation failed: ${(err as Error).message.split('\n')[0]}`;
        }
      }
      s.active = 0;
      s.page = s.pages[0];
      this.snapshotRestore(s);
      this.metrics.observe('browser.recovery', ms(t0));
    }
  }

  /** Get (or create) a healthy session. Recovers crashed pages transparently. */
  async session(id = 'default'): Promise<Session> {
    const b = await this.ensureBrowser();
    let s = this.sessions.get(id);
    if (!s) {
      s = await this.freshSession(id, b);
      this.sessions.set(id, s);
      return s;
    }
    if (s.crashed || s.page.isClosed()) {
      const t0 = now();
      const url = lastUrlOf(s) || s.restore.active;
      try {
        await Promise.race([s.page.close().catch(() => {}), new Promise((r) => setTimeout(r, 2000))]);
        const p = await s.context.newPage();
        this.addPage(s, p);
        s.active = s.pages.indexOf(p);
        s.page = p;
      } catch {
        const fresh = await this.freshSession(id, b);
        Object.assign(s, { context: fresh.context, pages: fresh.pages, active: 0, page: fresh.page, lastUrls: fresh.lastUrls });
        this.wireContext(s, fresh.context);
      }
      s.crashed = false;
      s.cache = {};
      s.refs = new Map();
      this.recoveries++;
      if (url) await s.page.goto(url, { waitUntil: 'domcontentloaded', timeout: config.timeouts.navigate }).catch(() => {});
      this.metrics.observe('browser.recovery', ms(t0));
    }
    return s;
  }

  // ---- tabs ----
  async openTab(s: Session, url?: string): Promise<number> {
    const p = await s.context.newPage();
    this.addPage(s, p);
    this.switchTab(s, s.pages.indexOf(p));
    if (url) await p.goto(url, { waitUntil: 'domcontentloaded', timeout: config.timeouts.navigate });
    return s.active;
  }

  switchTab(s: Session, index: number): void {
    if (index < 0 || index >= s.pages.length) throw new ApiError(404, 'no_tab', `no tab ${index} (have ${s.pages.length})`);
    s.active = index;
    s.page = s.pages[index];
    s.cache = {};
    s.refs = new Map();
    this.snapshotRestore(s);
    void s.page.bringToFront().catch(() => {});
  }

  async closeTab(s: Session, index: number): Promise<void> {
    if (s.pages.length <= 1) throw new ApiError(409, 'last_tab', 'cannot close the last tab of a session');
    const p = s.pages[index];
    if (!p) throw new ApiError(404, 'no_tab', `no tab ${index}`);
    await p.close();
    this.switchTab(s, Math.min(s.active, s.pages.length - 1));
    this.snapshotRestore(s);
  }

  async tabs(s: Session): Promise<{ index: number; url: string; title: string; active: boolean }[]> {
    return Promise.all(
      s.pages.map(async (p, i) => ({
        index: i, url: p.url(), active: i === s.active,
        title: await Promise.race([p.title().catch(() => ''), new Promise<string>((r) => setTimeout(() => r(''), 300))]),
      })),
    );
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
    const w = this.resumeWaiters.splice(0);
    w.forEach((r) => r());
  }

  /** User-requested disconnect: closes our pages (launch) or detaches from the user's browser (CDP); stays detached. */
  async disconnect(): Promise<void> {
    for (const s of this.sessions.values()) this.snapshotRestore(s);
    this.detached = true;
    const b = this.browser;
    this.browser = undefined;
    for (const s of this.sessions.values()) s.crashed = true;
    if (!b) return;
    if (this.cdpUrl) for (const s of this.sessions.values()) for (const p of [...s.pages]) await p.close().catch(() => {});
    await b.close().catch(() => {});
  }

  async reconnect(): Promise<void> {
    this.detached = false;
    await this.ensureBrowser();
    for (const id of this.sessions.keys()) await this.session(id);
  }

  startHealthChecks(): void {
    if (this.healthTimer) return;
    this.healthTimer = setInterval(() => void this.healthCheck(), config.healthIntervalMs);
    this.healthTimer.unref();
  }

  async healthCheck(): Promise<Record<string, unknown>> {
    const result: Record<string, unknown> = { connected: !!this.browser?.isConnected() };
    if (!this.detached && !this.browser?.isConnected() && this.sessions.size > 0 && !this.starting) {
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
    let url = '';
    let tabs: { title: string }[] = [];
    if (def && !def.crashed && !def.page.isClosed() && this.browser?.isConnected()) {
      url = def.page.url();
      tabs = await this.tabs(def);
    }
    return {
      connected: !!this.browser?.isConnected(),
      detached: this.detached,
      mode: this.mode,
      headless: this.headless,
      browser_version: this.browser?.version() ?? null,
      sessions: [...this.sessions.values()].map((s) => ({ id: s.id, url: s.crashed ? lastUrlOf(s) : s.page.url(), tabs: s.pages.length, pending: s.pending, crashed: s.crashed })),
      tabs,
      current_url: url,
      title: def ? tabs[def.active]?.title ?? '' : '',
      current_action: this.current?.action ?? null,
      current_strategy: this.current?.strategy ?? null,
      current_wait: this.current?.wait ?? null,
      last_action_ms: this.lastActionMs,
      last_error: this.lastError || null,
      launches: this.launches,
      recoveries: this.recoveries,
      paused: this.paused,
      stopped: this.stopped,
      locator_cache: def ? { hits: def.locators.hits, misses: def.locators.misses } : null,
      uptime_s: Math.round((Date.now() - this.startedAt) / 1000),
    };
  }

  async close(): Promise<void> {
    if (this.healthTimer) clearInterval(this.healthTimer);
    const b = this.browser;
    this.browser = undefined;
    this.sessions.clear();
    if (b) await b.close().catch(() => {});
  }

  async crashBrowser(): Promise<void> {
    const b = this.browser;
    if (!b) return;
    const gone = new Promise<void>((r) => b.once('disconnected', () => r()));
    const cdp = await b.newBrowserCDPSession();
    void cdp.send('Browser.crash').catch(() => {});
    await Promise.race([gone, new Promise((r) => setTimeout(r, 5000))]);
  }

  async crashPage(id = 'default'): Promise<void> {
    const s = this.sessions.get(id);
    if (!s) return;
    const crashed = new Promise<void>((r) => s.page.once('crash', () => r()));
    const cdp = await s.context.newCDPSession(s.page);
    void cdp.send('Page.crash').catch(() => {});
    await Promise.race([crashed, new Promise((r) => setTimeout(r, 5000))]);
  }
}
