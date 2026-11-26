// Typed client for the APEX REST + WebSocket API.

export type Task = {
  id: string; goal: string; lang: string; intent: string; state: string; state_reason: string;
  result: string; result_meta: Record<string, any>; checkpoint: Record<string, any>;
  created_at: string; updated_at: string; completed_at?: string; heartbeat_at?: string; deadline_at?: string;
  steps?: Step[]; observations?: Observation[];
  display_state?: string; activity?: Activity;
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
