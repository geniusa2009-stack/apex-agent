package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/apex-agent/apex/internal/browser"
	"github.com/apex-agent/apex/internal/events"
	"github.com/apex-agent/apex/internal/execution"
	"github.com/apex-agent/apex/internal/memory"
	"github.com/apex-agent/apex/internal/metrics"
	"github.com/apex-agent/apex/internal/providers"
	"github.com/apex-agent/apex/internal/qureo"
	"github.com/apex-agent/apex/internal/research"
	"github.com/apex-agent/apex/internal/semantic"
	"github.com/apex-agent/apex/internal/tools"
)

// LLM is the provider router interface used by the agent.
type LLM interface {
	Chat(ctx context.Context, req providers.Request) (*providers.Response, error)
	AnyAvailable() bool
}

// Options configure the agent.
type Options struct {
	Workers      int
	MaxRepairs   int
	MaxRetries   int
	RetryBackoff time.Duration
	TaskDeadline time.Duration // per-task execution deadline (0 = 30m)
	Heartbeat    time.Duration // heartbeat interval for running tasks (0 = 10s)
	StallTimeout time.Duration // watchdog: a step with no progress for this long is cancelled (0 = 10m)
}

// Agent owns task execution.
type Agent struct {
	store    *memory.Store
	tools    *tools.Registry
	llm      LLM
	bus      *events.Bus
	metrics  *metrics.Registry
	log      *slog.Logger
	sandbox  *execution.Sandbox
	research *research.Service
	browser  *browser.Client
	retr     *semantic.Retriever
	opts     Options

	qureoLoop   *QureoLoop
	qureoStalls int // consecutive cycles that failed without solving anything

	queue   chan string
	mu      sync.Mutex
	running map[string]*control
	queued  map[string]bool
	stopped atomic.Bool
	hold    atomic.Value // non-empty string: no new task starts; running tasks pause at the next step boundary
	wg      sync.WaitGroup
	baseCtx context.Context
	cancel  context.CancelFunc
}

type control struct {
	cancel     context.CancelFunc
	pause      atomic.Bool
	reason     atomic.Value
	activity   atomic.Value // Activity
	progress   atomic.Int64 // unix nanos of the last observable progress
	stepCancel atomic.Value // context.CancelCauseFunc for the step in flight
}

// Activity is what a running task is doing right now (shown in the UI).
type Activity struct {
	Phase    string    `json:"phase"` // running|waiting|retrying
	Stage    string    `json:"stage,omitempty"`
	Tool     string    `json:"tool,omitempty"`
	Provider string    `json:"provider,omitempty"`
	Model    string    `json:"model,omitempty"`
	Attempt  int       `json:"attempt,omitempty"`
	Detail   string    `json:"detail,omitempty"`
	Since    time.Time `json:"since"`
}

// ErrStalled is the cancellation cause used by the watchdog.
var ErrStalled = errors.New("step stalled: no progress within the stall timeout")

// Activity returns the current activity of a running task (nil when not running).
func (a *Agent) Activity(id string) *Activity {
	a.mu.Lock()
	c := a.running[id]
	a.mu.Unlock()
	if c == nil {
		return nil
	}
	if act, ok := c.activity.Load().(Activity); ok {
		return &act
	}
	return &Activity{Phase: "running"}
}

func (a *Agent) setActivity(taskID string, act Activity) {
	a.mu.Lock()
	c := a.running[taskID]
	a.mu.Unlock()
	if c == nil {
		return
	}
	act.Since = time.Now()
	c.activity.Store(act)
	c.progress.Store(time.Now().UnixNano())
	a.bus.Publish(events.Event{Type: "task.activity", TaskID: taskID, Data: map[string]any{"phase": act.Phase, "stage": act.Stage, "tool": act.Tool,
		"provider": act.Provider, "model": act.Model, "attempt": act.Attempt, "detail": act.Detail}})
}

// watchdog cancels steps that make no observable progress for StallTimeout (a safety net on top of per-call timeouts).
func (a *Agent) watchdog() {
	defer a.wg.Done()
	period := a.opts.StallTimeout / 4
	if period > 5*time.Second {
		period = 5 * time.Second
	}
	tk := time.NewTicker(period)
	defer tk.Stop()
	for {
		select {
		case <-a.baseCtx.Done():
			return
		case <-tk.C:
		}
		now := time.Now().UnixNano()
		a.mu.Lock()
		for id, c := range a.running {
			last := c.progress.Load()
			if last == 0 || time.Duration(now-last) < a.opts.StallTimeout {
				continue
			}
			if f, ok := c.stepCancel.Load().(context.CancelCauseFunc); ok && f != nil {
				f(ErrStalled)
				c.progress.Store(now)
				a.log.Warn("watchdog cancelled a stalled step", "task", id, "stall_timeout", a.opts.StallTimeout)
			}
		}
		a.mu.Unlock()
	}
}

// Deps wires the agent's collaborators.
type Deps struct {
	Store      *memory.Store
	SessionDir string // where the continuous QUREO session state is kept
	Tools      *tools.Registry
	LLM        LLM
	Bus        *events.Bus
	Metrics    *metrics.Registry
	Log        *slog.Logger
	Sandbox    *execution.Sandbox
	Research   *research.Service
	Browser    *browser.Client
	Retriever  *semantic.Retriever
}

// BrowserActivity reports the interactions the browser actually performed, so a caller can show real clicks and real
// navigations instead of a simulation of them.
func (a *Agent) BrowserActivity(ctx context.Context) (map[string]any, error) {
	if a.browser == nil {
		return nil, fmt.Errorf("no browser service is configured")
	}
	return a.browser.Do(ctx, "/v1/activity", nil)
}

// BrowserNavigation returns the navigation engine's live state (page, container, scroll, strategy, recovery, transition).
func (a *Agent) BrowserNavigation(ctx context.Context) (map[string]any, error) {
	if a.browser == nil {
		return nil, fmt.Errorf("no browser service is configured")
	}
	return a.browser.Do(ctx, "/v1/nav", map[string]any{"op": "state"})
}

// New creates an agent and registers agent-level tools (llm.*, memory.lookup, research.gather, answer.compose, task.*).
func New(d Deps, opts Options) *Agent {
	if opts.Workers <= 0 {
		opts.Workers = 2
	}
	if opts.MaxRepairs <= 0 {
		opts.MaxRepairs = 2
	}
	if opts.MaxRetries <= 0 {
		opts.MaxRetries = 2
	}
	if opts.RetryBackoff <= 0 {
		opts.RetryBackoff = 500 * time.Millisecond
	}
	if opts.TaskDeadline <= 0 {
		opts.TaskDeadline = 30 * time.Minute
	}
	if opts.Heartbeat <= 0 {
		opts.Heartbeat = 10 * time.Second
	}
	if opts.StallTimeout <= 0 {
		opts.StallTimeout = 10 * time.Minute
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.Metrics == nil {
		d.Metrics = metrics.New()
	}
	if d.Bus == nil {
		d.Bus = events.New()
	}
	a := &Agent{store: d.Store, tools: d.Tools, llm: d.LLM, bus: d.Bus, metrics: d.Metrics, log: d.Log, sandbox: d.Sandbox,
		research: d.Research, browser: d.Browser, retr: d.Retriever, opts: opts, queue: make(chan string, 1024), running: map[string]*control{}, queued: map[string]bool{}}
	// Continuous QUREO mode keeps its session state beside the other agent state, so a restart resumes with the
	// same record of what was solved and what failed.
	if d.SessionDir != "" {
		a.qureoLoop = &QureoLoop{store: qureo.NewSessionStore(filepath.Join(d.SessionDir, "qureo-session.json"))}
	}
	if a.qureoLoop != nil {
		if sess, err := a.qureoLoop.store.Load(); err == nil && sess != nil {
			if sess.State == qureo.SessionRunning {
				// A session that was running when the process died did not complete: mark it stopped honestly.
				sess.Finish(qureo.SessionStopped, "the process restarted while the session was running")
				_ = a.qureoLoop.store.Save(sess)
			}
			a.qureoLoop.sess = sess
		}
	}
	a.registerAgentTools()
	return a
}

// Start launches workers and resumes interrupted tasks.
func (a *Agent) Start(ctx context.Context) error {
	a.baseCtx, a.cancel = context.WithCancel(ctx)
	for i := 0; i < a.opts.Workers; i++ {
		a.wg.Add(1)
		go a.worker()
	}
	a.wg.Add(1)
	go a.watchdog()
	return a.recover(a.baseCtx)
}

// Shutdown stops workers. Running tasks are checkpointed and marked for resumption on next start.
func (a *Agent) Shutdown(timeout time.Duration) {
	a.mu.Lock()
	for _, c := range a.running {
		c.reason.Store("service shutdown")
		c.pause.Store(true)
		c.cancel()
	}
	a.mu.Unlock()
	if a.cancel != nil {
		a.cancel()
	}
	done := make(chan struct{})
	go func() { a.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(timeout):
	}
}

func (a *Agent) worker() {
	defer a.wg.Done()
	for {
		select {
		case <-a.baseCtx.Done():
			return
		case id := <-a.queue:
			a.mu.Lock()
			delete(a.queued, id)
			a.mu.Unlock()
			if a.stopped.Load() || a.HoldReason() != "" {
				continue // left in queued/resuming state; re-enqueued when the stop/hold is released
			}
			a.runTask(id)
		}
	}
}

func (a *Agent) enqueue(id string) {
	a.mu.Lock()
	if a.queued[id] || a.running[id] != nil {
		a.mu.Unlock()
		return
	}
	a.queued[id] = true
	a.mu.Unlock()
	select {
	case a.queue <- id:
	default:
		a.log.Error("task queue full", "task", id)
	}
}

// recover resumes tasks interrupted by a crash or restart.
func (a *Agent) recover(ctx context.Context) error {
	tasks, err := a.store.ListTasks(ctx, strings.Join([]string{memory.StateQueued, memory.StateRunning, memory.StateResuming}, ","), 500)
	if err != nil {
		return err
	}
	for i := len(tasks) - 1; i >= 0; i-- { // oldest first
		t := tasks[i]
		if t.State == memory.StateRunning || t.State == memory.StateResuming {
			cp := loadCheckpoint(t.Checkpoint)
			cp.Recovered++
			if cp.Recovered > 3 {
				// The task was interrupted mid-run repeatedly: do not keep resurrecting a permanently stuck task.
				t.Checkpoint, _ = json.Marshal(cp)
				t.State, t.StateReason = memory.StateFailed, fmt.Sprintf("not resumed: interrupted while running %d times (possible permanent stall); checkpoint kept", cp.Recovered)
				_ = a.store.UpdateTask(ctx, t)
				a.store.RecordFailure(ctx, t.ID, "", "", FailStalled, t.StateReason, "fail instead of resuming again", false)
				continue
			}
			t.Checkpoint, _ = json.Marshal(cp)
			t.State, t.StateReason = memory.StateResuming, fmt.Sprintf("service restarted; resuming from checkpoint (recovery %d)", cp.Recovered)
			_ = a.store.UpdateTask(ctx, t)
			a.observe(ctx, t.ID, "", "observe", "recovery", "Service restarted while task was running; resuming from last checkpoint.", map[string]any{"cursor": cp.Cursor})
		}
		a.enqueue(t.ID)
	}
	return nil
}

// NewID returns a random task id.
func NewID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "t_" + hex.EncodeToString(b)
}

// ErrQueueFull is returned when the bounded task queue is full.
var ErrQueueFull = errors.New("task queue is full; try again later")

// HoldReason returns the active hold (global pause or resource protection), or "".
func (a *Agent) HoldReason() string {
	v, _ := a.hold.Load().(string)
	return v
}

// Hold stops new tasks from starting and pauses running tasks at their next safe step boundary.
// Tasks paused by a hold resume automatically when it is released.
func (a *Agent) Hold(reason string) {
	if reason == "" || a.HoldReason() == reason {
		return
	}
	a.hold.Store(reason)
	a.mu.Lock()
	for _, c := range a.running {
		c.reason.Store("hold: " + reason)
		c.pause.Store(true)
	}
	a.mu.Unlock()
	a.store.Audit("system", "hold", "", map[string]any{"reason": reason})
	a.publish("global.hold", "", map[string]any{"reason": reason})
}

// ReleaseHold lifts a hold (only if its reason starts with prefix, when prefix is non-empty) and resumes held tasks.
func (a *Agent) ReleaseHold(ctx context.Context, prefix string) bool {
	cur := a.HoldReason()
	if cur == "" || (prefix != "" && !strings.HasPrefix(cur, prefix)) {
		return false
	}
	a.hold.Store("")
	tasks, _ := a.store.ListTasks(ctx, memory.StatePaused, 500)
	for _, t := range tasks {
		if strings.HasPrefix(t.StateReason, "hold: ") {
			_, _ = a.Resume(ctx, t.ID)
		}
	}
	queued, _ := a.store.ListTasks(ctx, memory.StateQueued+","+memory.StateResuming, 500)
	for i := len(queued) - 1; i >= 0; i-- {
		a.enqueue(queued[i].ID)
	}
	a.store.Audit("system", "hold.release", "", map[string]any{"reason": cur})
	a.publish("global.release", "", map[string]any{"reason": cur})
	return true
}

// SetDeadlineForTest changes the deadline applied to newly submitted tasks.
func (a *Agent) SetDeadlineForTest(d time.Duration) { a.opts.TaskDeadline = d }

// QueueLen returns in-memory queue occupancy and capacity.
func (a *Agent) QueueLen() (int, int) { return len(a.queue), cap(a.queue) }

// Submit creates and enqueues a task.
func (a *Agent) Submit(ctx context.Context, goal, lang, source string) (*memory.Task, error) {
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return nil, errors.New("goal is empty")
	}
	if len(a.queue) >= cap(a.queue)-1 {
		return nil, ErrQueueFull
	}
	dl := time.Now().UTC().Add(a.opts.TaskDeadline).Format(time.RFC3339Nano)
	t := &memory.Task{ID: NewID(), Goal: goal, Lang: lang, Source: source, State: memory.StateQueued, DeadlineAt: &dl}
	if t.Lang == "" {
		t.Lang = "auto"
	}
	if err := a.store.CreateTask(ctx, t); err != nil {
		return nil, err
	}
	a.store.Audit("user", "task.create", t.ID, map[string]any{"source": source})
	a.publish("task.created", t.ID, map[string]any{"goal": goal})
	if !a.stopped.Load() && a.HoldReason() == "" {
		a.enqueue(t.ID)
	}
	return t, nil
}

// Wait blocks until the task reaches a terminal or paused state, or ctx ends.
func (a *Agent) Wait(ctx context.Context, id string) (*memory.Task, error) {
	sub, cancel := a.bus.Subscribe()
	defer cancel()
	for {
		t, err := a.store.GetTask(ctx, id)
		if err != nil {
			return nil, err
		}
		if memory.Terminal(t.State) || t.State == memory.StatePaused {
			return t, nil
		}
		select {
		case <-ctx.Done():
			return t, ctx.Err()
		case <-sub:
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// ErrInvalidTransition is returned for disallowed state changes.
var ErrInvalidTransition = errors.New("invalid task state transition")

// Pause requests a pause. A running task pauses at the next step boundary (in-flight actions finish safely).
func (a *Agent) Pause(ctx context.Context, id, reason string) (*memory.Task, error) {
	t, err := a.store.GetTask(ctx, id)
	if err != nil {
		return nil, err
	}
	if memory.Terminal(t.State) || t.State == memory.StatePaused {
		return t, ErrInvalidTransition
	}
	if reason == "" {
		reason = "paused by user"
	}
	a.mu.Lock()
	c := a.running[id]
	a.mu.Unlock()
	if c != nil {
		c.reason.Store(reason)
		c.pause.Store(true)
		a.store.Audit("user", "task.pause", id, map[string]any{"reason": reason})
		return t, nil
	}
	t.State, t.StateReason = memory.StatePaused, reason
	err = a.store.UpdateTask(ctx, t)
	a.store.Audit("user", "task.pause", id, map[string]any{"reason": reason})
	a.publish("task.state", id, map[string]any{"state": t.State})
	return t, err
}

// Resume re-queues a paused task.
func (a *Agent) Resume(ctx context.Context, id string) (*memory.Task, error) {
	t, err := a.store.GetTask(ctx, id)
	if err != nil {
		return nil, err
	}
	if t.State != memory.StatePaused {
		return t, ErrInvalidTransition
	}
	t.State, t.StateReason = memory.StateResuming, "resumed by user"
	if err := a.store.UpdateTask(ctx, t); err != nil {
		return nil, err
	}
	a.store.Audit("user", "task.resume", id, nil)
	a.publish("task.state", id, map[string]any{"state": t.State})
	if !a.stopped.Load() {
		a.enqueue(id)
	}
	return t, nil
}

// Cancel cancels a task (running tasks are interrupted).
func (a *Agent) Cancel(ctx context.Context, id string) (*memory.Task, error) {
	t, err := a.store.GetTask(ctx, id)
	if err != nil {
		return nil, err
	}
	if memory.Terminal(t.State) {
		return t, ErrInvalidTransition
	}
	a.mu.Lock()
	c := a.running[id]
	a.mu.Unlock()
	t.State, t.StateReason = memory.StateCancelled, "cancelled by user"
	if err := a.store.UpdateTask(ctx, t); err != nil {
		return nil, err
	}
	if c != nil {
		c.cancel()
	}
	a.store.Audit("user", "task.cancel", id, nil)
	a.publish("task.state", id, map[string]any{"state": t.State})
	return t, nil
}

// Approve approves or rejects the step awaiting approval, then resumes the task.
func (a *Agent) Approve(ctx context.Context, id string, approve bool) (*memory.Task, error) {
	t, err := a.store.GetTask(ctx, id)
	if err != nil {
		return nil, err
	}
	cp := loadCheckpoint(t.Checkpoint)
	if t.State != memory.StatePaused || cp.Cursor >= len(cp.States) || cp.States[cp.Cursor].Status != memory.StepAwaitingApproval {
		return t, fmt.Errorf("%w: no step is awaiting approval", ErrInvalidTransition)
	}
	st := &cp.States[cp.Cursor]
	if approve {
		st.Approved = true
		st.Status = memory.StepPending
	} else {
		st.Status = memory.StepSkipped
		st.Decision = "rejected by user"
		st.Error = "user rejected this action"
		cp.Failures = append(cp.Failures, fmt.Sprintf("step %d rejected by user", cp.Cursor+1))
		cp.Cursor++
	}
	t.Checkpoint, _ = json.Marshal(cp)
	t.State, t.StateReason = memory.StateResuming, map[bool]string{true: "approved by user", false: "action rejected by user"}[approve]
	if err := a.store.UpdateTask(ctx, t); err != nil {
		return nil, err
	}
	a.store.Audit("user", map[bool]string{true: "task.approve", false: "task.reject"}[approve], id, map[string]any{"step": cp.Cursor})
	a.publish("task.state", id, map[string]any{"state": t.State})
	if !a.stopped.Load() {
		a.enqueue(id)
	}
	return t, nil
}

// EmergencyStop halts all execution: running tasks are interrupted and paused, no new tasks start, browser actions stop.
func (a *Agent) EmergencyStop(ctx context.Context) map[string]any {
	a.stopped.Store(true)
	a.mu.Lock()
	n := 0
	for _, c := range a.running {
		c.reason.Store("emergency stop")
		c.pause.Store(true)
		c.cancel()
		n++
	}
	a.mu.Unlock()
	res := map[string]any{"stopped": true, "interrupted_tasks": n}
	if a.browser != nil {
		if _, err := a.browser.Control(ctx, "stop"); err != nil {
			res["browser"] = err.Error()
		} else {
			res["browser"] = "stopped"
		}
	}
	a.store.Audit("user", "global.stop", "", res)
	a.publish("global.stop", "", res)
	return res
}

// Release lifts an emergency stop and re-enqueues queued/resuming tasks.
func (a *Agent) Release(ctx context.Context) error {
	a.stopped.Store(false)
	if a.browser != nil {
		_, _ = a.browser.Control(ctx, "resume")
	}
	a.store.Audit("user", "global.start", "", nil)
	a.publish("global.start", "", nil)
	tasks, err := a.store.ListTasks(ctx, memory.StateQueued+","+memory.StateResuming, 500)
	if err != nil {
		return err
	}
	for i := len(tasks) - 1; i >= 0; i-- {
		a.enqueue(tasks[i].ID)
	}
	return nil
}

// Stopped reports whether the global stop is active.
func (a *Agent) Stopped() bool { return a.stopped.Load() }

// RunningTasks returns ids of currently executing tasks.
func (a *Agent) RunningTasks() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for id := range a.running {
		out = append(out, id)
	}
	return out
}

func (a *Agent) publish(typ, taskID string, data map[string]any) {
	if taskID != "" {
		a.mu.Lock()
		if c := a.running[taskID]; c != nil {
			c.progress.Store(time.Now().UnixNano())
		}
		a.mu.Unlock()
	}
	a.bus.Publish(events.Event{Type: typ, TaskID: taskID, Data: data})
}

func (a *Agent) observe(ctx context.Context, taskID, stepID, stage, kind, summary string, data any) {
	b, _ := json.Marshal(data)
	o := &memory.Observation{TaskID: taskID, StepID: stepID, Stage: stage, Kind: kind, Summary: summary, Data: b}
	if err := a.store.AddObservation(context.WithoutCancel(ctx), o); err != nil {
		a.log.Warn("store observation", "err", err)
	}
	a.publish("observation", taskID, map[string]any{"stage": stage, "kind": kind, "summary": summary, "step_id": stepID})
}
