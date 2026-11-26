// Shared helpers: config, errors, metrics.

export const config = {
  port: Number(process.env.BROWSER_PORT ?? 7071),
  host: process.env.BROWSER_HOST ?? '127.0.0.1',
  headless: (process.env.BROWSER_HEADLESS ?? 'false') !== 'false',
  cdpUrl: process.env.BROWSER_CDP_URL ?? '',
  // A relative BROWSER_ARTIFACTS is resolved against the repository root (where .env files live), not against the
  // browser-service working directory; otherwise "./browser-service/artifacts" became browser-service/browser-service/….
  artifactsDir: process.env.BROWSER_ARTIFACTS
    ? (process.env.BROWSER_ARTIFACTS.startsWith('/') ? process.env.BROWSER_ARTIFACTS : new URL('../../' + process.env.BROWSER_ARTIFACTS.replace(/^\.\//, ''), import.meta.url).pathname)
    : new URL('../artifacts/', import.meta.url).pathname,
  allowLocalhost: (process.env.BROWSER_ALLOW_LOCALHOST ?? 'true') !== 'false',
  blockedDomains: (process.env.BROWSER_BLOCKED_DOMAINS ?? '').split(',').map((s) => s.trim()).filter(Boolean),
  healthIntervalMs: Number(process.env.BROWSER_HEALTH_INTERVAL_MS ?? 5000),
  timeouts: {
    navigate: Number(process.env.BROWSER_TIMEOUT_NAVIGATE_MS ?? 30000),
    action: Number(process.env.BROWSER_TIMEOUT_ACTION_MS ?? 10000),
    resolve: Number(process.env.BROWSER_TIMEOUT_RESOLVE_MS ?? 5000),
    expect: Number(process.env.BROWSER_TIMEOUT_EXPECT_MS ?? 10000),
    settle: Number(process.env.BROWSER_TIMEOUT_SETTLE_MS ?? 800),
    observe: Number(process.env.BROWSER_TIMEOUT_OBSERVE_MS ?? 8000),
  },
};

export class ApiError extends Error {
  status: number;
  code: string;
  details?: Record<string, unknown>;
  constructor(status: number, code: string, message: string, details?: Record<string, unknown>) {
    super(message);
    this.status = status;
    this.code = code;
    this.details = details;
  }
}

/** Map Playwright/Node errors onto stable API error codes. */
export function classify(err: unknown): ApiError {
  if (err instanceof ApiError) return err;
  const msg = err instanceof Error ? err.message : String(err);
  const name = err instanceof Error ? err.name : '';
  if (name === 'TimeoutError' || /Timeout \d+ms exceeded/.test(msg)) return new ApiError(504, 'timeout', firstLine(msg));
  if (/not attached to the DOM|element was detached|Element is not attached|stale/i.test(msg)) return new ApiError(409, 'stale_element', firstLine(msg));
  if (/Target page, context or browser has been closed|Browser has been closed|browser has disconnected|Target closed/i.test(msg))
    return new ApiError(503, 'browser_disconnected', firstLine(msg));
  if (/Page crashed/i.test(msg)) return new ApiError(503, 'page_crashed', firstLine(msg));
  if (/net::ERR_|NS_ERROR/.test(msg)) return new ApiError(502, 'navigation_failed', firstLine(msg));
  if (/Navigation .* interrupted|frame was detached/i.test(msg)) return new ApiError(409, 'navigation_interrupted', firstLine(msg));
  return new ApiError(500, 'error', firstLine(msg));
}

function firstLine(s: string): string {
  return s.split('\n')[0].slice(0, 500);
}

export function now(): number {
  return performance.now();
}

export function ms(start: number): number {
  return Math.round((performance.now() - start) * 100) / 100;
}

type Series = { samples: number[]; count: number; errors: number };

/** Latency metrics with p50/p95/p99. */
export class Metrics {
  series = new Map<string, Series>();
  observe(name: string, value: number, ok = true): void {
    let s = this.series.get(name);
    if (!s) {
      s = { samples: [], count: 0, errors: 0 };
      this.series.set(name, s);
    }
    s.samples.push(value);
    if (s.samples.length > 2048) s.samples.shift();
    s.count++;
    if (!ok) s.errors++;
  }
  snapshot(): Record<string, unknown>[] {
    const out: Record<string, unknown>[] = [];
    for (const [name, s] of [...this.series.entries()].sort()) {
      const sorted = [...s.samples].sort((a, b) => a - b);
      out.push({
        name, count: s.count, errors: s.errors,
        p50_ms: quantile(sorted, 0.5), p95_ms: quantile(sorted, 0.95), p99_ms: quantile(sorted, 0.99),
        max_ms: sorted.at(-1) ?? 0, sufficient_samples: sorted.length >= 20,
      });
    }
    return out;
  }
}

export function quantile(sorted: number[], q: number): number {
  if (sorted.length === 0) return 0;
  const pos = q * (sorted.length - 1);
  const lo = Math.floor(pos);
  const hi = Math.ceil(pos);
  return Math.round((sorted[lo] + (sorted[hi] - sorted[lo]) * (pos - lo)) * 100) / 100;
}

const IRREVERSIBLE = /\b(delete|remove|erase|destroy|drop|pay|purchase|buy|checkout|place order|order now|transfer|send|publish|post|submit order|confirm|unsubscribe|close account|deactivate)\b|حذف|إزالة|ادفع|دفع|شراء|اشتر|إرسال|ارسال|نشر|تأكيد|تحويل/i;
const CREDENTIAL = /pass(word)?|otp|one[- ]time|2fa|mfa|cvv|card number|ssn|token|secret|كلمة المرور|رمز التحقق/i;

export const isIrreversible = (label: string): boolean => IRREVERSIBLE.test(label);
export const isCredential = (label: string): boolean => CREDENTIAL.test(label);

/** Validate a navigation URL: http(s) only, optional domain blocklist. */
export function checkUrl(raw: string): URL {
  let u: URL;
  try {
    u = new URL(raw);
  } catch {
    throw new ApiError(422, 'invalid_url', 'url must be an absolute http(s) URL');
  }
  if (u.protocol !== 'http:' && u.protocol !== 'https:') throw new ApiError(422, 'invalid_url', `scheme ${u.protocol} is not allowed`);
  const host = u.hostname.toLowerCase();
  if (!config.allowLocalhost && (host === 'localhost' || host === '127.0.0.1' || host === '::1'))
    throw new ApiError(403, 'blocked_url', 'localhost navigation is disabled');
  if (config.blockedDomains.some((d) => host === d || host.endsWith('.' + d))) throw new ApiError(403, 'blocked_url', `domain ${host} is blocked`);
  return u;
}

/** A navigation in flight destroys the page's execution context mid-evaluate: that is transient, so retry it. */
export function isNavigationError(e: unknown): boolean {
  return /Execution context was destroyed|most likely because of a navigation|Cannot find context|frame was detached/i.test(String((e as Error)?.message ?? e));
}

/** Run a page read, retrying only while the page is navigating; every other failure surfaces at once. */
export async function retryOnNavigation<T>(run: () => Promise<T>, settle: () => Promise<void> = async () => {}, attempts = 4): Promise<T> {
  for (let attempt = 1; ; attempt++) {
    try {
      return await run();
    } catch (err) {
      if (attempt >= attempts || !isNavigationError(err)) throw err;
      await settle();
    }
  }
}
