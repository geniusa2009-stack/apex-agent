package qureo

// A continuous QUREO session: durable state for an autonomous solving run. It survives restarts, carries the
// per-exercise retry counts, and is the single source the dashboard reads, so progress reported is real progress.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Session states.
const (
	SessionRunning   = "running"
	SessionStopped   = "stopped"   // the user stopped it
	SessionCompleted = "completed" // nothing unfinished and nowhere left to navigate
	SessionBlocked   = "blocked"   // a real blocker: the reason says exactly what it is
)

// Limits bound a session without turning it into a fixed-exercise run.
type Limits struct {
	TestAccount            bool `json:"test_account"`
	MaxAttemptsPerExercise int  `json:"max_attempts_per_exercise"`
	MaxDurationSec         int  `json:"max_duration_s"`
	CyclePauseMS           int  `json:"cycle_pause_ms"`
}

// DefaultLimits are the bounds used when the caller sets none.
func DefaultLimits() Limits {
	return Limits{MaxAttemptsPerExercise: 3, MaxDurationSec: 3 * 60 * 60, CyclePauseMS: 400}
}

func (l Limits) normalized() Limits {
	d := DefaultLimits()
	if l.MaxAttemptsPerExercise <= 0 {
		l.MaxAttemptsPerExercise = d.MaxAttemptsPerExercise
	}
	if l.MaxDurationSec <= 0 {
		l.MaxDurationSec = d.MaxDurationSec
	}
	if l.CyclePauseMS <= 0 {
		l.CyclePauseMS = d.CyclePauseMS
	}
	return l
}

// Outcome is what happened to one exercise.
type Outcome struct {
	URL         string    `json:"url"`
	EditorIndex int       `json:"editor_index"`
	Fingerprint string    `json:"fingerprint,omitempty"`
	Statement   string    `json:"statement,omitempty"`
	Status      string    `json:"status"` // SOLVED | FAILED | SKIPPED
	Code        string    `json:"code,omitempty"`
	VerifiedBy  string    `json:"verified_by,omitempty"`
	Attempts    int       `json:"attempts"`
	Reason      string    `json:"reason,omitempty"`
	At          time.Time `json:"at"`
}

// Session is the durable state of one continuous run.
type Session struct {
	ID          string         `json:"id"`
	State       string         `json:"state"`
	StartedAt   time.Time      `json:"started_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DurationMS  int64          `json:"duration_ms"`
	CurrentURL  string         `json:"current_url,omitempty"`
	Lesson      string         `json:"lesson,omitempty"`
	Exercise    string         `json:"exercise,omitempty"`
	Step        string         `json:"step,omitempty"`
	Attempted   int            `json:"attempted"`
	Solved      int            `json:"solved"`
	Failed      int            `json:"failed"`
	Skipped     int            `json:"skipped"`
	Cycles      int            `json:"cycles"`
	Retries     map[string]int `json:"retries"`
	Completed   []Outcome      `json:"completed"`
	Failures    []Outcome      `json:"failures"`
	SkippedList []Outcome      `json:"skipped_exercises"`
	LastSuccess *Outcome       `json:"last_success,omitempty"`
	Blocked     string         `json:"blocked,omitempty"`
	StopReason  string         `json:"stop_reason,omitempty"`
	Limits      Limits         `json:"limits"`
}

// Key identifies an exercise inside a session: the page plus the position of its editor on that page.
func Key(url string, editorIndex int) string { return fmt.Sprintf("%s#%d", url, editorIndex) }

// NewSession starts a fresh session with normalized limits.
func NewSession(limits Limits) *Session {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	now := time.Now().UTC()
	return &Session{ID: "qs_" + hex.EncodeToString(b), State: SessionRunning, StartedAt: now, UpdatedAt: now,
		Retries: map[string]int{}, Completed: []Outcome{}, Failures: []Outcome{}, Limits: limits.normalized()}
}

// Touch refreshes the timestamp and elapsed time.
func (s *Session) Touch() {
	s.UpdatedAt = time.Now().UTC()
	s.DurationMS = s.UpdatedAt.Sub(s.StartedAt).Milliseconds()
}

// Exhausted reports whether an exercise key has used up its attempts.
func (s *Session) Exhausted(key string) bool {
	return s.Retries[key] >= s.Limits.MaxAttemptsPerExercise
}

// IsCompleted reports whether a key was already solved in this session.
func (s *Session) IsCompleted(key string) bool {
	for _, c := range s.Completed {
		if Key(c.URL, c.EditorIndex) == key {
			return true
		}
	}
	return false
}

// RecordSolved adds a verified success and its attempt count.
func (s *Session) RecordSolved(o Outcome) {
	s.Attempted++
	s.Solved++
	o.Status, o.At = "SOLVED", time.Now().UTC()
	s.Completed = append(s.Completed, o)
	s.LastSuccess = &o
	s.Touch()
}

// RecordFailure adds a failed exercise, keeping its attempt count so it is never retried forever.
func (s *Session) RecordFailure(o Outcome) {
	s.Attempted++
	s.Failed++
	o.Status, o.At = "FAILED", time.Now().UTC()
	s.Failures = append(s.Failures, o)
	s.Touch()
}

// RecordSkipped notes an exercise that is not solvable here (no statement, not an exercise, retries exhausted).
func (s *Session) RecordSkipped(o Outcome) {
	s.Skipped++
	o.Status, o.At = "SKIPPED", time.Now().UTC()
	s.SkippedList = append(s.SkippedList, o)
	s.Touch()
}

// Attempt increments and returns the attempt counter for an exercise.
func (s *Session) Attempt(key string) int {
	s.Retries[key]++
	s.Touch()
	return s.Retries[key]
}

// Finish moves the session to a terminal state with the reason it stopped.
func (s *Session) Finish(state, reason string) {
	s.State, s.StopReason = state, reason
	if state == SessionBlocked {
		s.Blocked = reason
	}
	if state != SessionRunning {
		s.Step = ""
	}
	s.Touch()
}

// SessionStore persists the session as JSON so a restart resumes with the same record of what was done.
type SessionStore struct {
	path string
	mu   sync.Mutex
}

// NewSessionStore keeps the session file beside the other APEX state.
func NewSessionStore(path string) *SessionStore { return &SessionStore{path: path} }

// Path is where the session is kept.
func (st *SessionStore) Path() string { return st.path }

// Save writes the session atomically.
func (st *SessionStore) Save(s *Session) error {
	if st == nil || st.path == "" || s == nil {
		return nil
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(st.path), 0o755); err != nil {
		return err
	}
	tmp := st.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, st.path)
}

// Load reads the stored session, or nil when there is none.
func (st *SessionStore) Load() (*Session, error) {
	if st == nil || st.path == "" {
		return nil, nil
	}
	b, err := os.ReadFile(st.path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s Session
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	if s.Retries == nil {
		s.Retries = map[string]int{}
	}
	return &s, nil
}
