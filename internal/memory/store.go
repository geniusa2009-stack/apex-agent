// Package memory is the SQLite-backed persistent store for tasks, steps, evidence and learned solutions.
package memory

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"

	"github.com/apex-agent/apex/migrations"
	_ "modernc.org/sqlite"
)

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// Store wraps the SQLite database.
type Store struct {
	db         *sql.DB
	path       string
	lastErr    atomic.Value
	failWrites atomic.Int64
	redact     func(string) string
}

// SetRedactor installs a function that masks secrets in text before it is persisted.
func (s *Store) SetRedactor(f func(string) string) { s.redact = f }

func (s *Store) r(text string) string {
	if s.redact == nil {
		return text
	}
	return s.redact(text)
}

// SetLastError records the most recent persistence failure (reported by /health).
func (s *Store) SetLastError(err error) {
	if err != nil {
		s.lastErr.Store(err.Error() + " @ " + now())
	}
}

// LastError returns the most recent persistence failure, if any.
func (s *Store) LastError() string {
	v, _ := s.lastErr.Load().(string)
	return v
}

// DiskFreeMB returns free space on the database volume.
func (s *Store) DiskFreeMB() int64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(filepath.Dir(s.path), &st); err != nil {
		return -1
	}
	return int64(st.Bavail) * int64(st.Bsize) / (1 << 20)
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// Open opens (and creates) the database and applies migrations.
func Open(path string) (*Store, error) {
	dsn := "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// A single connection serialises writes and avoids SQLITE_BUSY in this local, low-QPS service.
	db.SetMaxOpenConns(1)
	s := &Store{db: db, path: path}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Chmod(path+suffix, 0o600) // task history may contain private content
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// DB exposes the handle for tests.
func (s *Store) DB() *sql.DB { return s.db }

func (s *Store) migrate() error {
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (name TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		return err
	}
	names := []string{}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, n := range names {
		var x string
		if err := s.db.QueryRow(`SELECT name FROM schema_migrations WHERE name=?`, n).Scan(&x); err == nil {
			continue
		}
		body, err := migrations.FS.ReadFile(n)
		if err != nil {
			return err
		}
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(string(body)); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %s: %w", n, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(name, applied_at) VALUES(?,?)`, n, now()); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// ---------------- Tasks ----------------

// Task states.
const (
	StateQueued    = "queued"
	StateRunning   = "running"
	StatePaused    = "paused"
	StateResuming  = "resuming"
	StateCompleted = "completed"
	StateFailed    = "failed"
	StateCancelled = "cancelled"
)

// Terminal reports whether a state is final.
func Terminal(state string) bool {
	return state == StateCompleted || state == StateFailed || state == StateCancelled
}

// Task is a persisted unit of work.
type Task struct {
	ID          string          `json:"id"`
	Goal        string          `json:"goal"`
	Lang        string          `json:"lang"`
	Intent      string          `json:"intent"`
	State       string          `json:"state"`
	StateReason string          `json:"state_reason"`
	Checkpoint  json.RawMessage `json:"checkpoint"`
	Result      string          `json:"result"`
	ResultMeta  json.RawMessage `json:"result_meta"`
	Source      string          `json:"source"`
	CreatedAt   string          `json:"created_at"`
	UpdatedAt   string          `json:"updated_at"`
	CompletedAt *string         `json:"completed_at,omitempty"`
	HeartbeatAt *string         `json:"heartbeat_at,omitempty"`
	DeadlineAt  *string         `json:"deadline_at,omitempty"`
}

const taskCols = `id, goal, lang, intent, state, state_reason, checkpoint, result, result_meta, source, created_at, updated_at, completed_at, heartbeat_at, deadline_at`

func scanTask(sc interface{ Scan(...any) error }) (*Task, error) {
	t := &Task{}
	var cp, meta string
	var completed, hb, dl sql.NullString
	if err := sc.Scan(&t.ID, &t.Goal, &t.Lang, &t.Intent, &t.State, &t.StateReason, &cp, &t.Result, &meta, &t.Source, &t.CreatedAt, &t.UpdatedAt, &completed, &hb, &dl); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	t.Checkpoint = json.RawMessage(cp)
	t.ResultMeta = json.RawMessage(meta)
	if completed.Valid {
		t.CompletedAt = &completed.String
	}
	if hb.Valid {
		t.HeartbeatAt = &hb.String
	}
	if dl.Valid {
		t.DeadlineAt = &dl.String
	}
	return t, nil
}

// CreateTask inserts a new task.
func (s *Store) CreateTask(ctx context.Context, t *Task) error {
	ts := now()
	t.CreatedAt, t.UpdatedAt = ts, ts
	if t.State == "" {
		t.State = StateQueued
	}
	if len(t.Checkpoint) == 0 {
		t.Checkpoint = json.RawMessage(`{}`)
	}
	if len(t.ResultMeta) == 0 {
		t.ResultMeta = json.RawMessage(`{}`)
	}
	t.Goal = s.r(t.Goal) // never persist credentials pasted into a request
	_, err := s.db.ExecContext(ctx, `INSERT INTO tasks(`+taskCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,NULL,NULL,?)`,
		t.ID, t.Goal, t.Lang, t.Intent, t.State, t.StateReason, string(t.Checkpoint), t.Result, string(t.ResultMeta), t.Source, t.CreatedAt, t.UpdatedAt, t.DeadlineAt)
	return err
}

// GetTask loads one task.
func (s *Store) GetTask(ctx context.Context, id string) (*Task, error) {
	return scanTask(s.db.QueryRowContext(ctx, `SELECT `+taskCols+` FROM tasks WHERE id=?`, id))
}

// ListTasks lists tasks, newest first, optionally filtered by state.
func (s *Store) ListTasks(ctx context.Context, state string, limit int) ([]*Task, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	q := `SELECT ` + taskCols + ` FROM tasks`
	args := []any{}
	if state != "" {
		q += ` WHERE state IN (` + placeholders(strings.Split(state, ","), &args) + `)`
	}
	q += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func placeholders(vals []string, args *[]any) string {
	ph := make([]string, len(vals))
	for i, v := range vals {
		ph[i] = "?"
		*args = append(*args, strings.TrimSpace(v))
	}
	return strings.Join(ph, ",")
}

// InjectWriteFailures makes the next n UpdateTask calls fail as if the disk were full (tests / chaos drills).
func (s *Store) InjectWriteFailures(n int) { s.failWrites.Store(int64(n)) }

// UpdateTask persists mutable task fields.
func (s *Store) UpdateTask(ctx context.Context, t *Task) error {
	if s.failWrites.Load() > 0 && s.failWrites.Add(-1) >= 0 {
		return errors.New("database or disk is full (13) [injected]")
	}
	t.UpdatedAt = now()
	var completed any
	if Terminal(t.State) {
		if t.CompletedAt == nil {
			c := t.UpdatedAt
			t.CompletedAt = &c
		}
		completed = *t.CompletedAt
	}
	res, err := s.db.ExecContext(ctx, `UPDATE tasks SET lang=?, intent=?, state=?, state_reason=?, checkpoint=?, result=?, result_meta=?, updated_at=?, completed_at=? WHERE id=?`,
		t.Lang, t.Intent, t.State, s.r(t.StateReason), s.r(string(t.Checkpoint)), s.r(t.Result), string(t.ResultMeta), t.UpdatedAt, completed, t.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Heartbeat marks a running task as alive.
func (s *Store) Heartbeat(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tasks SET heartbeat_at=? WHERE id=?`, now(), id)
	return err
}

// QueueDepth counts queued/resuming tasks.
func (s *Store) QueueDepth(ctx context.Context) int {
	var n int
	s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE state IN ('queued','resuming')`).Scan(&n)
	return n
}

// DBSizeMB returns the database file size including the WAL.
func (s *Store) DBSizeMB() float64 {
	var total int64
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if st, err := os.Stat(s.path + suffix); err == nil {
			total += st.Size()
		}
	}
	return float64(total) / (1 << 20)
}

// ---------------- Steps ----------------

// Step statuses.
const (
	StepPending          = "pending"
	StepInProgress       = "in_progress"
	StepSucceeded        = "succeeded"
	StepFailed           = "failed"
	StepSkipped          = "skipped"
	StepAwaitingApproval = "awaiting_approval"
	StepUnknownOutcome   = "unknown_outcome"
)

// Step is one planned tool invocation.
type Step struct {
	ID             string          `json:"id"`
	TaskID         string          `json:"task_id"`
	Seq            int             `json:"seq"`
	Tool           string          `json:"tool"`
	Args           json.RawMessage `json:"args"`
	Purpose        string          `json:"purpose"`
	Status         string          `json:"status"`
	Attempts       int             `json:"attempts"`
	IdempotencyKey string          `json:"idempotency_key"`
	Output         json.RawMessage `json:"output"`
	Verification   json.RawMessage `json:"verification"`
	Error          string          `json:"error"`
	StartedAt      *string         `json:"started_at,omitempty"`
	FinishedAt     *string         `json:"finished_at,omitempty"`
}

func orJSON(b json.RawMessage) string {
	if len(b) == 0 {
		return "{}"
	}
	return string(b)
}

// UpsertStep inserts or updates a step.
func (s *Store) UpsertStep(ctx context.Context, st *Step) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO task_steps(id, task_id, seq, tool, args, purpose, status, attempts, idempotency_key, output, verification, error, started_at, finished_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET seq=excluded.seq, tool=excluded.tool, args=excluded.args, purpose=excluded.purpose, status=excluded.status, attempts=excluded.attempts,
		output=excluded.output, verification=excluded.verification, error=excluded.error, started_at=excluded.started_at, finished_at=excluded.finished_at`,
		st.ID, st.TaskID, st.Seq, st.Tool, orJSON(st.Args), st.Purpose, st.Status, st.Attempts, st.IdempotencyKey,
		orJSON(st.Output), orJSON(st.Verification), st.Error, st.StartedAt, st.FinishedAt)
	return err
}

// ListSteps returns a task's steps ordered by seq.
func (s *Store) ListSteps(ctx context.Context, taskID string) ([]*Step, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, task_id, seq, tool, args, purpose, status, attempts, idempotency_key, output, verification, error, started_at, finished_at
		FROM task_steps WHERE task_id=? ORDER BY seq`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Step
	for rows.Next() {
		st := &Step{}
		var args, output, verif string
		var started, finished sql.NullString
		if err := rows.Scan(&st.ID, &st.TaskID, &st.Seq, &st.Tool, &args, &st.Purpose, &st.Status, &st.Attempts, &st.IdempotencyKey, &output, &verif, &st.Error, &started, &finished); err != nil {
			return nil, err
		}
		st.Args, st.Output, st.Verification = json.RawMessage(args), json.RawMessage(output), json.RawMessage(verif)
		if started.Valid {
			st.StartedAt = &started.String
		}
		if finished.Valid {
			st.FinishedAt = &finished.String
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// ---------------- Observations & tool executions ----------------

// Observation is a concise, auditable record of a decision or piece of evidence.
// It never contains hidden chain-of-thought — only summaries, plans, tool calls and results.
type Observation struct {
	ID        int64           `json:"id"`
	TaskID    string          `json:"task_id"`
	StepID    string          `json:"step_id,omitempty"`
	Stage     string          `json:"stage"`
	Kind      string          `json:"kind"`
	Summary   string          `json:"summary"`
	Data      json.RawMessage `json:"data"`
	CreatedAt string          `json:"created_at"`
}

// AddObservation stores an observation.
func (s *Store) AddObservation(ctx context.Context, o *Observation) error {
	o.CreatedAt = now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO observations(task_id, step_id, stage, kind, summary, data, created_at) VALUES(?,?,?,?,?,?,?)`,
		nullable(o.TaskID), o.StepID, o.Stage, o.Kind, s.r(o.Summary), s.r(orJSON(o.Data)), o.CreatedAt)
	if err != nil {
		return err
	}
	o.ID, _ = res.LastInsertId()
	return nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// ListObservations returns a task's observations (oldest first).
func (s *Store) ListObservations(ctx context.Context, taskID string, limit int) ([]*Observation, error) {
	if limit <= 0 {
		limit = 500
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, COALESCE(task_id,''), step_id, stage, kind, summary, data, created_at FROM observations WHERE task_id=? ORDER BY id LIMIT ?`, taskID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Observation
	for rows.Next() {
		o := &Observation{}
		var data string
		if err := rows.Scan(&o.ID, &o.TaskID, &o.StepID, &o.Stage, &o.Kind, &o.Summary, &data, &o.CreatedAt); err != nil {
			return nil, err
		}
		o.Data = json.RawMessage(data)
		out = append(out, o)
	}
	return out, rows.Err()
}

// ToolExecution is an audit record of a tool call.
type ToolExecution struct {
	ID             int64           `json:"id"`
	TaskID         string          `json:"task_id"`
	StepID         string          `json:"step_id"`
	Tool           string          `json:"tool"`
	Input          json.RawMessage `json:"input"`
	Output         json.RawMessage `json:"output"`
	OK             bool            `json:"ok"`
	Error          string          `json:"error"`
	DurationMS     float64         `json:"duration_ms"`
	IdempotencyKey string          `json:"idempotency_key"`
	CreatedAt      string          `json:"created_at"`
}

// RecordToolExecution persists a tool call.
func (s *Store) RecordToolExecution(ctx context.Context, e *ToolExecution) error {
	e.CreatedAt = now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO tool_executions(task_id, step_id, tool, input, output, ok, error, duration_ms, idempotency_key, created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		e.TaskID, e.StepID, e.Tool, s.r(orJSON(e.Input)), s.r(orJSON(e.Output)), boolInt(e.OK), s.r(e.Error), e.DurationMS, e.IdempotencyKey, e.CreatedAt)
	if err != nil {
		return err
	}
	e.ID, _ = res.LastInsertId()
	return nil
}

// ListToolExecutions returns recent executions (optionally for one task), newest first.
func (s *Store) ListToolExecutions(ctx context.Context, taskID string, limit int) ([]*ToolExecution, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	q := `SELECT id, task_id, step_id, tool, input, output, ok, error, duration_ms, idempotency_key, created_at FROM tool_executions`
	args := []any{}
	if taskID != "" {
		q += ` WHERE task_id=?`
		args = append(args, taskID)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*ToolExecution
	for rows.Next() {
		e := &ToolExecution{}
		var in, outp string
		var ok int
		if err := rows.Scan(&e.ID, &e.TaskID, &e.StepID, &e.Tool, &in, &outp, &ok, &e.Error, &e.DurationMS, &e.IdempotencyKey, &e.CreatedAt); err != nil {
			return nil, err
		}
		e.Input, e.Output, e.OK = json.RawMessage(in), json.RawMessage(outp), ok == 1
		out = append(out, e)
	}
	return out, rows.Err()
}

// SuccessfulExecution returns a prior successful execution with the given idempotency key, if any.
func (s *Store) SuccessfulExecution(ctx context.Context, key string) (*ToolExecution, error) {
	if key == "" {
		return nil, ErrNotFound
	}
	row := s.db.QueryRowContext(ctx, `SELECT id, tool, output FROM tool_executions WHERE idempotency_key=? AND ok=1 ORDER BY id DESC LIMIT 1`, key)
	e := &ToolExecution{IdempotencyKey: key, OK: true}
	var out string
	if err := row.Scan(&e.ID, &e.Tool, &out); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	e.Output = json.RawMessage(out)
	return e, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ---------------- Solutions ----------------

// Solution is a stored attempt. Verified is only true when Evidence proves it.
type Solution struct {
	ID               int64           `json:"id"`
	Fingerprint      string          `json:"fingerprint"`
	Category         string          `json:"category"`
	InputDescription string          `json:"input_description"`
	Solution         string          `json:"solution"`
	Outcome          string          `json:"outcome"` // success|failure
	Verified         bool            `json:"verified"`
	ValidationResult json.RawMessage `json:"validation_result"`
	Evidence         json.RawMessage `json:"evidence"`
	Context          json.RawMessage `json:"context"`
	DurationMS       float64         `json:"duration_ms"`
	Provider         string          `json:"provider"`
	Model            string          `json:"model"`
	Confidence       float64         `json:"confidence"`
	Reusable         bool            `json:"reusable"`
	TaskID           string          `json:"task_id"`
	Notes            string          `json:"notes"`
	Invalidated      bool            `json:"invalidated"`
	TrustLevel       string          `json:"trust_level"`
	NormalizedIntent string          `json:"normalized_intent,omitempty"`
	KeyTerms         string          `json:"key_terms,omitempty"`
	ReuseCount       int             `json:"reuse_count"`
	ReuseFailures    int             `json:"reuse_failures"`
	Sources          []string        `json:"sources,omitempty"`
	CreatedAt        string          `json:"created_at"`
	UpdatedAt        string          `json:"updated_at"`
	// MatchType is set by lookups: exact|similar.
	MatchType string  `json:"match_type,omitempty"`
	Score     float64 `json:"score,omitempty"`
}

// ErrUnverifiedEvidence guards the "never mark unverified as verified" rule.
var ErrUnverifiedEvidence = errors.New("verified=true requires non-empty evidence with verified:true")

// Fingerprint returns a stable fingerprint for a task input within a category.
func Fingerprint(category, input string) string {
	h := sha256.Sum256([]byte(strings.ToLower(category) + "\n" + Normalize(input)))
	return hex.EncodeToString(h[:16])
}

// Normalize lower-cases and collapses whitespace.
func Normalize(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}

// SaveSolution stores a solution, enforcing the verification rule.
func (s *Store) SaveSolution(ctx context.Context, sol *Solution) error {
	if sol.Verified {
		var ev map[string]any
		if json.Unmarshal(sol.Evidence, &ev) != nil || ev["verified"] != true {
			return ErrUnverifiedEvidence
		}
	}
	if !sol.Verified {
		sol.Reusable = false // only verified solutions may be reused automatically
	}
	if sol.Fingerprint == "" {
		sol.Fingerprint = Fingerprint(sol.Category, sol.InputDescription)
	}
	ts := now()
	sol.CreatedAt, sol.UpdatedAt = ts, ts
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if sol.TrustLevel == "" || (!sol.Verified && (sol.TrustLevel == TrustTested || sol.TrustLevel == TrustExternal)) {
		sol.TrustLevel = TrustUnverified
		if sol.Verified {
			sol.TrustLevel = TrustTested
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO solutions(fingerprint, category, input_description, solution, outcome, verified, validation_result, evidence, context, duration_ms, provider, model, confidence, reusable, task_id, notes, created_at, updated_at, trust_level, normalized_intent, key_terms)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		sol.Fingerprint, sol.Category, sol.InputDescription, sol.Solution, sol.Outcome, boolInt(sol.Verified), orJSON(sol.ValidationResult), orJSON(sol.Evidence), orJSON(sol.Context),
		sol.DurationMS, sol.Provider, sol.Model, sol.Confidence, boolInt(sol.Reusable), nullable(sol.TaskID), sol.Notes, ts, ts, sol.TrustLevel, sol.NormalizedIntent, sol.KeyTerms)
	if err != nil {
		return err
	}
	sol.ID, _ = res.LastInsertId()
	if sol.Verified {
		// A newer verified solution for the same task supersedes older trusted ones (kept for audit, never reused).
		if _, err := tx.ExecContext(ctx, `UPDATE solutions SET trust_level=?, superseded_by=?, reusable=0, updated_at=? WHERE fingerprint=? AND id<>? AND trust_level IN (?,?)`,
			TrustSuperseded, sol.ID, ts, sol.Fingerprint, sol.ID, TrustTested, TrustExternal); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO memory_fts(owner_table, owner_id, category, body) VALUES('solutions', ?, ?, ?)`,
		sol.ID, sol.Category, sol.InputDescription+"\n"+truncate(sol.Solution, 4000)); err != nil {
		return err
	}
	for _, u := range sol.Sources {
		var srcID int64
		r, err := tx.ExecContext(ctx, `INSERT INTO source_references(url, domain, retrieved_at) VALUES(?,?,?)`, u, domainOf(u), ts)
		if err != nil {
			return err
		}
		srcID, _ = r.LastInsertId()
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO solution_sources(solution_id, source_id) VALUES(?,?)`, sol.ID, srcID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const solCols = `id, fingerprint, category, input_description, solution, outcome, verified, validation_result, evidence, context, duration_ms, provider, model, confidence, reusable, COALESCE(task_id,''), notes, invalidated, created_at, updated_at, trust_level, normalized_intent, key_terms, reuse_count, reuse_failures`

func scanSolution(sc interface{ Scan(...any) error }) (*Solution, error) {
	sol := &Solution{}
	var verified, reusable, invalid int
	var vr, ev, cx string
	if err := sc.Scan(&sol.ID, &sol.Fingerprint, &sol.Category, &sol.InputDescription, &sol.Solution, &sol.Outcome, &verified, &vr, &ev, &cx,
		&sol.DurationMS, &sol.Provider, &sol.Model, &sol.Confidence, &reusable, &sol.TaskID, &sol.Notes, &invalid, &sol.CreatedAt, &sol.UpdatedAt,
		&sol.TrustLevel, &sol.NormalizedIntent, &sol.KeyTerms, &sol.ReuseCount, &sol.ReuseFailures); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	sol.Verified, sol.Reusable, sol.Invalidated = verified == 1, reusable == 1, invalid == 1
	sol.ValidationResult, sol.Evidence, sol.Context = json.RawMessage(vr), json.RawMessage(ev), json.RawMessage(cx)
	return sol, nil
}

// GetSolution loads one solution.
func (s *Store) GetSolution(ctx context.Context, id int64) (*Solution, error) {
	sol, err := scanSolution(s.db.QueryRowContext(ctx, `SELECT `+solCols+` FROM solutions WHERE id=?`, id))
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT r.url FROM solution_sources ss JOIN source_references r ON r.id=ss.source_id WHERE ss.solution_id=?`, id)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var u string
			rows.Scan(&u)
			sol.Sources = append(sol.Sources, u)
		}
	}
	return sol, nil
}

// FindExact returns non-invalidated solutions with the exact fingerprint, best first.
func (s *Store) FindExact(ctx context.Context, fingerprint string) ([]*Solution, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+solCols+` FROM solutions WHERE fingerprint=? AND invalidated=0 AND trust_level NOT IN ('rejected','superseded') ORDER BY verified DESC, outcome='success' DESC, id DESC LIMIT 10`, fingerprint)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Solution
	for rows.Next() {
		sol, err := scanSolution(rows)
		if err != nil {
			return nil, err
		}
		sol.MatchType = "exact"
		out = append(out, sol)
	}
	return out, rows.Err()
}

// FTSQuery converts free text into a safe FTS5 OR query.
func FTSQuery(text string) string {
	var toks []string
	seen := map[string]bool{}
	for _, f := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' }) {
		if len([]rune(f)) < 2 || seen[f] {
			continue
		}
		seen[f] = true
		toks = append(toks, `"`+f+`"`)
		if len(toks) >= 24 {
			break
		}
	}
	return strings.Join(toks, " OR ")
}

// SearchHit is a generic memory search result.
type SearchHit struct {
	Table    string    `json:"table"`
	ID       int64     `json:"id"`
	Category string    `json:"category"`
	Snippet  string    `json:"snippet"`
	Score    float64   `json:"score"`
	Solution *Solution `json:"solution,omitempty"`
}

// Search runs full-text search over solutions and knowledge documents.
func (s *Store) Search(ctx context.Context, text string, limit int) ([]*SearchHit, error) {
	q := FTSQuery(text)
	if q == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 10
	}
	rows, err := s.db.QueryContext(ctx, `SELECT owner_table, owner_id, category, snippet(memory_fts, 3, '[', ']', '…', 16), bm25(memory_fts) FROM memory_fts WHERE memory_fts MATCH ? ORDER BY bm25(memory_fts) LIMIT ?`, q, limit)
	if err != nil {
		return nil, err
	}
	var hits []*SearchHit
	for rows.Next() {
		h := &SearchHit{}
		if err := rows.Scan(&h.Table, &h.ID, &h.Category, &h.Snippet, &h.Score); err != nil {
			rows.Close()
			return nil, err
		}
		h.Score = -h.Score // bm25: lower is better; expose higher-is-better
		hits = append(hits, h)
	}
	rows.Close()
	for _, h := range hits {
		if h.Table == "solutions" {
			if sol, err := s.GetSolution(ctx, h.ID); err == nil {
				sol.MatchType = "similar"
				h.Solution = sol
			}
		}
	}
	return hits, nil
}

// FindSimilar returns similar (non-exact) non-invalidated solutions.
func (s *Store) FindSimilar(ctx context.Context, category, text, excludeFP string, limit int) ([]*Solution, error) {
	hits, err := s.Search(ctx, text, limit*3)
	if err != nil {
		return nil, err
	}
	var out []*Solution
	for _, h := range hits {
		if h.Solution == nil || h.Solution.Invalidated || h.Solution.Fingerprint == excludeFP {
			continue
		}
		if category != "" && h.Solution.Category != category {
			continue
		}
		h.Solution.Score = h.Score
		out = append(out, h.Solution)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// SolutionPatch is a user correction.
type SolutionPatch struct {
	Notes       *string `json:"notes"`
	Invalidated *bool   `json:"invalidated"`
	Reusable    *bool   `json:"reusable"`
	TrustLevel  *string `json:"trust_level"`
}

// PatchSolution applies a user correction. Reusable can only be set for verified solutions.
func (s *Store) PatchSolution(ctx context.Context, id int64, p SolutionPatch) (*Solution, error) {
	sol, err := s.GetSolution(ctx, id)
	if err != nil {
		return nil, err
	}
	if p.Notes != nil {
		sol.Notes = *p.Notes
	}
	if p.Invalidated != nil {
		sol.Invalidated = *p.Invalidated
	}
	if p.Reusable != nil {
		if *p.Reusable && !sol.Verified {
			return nil, ErrUnverifiedEvidence
		}
		sol.Reusable = *p.Reusable
	}
	if sol.Invalidated {
		sol.Reusable = false
		sol.TrustLevel = TrustRejected
	}
	if p.TrustLevel != nil {
		switch *p.TrustLevel {
		case TrustExternal, TrustTested:
			if !sol.Verified {
				return nil, ErrUnverifiedEvidence
			}
		case TrustUnverified, TrustRejected, TrustSuperseded:
			sol.Reusable = false
		default:
			return nil, fmt.Errorf("unknown trust level %q", *p.TrustLevel)
		}
		sol.TrustLevel = *p.TrustLevel
	}
	_, err = s.db.ExecContext(ctx, `UPDATE solutions SET notes=?, invalidated=?, reusable=?, trust_level=?, updated_at=? WHERE id=?`,
		sol.Notes, boolInt(sol.Invalidated), boolInt(sol.Reusable), sol.TrustLevel, now(), id)
	return sol, err
}

// DeleteSolution removes a solution and its index entry.
func (s *Store) DeleteSolution(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM solutions WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM memory_fts WHERE owner_table='solutions' AND owner_id=?`, id)
	return err
}

// ListSolutions lists recent solutions.
func (s *Store) ListSolutions(ctx context.Context, limit int) ([]*Solution, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+solCols+` FROM solutions ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Solution
	for rows.Next() {
		sol, err := scanSolution(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sol)
	}
	return out, rows.Err()
}

// ---------------- Knowledge & sources ----------------

// Source is a retrieved web source.
type Source struct {
	ID          int64  `json:"id"`
	URL         string `json:"url"`
	Title       string `json:"title"`
	Domain      string `json:"domain"`
	Official    bool   `json:"official"`
	RetrievedAt string `json:"retrieved_at"`
	ContentHash string `json:"content_hash"`
	Excerpt     string `json:"excerpt"`
}

// SaveKnowledge stores a research summary with its sources.
func (s *Store) SaveKnowledge(ctx context.Context, topic, title, content string, confirmed bool, taskID string, sources []Source) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	ts := now()
	res, err := tx.ExecContext(ctx, `INSERT INTO knowledge_documents(topic, title, content, confirmed, task_id, created_at) VALUES(?,?,?,?,?,?)`,
		topic, title, content, boolInt(confirmed), nullable(taskID), ts)
	if err != nil {
		return 0, err
	}
	kid, _ := res.LastInsertId()
	for _, src := range sources {
		ra := src.RetrievedAt
		if ra == "" {
			ra = ts
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO source_references(url, title, domain, official, retrieved_at, content_hash, excerpt, knowledge_id) VALUES(?,?,?,?,?,?,?,?)`,
			src.URL, src.Title, domainOf(src.URL), boolInt(src.Official), ra, src.ContentHash, truncate(src.Excerpt, 1000), kid); err != nil {
			return 0, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO memory_fts(owner_table, owner_id, category, body) VALUES('knowledge_documents', ?, 'research', ?)`, kid, topic+"\n"+title+"\n"+truncate(content, 6000)); err != nil {
		return 0, err
	}
	return kid, tx.Commit()
}

// KnowledgeDoc is a stored research summary.
type KnowledgeDoc struct {
	ID        int64    `json:"id"`
	Topic     string   `json:"topic"`
	Title     string   `json:"title"`
	Content   string   `json:"content"`
	Confirmed bool     `json:"confirmed"`
	CreatedAt string   `json:"created_at"`
	Sources   []Source `json:"sources"`
}

// GetKnowledge loads a knowledge document with its sources.
func (s *Store) GetKnowledge(ctx context.Context, id int64) (*KnowledgeDoc, error) {
	d := &KnowledgeDoc{}
	var conf int
	err := s.db.QueryRowContext(ctx, `SELECT id, topic, title, content, confirmed, created_at FROM knowledge_documents WHERE id=?`, id).Scan(&d.ID, &d.Topic, &d.Title, &d.Content, &conf, &d.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	d.Confirmed = conf == 1
	rows, err := s.db.QueryContext(ctx, `SELECT id, url, title, domain, official, retrieved_at, content_hash, excerpt FROM source_references WHERE knowledge_id=?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var src Source
		var off int
		rows.Scan(&src.ID, &src.URL, &src.Title, &src.Domain, &off, &src.RetrievedAt, &src.ContentHash, &src.Excerpt)
		src.Official = off == 1
		d.Sources = append(d.Sources, src)
	}
	return d, nil
}

// DeleteKnowledge removes a knowledge document.
func (s *Store) DeleteKnowledge(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM knowledge_documents WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM memory_fts WHERE owner_table='knowledge_documents' AND owner_id=?`, id)
	return err
}

// ---------------- Metrics, provider health, audit, learning ----------------

// RecordMetric persists a performance sample.
func (s *Store) RecordMetric(name string, ms float64, labels map[string]string) {
	b, _ := json.Marshal(labels)
	_, _ = s.db.Exec(`INSERT INTO performance_metrics(name, value_ms, labels, created_at) VALUES(?,?,?,?)`, name, ms, string(b), now())
}

// RecordProviderHealth persists a provider call outcome.
func (s *Store) RecordProviderHealth(provider, model string, ok bool, status int, errClass string, latencyMS float64) {
	_, _ = s.db.Exec(`INSERT INTO provider_health(provider, model, ok, status_code, error_class, latency_ms, created_at) VALUES(?,?,?,?,?,?,?)`,
		provider, model, boolInt(ok), status, errClass, latencyMS, now())
}

// ProviderHealthRow is a provider health history entry.
type ProviderHealthRow struct {
	Provider   string  `json:"provider"`
	Model      string  `json:"model"`
	OK         bool    `json:"ok"`
	StatusCode int     `json:"status_code"`
	ErrorClass string  `json:"error_class"`
	LatencyMS  float64 `json:"latency_ms"`
	CreatedAt  string  `json:"created_at"`
}

// ProviderHealthHistory returns recent provider health rows.
func (s *Store) ProviderHealthHistory(ctx context.Context, limit int) ([]ProviderHealthRow, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `SELECT provider, model, ok, status_code, error_class, latency_ms, created_at FROM provider_health ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProviderHealthRow
	for rows.Next() {
		var r ProviderHealthRow
		var ok int
		rows.Scan(&r.Provider, &r.Model, &ok, &r.StatusCode, &r.ErrorClass, &r.LatencyMS, &r.CreatedAt)
		r.OK = ok == 1
		out = append(out, r)
	}
	return out, nil
}

// Audit appends to the audit log.
func (s *Store) Audit(actor, action, target string, detail any) {
	b, _ := json.Marshal(detail)
	_, _ = s.db.Exec(`INSERT INTO audit_log(actor, action, target, detail, created_at) VALUES(?,?,?,?,?)`, actor, action, target, string(b), now())
}

// AuditEntry is an audit log row.
type AuditEntry struct {
	ID        int64           `json:"id"`
	Actor     string          `json:"actor"`
	Action    string          `json:"action"`
	Target    string          `json:"target"`
	Detail    json.RawMessage `json:"detail"`
	CreatedAt string          `json:"created_at"`
}

// ListAudit returns recent audit entries.
func (s *Store) ListAudit(ctx context.Context, limit int) ([]AuditEntry, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, actor, action, target, detail, created_at FROM audit_log ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var a AuditEntry
		var d string
		rows.Scan(&a.ID, &a.Actor, &a.Action, &a.Target, &d, &a.CreatedAt)
		a.Detail = json.RawMessage(d)
		out = append(out, a)
	}
	return out, nil
}

// Learning is self-reported human learning progress (kept apart from automation results).
type Learning struct {
	ID        int64  `json:"id"`
	Topic     string `json:"topic"`
	Level     string `json:"level"`
	Notes     string `json:"notes"`
	UpdatedAt string `json:"updated_at"`
}

// UpsertLearning sets learning progress for a topic.
func (s *Store) UpsertLearning(ctx context.Context, l *Learning) error {
	l.UpdatedAt = now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO learning_progress(topic, level, notes, updated_at) VALUES(?,?,?,?)
		ON CONFLICT(topic) DO UPDATE SET level=excluded.level, notes=excluded.notes, updated_at=excluded.updated_at`, l.Topic, l.Level, l.Notes, l.UpdatedAt)
	return err
}

// ListLearning lists learning progress.
func (s *Store) ListLearning(ctx context.Context) ([]Learning, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, topic, level, notes, updated_at FROM learning_progress ORDER BY topic`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Learning
	for rows.Next() {
		var l Learning
		rows.Scan(&l.ID, &l.Topic, &l.Level, &l.Notes, &l.UpdatedAt)
		out = append(out, l)
	}
	return out, nil
}

// Stats returns row counts for the dashboard.
func (s *Store) Stats(ctx context.Context) map[string]int64 {
	out := map[string]int64{}
	for _, t := range []string{"tasks", "task_steps", "observations", "tool_executions", "solutions", "knowledge_documents", "source_references"} {
		var n int64
		s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+t).Scan(&n)
		out[t] = n
	}
	var v int64
	s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM solutions WHERE verified=1 AND invalidated=0`).Scan(&v)
	out["verified_solutions"] = v
	return out
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

func domainOf(u string) string {
	u = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	if i := strings.IndexAny(u, "/?#"); i >= 0 {
		u = u[:i]
	}
	return strings.ToLower(u)
}
