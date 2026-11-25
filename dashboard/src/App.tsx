import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { api, connectEvents } from './api.ts';
import type { ApexEvent, Task } from './api.ts';
import { t } from './i18n.ts';
import type { Lang } from './i18n.ts';
import { Markdown } from './md.tsx';
import { InsightsPanel, LiveLog, ProvidersPanel, ResourcesPanel, SemanticSearch, TaskInsight } from './panels.tsx';

const STATUS_ICON: Record<string, string> = {
  pending: '○', in_progress: '◐', succeeded: '●', failed: '✕', skipped: '–', awaiting_approval: '⏸', unknown_outcome: '?',
};

function usePoll<T>(path: string, ms: number, deps: unknown[] = []): [T | undefined, () => void] {
  const [data, setData] = useState<T>();
  const load = useCallback(() => {
    api<T>(path).then(setData).catch(() => {});
  }, [path]);
  useEffect(() => {
    load();
    const id = setInterval(load, ms);
    return () => clearInterval(id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [load, ms, ...deps]);
  return [data, load];
}

export default function App() {
  const [lang, setLang] = useState<Lang>(() => (localStorageGet('apex_lang') as Lang) || 'en');
  const [tasks, setTasks] = useState<Task[]>([]);
  const [selected, setSelected] = useState<string>();
  const [task, setTask] = useState<Task>();
  const [input, setInput] = useState('');
  const [busy, setBusy] = useState(false);
  const [wsUp, setWsUp] = useState(false);
  const [feed, setFeed] = useState<ApexEvent[]>([]);
  const [error, setError] = useState('');
  const [memQuery, setMemQuery] = useState('');
  const [memHits, setMemHits] = useState<any[]>();
  const [health, reloadHealth] = usePoll<any>('/health', 10000);
  const [providers, reloadProviders] = usePoll<any>('/providers', 15000);
  const [resources] = usePoll<any>('/resources', 10000);
  const [insights] = usePoll<any>('/insights', 20000);
  const [metrics] = usePoll<any>('/metrics', 15000);
  const [execs, reloadExecs] = usePoll<any>(`/tool-executions?limit=40${selected ? `&task_id=${selected}` : ''}`, 6000, [selected]);
  const [solutions, reloadSolutions] = usePoll<any>('/memory/solutions?limit=15', 8000);
  const selectedRef = useRef<string | undefined>(undefined);
  selectedRef.current = selected;

  useEffect(() => {
    document.documentElement.lang = lang;
    document.documentElement.dir = lang === 'ar' ? 'rtl' : 'ltr';
    try {
      localStorage.setItem('apex_lang', lang);
    } catch {}
  }, [lang]);

  const loadTasks = useCallback(() => api<{ tasks: Task[] }>('/tasks?limit=30').then((r) => setTasks(r.tasks)).catch(() => {}), []);
  const loadTask = useCallback((id?: string) => {
    if (!id) return;
    api<Task>(`/tasks/${id}`).then(setTask).catch((e) => setError(e.message));
  }, []);

  useEffect(() => {
    loadTasks();
  }, [loadTasks]);
  useEffect(() => loadTask(selected), [selected, loadTask]);

  // Live updates: refresh what the event touches (debounced per animation frame).
  useEffect(() => {
    let pending = false;
    return connectEvents(
      (ev) => {
        setFeed((f) => [ev, ...f].slice(0, 150));
        if (pending) return;
        pending = true;
        requestAnimationFrame(() => {
          pending = false;
          if (ev.type.startsWith('task.')) loadTasks();
          if (ev.task_id && ev.task_id === selectedRef.current) loadTask(ev.task_id);
          if (ev.type.startsWith('tool.')) reloadExecs();
          if (ev.type === 'memory.stored') reloadSolutions();
          if (ev.type.startsWith('global.')) reloadHealth();
        });
      },
      setWsUp,
    );
  }, [loadTasks, loadTask, reloadExecs, reloadSolutions, reloadHealth]);

  const send = async () => {
    const msg = input.trim();
    if (!msg) return;
    setBusy(true);
    setError('');
    try {
      const created = await api<Task>('/tasks', { method: 'POST', body: { goal: msg } });
      setInput('');
      setSelected(created.id);
      loadTasks();
    } catch (e: any) {
      setError(e.message);
    } finally {
      setBusy(false);
    }
  };

  const control = async (action: string) => {
    if (!selected) return;
    try {
      await api(`/tasks/${selected}/${action}`, { method: 'POST' });
      loadTask(selected);
      loadTasks();
    } catch (e: any) {
      setError(e.message);
    }
  };

  const post = async (path: string) => {
    await api(path, { method: 'POST' }).catch((e) => setError(e.message));
    reloadHealth();
  };

  const globalStop = async () => {
    await api(health?.global_stop ? '/start' : '/stop', { method: 'POST' }).catch((e) => setError(e.message));
    reloadHealth();
  };

  const searchMemory = async () => {
    if (!memQuery.trim()) return setMemHits(undefined);
    const r = await api<any>(`/memory/search?q=${encodeURIComponent(memQuery)}`).catch(() => ({ hits: [] }));
    setMemHits(r.hits);
  };

  const patchSolution = async (id: number, body: any) => {
    await api(`/memory/solutions/${id}`, { method: 'PATCH', body }).catch((e) => setError(e.message));
    reloadSolutions();
  };
  const deleteSolution = async (id: number) => {
    if (!confirm(`Delete solution #${id}? This cannot be undone.`)) return;
    await api(`/memory/solutions/${id}`, { method: 'DELETE' }).catch((e) => setError(e.message));
    reloadSolutions();
  };

  const conversation = useMemo(() => [...tasks].reverse(), [tasks]);
  const cp = task?.checkpoint ?? {};
  const states: any[] = cp.states ?? [];
  const planSteps: any[] = cp.plan?.steps ?? [];
  const cursor: number = cp.cursor ?? 0;
  const llm: any[] = cp.llm ?? [];
  const awaiting = task?.state === 'paused' && states[cursor]?.status === 'awaiting_approval';
  const errorsObs = (task?.observations ?? []).filter((o) => o.kind === 'error' || o.kind === 'recovery');
  const b = health?.browser ?? {};
  const core: any[] = metrics?.core ?? [];
  const bm: any[] = metrics?.browser?.metrics ?? [];

  return (
    <div className="app">
      <header>
        <h1>{t(lang, 'title')}</h1>
        <div className="pills">
          <span className={`pill ${health?.status === 'ok' ? 'ok' : 'bad'}`}>API {health?.status ?? '…'}</span>
          <span className={`pill ${health?.browser_ok ? 'ok' : 'bad'}`}>{t(lang, 'browser')} {health?.browser_ok ? t(lang, 'connected') : t(lang, 'disconnected')}</span>
          <span className={`pill ${health?.providers_available ? 'ok' : 'warn'}`}>AI {health?.providers_available ? '✓' : '✕'}</span>
          <span className={`pill ${wsUp ? 'ok' : 'warn'}`}>{t(lang, 'live')} {wsUp ? '●' : '○'}</span>
          {health?.sandbox && <span className="pill ok">sandbox {health.sandbox.sandbox}</span>}
        </div>
        <div className="spacer" />
        <button className="ghost" onClick={() => setLang(lang === 'en' ? 'ar' : 'en')}>{lang === 'en' ? 'العربية' : 'English'}</button>
        {health?.hold ? (
          <button className="primary" onClick={() => post('/resume')} title={health.hold}>{t(lang, 'resumeAll')}</button>
        ) : (
          <button onClick={() => post('/pause')}>{t(lang, 'pauseAll')}</button>
        )}
        {health?.browser?.detached ? (
          <button onClick={() => post('/browser/reconnect')}>{t(lang, 'reconnect')}</button>
        ) : (
          <button className="ghost" onClick={() => post('/browser/disconnect')}>{t(lang, 'disconnect')}</button>
        )}
        <button className={health?.global_stop ? 'primary' : 'danger'} onClick={globalStop}>
          {health?.global_stop ? t(lang, 'release') : t(lang, 'stopAll')}
        </button>
      </header>

      {error && <div className="banner" onClick={() => setError('')}>{error}</div>}

      <main className="grid">
        <section className="card chat">
          <h2>{t(lang, 'conversation')}</h2>
          <div className="messages">
            {conversation.map((tk) => (
              <div key={tk.id} className={`turn ${tk.id === selected ? 'sel' : ''}`} onClick={() => setSelected(tk.id)}>
                <div className="user" dir="auto">{tk.goal}</div>
                <div className="agent" dir="auto">
                  <span className={`state s-${tk.state}`}>{tk.state}</span>
                  {tk.result ? <Markdown text={tk.result} /> : <em className="muted">{tk.state_reason || '…'}</em>}
                </div>
              </div>
            ))}
          </div>
          <div className="composer">
            <textarea dir="auto" value={input} placeholder={t(lang, 'placeholder')} onChange={(e) => setInput(e.target.value)}
              onKeyDown={(e) => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) send(); }} rows={3} />
            <button className="primary" disabled={busy || !input.trim()} onClick={send}>{t(lang, 'send')}</button>
          </div>
        </section>

        <section className="card">
          <h2>{t(lang, 'task')}</h2>
          {!task ? <p className="muted">{t(lang, 'noTask')}</p> : (
            <>
              <div className="taskhead">
                <span className={`state s-${task.state}`}>{task.state}</span>
                <code>{task.id}</code>
                <span className="muted">{task.intent}</span>
              </div>
              {task.state_reason && <p className="reason" dir="auto">{task.state_reason}</p>}
              <TaskInsight lang={lang} task={task} feed={feed} />
              {awaiting && <div className="approval">⚠️ {t(lang, 'awaiting')}: {task.state_reason.replace('awaiting approval: ', '')}</div>}
              <div className="controls">
                <button onClick={() => control('pause')} disabled={!['running', 'queued', 'resuming'].includes(task.state)}>{t(lang, 'pause')}</button>
                <button onClick={() => control('resume')} disabled={task.state !== 'paused' || awaiting}>{t(lang, 'resume')}</button>
                <button onClick={() => control('cancel')} disabled={['completed', 'failed', 'cancelled'].includes(task.state)}>{t(lang, 'cancel')}</button>
                {awaiting && <button className="primary" onClick={() => control('approve')}>{t(lang, 'approve')}</button>}
                {awaiting && <button className="danger" onClick={() => control('reject')}>{t(lang, 'reject')}</button>}
              </div>
              <h3>{t(lang, 'plan')} {cp.plan?.strategy && <span className="muted">· {cp.plan.strategy}</span>}</h3>
              {cp.plan?.summary && <p className="muted small">{cp.plan.summary}</p>}
              <ol className="steps">
                {planSteps.map((s, i) => {
                  const st = states[i] ?? {};
                  return (
                    <li key={i} className={`st-${st.status} ${i === cursor && !['completed', 'failed'].includes(task.state) ? 'cur' : ''}`}>
                      <span className="icon">{STATUS_ICON[st.status] ?? '○'}</span>
                      <code>{s.tool}</code> <span dir="auto">{s.purpose}</span>
                      {st.attempts > 1 && <span className="muted"> ×{st.attempts}</span>}
                      {st.verification && <div className={`ver ${st.verification.passed ? 'pass' : 'fail'}`}>{st.verification.passed ? '✓' : '✕'} {st.verification.reason}</div>}
                      {st.error && <div className="err">{st.error}</div>}
                    </li>
                  );
                })}
              </ol>
              {llm.length > 0 && (
                <p className="small">{t(lang, 'provider')}: {llm.map((u) => `${u.provider}/${u.model} (${Math.round(u.latency_ms)}ms)`).join(', ')}</p>
              )}
              <h3>{t(lang, 'evidence')}</h3>
              <ul className="timeline">
                {(task.observations ?? []).slice(-40).map((o) => (
                  <li key={o.id} className={`k-${o.kind}`}><span className="stage">{o.stage}</span> <span dir="auto">{o.summary}</span></li>
                ))}
              </ul>
              {errorsObs.length > 0 && (
                <>
                  <h3>{t(lang, 'errors')}</h3>
                  <ul className="timeline">{errorsObs.map((o) => <li key={o.id} className={`k-${o.kind}`}>{o.summary}</li>)}</ul>
                </>
              )}
            </>
          )}
        </section>

        <section className="card">
          <h2>{t(lang, 'browser')}</h2>
          <dl className="kv">
            <dt>status</dt><dd className={b.connected ? 'okc' : 'badc'}>{b.connected ? t(lang, 'connected') : (b.error ?? t(lang, 'disconnected'))}</dd>
            <dt>mode</dt><dd>{b.mode} {b.headless ? '(headless)' : '(visible)'}</dd>
            <dt>url</dt><dd className="wrap">{b.current_url || '—'}</dd>
            <dt>title</dt><dd>{b.title || '—'}</dd>
            <dt>action</dt><dd>{b.current_action ?? '—'} {b.current_strategy && <code>{b.current_strategy}</code>}</dd>
            <dt>wait</dt><dd>{b.current_wait ?? '—'}</dd>
            <dt>last ms</dt><dd>{b.last_action_ms ?? '—'}</dd>
            <dt>recoveries</dt><dd>{b.recoveries ?? 0}</dd>
            <dt>last error</dt><dd className="wrap">{b.last_error ?? '—'}</dd>
            {b.tabs?.length > 1 && (<><dt>tabs</dt><dd className="wrap">{b.tabs.map((tb: any) => `${tb.active ? '▶ ' : ''}${tb.title || tb.url}`).join(' | ')}</dd></>)}
          </dl>
          <h2>{t(lang, 'providers')}</h2>
          <ProvidersPanel lang={lang} data={providers} reload={reloadProviders} />
          <h2>{t(lang, 'resources')}</h2>
          <ResourcesPanel data={resources} />
        </section>

        <section className="card">
          <h2>{t(lang, 'tools')}</h2>
          <table className="dense">
            <tbody>
              {(execs?.executions ?? []).map((x: any) => (
                <tr key={x.id} title={x.error}>
                  <td>{x.ok ? '✓' : '✕'}</td><td><code>{x.tool}</code></td><td className="num">{Math.round(x.duration_ms)} ms</td>
                  <td className="muted small">{new Date(x.created_at).toLocaleTimeString()}</td>
                </tr>
              ))}
            </tbody>
          </table>
          <h2>{t(lang, 'metrics')}</h2>
          <table className="dense">
            <thead><tr><th>metric</th><th>n</th><th>p50</th><th>p95</th><th>p99</th></tr></thead>
            <tbody>
              {[...core, ...bm.map((m) => ({ ...m, name: 'browser.' + m.name, count: m.count }))].map((m: any) => (
                <tr key={m.name}><td>{m.name}</td><td className="num">{m.count}</td><td className="num">{m.p50_ms}</td><td className="num">{m.p95_ms}</td><td className="num">{m.p99_ms}</td></tr>
              ))}
            </tbody>
          </table>
        </section>

        <section className="card">
          <h2>{t(lang, 'memory')}</h2>
          {health?.memory && (
            <p className="small muted">
              {health.memory.tasks} tasks · {health.memory.solutions} solutions ({health.memory.verified_solutions} {t(lang, 'verified')}) · {health.memory.knowledge_documents} research docs
            </p>
          )}
          <div className="row">
            <input dir="auto" value={memQuery} placeholder={t(lang, 'search')} onChange={(e) => setMemQuery(e.target.value)} onKeyDown={(e) => e.key === 'Enter' && searchMemory()} />
            <button onClick={searchMemory}>⌕</button>
          </div>
          {memHits && <ul className="timeline">{memHits.map((h) => <li key={`${h.table}-${h.id}`}>[{h.table} #{h.id}] {h.snippet}</li>)}</ul>}
          <ul className="sols">
            {(solutions?.solutions ?? []).map((s: any) => (
              <li key={s.id} className={s.invalidated ? 'inv' : ''}>
                <span className={`badge ${s.verified ? 'okc' : 'badc'}`}>{s.trust_level ?? (s.verified ? t(lang, 'verified') : t(lang, 'unverified'))}</span>
                <code>{s.category}</code> <span dir="auto">{s.input_description.slice(0, 80)}</span>
                <span className="actions">
                  {!s.invalidated && <button className="ghost small" onClick={() => patchSolution(s.id, { invalidated: true })}>{t(lang, 'invalidate')}</button>}
                  <button className="ghost small" onClick={() => deleteSolution(s.id)}>{t(lang, 'del')}</button>
                </span>
              </li>
            ))}
          </ul>
          <SemanticSearch lang={lang} />
          <h3>{t(lang, 'insights')}</h3>
          <InsightsPanel data={insights} />
          <h3>{t(lang, 'logs')}</h3>
          <LiveLog feed={feed} />
        </section>
      </main>
    </div>
  );
}

function localStorageGet(k: string): string | null {
  try {
    return localStorage.getItem(k);
  } catch {
    return null;
  }
}
