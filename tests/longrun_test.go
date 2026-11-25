package tests

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apex-agent/apex/internal/agent"
	"github.com/apex-agent/apex/internal/memory"
	"github.com/apex-agent/apex/internal/providers"
)

// Long-running chaos run: sequential tasks in one service lifetime with injected failures of every class.
// Each task must end correctly (or fail honestly), completed work must be preserved, and failures must be recorded.
func TestLongRunningChaos(t *testing.T) {
	db := filepath.Join(t.TempDir(), "apex.db")
	outage := &providers.Error{Class: providers.ClassServer, Status: 503, Msg: "injected outage"}
	llm := coder(
		providers.MockStep{Err: outage}, providers.MockStep{Err: outage}, // provider outage: 2 failed calls (router retries once)
		providers.MockStep{Text: codeReply("python", fixed)},
	)
	llm.SetFallback(func(req providers.Request) (string, error) { return codeReply("python", fixed), nil })
	e := newEnv(t, envOpts{providers: []providers.Provider{llm}, dbPath: db})
	type result struct {
		name, state, note string
		dur               time.Duration
	}
	var results []result
	run := func(name, goal string, setup func(), check func(*memory.Task) string) {
		if setup != nil {
			setup()
		}
		start := time.Now()
		task := e.wait(e.submit(goal).ID, 60*time.Second)
		note := ""
		if check != nil {
			note = check(task)
		}
		results = append(results, result{name, task.State, note, time.Since(start)})
		if strings.HasPrefix(note, "FAIL") {
			t.Errorf("%s: %s (state=%s reason=%s)", name, note, task.State, task.StateReason)
		}
	}
	completed := func(tk *memory.Task) string {
		if tk.State != memory.StateCompleted {
			return "FAIL: not completed"
		}
		return "completed"
	}

	run("1 provider outage → bounded retry", "Write a Python function that checks if a number is prime", nil, completed)
	run("2 browser crash (503) → retry", `open https://example.com and click "More information"`, func() { e.browser.failNext["/v1/act"] = 1 }, completed)
	run("3 network failure (dropped connection) → retry", `open https://example.com/x and click "More information"`, func() { e.browser.dropNext["/v1/navigate"] = 1 }, completed)
	run("4 SQLite write failures → write retries", "run this:\n```python\nprint(42)\n```", func() { e.app.Store.InjectWriteFailures(3) }, completed)

	// 5 low disk: hold engages, new work waits, resumes automatically when space recovers.
	e.app.SetMinFreeDiskMB(1 << 40)
	e.app.CheckResources(e.ctx)
	held := e.submit("run this:\n```python\nprint('held')\n```")
	time.Sleep(300 * time.Millisecond)
	if got, _ := e.app.Store.GetTask(e.ctx, held.ID); got.State != memory.StateQueued {
		t.Errorf("task started during a low-disk hold: %s", got.State)
	}
	e.app.SetMinFreeDiskMB(1)
	e.app.CheckResources(e.ctx)
	heldDone := e.wait(held.ID, 30*time.Second)
	results = append(results, result{"5 disk exhaustion → hold, auto-resume", heldDone.State, map[bool]string{true: "held, then completed", false: "FAIL"}[heldDone.State == memory.StateCompleted], 0})

	// 6 deadline exceeded on one task while an independent task completes.
	e.app.Agent.SetDeadlineForTest(200 * time.Millisecond)
	slow := coder(providers.MockStep{Text: codeReply("python", fixed), Delay: 2 * time.Second})
	_ = slow
	llm.Fallback = func(req providers.Request) (string, error) {
		time.Sleep(1500 * time.Millisecond)
		return codeReply("python", fixed), nil
	}
	late := e.submit("Write a Python function that checks if a number is prime (slow)")
	e.app.Agent.SetDeadlineForTest(30 * time.Minute)
	other := e.submit("run this:\n```python\nprint('independent')\n```")
	lateT := e.wait(late.ID, 30*time.Second)
	otherT := e.wait(other.ID, 30*time.Second)
	note := "deadline enforced; independent task completed"
	if lateT.State != memory.StateFailed || !strings.Contains(lateT.StateReason, "deadline") || otherT.State != memory.StateCompleted {
		note = fmt.Sprintf("FAIL: late=%s(%s) other=%s", lateT.State, lateT.StateReason, otherT.State)
		t.Error(note)
	}
	results = append(results, result{"6 deadline + task independence", lateT.State + "/" + otherT.State, note, 0})
	llm.SetFallback(func(req providers.Request) (string, error) { return codeReply("python", fixed), nil })

	// 7 service restart mid-task: resumes from checkpoint.
	llm.Fallback = func(req providers.Request) (string, error) {
		time.Sleep(800 * time.Millisecond)
		return codeReply("python", fixed), nil
	}
	mid := e.submit("Write a Python function that checks if a number is prime (restart)")
	e.waitState(mid.ID, map[string]bool{memory.StateRunning: true}, 5*time.Second)
	time.Sleep(150 * time.Millisecond)
	e.close()
	fast := coder(providers.MockStep{Text: codeReply("python", fixed)})
	e = newEnv(t, envOpts{providers: []providers.Provider{fast}, dbPath: db})
	midT := e.wait(mid.ID, 60*time.Second)
	results = append(results, result{"7 service restart → resume", midT.State, completed(midT), 0})
	if midT.State != memory.StateCompleted {
		t.Errorf("restart recovery failed: %s %s", midT.State, midT.StateReason)
	}

	// 8 a final normal task after all the chaos.
	run("8 normal task after chaos", "hello", nil, completed)

	// Integrity: failure records exist for the injected classes and no task is left running.
	ins := e.app.Store.Insights(context.Background())
	classes := fmt.Sprint(ins["failure_classes"])
	for _, want := range []string{agent.FailBrowserCrash, agent.FailOutage} {
		if !strings.Contains(classes, want) {
			t.Errorf("failure class %s not recorded: %s", want, classes)
		}
	}
	running, _ := e.app.Store.ListTasks(e.ctx, memory.StateRunning+","+memory.StateResuming+","+memory.StateQueued, 100)
	if len(running) != 0 {
		t.Errorf("%d tasks left unfinished", len(running))
	}
	t.Log("\n| Scenario | Final state | Outcome |\n|---|---|---|")
	for _, r := range results {
		t.Logf("| %s | %s | %s |", r.name, r.state, r.note)
	}
	t.Logf("failure classes recorded: %s", classes)
	logFailures(t, e)
}

func logFailures(t *testing.T, e *env) {
	rows, _ := e.app.Store.DB().Query(`SELECT class, tool, substr(message,1,140), recovery FROM failures ORDER BY id`)
	defer rows.Close()
	for rows.Next() {
		var c, tool, m, r string
		rows.Scan(&c, &tool, &m, &r)
		t.Logf("failure %-20s %-16s %s → %s", c, tool, m, r[:min(len(r), 40)])
	}
}
