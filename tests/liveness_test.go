package tests

import (
	"context"
	"encoding/json"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/apex-agent/apex/internal/agent"
	"github.com/apex-agent/apex/internal/memory"
	"github.com/apex-agent/apex/internal/providers"
	"github.com/apex-agent/apex/internal/tools"
)

func TestNeverReturningModelCallTerminatesWithoutLeaks(t *testing.T) {
	hang := coder(providers.MockStep{Text: "never", Delay: time.Hour}) // honours ctx cancellation only
	e := newEnv(t, envOpts{providers: []providers.Provider{hang},
		routerOpt: &providers.RouterOptions{MaxRetries: 0, CallTimeout: 250 * time.Millisecond, BaseBackoff: time.Millisecond},
		agentOpt:  &agent.Options{Workers: 2, MaxRetries: 1, RetryBackoff: 10 * time.Millisecond}})
	before := runtime.NumGoroutine()
	start := time.Now()
	stuck := e.submit("Write a Python function that checks if a number is prime")
	// Observe "waiting on provider" through the API while the call hangs.
	sawWaiting := false
	for i := 0; i < 40 && !sawWaiting; i++ {
		_, v := e.do("GET", "/api/v1/tasks/"+stuck.ID, nil, nil)
		if v["display_state"] == "waiting" || v["display_state"] == "retrying" {
			act, _ := v["activity"].(map[string]any)
			sawWaiting = act["provider"] == "mockllm"
		}
		time.Sleep(25 * time.Millisecond)
	}
	other := e.submit("run this:\n```python\nprint('independent')\n```")
	otherT := e.wait(other.ID, 20*time.Second)
	stuckT := e.wait(stuck.ID, 20*time.Second)
	if !sawWaiting {
		t.Error("API never reported the task as waiting on provider mockllm")
	}
	if otherT.State != memory.StateCompleted {
		t.Errorf("independent task affected: %s", otherT.State)
	}
	if stuckT.State != memory.StateFailed || !strings.Contains(stuckT.StateReason, "llm.code") {
		t.Fatalf("hung model call must fail the task: %s %s", stuckT.State, stuckT.StateReason)
	}
	if d := time.Since(start); d > 8*time.Second {
		t.Fatalf("task did not terminate within its bound: %s", d)
	}
	if hang.CallCount() > 3 {
		t.Fatalf("retries not bounded: %d calls", hang.CallCount())
	}
	deadline := time.Now().Add(3 * time.Second)
	for runtime.NumGoroutine() > before+5 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before+5 {
		t.Fatalf("goroutine leak: before=%d after=%d", before, n)
	}
	var fails int
	e.app.Store.DB().QueryRow(`SELECT COUNT(*) FROM failures WHERE task_id=? AND class=?`, stuck.ID, agent.FailProviderTO).Scan(&fails)
	if fails == 0 {
		t.Error("provider timeout not persisted as a failure record")
	}
}

func TestWatchdogCancelsStepWithoutProgress(t *testing.T) {
	e := newEnv(t, envOpts{providers: []providers.Provider{coder(providers.MockStep{Text: "x"})},
		agentOpt: &agent.Options{Workers: 1, MaxRetries: 1, RetryBackoff: 10 * time.Millisecond, StallTimeout: 300 * time.Millisecond}})
	// A tool that blocks without reporting progress (it does honour cancellation).
	orig, _ := e.app.Tools.Get("llm.code")
	blocking := *orig
	blocking.Handler = func(ctx context.Context, c *tools.Call) (map[string]any, error) { <-ctx.Done(); return nil, ctx.Err() }
	e.app.Tools.Register(&blocking)
	start := time.Now()
	task := e.wait(e.submit("Write a Python function that checks if a number is prime").ID, 20*time.Second)
	if task.State != memory.StateFailed || !strings.Contains(task.StateReason, "stalled") {
		t.Fatalf("expected stalled failure: %s %s", task.State, task.StateReason)
	}
	if time.Since(start) > 8*time.Second {
		t.Fatalf("watchdog too slow: %s", time.Since(start))
	}
}

func TestPermanentlyStuckTaskIsNotResurrectedOnRestart(t *testing.T) {
	db := filepath.Join(t.TempDir(), "apex.db")
	st, err := memory.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	cp, _ := json.Marshal(map[string]any{"version": 1, "recovered": 3, "outputs": map[string]any{}})
	st.CreateTask(context.Background(), &memory.Task{ID: "t_stuck", Goal: "hello", Lang: "en", State: memory.StateRunning, Checkpoint: cp})
	st.Close()
	e := newEnv(t, envOpts{dbPath: db})
	got := e.waitState("t_stuck", map[string]bool{memory.StateFailed: true, memory.StateCompleted: true}, 5*time.Second)
	if got.State != memory.StateFailed || !strings.Contains(got.StateReason, "not resumed") {
		t.Fatalf("stuck task must not be resumed a 4th time: %s %s", got.State, got.StateReason)
	}
}
