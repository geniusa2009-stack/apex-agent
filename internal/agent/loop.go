package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"regexp"

	"github.com/apex-agent/apex/internal/browser"
	"github.com/apex-agent/apex/internal/memory"
	"github.com/apex-agent/apex/internal/planner"
	"github.com/apex-agent/apex/internal/providers"
	"github.com/apex-agent/apex/internal/tools"
)

// save persists the checkpoint with bounded retries (transient SQLite errors such as a momentarily full disk).
// If it still fails, the task stays at its last durable checkpoint and is resumed from there on restart.
func (a *Agent) save(ctx context.Context, t *memory.Task, cp *Checkpoint) {
	t.Checkpoint, _ = json.Marshal(cp)
	var err error
	for attempt := 0; attempt < 6; attempt++ {
		if err = a.store.UpdateTask(context.WithoutCancel(ctx), t); err == nil {
			return
		}
		a.metrics.Observe("db.write_retry", 0, false, nil)
		time.Sleep(time.Duration(100*(1<<attempt)) * time.Millisecond)
	}
	a.store.SetLastError(err)
	a.log.Error("checkpoint save failed after retries; task will resume from its last durable checkpoint", "task", t.ID, "err", err)
}

func (a *Agent) saveStep(ctx context.Context, t *memory.Task, cp *Checkpoint, i int) {
	if i >= len(cp.States) || cp.Plan == nil || i >= len(cp.Plan.Steps) {
		return
	}
	st, ps := cp.States[i], cp.Plan.Steps[i]
	args, _ := json.Marshal(ps.Args)
	out, _ := json.Marshal(st.Output)
	if len(out) > 200_000 {
		out, _ = json.Marshal(map[string]any{"truncated": true})
	}
	ver, _ := json.Marshal(st.Verification)
	if string(ver) == "null" {
		ver = []byte("{}")
	}
	ts := time.Now().UTC().Format(time.RFC3339Nano)
	row := &memory.Step{ID: st.StepID, TaskID: t.ID, Seq: i, Tool: ps.Tool, Args: args, Purpose: ps.Purpose, Status: st.Status,
		Attempts: st.Attempts, IdempotencyKey: st.Key, Output: out, Verification: ver, Error: st.Error}
	if st.Status == memory.StepInProgress {
		row.StartedAt = &ts
	} else if st.Status != memory.StepPending {
		row.FinishedAt = &ts
	}
	if err := a.store.UpsertStep(context.WithoutCancel(ctx), row); err != nil {
		a.log.Warn("save step", "err", err)
	}
	a.publish("step.updated", t.ID, map[string]any{"seq": i, "tool": ps.Tool, "status": st.Status, "purpose": ps.Purpose, "attempts": st.Attempts})
}

func stepKey(taskID string, seq int, tool string) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%s", taskID, seq, tool)))
	return hex.EncodeToString(h[:12])
}

func (a *Agent) initStates(t *memory.Task, cp *Checkpoint, from int) {
	for i := from; i < len(cp.Plan.Steps); i++ {
		if i < len(cp.States) {
			continue
		}
		cp.States = append(cp.States, StepState{StepID: fmt.Sprintf("%s-%03d", t.ID, i), Key: stepKey(t.ID, i, cp.Plan.Steps[i].Tool), Status: memory.StepPending})
	}
}

// runTask executes one task until it completes, fails, pauses or is cancelled.
func (a *Agent) runTask(id string) {
	ctx, cancel := context.WithCancel(a.baseCtx)
	defer cancel()
	c := &control{cancel: cancel}
	a.mu.Lock()
	if a.running[id] != nil {
		a.mu.Unlock()
		return
	}
	a.running[id] = c
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.running, id)
		a.mu.Unlock()
	}()
	// A single failing task must never crash the service.
	defer func() {
		if r := recover(); r != nil {
			a.log.Error("task panicked", "task", id, "panic", fmt.Sprint(r))
			if t, err := a.store.GetTask(context.Background(), id); err == nil && !memory.Terminal(t.State) {
				t.State, t.StateReason = memory.StateFailed, fmt.Sprintf("internal error: %v", r)
				_ = a.store.UpdateTask(context.Background(), t)
				a.publish("task.state", id, map[string]any{"state": t.State})
			}
		}
	}()

	t, err := a.store.GetTask(ctx, id)
	if err != nil || memory.Terminal(t.State) || t.State == memory.StatePaused {
		return
	}
	start := time.Now()
	// Execution deadline (persisted, so it survives restarts).
	if t.DeadlineAt != nil {
		if dl, err := time.Parse(time.RFC3339Nano, *t.DeadlineAt); err == nil {
			var dcancel context.CancelFunc
			ctx, dcancel = context.WithDeadline(ctx, dl)
			defer dcancel()
			c.cancel = func() { dcancel(); cancel() }
		}
	}
	// Heartbeat: proves the task is alive and reports progress for long-running work.
	hbDone := make(chan struct{})
	defer close(hbDone)
	go func() {
		tk := time.NewTicker(a.opts.Heartbeat)
		defer tk.Stop()
		for {
			select {
			case <-hbDone:
				return
			case <-tk.C:
				_ = a.store.Heartbeat(context.Background(), id)
				a.publish("task.heartbeat", id, map[string]any{"elapsed_s": int(time.Since(start).Seconds())})
			}
		}
	}()
	cp := loadCheckpoint(t.Checkpoint)
	t.State, t.StateReason = memory.StateRunning, ""
	a.save(ctx, t, cp)
	a.publish("task.state", id, map[string]any{"state": t.State})

	if cp.Plan == nil {
		u := a.stageUnderstand(ctx, t)
		cp.Understanding = u
		t.Intent = u.Intent
		if t.Lang == "auto" || t.Lang == "" {
			t.Lang = u.Lang
		}
		cp.Plan = a.stagePlan(ctx, t, u)
		a.initStates(t, cp, 0)
		a.save(ctx, t, cp)
		for i := range cp.States {
			a.saveStep(ctx, t, cp, i)
		}
	}
	if cp.Cursor < len(cp.States) {
		if s := cp.States[cp.Cursor].Status; s == memory.StepInProgress || s == memory.StepUnknownOutcome {
			if paused := a.recoverStep(ctx, t, cp); paused {
				return
			}
		}
	}

	for cp.Cursor < len(cp.Plan.Steps) {
		if c.pause.Load() || ctx.Err() != nil {
			a.interrupt(t, cp, c)
			return
		}
		i := cp.Cursor
		step := cp.Plan.Steps[i]
		st := &cp.States[i]

		a.stageObserve(ctx, t, cp)
		sel := a.stageSelect(ctx, t, cp, step)

		var act ActOutput
		if sel.Blocked != "" {
			err := sel.BlockErr
			if err == nil {
				err = errors.New(sel.Blocked)
			}
			act = ActOutput{Err: err, Error: sel.Blocked}
		} else {
			st.Status = memory.StepInProgress
			st.Attempts++
			st.Decision = ""
			a.save(ctx, t, cp) // checkpoint BEFORE acting so a crash leaves a recoverable record
			a.saveStep(ctx, t, cp, i)
			act = a.stageAct(ctx, t, cp, step, sel)
			if ctx.Err() != nil && act.Err != nil {
				tool, _ := a.tools.Get(sel.Tool)
				if tool != nil && tool.Idempotent {
					st.Status = memory.StepPending
				} else {
					st.Status = memory.StepUnknownOutcome
				}
				st.Attempts--
				a.interrupt(t, cp, c)
				return
			}
		}

		ver := a.stageVerify(step, act)
		st.Verification, st.Output, st.Error = &ver, act.Output, act.Error
		if act.Err == nil {
			cp.Outputs[step.Ref] = act.Output
		}
		ref := a.stageReflect(ctx, t, cp, step, sel, act, ver)
		st.Decision = ref.Decision

		switch ref.Decision {
		case DecideContinue:
			st.Status = memory.StepSucceeded
			cp.Cursor++
		case DecideSkip:
			st.Status = memory.StepSkipped
			cp.Cursor++
		case DecideRetry:
			a.setActivity(t.ID, Activity{Phase: "retrying", Stage: "reflect", Tool: step.Tool, Attempt: st.Attempts, Detail: ref.Summary})
			st.Status = memory.StepPending
			a.saveStep(ctx, t, cp, i)
			a.save(ctx, t, cp)
			select {
			case <-ctx.Done():
			case <-time.After(a.opts.RetryBackoff * time.Duration(st.Attempts)):
			}
			continue
		case DecideRepair, DecideExtend:
			if ref.Decision == DecideRepair {
				st.Status = memory.StepFailed
				cp.Repairs++
			} else {
				st.Status = memory.StepSucceeded
				cp.Outputs[step.Ref] = act.Output
			}
			rest := append([]planner.PlanStep{}, cp.Plan.Steps[i+1:]...)
			restStates := append([]StepState{}, cp.States[i+1:]...)
			if ref.Decision == DecideRepair {
				// A repair that replays the attempt supersedes the failed attempt's own pending steps: running them
				// afterwards would act a second time (pressing Run again on an exercise the repair already solved).
				drop := supersededPending(ref.NewSteps, rest, restStates)
				rest, restStates = rest[drop:], restStates[drop:]
			}
			cp.Plan.Steps = append(append(cp.Plan.Steps[:i+1], ref.NewSteps...), rest...)
			// States for inserted steps are appended at the right indexes.
			newStates := make([]StepState, 0, len(cp.Plan.Steps))
			newStates = append(newStates, cp.States[:i+1]...)
			for j := range ref.NewSteps {
				seq := len(cp.States) + j // unique sequence numbers for new rows
				newStates = append(newStates, StepState{StepID: fmt.Sprintf("%s-%03d", t.ID, seq), Key: stepKey(t.ID, seq, ref.NewSteps[j].Tool), Status: memory.StepPending})
			}
			newStates = append(newStates, restStates...)
			cp.States = newStates
			cp.Cursor++
			// Persist reordered rows (seq = plan index).
			a.save(ctx, t, cp)
			for j := i; j < len(cp.States); j++ {
				a.saveStep(ctx, t, cp, j)
			}
			continue
		case DecideFail:
			st.Status = memory.StepFailed
			cp.Failures = append(cp.Failures, fmt.Sprintf("%s: %s", step.Tool, firstNonEmpty(act.Error, ver.Reason)))
			// Skip dependent steps but still compose an honest answer.
			next := len(cp.Plan.Steps)
			for j := len(cp.Plan.Steps) - 1; j > i; j-- {
				if cp.Plan.Steps[j].Tool == "answer.compose" {
					next = j
					break
				}
			}
			for j := i + 1; j < next; j++ {
				cp.States[j].Status = memory.StepSkipped
				cp.States[j].Decision = "skipped after failure of step " + fmt.Sprint(i+1)
				a.saveStep(ctx, t, cp, j)
			}
			cp.Cursor = next
		case DecideApproval:
			st.Status = memory.StepAwaitingApproval
			st.Attempts--
			t.State, t.StateReason = memory.StatePaused, "awaiting approval: "+act.Approval
			a.saveStep(ctx, t, cp, i)
			a.save(ctx, t, cp)
			a.publish("task.approval_required", t.ID, map[string]any{"step": i, "tool": step.Tool, "reason": act.Approval, "args": sel.Args})
			a.publish("task.state", t.ID, map[string]any{"state": t.State, "reason": t.StateReason})
			return
		}
		a.saveStep(ctx, t, cp, i)
		a.save(ctx, t, cp)
	}
	a.finish(ctx, t, cp, start)
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// interrupt persists state after a pause/cancel/shutdown request.
func (a *Agent) interrupt(t *memory.Task, cp *Checkpoint, c *control) {
	ctx := context.Background()
	if t.DeadlineAt != nil {
		if dl, err := time.Parse(time.RFC3339Nano, *t.DeadlineAt); err == nil && time.Now().After(dl) {
			t.State, t.StateReason = memory.StateFailed, "deadline exceeded ("+*t.DeadlineAt+"); checkpoint kept"
			a.store.RecordFailure(ctx, t.ID, "", "", FailDeadline, t.StateReason, RecoveryPolicy[FailDeadline], false)
			a.save(ctx, t, cp)
			a.observe(ctx, t.ID, "", "reflect", "error", t.StateReason, nil)
			a.publish("task.state", t.ID, map[string]any{"state": t.State, "reason": t.StateReason})
			return
		}
	}
	cur, err := a.store.GetTask(ctx, t.ID)
	if err == nil && cur.State == memory.StateCancelled {
		cur.Checkpoint, _ = json.Marshal(cp)
		_ = a.store.UpdateTask(ctx, cur)
		a.observe(ctx, t.ID, "", "reflect", "info", "Task cancelled; execution stopped.", nil)
		return
	}
	reason, _ := c.reason.Load().(string)
	if reason == "" {
		reason = "paused"
	}
	t.State, t.StateReason = memory.StatePaused, reason
	if reason == "service shutdown" {
		t.State = memory.StateResuming // resumes automatically on next start
	}
	a.save(ctx, t, cp)
	if cp.Cursor < len(cp.States) {
		a.saveStep(ctx, t, cp, cp.Cursor)
	}
	a.observe(ctx, t.ID, "", "reflect", "info", "Execution interrupted: "+reason, map[string]any{"cursor": cp.Cursor})
	a.publish("task.state", t.ID, map[string]any{"state": t.State, "reason": reason})
}

// recoverStep handles a step that was in flight when the service stopped. Returns true if the task paused.
func (a *Agent) recoverStep(ctx context.Context, t *memory.Task, cp *Checkpoint) bool {
	i := cp.Cursor
	st := &cp.States[i]
	step := cp.Plan.Steps[i]
	tool, _ := a.tools.Get(step.Tool)
	if tool != nil && tool.Idempotent {
		st.Status = memory.StepPending
		a.observe(ctx, t.ID, st.StepID, "reflect", "recovery", fmt.Sprintf("Step %d (%s) was interrupted; it is idempotent, re-running it.", i+1, step.Tool), nil)
		return false
	}
	if prev, err := a.store.SuccessfulExecution(ctx, st.Key); err == nil {
		var out map[string]any
		_ = json.Unmarshal(prev.Output, &out)
		st.Status, st.Output = memory.StepSucceeded, out
		cp.Outputs[step.Ref] = out
		cp.Cursor++
		a.observe(ctx, t.ID, st.StepID, "verify", "recovery", fmt.Sprintf("Step %d (%s) had completed before the interruption (audit log); not repeating it.", i+1, step.Tool), nil)
		a.saveStep(ctx, t, cp, i)
		a.save(ctx, t, cp)
		return false
	}
	// Outcome unknown for a state-changing action: never repeat silently.
	st.Status = memory.StepAwaitingApproval
	reason := fmt.Sprintf("step %d (%s) was interrupted and its outcome is unknown; approve to re-run it (it may repeat the action) or reject to skip", i+1, step.Tool)
	t.State, t.StateReason = memory.StatePaused, "awaiting approval: "+reason
	a.observe(ctx, t.ID, st.StepID, "reflect", "recovery", reason, nil)
	a.saveStep(ctx, t, cp, i)
	a.save(ctx, t, cp)
	a.publish("task.approval_required", t.ID, map[string]any{"step": i, "tool": step.Tool, "reason": reason})
	return true
}

// ---------------- Stages ----------------

// stageUnderstand: classify the request (deterministic first; LLM only when ambiguous).
func (a *Agent) stageUnderstand(ctx context.Context, t *memory.Task) *planner.Understanding {
	done := a.metrics.Time("stage.understand")
	u := planner.Understand(t.Goal)
	if u.Confidence < 0.6 && a.llm != nil {
		u = planner.Refine(ctx, a.llm, u)
	}
	done(true)
	a.observe(ctx, t.ID, "", "understand", "decision", fmt.Sprintf("Intent=%s (%s, confidence %.2f), lang=%s, code language=%s",
		u.Intent, u.Method, u.Confidence, u.Lang, nzs(u.Language, "-")), u)
	return u
}

// stagePlan: build the typed plan.
func (a *Agent) stagePlan(ctx context.Context, t *memory.Task, u *planner.Understanding) *planner.Plan {
	p := planner.Build(u)
	var names []string
	for _, s := range p.Steps {
		names = append(names, s.Tool)
	}
	a.observe(ctx, t.ID, "", "plan", "decision", p.Summary+" Steps: "+strings.Join(names, " → "), p)
	return p
}

// stageObserve: summarise progress and (for browser tasks) current browser state.
func (a *Agent) stageObserve(ctx context.Context, t *memory.Task, cp *Checkpoint) ObserveOutput {
	o := ObserveOutput{Completed: cp.Cursor, Remaining: len(cp.Plan.Steps) - cp.Cursor}
	if strings.HasPrefix(cp.Plan.Steps[cp.Cursor].Tool, "browser.") && a.browser != nil {
		if h, err := a.browser.Health(ctx); err == nil {
			o.Browser = map[string]any{"connected": h["connected"], "url": h["current_url"], "title": h["title"]}
		}
	}
	o.Summary = fmt.Sprintf("step %d/%d: %s", cp.Cursor+1, len(cp.Plan.Steps), cp.Plan.Steps[cp.Cursor].Purpose)
	a.publish("task.progress", t.ID, map[string]any{"cursor": cp.Cursor, "total": len(cp.Plan.Steps), "summary": o.Summary, "browser": o.Browser})
	return o
}

// lookupPath resolves "ref.key.sub" against step outputs.
func lookupPath(outputs map[string]map[string]any, path string) (any, bool) {
	parts := strings.Split(path, ".")
	out, ok := outputs[parts[0]]
	if !ok {
		return nil, false
	}
	var cur any = out
	for _, p := range parts[1:] {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = m[p]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

// stageSelect: resolve arguments from earlier outputs, validate them, and refuse repeats of failed actions.
func (a *Agent) stageSelect(ctx context.Context, t *memory.Task, cp *Checkpoint, step planner.PlanStep) SelectOutput {
	args := map[string]any{}
	for k, v := range step.Args {
		args[k] = v
	}
	for arg, path := range step.From {
		if v, ok := lookupPath(cp.Outputs, path); ok && v != nil {
			args[arg] = v
		}
	}
	sel := SelectOutput{Tool: step.Tool, Args: args, Fingerprint: planner.ActionFingerprint(step.Tool, args)}
	if err := a.tools.CheckArgs(step.Tool, args); err != nil {
		sel.Blocked, sel.BlockErr = err.Error(), err
		return sel
	}
	st := cp.States[cp.Cursor]
	retrying := st.Attempts > 0 && st.Decision == DecideRetry
	if cp.Failed[sel.Fingerprint] > 0 && !retrying && !st.Approved {
		sel.Blocked = "identical action already failed; refusing to repeat it without a changed plan"
	}
	if cp.Failed[sel.Fingerprint] > a.opts.MaxRetries {
		sel.Blocked = "identical action failed repeatedly; refusing to repeat it"
	}
	return sel
}

// stageAct: execute the selected tool through the validated registry.
func (a *Agent) stageAct(ctx context.Context, t *memory.Task, cp *Checkpoint, step planner.PlanStep, sel SelectOutput) ActOutput {
	st := cp.States[cp.Cursor]
	start := time.Now()
	// Per-step context: the watchdog can cancel just this step (cause ErrStalled) without killing the task.
	stepCtx, stepCancel := context.WithCancelCause(ctx)
	defer stepCancel(nil)
	a.mu.Lock()
	if c := a.running[t.ID]; c != nil {
		c.stepCancel.Store(stepCancel)
	}
	a.mu.Unlock()
	a.setActivity(t.ID, Activity{Phase: "running", Stage: "act", Tool: sel.Tool})
	stepCtx = context.WithValue(stepCtx, observerKey{}, func(provider, model, phase string, attempt int) {
		switch phase {
		case "retry_wait":
			a.setActivity(t.ID, Activity{Phase: "retrying", Stage: "act", Tool: sel.Tool, Provider: provider, Model: model, Attempt: attempt, Detail: "backing off before retrying the model call"})
		case "streaming":
			a.setActivity(t.ID, Activity{Phase: "waiting", Stage: "act", Tool: sel.Tool, Provider: provider, Model: model, Detail: "receiving model output"})
		default:
			a.setActivity(t.ID, Activity{Phase: "waiting", Stage: "act", Tool: sel.Tool, Provider: provider, Model: model, Attempt: attempt, Detail: "waiting for model response"})
		}
	})
	out, err := a.tools.Execute(stepCtx, sel.Tool, &tools.Call{TaskID: t.ID, StepID: st.StepID, IdempotencyKey: st.Key, Approved: st.Approved, Args: sel.Args})
	if err != nil && errors.Is(context.Cause(stepCtx), ErrStalled) && ctx.Err() == nil {
		err = fmt.Errorf("%w (%s)", ErrStalled, sel.Tool)
	}
	act := ActOutput{Output: normalize(out), Err: err, DurationMS: float64(time.Since(start).Microseconds()) / 1000}
	if err != nil {
		act.Error = err.Error()
		var ar *tools.ErrApprovalRequired
		if errors.As(err, &ar) {
			act.Approval = ar.Reason
		}
	}
	if p, ok := act.Output["_provider"].(map[string]any); ok {
		cp.LLM = append(cp.LLM, LLMUse{Step: step.Ref, Provider: fmt.Sprint(p["provider"]), Model: fmt.Sprint(p["model"]), LatencyMS: toF(p["latency_ms"]),
			InputTokens: int(toF(p["input_tokens"])), OutputTokens: int(toF(p["output_tokens"]))})
	}
	sum := fmt.Sprintf("%s → ok in %.0fms", sel.Tool, act.DurationMS)
	kind := "evidence"
	if err != nil {
		sum, kind = fmt.Sprintf("%s → error: %s", sel.Tool, truncate(act.Error, 300)), "error"
	}
	a.observe(ctx, t.ID, st.StepID, "act", kind, sum, map[string]any{"args": summarizeArgs(sel.Args), "duration_ms": act.DurationMS})
	return act
}

func toF(v any) float64 {
	f, _ := v.(float64)
	return f
}

func summarizeArgs(args map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range args {
		if s, ok := v.(string); ok && len(s) > 200 {
			v = s[:200] + "…"
		}
		if _, ok := v.(map[string]any); ok && k != "target" && k != "expect" {
			v = "{…}"
		}
		out[k] = v
	}
	return out
}

func normalize(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return m
	}
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

// stageVerify: check the step's postcondition against real evidence.
func (a *Agent) stageVerify(step planner.PlanStep, act ActOutput) VerifyOutput {
	v := VerifyOutput{Kind: step.Verify.Kind}
	if act.Err != nil {
		v.Reason = "tool error: " + truncate(act.Error, 300)
		return v
	}
	out := act.Output
	switch step.Verify.Kind {
	case "", "none", "answer":
		v.Passed = true
		v.Reason = "tool completed"
		if step.Verify.Kind == "answer" {
			txt, _ := out["text"].(string)
			v.Passed = strings.TrimSpace(txt) != ""
		}
	case "exit_zero":
		run, _ := out["run"].(map[string]any)
		ok, _ := run["ok"].(bool)
		v.Passed = ok
		v.Evidence = map[string]any{"exit_code": run["exit_code"], "timed_out": run["timed_out"], "stage": run["stage"], "sandbox": run["sandbox"],
			"stdout": truncate(fmt.Sprint(run["stdout"]), 1500), "stderr": truncate(fmt.Sprint(run["stderr"]), 1500)}
		if ok {
			v.Reason = "program exited with code 0 in the sandbox"
		} else {
			v.Reason = fmt.Sprintf("program failed (stage=%v exit=%v timed_out=%v)", run["stage"], run["exit_code"], run["timed_out"])
		}
	case "valid":
		val, _ := out["validation"].(map[string]any)
		ok, isBool := val["ok"].(bool)
		v.Passed = !isBool || ok
		v.Evidence = map[string]any{"validation": val}
		v.Reason = map[bool]string{true: "syntax valid (or no validator)", false: "syntax errors found"}[v.Passed]
	case "non_empty":
		key, _ := step.Verify.Params["key"].(string)
		s, _ := out[key].(string)
		v.Passed = strings.TrimSpace(s) != ""
		v.Reason = map[bool]string{true: key + " present", false: "model output did not contain " + key}[v.Passed]
	case "has_results":
		g, _ := out["gathered"].(map[string]any)
		pages, _ := g["pages"].([]any)
		results, _ := g["results"].([]any)
		v.Passed = len(pages) > 0 || len(results) > 0
		v.Evidence = map[string]any{"pages": len(pages), "results": len(results)}
		v.Reason = fmt.Sprintf("%d results, %d pages read", len(results), len(pages))
	case "observed":
		page, _ := out["page"].(map[string]any)
		url := ""
		if page != nil {
			url = strings.TrimSpace(fmt.Sprint(page["url"]))
		}
		v.Passed = page != nil && url != "" && url != "<nil>"
		v.Evidence = map[string]any{"url": url, "title": page["title"], "state": page["state"], "editors": lenOf(page["editors"]),
			"controls": lenOf(page["controls"]), "text_chars": len(fmt.Sprint(page["text"]))}
		v.Reason = fmt.Sprintf("observed %s (%v)", url, page["state"])
		if !v.Passed {
			v.Reason = "the browser observation returned no visible page"
		}
	case "page_loaded":
		status := toF(out["status"])
		url, _ := out["url"].(string)
		v.Passed = url != "" && (status == 0 || status < 400)
		v.Evidence = map[string]any{"url": url, "status": status, "title": out["title"]}
		v.Reason = fmt.Sprintf("loaded %s (HTTP %v)", url, status)
	case "autopilot":
		ok, _ := out["verified"].(bool)
		v.Passed = ok
		v.Evidence = map[string]any{"status": out["status"], "steps": lenOf(out["steps"]), "evidence": lenOf(out["evidence"]), "llm_calls": out["llm_calls"]}
		v.Reason = fmt.Sprintf("autopilot %v: %v", out["status"], out["reason"])
	case "expect":
		ver, has := out["verified"].(bool)
		v.Passed = !has || ver
		v.Evidence = map[string]any{"verification": out["verification"], "locator": out["locator"]}
		v.Reason = fmt.Sprint(out["verification_detail"])
		if v.Reason == "<nil>" {
			v.Reason = "action completed"
		}
	default:
		if qv, ok := verifyQureo(step.Verify.Kind, out); ok {
			return qv
		}
		v.Passed = true
	}
	return v
}

func lenOf(v any) int {
	a, _ := v.([]any)
	return len(a)
}

func isTransient(err error) bool {
	if err == nil {
		return false
	}
	var be *browser.Error
	if errors.As(err, &be) {
		switch be.Code {
		case "service_unreachable", "browser_disconnected", "timeout", "stale_element", "navigation_interrupted", "page_crashed":
			return true
		}
		return false
	}
	if errors.Is(err, ErrStalled) {
		return true
	}
	if errors.Is(err, providers.ErrAllUnavailable) {
		// A temporary outage (providers were tried and failed) gets a bounded retry; "nothing configured" does not.
		return strings.Contains(err.Error(), "tried")
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "timed out") || strings.Contains(s, "timeout") || strings.Contains(s, "connection refused") || strings.Contains(s, "temporarily")
}

// stageReflect: decide whether to continue, retry, repair (changed strategy), skip, fail or ask for approval.
func (a *Agent) stageReflect(ctx context.Context, t *memory.Task, cp *Checkpoint, step planner.PlanStep, sel SelectOutput, act ActOutput, ver VerifyOutput) ReflectOutput {
	st := cp.States[cp.Cursor]
	r := ReflectOutput{Decision: DecideContinue, Summary: "verified: " + ver.Reason}
	switch {
	case act.Approval != "":
		r = ReflectOutput{Decision: DecideApproval, Summary: "user approval required: " + act.Approval}
	case act.Err != nil || !ver.Passed:
		cp.Failed[sel.Fingerprint]++
		if act.Err != nil && isTransient(act.Err) && st.Attempts <= a.opts.MaxRetries && sel.Blocked == "" {
			r = ReflectOutput{Decision: DecideRetry, Summary: fmt.Sprintf("transient failure (%s); retry %d/%d", truncate(act.Error, 120), st.Attempts, a.opts.MaxRetries)}
		} else if steps := extendForApproval(step, act); steps != nil {
			r = ReflectOutput{Decision: DecideExtend, Summary: "irreversible next step proposed by the browser agent; asking for approval, then resuming", NewSteps: steps}
		} else if steps, why := a.repairFor(cp, step, act, ver); steps != nil {
			r = ReflectOutput{Decision: DecideRepair, Summary: "changing strategy: " + why, NewSteps: steps}
		} else if step.Optional {
			r = ReflectOutput{Decision: DecideSkip, Summary: "optional step failed; continuing without it: " + firstNonEmpty(act.Error, ver.Reason)}
		} else {
			r = ReflectOutput{Decision: DecideFail, Summary: "cannot recover: " + firstNonEmpty(act.Error, ver.Reason)}
		}
	}
	if act.Err != nil || !ver.Passed {
		class := ClassifyFailure(step.Tool, act.Err, ver, act.Output)
		r.Summary = "[" + class + "] " + r.Summary
		msg := firstNonEmpty(act.Error, ver.Reason)
		a.store.RecordFailure(ctx, t.ID, st.StepID, step.Tool, class, msg, r.Decision+": "+RecoveryPolicy[class], r.Decision != DecideFail)
		a.publish("task.failure", t.ID, map[string]any{"class": class, "tool": step.Tool, "decision": r.Decision})
	}
	kind := "decision"
	if r.Decision == DecideRetry || r.Decision == DecideRepair {
		kind = "recovery"
	} else if r.Decision == DecideFail {
		kind = "error"
	}
	a.observe(ctx, t.ID, st.StepID, "verify", "evidence", fmt.Sprintf("%s: %s", map[bool]string{true: "PASS", false: "FAIL"}[ver.Passed], ver.Reason), ver)
	a.observe(ctx, t.ID, st.StepID, "reflect", kind, r.Summary, map[string]any{"decision": r.Decision})
	return r
}

type observerKey struct{}

// extendForApproval turns an autopilot "needs_approval" result into an approval-gated action plus a resumed autopilot.
// changesetsOf lists applied change sets in plan order (for reporting and rollback).
func changesetsOf(cp *Checkpoint) []string {
	var ids []string
	for i, st := range cp.Plan.Steps {
		if st.Tool == "workspace.apply" && i < len(cp.States) && cp.States[i].Status == memory.StepSucceeded {
			if id, ok := cp.States[i].Output["changeset_id"].(string); ok {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

func extendForApproval(step planner.PlanStep, act ActOutput) []planner.PlanStep {
	if step.Tool != "browser.autopilot" || act.Err != nil || act.Output["status"] != "needs_approval" {
		return nil
	}
	pending, _ := act.Output["pending"].(map[string]any)
	if pending == nil {
		return nil
	}
	actArgs := map[string]any{"action": pending["action"], "target": pending["target"]}
	resume := copyArgs(step.Args)
	delete(resume, "start_url")
	r, _ := act.Output["resume"].(map[string]any)
	r = copyArgs(r)
	r["pending"] = pending
	resume["resume"] = r
	return []planner.PlanStep{
		{Ref: "approved_act", Tool: "browser.act", Args: actArgs, Purpose: fmt.Sprintf("irreversible step (needs approval): %v", pending["reason"]), Verify: planner.Verify{Kind: "expect"}},
		{Ref: "auto", Tool: "browser.autopilot", Args: resume, From: map[string]string{"approved_result": "approved_act"},
			Purpose: "resume the browsing objective after the approved step", Verify: planner.Verify{Kind: "autopilot"}},
	}
}

// repairFor proposes a different strategy for a failed step, or nil.
func (a *Agent) repairFor(cp *Checkpoint, step planner.PlanStep, act ActOutput, ver VerifyOutput) ([]planner.PlanStep, string) {
	if cp.Repairs >= a.opts.MaxRepairs {
		return nil, ""
	}
	if steps, why := qureoRepair(cp, step, act, ver); steps != nil {
		return steps, why
	}
	u := cp.Understanding
	switch {
	case u != nil && u.Intent == planner.IntentCodeProject && ((step.Tool == "workspace.test" && step.Ref == "test" && act.Err == nil) || (step.Tool == "workspace.preview" && act.Err != nil)):
		// Repair only from evidence: failing test output, or the concrete reason the edits could not be applied.
		feedback := map[string]string{"failure": "test.run", "previous_diff": "prev.changes"}
		if step.Tool == "workspace.preview" {
			feedback = map[string]string{}
		}
		feedback["info"], feedback["files"] = "ws.info", "ctx.files"
		fix := planner.PlanStep{Ref: "gen", Tool: "llm.project_edit", Args: map[string]any{"request": u.Query, "attempt": float64(cp.Repairs + 1), "edit_error": firstNonEmpty(act.Error, "")},
			From: feedback, Purpose: fmt.Sprintf("repair %d from %s", cp.Repairs+1, map[bool]string{true: "edit application error", false: "failing tests"}[step.Tool == "workspace.preview"]),
			Verify: planner.Verify{Kind: "non_empty", Params: map[string]any{"key": "edits"}}}
		ws, _ := step.Args["path"].(string)
		steps := []planner.PlanStep{fix,
			{Ref: "prev", Tool: "workspace.preview", Args: map[string]any{"path": ws}, From: map[string]string{"edits": "gen.edits"}, Purpose: "validate and diff the repair", Verify: planner.Verify{Kind: "none"}},
			{Ref: "apply", Tool: "workspace.apply", Args: map[string]any{}, From: map[string]string{"changeset_id": "prev.changeset_id"}, Purpose: "apply the repair (new rollback point)", Verify: planner.Verify{Kind: "none"}},
			{Ref: "test", Tool: "workspace.test", Args: map[string]any{"path": ws, "phase": "verify"}, From: map[string]string{"after": "apply.changeset_id"},
				Purpose: "re-run tests after repair", Verify: planner.Verify{Kind: "exit_zero"}},
		}
		if step.Tool == "workspace.preview" {
			// the failed preview is retried in place of the original preview step; apply/test follow in the plan already
			steps = steps[:2]
		}
		return steps, "repairing from real evidence"
	case step.Tool == "code.run" && step.Ref == "run_ind":
		if u == nil || u.Intent != planner.IntentCodeGenerate || act.Err != nil {
			// Only a program that actually ran and failed is repaired; tool errors (e.g. no tests to append) are not.
			return nil, ""
		}
		lang, _ := step.Args["language"].(string)
		fix := planner.PlanStep{Ref: "gen", Tool: "llm.fix", Args: map[string]any{"language": lang, "request": u.Query, "attempt": float64(cp.Repairs + 1)},
			From:    map[string]string{"code": "gen.code", "tests": "gen.tests", "run_result": "run_ind.run"},
			Purpose: fmt.Sprintf("repair %d: decide code bug vs test bug against the request, then fix", cp.Repairs+1),
			Verify:  planner.Verify{Kind: "non_empty", Params: map[string]any{"key": "code"}}}
		check := step
		check.Purpose = fmt.Sprintf("re-run independent tests after repair %d", cp.Repairs+1)
		return []planner.PlanStep{fix, check}, "independent tests failed; diagnosing against the original request using the actual failing values"
	case (step.Tool == "code.run" && step.Ref == "run") || (step.Tool == "code.validate" && step.Ref == "val" && step.From["code"] != ""):
		if u == nil || (u.Intent != planner.IntentCodeGenerate && u.Intent != planner.IntentCodeDebug) || act.Err != nil {
			return nil, ""
		}
		lang, _ := step.Args["language"].(string)
		fix := planner.PlanStep{Ref: "gen", Tool: "llm.fix", Args: map[string]any{"language": lang, "request": u.Query, "attempt": float64(cp.Repairs + 1)},
			From: map[string]string{"code": "gen.code", "run_result": "run.run", "validation": "val.validation"}, Purpose: fmt.Sprintf("repair attempt %d using the real error output", cp.Repairs+1),
			Verify: planner.Verify{Kind: "non_empty", Params: map[string]any{"key": "code"}}}
		check := step
		check.Purpose = fmt.Sprintf("re-test after repair %d", cp.Repairs+1)
		return []planner.PlanStep{fix, check}, "generated code failed verification; asking the model to fix it using the actual error output"
	case (step.Tool == "llm.code" || step.Tool == "llm.fix") && act.Err == nil && !ver.Passed:
		s := step
		s.Args = copyArgs(step.Args)
		s.Args["strict_format"] = true
		s.Purpose = "regenerate with strict output format"
		return []planner.PlanStep{s}, "model reply had no code block; regenerating with a stricter format instruction"
	case step.Tool == "browser.act" && act.Err != nil:
		var be *browser.Error
		if !errors.As(act.Err, &be) || be.Code != "not_found" {
			return nil, ""
		}
		target, _ := step.Args["target"].(map[string]any)
		name, _ := target["name"].(string)
		if name == "" || target["text"] != nil {
			return nil, ""
		}
		s := step
		s.Args = copyArgs(step.Args)
		s.Args["target"] = map[string]any{"text": name}
		s.Purpose = "retry with visible-text locator"
		obs := planner.PlanStep{Ref: "obs_repair", Tool: "browser.observe", Args: map[string]any{"mode": "incremental"}, Purpose: "re-observe page after locator failure", Verify: planner.Verify{Kind: "none"}}
		return []planner.PlanStep{obs, s}, fmt.Sprintf("no element with accessible name %q; re-observing and trying the visible-text locator", name)
	}
	return nil, ""
}

func copyArgs(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func nzs(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}

// finish: STORE MEMORY and complete the task.
func (a *Agent) finish(ctx context.Context, t *memory.Task, cp *Checkpoint, start time.Time) {
	ans, _ := cp.Outputs["answer"]["text"].(string)
	meta := map[string]any{"failures": cp.Failures, "llm": cp.LLM, "repairs": cp.Repairs, "duration_ms": float64(time.Since(start).Milliseconds()),
		"intent": t.Intent, "verification": cp.Outputs["answer"]["verification"], "sources": cp.Outputs["answer"]["sources"], "tested": cp.Outputs["answer"]["tested"]}
	if q, ok := cp.Outputs["answer"]["qureo"].(map[string]any); ok {
		meta["mode"], meta["qureo"] = "qureo", q
	}
	t.Result = ans
	t.ResultMeta, _ = json.Marshal(meta)
	if len(cp.Failures) > 0 {
		t.State, t.StateReason = memory.StateFailed, strings.Join(cp.Failures, "; ")
	} else {
		t.State, t.StateReason = memory.StateCompleted, ""
	}
	a.storeMemory(ctx, t, cp, time.Since(start))
	a.save(ctx, t, cp)
	a.metrics.Observe("task.total", float64(time.Since(start).Microseconds())/1000, t.State == memory.StateCompleted, nil)
	a.store.Audit("agent", "task."+t.State, t.ID, map[string]any{"failures": cp.Failures})
	a.publish("task.state", t.ID, map[string]any{"state": t.State, "result": truncate(ans, 4000)})
}

// storeMemory persists solutions (verified only with evidence) and research knowledge.
func (a *Agent) storeMemory(ctx context.Context, t *memory.Task, cp *Checkpoint, dur time.Duration) {
	u := cp.Understanding
	if u == nil {
		return
	}
	switch u.Intent {
	case planner.IntentCodeGenerate, planner.IntentCodeDebug:
		code, _ := cp.Outputs["gen"]["code"].(string)
		if code == "" {
			return
		}
		if fromMem, _ := cp.Outputs["gen"]["from_memory"].(bool); fromMem {
			id := int64(toF(cp.Outputs["gen"]["memory_id"]))
			ok := len(cp.Failures) == 0 && cp.Outputs["run"]["run"] != nil && cp.Repairs == 0
			// Reuse outcome is learned: a failed revalidation marks the memory as rejected (inaccurate).
			_ = a.store.RecordReuse(ctx, id, ok)
			if cp.Outputs["gen"]["match_type"] == "exact" && ok {
				a.observe(ctx, t.ID, "", "store", "info", "Reused a verified solution from memory and revalidated it; not storing a duplicate.", nil)
				return
			}
			if !ok {
				a.observe(ctx, t.ID, "", "store", "info", fmt.Sprintf("Remembered solution #%d failed revalidation; downgraded to rejected.", id), nil)
			}
		}
		run, _ := cp.Outputs["run"]["run"].(map[string]any)
		ranCode, _ := cp.Outputs["run"]["_code_hash"].(string)
		independent := false
		if ri, ok := cp.Outputs["run_ind"]["run"].(map[string]any); ok && cp.Outputs["run_ind"]["_code_hash"] == hashCode(code) {
			// The final code also passed the independent (spec-derived) tests: strongest local evidence.
			run, ranCode, independent = ri, hashCode(code), ri["ok"] == true
		}
		verified := false
		if ok, _ := run["ok"].(bool); ok && ranCode == hashCode(code) {
			verified = true
		}
		prov, model := "", ""
		if len(cp.LLM) > 0 {
			prov, model = cp.LLM[len(cp.LLM)-1].Provider, cp.LLM[len(cp.LLM)-1].Model
		}
		input := u.Query
		if u.Intent == planner.IntentCodeDebug {
			input = u.Query + "\n" + u.Code
		}
		ev := map[string]any{"verified": verified, "independent_tests": independent}
		ctxInfo := map[string]any{}
		if run != nil {
			ev["exit_code"], ev["stdout"], ev["sandbox"], ev["duration_ms"] = run["exit_code"], truncate(fmt.Sprint(run["stdout"]), 2000), run["sandbox"], run["duration_ms"]
			if c, ok := run["context"].(map[string]any); ok {
				ctxInfo = c
			}
		}
		evb, _ := json.Marshal(ev)
		cxb, _ := json.Marshal(ctxInfo)
		vr, _ := json.Marshal(map[string]any{"repairs": cp.Repairs, "failures": cp.Failures})
		outcome := "success"
		if !verified {
			outcome = "failure"
			if run == nil {
				outcome = "success" // not runnable language: produced but untested
			}
		}
		conf := 0.4
		if verified {
			conf = 0.9
		}
		sol := &memory.Solution{Category: u.Language, InputDescription: input, Solution: code, Outcome: outcome, Verified: verified,
			Evidence: evb, Context: cxb, ValidationResult: vr, DurationMS: float64(dur.Milliseconds()), Provider: prov, Model: model,
			Confidence: conf, Reusable: verified, TaskID: t.ID}
		if err := a.store.SaveSolution(ctx, sol); err != nil {
			a.log.Warn("save solution", "err", err)
			return
		}
		sol.NormalizedIntent = u.Normalized
		if a.retr != nil {
			ictx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
			if err := a.retr.Index(ictx, sol); err != nil {
				a.log.Warn("semantic index", "err", err)
			}
			cancel()
		}
		a.recordRepairs(ctx, t, cp, u.Language, verified)
		a.observe(ctx, t.ID, "", "store", "info", fmt.Sprintf("Stored solution #%d (verified=%v, trust=%s, outcome=%s).", sol.ID, verified, sol.TrustLevel, outcome), map[string]any{"solution_id": sol.ID})
		a.publish("memory.stored", t.ID, map[string]any{"kind": "solution", "id": sol.ID, "verified": verified})
	case planner.IntentResearch:
		g, _ := cp.Outputs["search"]["gathered"].(map[string]any)
		text, _ := cp.Outputs["gen"]["text"].(string)
		if g == nil || text == "" {
			return
		}
		var srcs []memory.Source
		pages, _ := g["pages"].([]any)
		for _, p := range pages {
			pm, _ := p.(map[string]any)
			srcs = append(srcs, memory.Source{URL: fmt.Sprint(pm["url"]), Title: fmt.Sprint(pm["title"]), Official: pm["official"] == true,
				RetrievedAt: fmt.Sprint(pm["retrieved_at"]), ContentHash: fmt.Sprint(pm["content_hash"]), Excerpt: truncate(fmt.Sprint(pm["text"]), 800)})
		}
		id, err := a.store.SaveKnowledge(ctx, u.Query, truncate(u.Query, 120), text, len(srcs) > 0, t.ID, srcs)
		if err != nil {
			a.log.Warn("save knowledge", "err", err)
			return
		}
		a.observe(ctx, t.ID, "", "store", "info", fmt.Sprintf("Stored research summary #%d with %d sources.", id, len(srcs)), nil)
		a.publish("memory.stored", t.ID, map[string]any{"kind": "knowledge", "id": id})
	}
}

var excRe = regexp.MustCompile(`(?m)^(\w+(?:Error|Exception|Warning)|panic|SyntaxError|AssertionError)\b`)

// errorSignature reduces a failure to a stable signature (exception type) for repeated-error analysis.
func errorSignature(run map[string]any) string {
	se := fmt.Sprint(run["stderr"])
	if m := excRe.FindAllString(se, -1); len(m) > 0 {
		return m[len(m)-1]
	}
	if run["timed_out"] == true {
		return "Timeout"
	}
	return ""
}

// recordRepairs stores how each repair went, for strategy statistics (/api/v1/insights).
func (a *Agent) recordRepairs(ctx context.Context, t *memory.Task, cp *Checkpoint, category string, finalOK bool) {
	var lastRun map[string]any
	for i, st := range cp.Plan.Steps {
		if i >= len(cp.States) {
			break
		}
		out := cp.States[i].Output
		if st.Tool == "code.run" {
			lastRun, _ = out["run"].(map[string]any)
		}
		if st.Tool != "llm.fix" || lastRun == nil {
			continue
		}
		prov, model := "", ""
		if p, ok := out["_provider"].(map[string]any); ok {
			prov, model = fmt.Sprint(p["provider"]), fmt.Sprint(p["model"])
		}
		a.store.RecordRepair(ctx, memory.RepairEvent{TaskID: t.ID, Category: category, ErrorClass: fmt.Sprint(lastRun["stage"]), ErrorSignature: errorSignature(lastRun),
			Strategy: "llm.fix with real execution output", Diagnosis: fmt.Sprint(out["diagnosis"]), Success: finalOK, Provider: prov, Model: model})
	}
}

func hashCode(code string) string {
	h := sha256.Sum256([]byte(code))
	return hex.EncodeToString(h[:8])
}

// attemptTools are the steps of one QUREO attempt that a repair replays as a whole.
var attemptTools = map[string]bool{"qureo.validate": true, "qureo.fill_editor": true, "qureo.run": true, "qureo.verify": true}

// supersededPending counts the leading pending steps of rest that belong to the failed attempt and are replayed by
// the repair's own steps.
func supersededPending(newSteps, rest []planner.PlanStep, restStates []StepState) int {
	replayed := map[string]bool{}
	for _, s := range newSteps {
		if attemptTools[s.Tool] {
			replayed[s.Tool] = true
		}
	}
	n := 0
	for n < len(rest) && n < len(restStates) && replayed[rest[n].Tool] && restStates[n].Status == memory.StepPending {
		n++
	}
	return n
}
