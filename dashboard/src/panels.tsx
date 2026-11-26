// Phase-2 dashboard panels: task insight, autopilot trajectory, providers control, resources, insights, memory, history, logs.
import { useCallback, useEffect, useState } from 'react';
import { api, getBrowserActivity, getBrowserNavigation, getLearning, getQureoSession, learningOp, startQureoSession, stopQureoSession } from './api.ts';
import type { ApexEvent, BrowserActivity, LearningState, NavState, QureoSession, Task } from './api.ts';
import { clock, t } from './i18n.ts';
import type { Lang } from './i18n.ts';

const fmtDur = (ms: number) => (ms < 60000 ? `${Math.round(ms / 1000)}s` : `${Math.floor(ms / 60000)}m ${Math.round((ms % 60000) / 1000)}s`);

export function TaskInsight({ lang, task, feed }: { lang: Lang; task: Task; feed: ApexEvent[] }) {
  const cp = task.checkpoint ?? {};
  const states: any[] = cp.states ?? [];
  const steps: any[] = cp.plan?.steps ?? [];
  const cur = cp.cursor ?? 0;
  const end = task.completed_at ? new Date(task.completed_at).getTime() : Date.now();
  const dur = end - new Date(task.created_at).getTime();
  const llm: any[] = cp.llm ?? [];
  const lastLLM = llm[llm.length - 1];
  const retrieval = feed.find((e) => e.type === 'memory.retrieved' && e.task_id === task.id)?.data?.matches as any[] | undefined;
  const failures = feed.filter((e) => e.type === 'task.failure' && e.task_id === task.id).slice(0, 6);
  const hb = task.heartbeat_at ? Math.round((Date.now() - new Date(task.heartbeat_at).getTime()) / 1000) : null;
  const auto = cp.outputs?.auto;
  return (
    <div className="insight">
      <dl className="kv">
        <dt>{t(lang, 'objective')}</dt><dd dir="auto">{cp.understanding?.objective || cp.understanding?.query || task.goal}</dd>
        <dt>{t(lang, 'plan')}</dt><dd>{cp.plan?.strategy ?? '—'}</dd>
        <dt>step</dt><dd>{steps[cur] ? `${cur + 1}/${steps.length} ${steps[cur].tool} — ${states[cur]?.status ?? ''}` : `${steps.length}/${steps.length}`}</dd>
        <dt>{t(lang, 'provider')}</dt><dd>{lastLLM ? `${lastLLM.provider} / ${lastLLM.model}` : '—'}</dd>
        <dt>{t(lang, 'duration')}</dt><dd>{fmtDur(dur)}{hb !== null && !task.completed_at ? ` · heartbeat ${hb}s ago` : ''}{task.deadline_at ? ` · deadline ${clock(task.deadline_at)}` : ''}</dd>
        {cp.understanding?.normalized && (<><dt>normalized</dt><dd className="small">{cp.understanding.normalized}</dd></>)}
        {cp.repairs > 0 && (<><dt>repairs</dt><dd>{cp.repairs}</dd></>)}
      </dl>
      {retrieval && retrieval.length > 0 && (
        <>
          <h3>{t(lang, 'retrieval')}</h3>
          <ul className="timeline">
            {retrieval.map((m: any) => (
              <li key={m.id}>
                <span className={`badge ${m.reusable ? 'okc' : ''}`}>{m.match_type}</span> {m.score?.toFixed?.(2)} · {m.trust_level} · <span dir="auto">{m.input}</span>
                {m.differences?.length > 0 && <div className="small badc">≠ {m.differences.join('; ')}</div>}
              </li>
            ))}
          </ul>
        </>
      )}
      {auto?.steps?.length > 0 && (
        <>
          <h3>{t(lang, 'trajectory')} <span className="muted small">· {auto.status} · LLM calls {auto.llm_calls}</span></h3>
          <ol className="steps">
            {auto.steps.map((s: any) => (
              <li key={s.n} className={s.verified ? 'st-succeeded' : ''}>
                <span className="icon">{s.verified ? '✓' : '·'}</span><span className="badge">{s.level}</span> {s.action} <span dir="auto">{s.target}</span> → <span className="small">{s.result}</span>
              </li>
            ))}
          </ol>
        </>
      )}
      {failures.length > 0 && (
        <>
          <h3>{t(lang, 'failures')}</h3>
          <ul className="timeline">{failures.map((f, i) => <li key={i} className="k-recovery">{f.data?.class} · {f.data?.tool} → {f.data?.decision}</li>)}</ul>
        </>
      )}
    </div>
  );
}

export function ProvidersPanel({ lang, data, reload }: { lang: Lang; data: any; reload: () => void }) {
  const toggle = async (name: string, enable: boolean) => {
    await api(`/providers/${encodeURIComponent(name)}/${enable ? 'enable' : 'disable'}`, { method: 'POST' }).catch(() => {});
    reload();
  };
  return (
    <table>
      <tbody>
        {(data?.providers ?? []).map((p: any) => (
          <tr key={p.name}>
            <td><strong>{p.name}</strong><div className="muted small">{p.model} · {p.capabilities?.cost_class ?? ''} · {p.capabilities?.speed_class ?? ''}</div></td>
            <td>
              {!p.configured ? <span className="muted">not configured</span> : !p.enabled ? <span className="muted">disabled</span> : p.operational ? <span className="okc">operational</span>
                : p.available ? <span className="muted">untested</span> : <span className="badc">{p.circuit_reason || 'unavailable'}</span>}
              {p.success_rate_by_task && <div className="small muted">{Object.entries(p.success_rate_by_task).map(([k, v]) => `${k} ${Math.round((v as number) * 100)}%`).join(' · ')}</div>}
            </td>
            <td className="num">{p.latency_ewma_ms ? `${Math.round(p.latency_ewma_ms)} ms` : ''}</td>
            <td>{p.configured && <button className="ghost small" onClick={() => toggle(p.name, !p.enabled)}>{p.enabled ? t(lang, 'disable') : t(lang, 'enable')}</button>}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

export function ResourcesPanel({ data }: { data: any }) {
  if (!data) return null;
  return (
    <dl className="kv">
      <dt>disk free</dt><dd className={data.disk_ok ? 'okc' : 'badc'}>{data.disk_free_mb} MB (min {data.disk_min_free_mb})</dd>
      <dt>database</dt><dd>{data.db_size_mb} MB{data.db_last_write_error ? ` · ${data.db_last_write_error}` : ''}</dd>
      <dt>memory</dt><dd>heap {data.heap_mb} MB · sys {data.sys_mb} MB · {data.goroutines} goroutines</dd>
      <dt>cpu</dt><dd>user {data.cpu_user_s?.toFixed?.(1)}s · sys {data.cpu_sys_s?.toFixed?.(1)}s</dd>
      <dt>queue</dt><dd>{data.queue?.in_memory}/{data.queue?.capacity} · waiting {data.queue?.persisted_waiting} · running {data.running_tasks?.length ?? 0}</dd>
      <dt>browser procs</dt><dd>{data.browser_processes}</dd>
      {data.hold && (<><dt>hold</dt><dd className="badc">{data.hold}</dd></>)}
    </dl>
  );
}

export function InsightsPanel({ data }: { data: any }) {
  if (!data) return null;
  const rows = (k: string) => (data[k] ?? []) as any[];
  return (
    <div className="small">
      {rows('trust_levels').length > 0 && <p>trust: {rows('trust_levels').map((r) => `${r.trust_level} ${r.n}`).join(' · ')}</p>}
      {rows('browser_levels').length > 0 && <p>browser decisions: {rows('browser_levels').slice(0, 6).map((r) => `${r.level}/${r.action} ${Math.round(r.success_rate * 100)}%×${r.uses}`).join(' · ')}</p>}
      {rows('repeated_errors').length > 0 && <p>repeated errors: {rows('repeated_errors').map((r) => `${r.error_signature}×${r.occurrences}`).join(' · ')}</p>}
      {rows('failure_classes').length > 0 && <p>failures: {rows('failure_classes').map((r) => `${r.class} ${r.occurrences} (recovered ${Math.round(r.recovered_rate * 100)}%)`).join(' · ')}</p>}
      {rows('slow_tools').length > 0 && <p>slowest tools: {rows('slow_tools').slice(0, 4).map((r) => `${r.tool} ${r.avg_ms}ms`).join(' · ')}</p>}
      {rows('inaccurate_memories').length > 0 && <p className="badc">inaccurate memories: {rows('inaccurate_memories').map((r) => `#${r.id}`).join(', ')}</p>}
    </div>
  );
}

export function SemanticSearch({ lang }: { lang: Lang }) {
  const [q, setQ] = useState('');
  const [res, setRes] = useState<any[]>();
  const go = async () => {
    if (!q.trim()) return;
    const r = await api<any>(`/memory/search?semantic=1&q=${encodeURIComponent(q)}`).catch(() => ({ matches: [] }));
    setRes(r.matches ?? []);
  };
  return (
    <>
      <div className="row">
        <input dir="auto" value={q} placeholder={`${t(lang, 'search')} (${t(lang, 'semantic')})`} onChange={(e) => setQ(e.target.value)} onKeyDown={(e) => e.key === 'Enter' && go()} />
        <button onClick={go}>⌕</button>
      </div>
      {res && (
        <ul className="timeline">
          {res.length === 0 && <li className="muted">—</li>}
          {res.map((m) => (
            <li key={m.solution.id}>
              <span className={`badge ${m.reusable ? 'okc' : ''}`}>{m.match_type}</span> {m.score.toFixed(2)} · {m.solution.trust_level} · <span dir="auto">{m.solution.input_description}</span>
              {m.differences?.length > 0 && <div className="badc">≠ {m.differences.join('; ')}</div>}
            </li>
          ))}
        </ul>
      )}
    </>
  );
}

export function LiveLog({ feed }: { feed: ApexEvent[] }) {
  return (
    <ul className="timeline feed">
      {feed.slice(0, 40).map((e, i) => (
        <li key={i} className={e.type === 'task.failure' ? 'k-recovery' : e.type.includes('error') ? 'k-error' : ''}>
          <span className="stage">{clock(e.at)}</span> <span className="stage">{e.type}</span>{' '}
          <span dir="auto">{e.data?.summary ?? (e.type === 'autopilot.step' ? `${e.data?.level} ${e.data?.action} ${e.data?.target ?? ''} → ${e.data?.result}` : e.data?.tool ?? e.data?.state ?? e.data?.class ?? '')}</span>
        </li>
      ))}
    </ul>
  );
}

// Live activity of a running task: what it is doing and what it is waiting on (model/provider, retry), with elapsed time.
// The elapsed counter ticks locally once a second; it makes no network requests.
export function ActivityLine({ lang, task }: { lang: Lang; task: Task }) {
  const a = task.activity;
  const live = a && !['completed', 'failed', 'cancelled'].includes(task.state);
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    if (!live) return;
    const id = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(id);
  }, [live]);
  if (!live || !a) return null;
  const secs = Math.max(0, Math.round((now - new Date(a.since).getTime()) / 1000));
  const who = a.provider ? `${a.provider}${a.model ? '/' + a.model : ''}` : a.tool ?? '';
  const label = a.phase === 'waiting' ? t(lang, 'waitingOn') : a.phase === 'retrying' ? t(lang, 'retrying') : t(lang, 'runningStage');
  return (
    <div className={`activity ph-${a.phase}`} role="status" dir="auto">
      <strong>{label}</strong> {who && <code>{who}</code>}
      {a.attempt ? <span className="muted"> · {t(lang, 'attempt')} {a.attempt}</span> : null}
      {a.stage && <span className="muted"> · {a.stage}</span>}
      {a.tool && a.provider && <span className="muted"> · {a.tool}</span>}
      <span className="muted"> · {secs}s</span>
      {a.detail && <div className="small muted">{a.detail}</div>}
    </div>
  );
}

// Multi-file workspace engineering: changed files, unified diffs (from the preview step) and rollback.
export function WorkspacePanel({ lang, task, onError }: { lang: Lang; task: Task; onError: (m: string) => void }) {
  const cp = task.checkpoint ?? {};
  const steps: any[] = cp.plan?.steps ?? [];
  const states: any[] = cp.states ?? [];
  const [done, setDone] = useState<Record<string, boolean>>({});
  const sets: { id: string; applied: boolean; changes: any[] }[] = [];
  const byId: Record<string, { id: string; applied: boolean; changes: any[] }> = {};
  steps.forEach((s, i) => {
    const o = states[i]?.output;
    if (!o?.changeset_id) return;
    const id = String(o.changeset_id);
    if (!byId[id]) sets.push((byId[id] = { id, applied: false, changes: [] }));
    if (s.tool === 'workspace.preview') byId[id].changes = o.changes ?? [];
    if (s.tool === 'workspace.apply' && o.applied) byId[id].applied = true;
  });
  if (sets.length === 0) return null;
  const rollback = async (id: string) => {
    if (!confirm(t(lang, 'confirmRollback'))) return;
    try {
      await api(`/workspace/rollback/${encodeURIComponent(id)}`, { method: 'POST' });
      setDone((d) => ({ ...d, [id]: true }));
    } catch (e: any) {
      onError(e.message);
    }
  };
  return (
    <>
      <h3>{t(lang, 'workspace')}</h3>
      {sets.map((cs) => (
        <div key={cs.id} className="changeset">
          <div className="row">
            <code>{cs.id}</code>
            <span className="muted small">{cs.applied ? 'applied' : 'preview only'}</span>
            <span className="spacer" />
            {cs.applied && (done[cs.id] ? <span className="okc small">{t(lang, 'rolledBack')}</span> :
              <button className="ghost small" onClick={() => rollback(cs.id)}>{t(lang, 'rollback')}</button>)}
          </div>
          {cs.changes.map((f) => (
            <details key={f.path}>
              <summary><code dir="ltr">{f.path}</code> <span className="muted small">{f.op} +{f.added} −{f.removed}</span></summary>
              <pre className="diff" dir="ltr">{(f.diff ?? '').split('\n').map((l: string, i: number) => (
                <span key={i} className={l.startsWith('+') && !l.startsWith('+++') ? 'add' : l.startsWith('-') && !l.startsWith('---') ? 'del' : l.startsWith('@@') ? 'hunk' : ''}>{l + '\n'}</span>
              ))}</pre>
            </details>
          ))}
        </div>
      ))}
    </>
  );
}

// QureoPanel shows the QUREO exercise workflow: visible page, evidence used, the candidate, its AST status,
// the provider that produced it, the platform run/result and the verification verdict. Automated completion is
// labelled separately from human mastery, because an automated run never becomes mastery.
export function QureoPanel({ lang, task }: { lang: Lang; task: Task }) {
  const q = task.qureo;
  if (task.mode !== 'qureo' || !q) return null;
  const stageClass: Record<string, string> = { done: 'okc', active: 'accc', failed: 'badc', skipped: 'muted', pending: 'muted' };
  const verifiedClass = q.status === 'SOLVED' ? 'okc' : q.status === 'FAILED' ? 'badc' : 'warnc';
  return (
    <>
      <h3>{t(lang, 'qureo')} <span className={`badge ${verifiedClass}`}>{q.status}</span></h3>
      <div className="qstages">
        {q.stages.map((s) => (
          <span key={s.name} className={`pill ${stageClass[s.status] ?? 'muted'}`} title={s.status}>{s.name}</span>
        ))}
      </div>
      <dl className="kv">
        {q.url && (<><dt>URL</dt><dd className="small" dir="ltr">{q.title ? `${q.title} — ` : ''}{q.url}</dd></>)}
        {q.exercise_type && (<><dt>{t(lang, 'qureo')}</dt><dd>{q.exercise_type}</dd></>)}
        <dt>{t(lang, 'qureoAST')}</dt>
        <dd>{q.ast === undefined || q.ast === 'null' ? '—' : q.ast} {q.validated !== undefined && <span className={q.validated ? 'okc' : 'badc'}>{q.validated ? '✓' : '✕'}</span>}</dd>
        <dt>{t(lang, 'provider')}</dt>
        <dd>{q.provider ? `${q.provider} / ${q.model}` : q.strategy || '—'}
          {q.fallbacks && q.fallbacks.length > 0 && <div className="muted small">fallbacks: {q.fallbacks.join(' → ')}</div>}
          {q.strategy && q.provider && <div className="muted small">{q.strategy}</div>}
        </dd>
        <dt>{t(lang, 'qureoRun')}</dt><dd>{q.run_status ?? '—'}{q.result ? ` · ${q.result}` : ''}</dd>
        <dt>{t(lang, 'qureoVerify')}</dt><dd>{q.verification ?? '—'}{q.verified_by ? <span className="muted small"> · {q.verified_by}</span> : null}</dd>
        <dt>{t(lang, 'qureoRetries')}</dt><dd>{q.retries}{q.failure_reason ? ` · ${q.failure_reason}` : ''}</dd>
        {q.entry_adapted && (<><dt>{t(lang, 'qureoRun')}</dt><dd className="muted small">entered in the editor's single-line form</dd></>)}
        <dt>{t(lang, 'qureoAutomated')}</dt><dd>{q.automated_completion ? 'yes' : 'no'} · {t(lang, 'qureoHuman')}: {q.human_mastery ? 'yes' : 'no'}</dd>
      </dl>
      {q.prompt && (
        <>
          <h3>{t(lang, 'qureoPrompt')}</h3>
          <p className="qprompt" dir="auto">{q.prompt}</p>
        </>
      )}
      {q.evidence_used && q.evidence_used.length > 0 && (
        <>
          <h3>{t(lang, 'qureoEvidence')}</h3>
          <ul className="timeline">
            {q.evidence_used.slice(0, 6).map((e: any, i: number) => (
              <li key={i}><span className="badge">{e.kind}</span> <span dir="auto">{(e.snippet ?? e.count ?? '').toString().slice(0, 240)}</span></li>
            ))}
          </ul>
        </>
      )}
      {(q.candidate || q.choice) && (
        <>
          <h3>{t(lang, 'qureoCandidate')}</h3>
          {q.choice ? <p dir="auto"><span className="badge">option</span> {q.choice}</p> :
            <pre className="code" dir="ltr">{q.candidate}</pre>}
        </>
      )}
      {q.errors && q.errors.length > 0 && (
        <ul className="timeline">{q.errors.map((e, i) => <li key={i} className="badc">{e}</li>)}</ul>
      )}
    </>
  );
}

// QureoSessionPanel is the continuous QUREO worker: it shows what the session is doing right now, what it has
// verified, what failed and exactly why it is blocked. Every number comes from the running session state.
export function QureoSessionPanel({ lang }: { lang: Lang }) {
  const [sess, setSess] = useState<QureoSession | undefined>(undefined);
  const [acts, setActs] = useState<BrowserActivity[]>([]);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const load = useCallback(() => {
    getQureoSession().then(setSess).catch((e) => setErr(String(e.message ?? e)));
    getBrowserActivity().then((r) => setActs(r.entries ?? [])).catch(() => setActs([]));
  }, []);
  useEffect(() => {
    load();
    const t = setInterval(load, 1500);
    return () => clearInterval(t);
  }, [load]);
  const state = sess?.state ?? 'idle';
  const running = state === 'running';
  const act = async (fn: () => Promise<QureoSession>) => {
    setBusy(true);
    setErr('');
    try {
      setSess(await fn());
    } catch (e: any) {
      setErr(String(e.message ?? e));
    } finally {
      setBusy(false);
    }
  };
  const stateClass = running ? 'accc' : state === 'completed' ? 'okc' : state === 'blocked' ? 'badc' : 'muted';
  const mins = Math.floor((sess?.duration_ms ?? 0) / 60000);
  const secs = Math.floor(((sess?.duration_ms ?? 0) % 60000) / 1000);
  return (
    <>
      <h2>{t(lang, 'qureoSession')} <span className={`badge ${stateClass}`}>{state}</span></h2>
      <div className="row">
        <button disabled={busy || running} onClick={() => act(() => startQureoSession())}>{t(lang, 'qureoSessionStart')}</button>
        <button disabled={busy || !running} onClick={() => act(() => stopQureoSession())}>{t(lang, 'qureoSessionStop')}</button>
      </div>
      {err && <p className="badc small">{err}</p>}
      <dl className="kv">
        <dt>{t(lang, 'qureoSessionStep')}</dt><dd>{sess?.step || '—'}</dd>
        <dt>URL</dt><dd className="small wrap" dir="ltr">{sess?.url || '—'}</dd>
        <dt>{t(lang, 'qureo')}</dt><dd className="wrap">{sess?.exercise || '—'}</dd>
        <dt>{t(lang, 'qureoSessionAttempted')}</dt><dd>{sess?.attempted ?? 0}</dd>
        <dt>{t(lang, 'qureoSolvedCount')}</dt><dd className="okc">{sess?.solved ?? 0}</dd>
        <dt>{t(lang, 'qureoFailedCount')}</dt><dd className={sess?.failed ? 'badc' : ''}>{sess?.failed ?? 0}</dd>
        <dt>{t(lang, 'qureoSkippedCount')}</dt><dd>{sess?.skipped ?? 0}</dd>
        <dt>{t(lang, 'qureoSessionDuration')}</dt><dd>{mins}m {secs}s</dd>
        <dt>{t(lang, 'qureoSessionLast')}</dt>
        <dd className="wrap">{sess?.last_success ? `${sess.last_success.code ?? ''} · ${sess.last_success.verified_by ?? ''}` : '—'}</dd>
        {(sess?.blocked || sess?.stop_reason) && (<><dt>{t(lang, 'qureoBlocked')}</dt><dd className="wrap badc">{sess.blocked || sess.stop_reason}</dd></>)}
      </dl>
      <h3>{t(lang, 'qureoBrowserActions')}</h3>
      {acts.length === 0 ? (
        <p className="muted small">—</p>
      ) : (
        <ul className="timeline">
          {acts.slice(0, 10).map((a, i) => (
            <li key={`${a.at}-${i}`} className={a.ok ? 'k-ok' : 'k-error'}>
              <span className="stage">{a.action}</span> <span dir="auto">{a.target || '—'}</span>
              <div className="muted small" dir="auto">
                {a.detail}{a.strategy ? ` · ${a.strategy}` : ''} · {a.duration_ms}ms{a.navigated ? ' · navigated' : ''}
              </div>
              <div className="muted small" dir="ltr">{a.url_after}</div>
            </li>
          ))}
        </ul>
      )}
      {sess?.failures && sess.failures.length > 0 && (
        <>
          <h3>{t(lang, 'qureoFailedCount')}</h3>
          <ul className="timeline">
            {sess.failures.slice(-8).map((f, i) => (
              <li key={i} className="k-error"><span className="stage">#{f.editor_index + 1}</span> <span dir="auto">{f.statement || f.url}</span>
                <div className="muted small" dir="auto">{f.reason || f.status}</div></li>
            ))}
          </ul>
        </>
      )}
    </>
  );
}

// NavigationPanel shows the adaptive navigation engine as it works: which region it scrolls, how far, with which
// strategy, how many interactions failed, the recovery it chose and the last page transition it verified.
export function NavigationPanel({ lang }: { lang: Lang }) {
  const [st, setSt] = useState<NavState | undefined>(undefined);
  const [err, setErr] = useState('');
  useEffect(() => {
    const load = () => getBrowserNavigation().then((r) => { setSt(r.state); setErr(''); }).catch((e) => setErr(String(e.message ?? e)));
    load();
    const id = setInterval(load, 1500);
    return () => clearInterval(id);
  }, []);
  const pct = st?.scroll && st.scroll.height > st.scroll.client ? Math.round((100 * st.scroll.top) / (st.scroll.height - st.scroll.client)) : null;
  return (
    <>
      <h2>{t(lang, 'navEngine')} {st && <span className={`badge ${st.outcome === 'completed' || st.outcome === 'reached' ? 'okc' : st.outcome && st.outcome !== 'no_action_needed' ? 'badc' : 'muted'}`}>{st.outcome || st.phase}</span>}</h2>
      {err && <p className="muted small">{err}</p>}
      <dl className="kv">
        <dt>{t(lang, 'navPage')}</dt><dd className="small wrap" dir="ltr">{st?.page || '—'}{st?.page_kind ? ` · ${st.page_kind}` : ''}</dd>
        <dt>{t(lang, 'navContainer')}</dt><dd dir="ltr">{st?.container || '—'}</dd>
        <dt>{t(lang, 'navScroll')}</dt><dd dir="ltr">{st?.scroll ? `${st.scroll.top} / ${st.scroll.height - st.scroll.client}px${pct !== null ? ` (${pct}%)` : ''}` : '—'}</dd>
        <dt>{t(lang, 'navStrategy')}</dt><dd dir="ltr">{st?.strategy || '—'}</dd>
        <dt>{t(lang, 'navTarget')}</dt><dd dir="auto">{st?.target || '—'}</dd>
        <dt>{t(lang, 'navFailed')}</dt><dd className={st?.failed_interactions ? 'badc' : ''}>{st?.failed_interactions ?? 0}{st?.failed_total ? ` (${t(lang, 'navTotal')} ${st.failed_total})` : ''}</dd>
        <dt>{t(lang, 'navRecovery')}</dt><dd className="wrap" dir="auto">{st?.recovery || '—'}</dd>
        <dt>{t(lang, 'navTransition')}</dt>
        <dd className="small wrap" dir="ltr">{st?.last_transition ? `${st.last_transition.how} → ${st.last_transition.to}${st.last_transition.verified ? ' ✓' : ''}` : '—'}</dd>
        <dt>{t(lang, 'navTaskState')}</dt><dd>{st?.task_state || '—'}</dd>
        <dt>{t(lang, 'navLastAction')}</dt>
        <dd className={(() => { const a = st?.actions?.at(-1); return a?.state === 'verified' ? 'okc' : a?.state === 'failed' ? 'badc' : 'muted'; })()} dir="auto">
          {(() => { const a = st?.actions?.at(-1); return a ? `${a.kind} ${a.element ? `"${a.element.name.slice(0, 60)}" (${a.element.role} in ${a.element.region})` : a.target} → ${a.verdict ?? a.state}${a.policy ? ` [${a.policy}]` : ''}${a.reaction_ms !== undefined ? ` (${a.reaction_ms} ms${a.late ? ', late' : ''})` : ''}` : '—'; })()}
        </dd>
      </dl>
      {st && st.history.length > 0 && (
        <ul className="timeline">
          {st.history.slice(-6).reverse().map((a) => (
            <li key={`${a.step}-${a.ms}`} className={a.diagnosis ? 'k-error' : a.moved === false ? 'muted' : 'k-ok'}>
              <span className="stage">{a.strategy}</span> <span className="muted small" dir="ltr">{a.container ?? ''}</span>
              <div className="muted small" dir="auto">{a.detail}{a.diagnosis ? ` · ${a.diagnosis}` : ''}</div>
            </li>
          ))}
        </ul>
      )}
    </>
  );
}

// LearningStudio is the supervisor's desk: what APEX is observing, the demonstration being recorded with its
// corrections, the skills it proposed (verified independently before they can be approved), their confidence and
// history, and the memory behind each one. Approve/reject/delete are supervisor decisions.
export function LearningStudio({ lang }: { lang: Lang }) {
  const [st, setSt] = useState<LearningState | undefined>(undefined);
  const [sel, setSel] = useState<string>('');
  const [mem, setMem] = useState<any>(undefined);
  const [msg, setMsg] = useState('');
  const load = useCallback(() => {
    getLearning(!!sel).then((s) => { setSt(s); if (sel) setMem(s.memory?.skills.find((k: any) => k.id === sel)); }).catch((e) => setMsg(String(e.message ?? e)));
  }, [sel]);
  useEffect(() => {
    load();
    const id = setInterval(load, 2000);
    return () => clearInterval(id);
  }, [load]);
  const op = async (body: Record<string, unknown>) => {
    setMsg('');
    try {
      const r = await learningOp({ by: 'dashboard', ...body });
      setMsg(`${body.op}: ${r.skill?.status ?? r.deleted ?? (r.ok === undefined ? 'ok' : r.ok ? 'ok' : r.detail)}`);
    } catch (e: any) {
      setMsg(String(e.message ?? e));
    }
    load();
  };
  const tone = (s: string) => (s === 'active' ? 'okc' : s === 'verified' ? 'accc' : s === 'rejected' || s === 'invalidated' || s === 'suspended' ? 'badc' : 'muted');
  return (
    <>
      <h2>{t(lang, 'learnStudio')}</h2>
      {msg && <p className="small muted">{msg}</p>}
      <dl className="kv">
        <dt>{t(lang, 'learnRecording')}</dt>
        <dd dir="auto">{st?.recording ? `${st.recording.title} · ${st.recording.steps.length} steps` : '—'}</dd>
        <dt>{t(lang, 'learnLast')}</dt>
        <dd dir="auto" className="small">{st?.last ? `${st.last.op} ${JSON.stringify(st.last.target ?? {})} → ${st.last.outcome}` : '—'}</dd>
      </dl>
      {st?.recording && (
        <ul className="timeline">
          {st.recording.steps.slice(-6).map((s, i) => (
            <li key={i} className={s.excluded ? 'muted' : ['completed', 'reached', 'no_action_needed'].includes(s.observed.outcome) ? 'k-ok' : 'k-error'}>
              <span className="stage">{s.step.op}</span> <span dir="auto">{JSON.stringify(s.step.target ?? {})}</span> → {s.observed.outcome}
              {s.excluded && <div className="small muted">{s.excluded}</div>}
              {s.correction && <div className="small accc" dir="auto">{s.correction.by}: {s.correction.note}</div>}
            </li>
          ))}
        </ul>
      )}
      <h3>{t(lang, 'learnSkills')}</h3>
      {!st || st.skills.length === 0 ? (
        <p className="muted small">{t(lang, 'learnNone')}</p>
      ) : (
        <ul className="timeline">
          {st.skills.map((k) => (
            <li key={k.id}>
              <strong dir="auto">{k.name}</strong> <span className={`badge ${tone(k.status)}`}>{k.status}</span> <span className="small muted">v{k.version}</span>
              <div className="small" dir="auto">{k.intent}</div>
              <div className="small">
                <meter min={0} max={1} value={k.confidence} /> {Math.round(k.confidence * 100)}% · ✓{k.successes} ✗{k.failures} · {k.verified_runs} verified run(s)
                {k.last_success_at ? ` · last ${new Date(k.last_success_at).toLocaleString()}` : ''}
                {k.last_verdict ? ` · last verdict: ${k.last_verdict}` : ''}{k.conditions === false ? ' · conditions not established' : ''}
              </div>
              {k.suspended_reason && <div className="small badc" dir="auto">{k.suspended_reason}</div>}
              <div className="row">
                <button onClick={() => op({ op: 'verify', skill: k.id })} disabled={k.status === 'rejected'}>{t(lang, 'learnVerify')}</button>
                <button onClick={() => op({ op: 'approve', skill: k.id })} disabled={k.status !== 'verified'}>{t(lang, 'learnApprove')}</button>
                <button onClick={() => op({ op: 'reject', skill: k.id, reason: 'rejected from the Learning Studio' })}>{t(lang, 'learnReject')}</button>
                <button onClick={() => { if (window.confirm(`${t(lang, 'learnDelete')} ${k.name}?`)) op({ op: 'delete', skill: k.id }); }}>{t(lang, 'learnDelete')}</button>
                <button onClick={() => setSel(sel === k.id ? '' : k.id)}>{t(lang, 'learnInspect')}</button>
              </div>
              {sel === k.id && mem && <pre className="small wrap" dir="ltr" style={{ maxHeight: 240, overflow: 'auto' }}>{JSON.stringify({ steps: mem.steps, semantic: mem.semantic, failure_patterns: mem.failure_patterns, recovery: mem.recovery, evidence: mem.evidence, versions: mem.versions.map((v: any) => ({ v: v.version, status: v.status, note: v.note })) }, null, 2)}</pre>}
            </li>
          ))}
        </ul>
      )}
      <h3>{t(lang, 'learnDemos')}</h3>
      <ul className="timeline">{(st?.demos ?? []).slice(-6).reverse().map((d) => <li key={d.id} className="small" dir="auto">{d.title} · {d.status} · {d.steps} steps ({d.corrected} corrected, {d.excluded} not learnable)</li>)}</ul>
      <h3>{t(lang, 'learnCorrections')}</h3>
      <ul className="timeline">{(st?.corrections ?? []).slice(-6).reverse().map((c, i) => <li key={i} className="small" dir="auto">{c.by}: {c.note}</li>)}</ul>
    </>
  );
}
