package memory

import (
	"context"
	"database/sql"
	"encoding/binary"
	"math"
	"strings"
)

// Trust levels for stored solutions. Only tested_locally / verified_externally may be reused automatically.
const (
	TrustUnverified = "unverified"
	TrustTested     = "tested_locally"
	TrustExternal   = "verified_externally"
	TrustRejected   = "rejected"
	TrustSuperseded = "superseded"
)

// Trusted reports whether a trust level permits automatic reuse.
func Trusted(level string) bool { return level == TrustTested || level == TrustExternal }

// ---------- embeddings ----------

func encodeVec(v []float32) []byte {
	b := make([]byte, 4*len(v))
	for i, f := range v {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(f))
	}
	return b
}

func decodeVec(b []byte) []float32 {
	v := make([]float32, len(b)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return v
}

// SaveEmbedding stores (or replaces) a vector for an owner row.
func (s *Store) SaveEmbedding(ctx context.Context, owner string, id int64, model string, vec []float32) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO embedding_metadata(owner_table, owner_id, model, dims, vector, created_at) VALUES(?,?,?,?,?,?)
		ON CONFLICT(owner_table, owner_id, model) DO UPDATE SET dims=excluded.dims, vector=excluded.vector, created_at=excluded.created_at`,
		owner, id, model, len(vec), encodeVec(vec), now())
	return err
}

// LoadEmbeddings returns all vectors of an owner table for a model.
func (s *Store) LoadEmbeddings(ctx context.Context, owner, model string) (map[int64][]float32, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT owner_id, vector FROM embedding_metadata WHERE owner_table=? AND model=?`, owner, model)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]float32{}
	for rows.Next() {
		var id int64
		var b []byte
		if err := rows.Scan(&id, &b); err != nil {
			return nil, err
		}
		out[id] = decodeVec(b)
	}
	return out, rows.Err()
}

// SetSolutionMeta stores the normalized intent and key terms used by hybrid retrieval.
func (s *Store) SetSolutionMeta(ctx context.Context, id int64, normalized string, terms []string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE solutions SET normalized_intent=?, key_terms=? WHERE id=?`, normalized, strings.Join(terms, " "), id)
	return err
}

// RecordReuse tracks whether a reused solution re-validated; a failed revalidation downgrades trust.
func (s *Store) RecordReuse(ctx context.Context, id int64, ok bool) error {
	if ok {
		_, err := s.db.ExecContext(ctx, `UPDATE solutions SET reuse_count=reuse_count+1, updated_at=? WHERE id=?`, now(), id)
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE solutions SET reuse_failures=reuse_failures+1, trust_level=?, reusable=0, updated_at=? WHERE id=?`, TrustRejected, now(), id)
	return err
}

// ---------- learning records ----------

// RepairEvent records how a failure was repaired and whether it worked.
type RepairEvent struct {
	TaskID, Category, ErrorClass, ErrorSignature, Strategy, Diagnosis, Provider, Model string
	Success                                                                            bool
}

func (s *Store) RecordRepair(ctx context.Context, e RepairEvent) {
	_, _ = s.db.ExecContext(ctx, `INSERT INTO repair_events(task_id, category, error_class, error_signature, strategy, diagnosis, success, provider, model, created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		nullable(e.TaskID), e.Category, e.ErrorClass, e.ErrorSignature, e.Strategy, e.Diagnosis, boolInt(e.Success), e.Provider, e.Model, now())
}

// RecordBrowserStrategy records one autonomous browser decision outcome.
func (s *Store) RecordBrowserStrategy(ctx context.Context, domain, level, action, target string, success bool, ms float64) {
	_, _ = s.db.ExecContext(ctx, `INSERT INTO browser_strategies(domain, level, action, target, success, duration_ms, created_at) VALUES(?,?,?,?,?,?,?)`,
		domain, level, action, target, boolInt(success), ms, now())
}

// RecordFailure persists a classified failure and the chosen recovery.
func (s *Store) RecordFailure(ctx context.Context, taskID, stepID, tool, class, message, recovery string, recovered bool) {
	_, _ = s.db.ExecContext(ctx, `INSERT INTO failures(task_id, step_id, tool, class, message, recovery, recovered, created_at) VALUES(?,?,?,?,?,?,?,?)`,
		nullable(taskID), stepID, tool, class, truncate(message, 1000), recovery, boolInt(recovered), now())
}

// ProviderEnabled returns persisted runtime enable/disable settings.
func (s *Store) ProviderSettings(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	rows, err := s.db.QueryContext(ctx, `SELECT provider, enabled FROM provider_settings`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		var e int
		rows.Scan(&p, &e)
		out[p] = e == 1
	}
	return out
}

func (s *Store) SetProviderEnabled(ctx context.Context, provider string, enabled bool) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO provider_settings(provider, enabled, updated_at) VALUES(?,?,?) ON CONFLICT(provider) DO UPDATE SET enabled=excluded.enabled, updated_at=excluded.updated_at`,
		provider, boolInt(enabled), now())
	return err
}

// RecordProviderHealthTyped persists a provider outcome with its task type (for per-category routing statistics).
func (s *Store) RecordProviderHealthTyped(provider, model, taskType string, ok bool, status int, errClass string, latencyMS float64) {
	_, _ = s.db.Exec(`INSERT INTO provider_health(provider, model, ok, status_code, error_class, latency_ms, created_at, task_type) VALUES(?,?,?,?,?,?,?,?)`,
		provider, model, boolInt(ok), status, errClass, latencyMS, now(), taskType)
}

// ProviderTaskStat is a measured success rate/latency for (provider, task type).
type ProviderTaskStat struct {
	Provider  string  `json:"provider"`
	Model     string  `json:"model"`
	TaskType  string  `json:"task_type"`
	Calls     int     `json:"calls"`
	Success   float64 `json:"success_rate"`
	LatencyMS float64 `json:"avg_latency_ms"`
}

// ProviderTaskStats aggregates provider history by task type (recent window).
func (s *Store) ProviderTaskStats(ctx context.Context) ([]ProviderTaskStat, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT provider, model, task_type, COUNT(*), AVG(ok), AVG(latency_ms) FROM
		(SELECT * FROM provider_health ORDER BY id DESC LIMIT 5000) GROUP BY provider, model, task_type ORDER BY provider, task_type`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProviderTaskStat
	for rows.Next() {
		var st ProviderTaskStat
		var lat sql.NullFloat64
		rows.Scan(&st.Provider, &st.Model, &st.TaskType, &st.Calls, &st.Success, &lat)
		st.LatencyMS = math.Round(lat.Float64)
		out = append(out, st)
	}
	return out, nil
}

// Insights summarises historical performance to guide strategy selection (no model retraining is implied).
func (s *Store) Insights(ctx context.Context) map[string]any {
	q := func(query string, args ...any) []map[string]any {
		rows, err := s.db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil
		}
		defer rows.Close()
		cols, _ := rows.Columns()
		var out []map[string]any
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			rows.Scan(ptrs...)
			m := map[string]any{}
			for i, c := range cols {
				if b, ok := vals[i].([]byte); ok {
					m[c] = string(b)
				} else {
					m[c] = vals[i]
				}
			}
			out = append(out, m)
		}
		return out
	}
	stats, _ := s.ProviderTaskStats(ctx)
	return map[string]any{
		"providers_by_task_type": stats,
		"repair_strategies":      q(`SELECT category, strategy, diagnosis, COUNT(*) AS attempts, ROUND(AVG(success),2) AS success_rate FROM repair_events GROUP BY category, strategy, diagnosis ORDER BY attempts DESC LIMIT 20`),
		"repeated_errors":        q(`SELECT error_signature, category, COUNT(*) AS occurrences FROM repair_events WHERE error_signature<>'' GROUP BY error_signature, category HAVING COUNT(*)>1 ORDER BY occurrences DESC LIMIT 15`),
		"browser_levels":         q(`SELECT level, action, COUNT(*) AS uses, ROUND(AVG(success),2) AS success_rate, ROUND(AVG(duration_ms)) AS avg_ms FROM browser_strategies GROUP BY level, action ORDER BY uses DESC LIMIT 20`),
		"browser_failing":        q(`SELECT domain, level, target, COUNT(*) AS failures FROM browser_strategies WHERE success=0 GROUP BY domain, level, target HAVING COUNT(*)>1 ORDER BY failures DESC LIMIT 15`),
		"failure_classes":        q(`SELECT class, COUNT(*) AS occurrences, ROUND(AVG(recovered),2) AS recovered_rate FROM failures GROUP BY class ORDER BY occurrences DESC`),
		"slow_tools":             q(`SELECT tool, COUNT(*) AS calls, ROUND(AVG(duration_ms)) AS avg_ms, ROUND(MAX(duration_ms)) AS max_ms, ROUND(AVG(ok),2) AS ok_rate FROM tool_executions GROUP BY tool HAVING COUNT(*)>=3 ORDER BY avg_ms DESC LIMIT 10`),
		"inaccurate_memories":    q(`SELECT id, category, substr(input_description,1,80) AS input, reuse_count, reuse_failures, trust_level FROM solutions WHERE reuse_failures>0 OR trust_level='rejected' ORDER BY reuse_failures DESC LIMIT 15`),
		"trust_levels":           q(`SELECT trust_level, COUNT(*) AS n FROM solutions GROUP BY trust_level`),
	}
}
