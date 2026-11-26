// Typed client for the APEX REST + WebSocket API.

export type Task = {
  id: string; goal: string; lang: string; intent: string; state: string; state_reason: string;
  result: string; result_meta: Record<string, any>; checkpoint: Record<string, any>;
  created_at: string; updated_at: string; completed_at?: string; heartbeat_at?: string; deadline_at?: string;
  steps?: Step[]; observations?: Observation[];
  display_state?: string; activity?: Activity;
  mode?: 'qureo'; qureo?: QureoView;
};
export type QureoStage = { name: string; status: 'pending' | 'active' | 'done' | 'failed' | 'skipped' };
export type QureoView = {
  stage: string; stages: QureoStage[]; action?: string; url?: string; title?: string; prompt?: string; exercise_type?: string;
  evidence?: Record<string, any>; evidence_used?: any[]; candidate?: string; choice?: string; strategy?: string; ast?: string;
  validated?: boolean; provider?: string; model?: string; fallbacks?: string[]; run_status?: string; verification?: string;
  verified_by?: string; entry_adapted?: boolean;
  retries: number; failure_reason?: string; status: string; result?: string; errors?: string[];
  automated_completion: boolean; human_mastery: boolean;
};
export type QureoOutcome = {
  url: string; editor_index: number; fingerprint?: string; statement?: string; status: string; code?: string;
  verified_by?: string; attempts?: number; reason?: string; at?: string;
};
export type QureoSession = {
  id?: string; state: 'running' | 'stopped' | 'completed' | 'blocked' | 'idle'; step?: string; url?: string; lesson?: string;
  exercise?: string; attempted: number; solved: number; failed: number; skipped: number; cycles?: number; duration_ms?: number;
  blocked?: string; stop_reason?: string; last_success?: QureoOutcome | null; completed?: QureoOutcome[]; failures?: QureoOutcome[];
  retries?: Record<string, number>; limits?: Record<string, number>;
};
export type Activity = { phase: string; stage?: string; tool?: string; provider?: string; model?: string; attempt?: number; detail?: string; since: string };
export type Step = { id: string; seq: number; tool: string; purpose: string; status: string; attempts: number; error: string; verification: any; args: any };
export type Observation = { id: number; stage: string; kind: string; summary: string; created_at: string; step_id?: string };
export type ApexEvent = { type: string; task_id?: string; data?: Record<string, any>; at: string };

const token = new URLSearchParams(location.search).get('token') ?? localStorageGet('apex_token');

function localStorageGet(k: string): string | null {
  try {
    return localStorage.getItem(k);
  } catch {
    return null;
  }
}

export class ApiError extends Error {
  code: string;
  status: number;
  constructor(status: number, code: string, message: string) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

export async function api<T = any>(path: string, init: { method?: string; body?: unknown } = {}): Promise<T> {
  const headers: Record<string, string> = {};
  if (init.body !== undefined) headers['Content-Type'] = 'application/json';
  if (token) headers.Authorization = `Bearer ${token}`;
  const res = await fetch(`/api/v1${path}`, { method: init.method ?? 'GET', headers, body: init.body === undefined ? undefined : JSON.stringify(init.body) });
  const json = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(res.status, json?.error?.code ?? 'error', json?.error?.message ?? res.statusText);
  return json as T;
}

export function connectEvents(onEvent: (e: ApexEvent) => void, onStatus: (connected: boolean) => void): () => void {
  let ws: WebSocket | undefined;
  let closed = false;
  let retry = 500;
  const open = () => {
    const proto = location.protocol === 'https:' ? 'wss' : 'ws';
    ws = new WebSocket(`${proto}://${location.host}/api/v1/events${token ? `?token=${encodeURIComponent(token)}` : ''}`);
    ws.onopen = () => {
      retry = 500;
      onStatus(true);
    };
    ws.onmessage = (m) => {
      try {
        onEvent(JSON.parse(m.data));
      } catch {
        /* ignore malformed */
      }
    };
    ws.onclose = () => {
      onStatus(false);
      if (!closed) setTimeout(open, (retry = Math.min(retry * 2, 10000)));
    };
  };
  open();
  return () => {
    closed = true;
    ws?.close();
  };
}

// ---- continuous QUREO mode ----

/** One interaction the browser actually performed: the real click, its strategy, and where the page went. */
export type BrowserActivity = {
  at: string; action: string; target: string; strategy: string | null; ok: boolean; detail: string;
  url_before: string; url_after: string; navigated: boolean; duration_ms: number;
};

export function getBrowserActivity(): Promise<{ entries: BrowserActivity[] }> {
  return api<{ entries: BrowserActivity[] }>('/browser/activity');
}

/** Live state of the adaptive navigation engine. */
export type NavAttempt = { step: number; phase: string; strategy: string; container?: string; detail: string; moved?: boolean; new_content?: boolean; diagnosis?: string; ms: number };
export type NavState = {
  phase: string; page: string; page_kind: string; container: string; scroll: { top: number; height: number; client: number } | null;
  strategy: string; target: string; failed_interactions: number; failed_total?: number; recovery: string; outcome: string;
  last_transition: { from: string; to: string; at: string; verified: boolean; how: string } | null; task_state: string; history: NavAttempt[]; updated_at: string;
  actions?: { id: string; kind: string; target: string; state: 'pending' | 'verified' | 'failed' | 'unknown'; evidence: string; reaction_ms?: number; late?: boolean;
    element?: { role: string; name: string; region: string; href: string }; verdict?: string; policy?: string }[];
};

export function getBrowserNavigation(): Promise<{ state: NavState }> {
  return api<{ state: NavState }>('/browser/navigation');
}

// ---- Learning Studio ----
export type LearnSkillRow = { id: string; name: string; status: string; version: number; confidence: number; successes: number; failures: number; verified_runs: number; site: string; intent: string; last_success_at?: string;
  last_verdict?: string; suspended_reason?: string; conditions?: boolean };
export type LearningState = {
  recording: { id: string; title: string; intent: string; steps: { url: string; page_kind: string; step: any; observed: { outcome: string; reason: string }; correction?: { note: string; by: string }; excluded?: string }[] } | null;
  last: { op: string; target: any; outcome: string; url: string } | null;
  skills: LearnSkillRow[];
  demos: { id: string; title: string; status: string; steps: number; excluded: number; corrected: number; started_at: string }[];
  corrections: { at: string; by: string; note: string; skill?: string; demo?: string }[];
  sites: { origin: string; pages: number }[];
  memory?: { skills: any[] };
};
export function getLearning(memory = false): Promise<LearningState> {
  return api<LearningState>('/learning' + (memory ? '?memory=1' : ''));
}
export function learningOp(body: Record<string, unknown>): Promise<any> {
  return api('/learning', { method: 'POST', body });
}

export function getQureoSession(): Promise<QureoSession> {
  return api<QureoSession>('/qureo/session');
}

export function startQureoSession(limits: { max_attempts_per_exercise?: number; max_duration_s?: number; cycle_pause_ms?: number } = {}): Promise<QureoSession> {
  return api<QureoSession>('/qureo/session/start', { method: 'POST', body: limits });
}

export function stopQureoSession(reason = 'stopped from the dashboard'): Promise<QureoSession> {
  return api<QureoSession>('/qureo/session/stop', { method: 'POST', body: { reason } });
}
