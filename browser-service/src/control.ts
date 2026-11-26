// Single-controller guarantees, crash-safe persistence and action deduplication for the browser service.
//
// 1. Process lock: in CDP mode only one browser service may attach to a given Chrome debugging endpoint. A lock file
//    holds the owner's pid; a lock whose pid is no longer alive is stale and is taken over.
// 2. Controller lease: one client (normally apexd) holds a lease token. While a lease is held, every state-changing
//    request must present it (header `x-apex-lease`); other callers get 423 controller_locked. Reads stay open.
// 3. Foreign CDP clients: other processes connected to the same Chrome debugging port are reported (macOS/Linux lsof),
//    so a second automation tool driving the same tabs is visible instead of silently racing.
// 4. Persistence + dedup: results of requests carrying an idempotency key are written to disk, so a replay after a
//    crash or restart returns the recorded result instead of clicking again. Navigation state survives restarts.
import { execFileSync } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { existsSync, mkdirSync, readFileSync, renameSync, unlinkSync, writeFileSync } from 'node:fs';
import { homedir } from 'node:os';
import { dirname, join } from 'node:path';
import { ApiError } from './util.ts';

// ---------------- process lock ----------------

function alive(pid: number): boolean {
  if (!pid || pid === process.pid) return pid === process.pid;
  try {
    process.kill(pid, 0);
    return true;
  } catch (e) {
    return (e as NodeJS.ErrnoException).code === 'EPERM';
  }
}

export type ProcessLock = { path: string; key: string; release: () => void; took_over_stale?: number };

/** Acquire an exclusive lock for `key` (e.g. the CDP endpoint). Throws 423 when a live process holds it. */
export function acquireProcessLock(key: string, dir = join(homedir(), '.apex', 'locks')): ProcessLock {
  mkdirSync(dir, { recursive: true });
  const path = join(dir, `${key.replace(/[^A-Za-z0-9._-]+/g, '_')}.lock`);
  let tookOver: number | undefined;
  for (let attempt = 0; attempt < 2; attempt++) {
    try {
      writeFileSync(path, JSON.stringify({ pid: process.pid, key, started: new Date().toISOString() }), { flag: 'wx' });
      const release = () => {
        try {
          const cur = JSON.parse(readFileSync(path, 'utf8'));
          if (cur.pid === process.pid) unlinkSync(path);
        } catch {}
      };
      return { path, key, release, took_over_stale: tookOver };
    } catch (e) {
      if ((e as NodeJS.ErrnoException).code !== 'EEXIST') throw e;
      let holder: { pid?: number; started?: string } = {};
      try {
        holder = JSON.parse(readFileSync(path, 'utf8'));
      } catch {}
      if (holder.pid && alive(holder.pid) && holder.pid !== process.pid) {
        throw new ApiError(423, 'controller_locked', `another browser service (pid ${holder.pid}, since ${holder.started}) already controls ${key}`, { holder });
      }
      tookOver = holder.pid;
      try {
        unlinkSync(path); // stale: its process is gone
      } catch {}
    }
  }
  throw new ApiError(423, 'controller_locked', `could not acquire the lock for ${key}`);
}

// ---------------- controller lease ----------------

export type Lease = { token: string; owner: string; acquired_at: string; expires_at: number; renewals: number; pid?: number };

export class Controller {
  lease?: Lease;
  history: { at: string; event: string; owner: string }[] = [];
  ttlMs: number;
  private persist?: (l: Lease | undefined) => void;
  constructor(ttlMs = Number(process.env.BROWSER_LEASE_TTL_MS ?? 120000), persist?: (l: Lease | undefined) => void) {
    this.ttlMs = ttlMs;
    this.persist = persist;
  }

  private log(event: string, owner: string) {
    this.history.push({ at: new Date().toISOString(), event, owner });
    if (this.history.length > 30) this.history.shift();
  }

  active(): Lease | undefined {
    // A holder on this machine whose process has exited cannot act again: its lease is stale at once (it was killed
    // before it could release), so a restarted controller is not locked out until the TTL runs out.
    if (this.lease?.pid && this.lease.pid !== process.pid && !alive(this.lease.pid)) {
      this.log('holder_exited', this.lease.owner);
      this.lease = undefined;
      this.persist?.(undefined);
    }
    if (this.lease && this.lease.expires_at <= Date.now()) {
      this.log('expired', this.lease.owner);
      this.lease = undefined;
      this.persist?.(undefined);
    }
    return this.lease;
  }

  acquire(owner: string, ttlMs?: number, token?: string, pid?: number): Lease {
    const cur = this.active();
    if (cur && cur.owner !== owner && cur.token !== token) {
      throw new ApiError(423, 'controller_locked', `the browser is controlled by ${cur.owner} until ${new Date(cur.expires_at).toISOString()}`, { owner: cur.owner, expires_at: cur.expires_at });
    }
    const ttl = Math.max(5000, Math.min(ttlMs ?? this.ttlMs, 3600000));
    this.lease = cur && (cur.owner === owner || cur.token === token)
      ? { ...cur, expires_at: Date.now() + ttl, renewals: cur.renewals + 1 }
      : { token: randomBytes(18).toString('base64url'), owner, acquired_at: new Date().toISOString(), expires_at: Date.now() + ttl, renewals: 0, ...(pid ? { pid } : {}) };
    this.log(cur ? 'renewed' : 'acquired', owner);
    this.persist?.(this.lease);
    return this.lease;
  }

  release(token: string): boolean {
    const cur = this.active();
    if (!cur || cur.token !== token) return false;
    this.log('released', cur.owner);
    this.lease = undefined;
    this.persist?.(undefined);
    return true;
  }

  /** Authorise a state-changing request; renews the lease for its holder. */
  check(token: string | undefined): void {
    const cur = this.active();
    if (!cur) return;
    if (token !== cur.token) {
      throw new ApiError(423, 'controller_locked', `the browser is controlled by ${cur.owner}; present its lease to act`, { owner: cur.owner, expires_at: cur.expires_at });
    }
    cur.expires_at = Date.now() + this.ttlMs;
  }

  status() {
    const cur = this.active();
    return { held: !!cur, owner: cur?.owner ?? null, expires_at: cur ? new Date(cur.expires_at).toISOString() : null, renewals: cur?.renewals ?? 0, history: this.history.slice(-10) };
  }
}

// ---------------- foreign CDP clients ----------------

export function cdpPort(cdpUrl: string): number | null {
  try {
    const u = new URL(cdpUrl);
    return Number(u.port || (u.protocol === 'https:' ? 443 : 80));
  } catch {
    return null;
  }
}

/** Processes other than this service (and Chrome itself) holding connections to the CDP port. */
export function foreignCdpClients(cdpUrl: string): { pid: number; command: string }[] {
  const port = cdpPort(cdpUrl);
  if (!port || process.platform === 'win32') return [];
  try {
    const listen = execFileSync('lsof', ['-nP', `-iTCP:${port}`, '-sTCP:LISTEN', '-Fp'], { encoding: 'utf8', timeout: 3000 });
    const owners = new Set(listen.split('\n').filter((l) => l.startsWith('p')).map((l) => Number(l.slice(1))));
    const est = execFileSync('lsof', ['-nP', `-iTCP:${port}`, '-sTCP:ESTABLISHED', '-Fpc'], { encoding: 'utf8', timeout: 3000 });
    const out: { pid: number; command: string }[] = [];
    let pid = 0;
    for (const l of est.split('\n')) {
      if (l.startsWith('p')) pid = Number(l.slice(1));
      else if (l.startsWith('c') && pid && pid !== process.pid && !owners.has(pid) && !out.some((o) => o.pid === pid)) out.push({ pid, command: l.slice(1) });
    }
    return out;
  } catch {
    return []; // lsof missing or nothing connected
  }
}

// ---------------- persistence ----------------

/** A small JSON file store written atomically (tmp + rename), debounced. */
export class JsonStore<T extends object> {
  data: T;
  private timer?: NodeJS.Timeout;
  path: string;
  constructor(path: string, init: T) {
    this.path = path;
    this.data = init;
    try {
      if (existsSync(path)) this.data = { ...init, ...JSON.parse(readFileSync(path, 'utf8')) };
    } catch {
      this.data = init; // a corrupt file is replaced, never fatal
    }
  }
  save(now = false) {
    const write = () => {
      try {
        mkdirSync(dirname(this.path), { recursive: true });
        const tmp = `${this.path}.${process.pid}.tmp`;
        writeFileSync(tmp, JSON.stringify(this.data));
        renameSync(tmp, this.path);
      } catch {}
    };
    if (now) {
      if (this.timer) clearTimeout(this.timer);
      this.timer = undefined;
      return write();
    }
    if (!this.timer) this.timer = setTimeout(() => ((this.timer = undefined), write()), 200);
  }
}

export type ActionRecord = { key: string; route: string; at: string; result: unknown };

/** Persistent idempotency results: a replayed key returns the recorded result instead of acting again. */
export class ActionLog {
  store: JsonStore<{ actions: ActionRecord[] }>;
  private max: number;
  constructor(path: string, max = 500) {
    this.max = max;
    this.store = new JsonStore(path, { actions: [] as ActionRecord[] });
  }
  get(key: string): ActionRecord | undefined {
    return this.store.data.actions.find((a) => a.key === key);
  }
  put(key: string, route: string, result: unknown) {
    const a = this.store.data.actions.filter((x) => x.key !== key);
    a.push({ key, route, at: new Date().toISOString(), result });
    this.store.data.actions = a.slice(-this.max);
    this.store.save(true); // the record must exist before the caller can observe the result
  }
}
