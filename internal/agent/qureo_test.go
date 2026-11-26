package agent

// QUREO mode wiring tests: the plan's arguments must satisfy the registered tool schemas, solving must follow the
// ladder (verified reuse → deterministic → grounded model) and must never repeat a failed candidate, verification
// must only accept a platform-confirmed result, and the report must keep automated completion apart from mastery.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apex-agent/apex/internal/browser"
	"github.com/apex-agent/apex/internal/memory"
	"github.com/apex-agent/apex/internal/planner"
	"github.com/apex-agent/apex/internal/providers"
	"github.com/apex-agent/apex/internal/qureo"
	"github.com/apex-agent/apex/internal/tools"
)

// stubLLM is a scripted model: each call returns the next reply.
type stubLLM struct {
	replies []string
	calls   []string
}

func (s *stubLLM) Chat(ctx context.Context, req providers.Request) (*providers.Response, error) {
	s.calls = append(s.calls, req.Messages[0].Content)
	if len(s.replies) == 0 {
		return nil, errors.New("no scripted reply")
	}
	reply := s.replies[0]
	if len(s.replies) > 1 {
		s.replies = s.replies[1:]
	}
	return &providers.Response{Text: reply, Provider: "gemini", Model: "gemini-2.5-flash", LatencyMS: 120, Fallbacks: []string{"groq"}}, nil
}

func (s *stubLLM) AnyAvailable() bool { return true }

func qureoAgent(t *testing.T, llm LLM) *Agent {
	t.Helper()
	store, err := memory.Open(filepath.Join(t.TempDir(), "apex.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	reg := tools.NewRegistry(store, nil, nil, nil)
	tools.RegisterBuiltins(reg, tools.Deps{Browser: browser.New("http://127.0.0.1:1")})
	return New(Deps{Store: store, Tools: reg, LLM: llm}, Options{MaxRetries: 1})
}

func exerciseMap(statement, exType string, choices ...string) map[string]any {
	m := map[string]any{"is_exercise": true, "reason": "visible code editor", "url": "https://me-tp.qureo.education/lesson/1",
		"title": "Loops", "statement": statement, "language": "python", "exercise_type": exType,
		"fingerprint": qureo.ExerciseFingerprint(exType, statement), "examples": []any{},
		"editor": map[string]any{"type": "monaco", "index": 0.0}, "run_control": map[string]any{"role": "button", "name": "Run", "kind": "run"}}
	if len(choices) > 0 {
		var cs []any
		for _, c := range choices {
			cs = append(cs, map[string]any{"role": "radio", "name": c})
		}
		m["choices"] = cs
		m["editor"] = nil
		m["run_control"] = nil
	}
	return m
}

// TestQureoPlanArgumentsSatisfySchemas resolves the plan's From paths against realistic step outputs and checks
// every resolved argument against the registered tool schema.
func TestQureoPlanArgumentsSatisfySchemas(t *testing.T) {
	a := qureoAgent(t, nil)
	p := planner.Build(planner.Understand("QUREO"))
	outputs := map[string]map[string]any{}
	code := `print("Hi")`
	hash := qureo.CodeHash(code)
	statement := `Print "Hi"`
	fingerprint := qureo.ExerciseFingerprint("print", statement)
	for _, step := range p.Steps {
		args := map[string]any{}
		for k, v := range step.Args {
			args[k] = v
		}
		for arg, path := range step.From {
			v, ok := lookupPath(outputs, path)
			if !ok {
				t.Errorf("step %s: From %q → %q did not resolve", step.Tool, arg, path)
				continue
			}
			args[arg] = v
		}
		if err := a.tools.CheckArgs(step.Tool, args); err != nil {
			t.Errorf("step %s: resolved arguments fail its schema: %v (args=%v)", step.Tool, err, args)
		}
		switch step.Ref {
		case "obs":
			outputs["obs"] = map[string]any{"page": map[string]any{"url": "https://me-tp.qureo.education/lesson/1", "title": "Loops",
				"text": statement + "\nRun", "controls": []any{}, "editors": []any{}}}
		case "ctx":
			outputs["ctx"] = map[string]any{"matched": true, "exercises": []any{}, "evidence": []any{}, "topics": []any{}}
		case "search":
			outputs["search"] = map[string]any{"results": []any{}}
		case "ex":
			outputs["ex"] = map[string]any{"exercise": exerciseMap(statement, "print")}
		case "gen":
			outputs["gen"] = candidateOut(qureo.Candidate{Kind: "code", Code: code, Language: "python", Strategy: "deterministic:print-literal"},
				decodeExercise(exerciseMap(statement, "print")), "deterministic rules")
			outputs["gen"]["_provider"] = map[string]any{"provider": "gemini", "model": "gemini-2.5-flash"}
		case "val":
			outputs["val"] = map[string]any{"ok": true, "ast_ok": true, "tested": true, "code_hash": hash, "summary": "1/1 local checks passed", "language": "python"}
		case "fill":
			outputs["fill"] = map[string]any{"verified": true, "code_hash": hash, "read_method": "monaco.editor#getValue", "strategy": "clipboard-paste", "kind": "code"}
		case "exec":
			outputs["exec"] = map[string]any{"clicked": true, "code_hash": hash, "wait_ms": 900.0, "preliminary_verdict": "success", "evidence": map[string]any{"new_success": []any{"Correct!"}}}
		case "check":
			outputs["check"] = map[string]any{"status": "SOLVED", "verdict": "success", "feedback": "Correct!", "fingerprint": fingerprint,
				"exercise_type": "code", "record_result": "verified", "checks": map[string]any{}, "matched": []any{"Correct!"}, "url": "https://me-tp.qureo.education/lesson/1", "kind": "code"}
		}
	}
}

func TestQureoSolveReusesVerifiedSolutionOnExactMatch(t *testing.T) {
	a := qureoAgent(t, nil)
	statement := `Print the number 7`
	ex := exerciseMap(statement, "print")
	fp := qureo.ExerciseFingerprint("print", statement)
	curriculum := map[string]any{"exercises": []any{map[string]any{"fingerprint": fp, "exercise_type": "print", "prompt": statement, "verified_solution": "print(7)"}}}
	out, err := a.tools.Execute(context.Background(), "qureo.solve", &tools.Call{Args: map[string]any{"exercise": ex, "curriculum": curriculum}})
	if err != nil {
		t.Fatalf("solve: %v", err)
	}
	if out["strategy"] != "reused-verified-solution" || out["code"] != "print(7)" {
		t.Fatalf("solve output = %+v", out)
	}
	// A stored solution for a different prompt (even with the same fingerprint value) is not reused.
	other := exerciseMap(`Summarise the visible paragraph in three sentences without any code.`, "code")
	out, err = a.tools.Execute(context.Background(), "qureo.solve", &tools.Call{Args: map[string]any{"exercise": other, "curriculum": curriculum}})
	if err == nil && out["strategy"] == "reused-verified-solution" {
		t.Fatalf("a mismatched prompt must not reuse the stored solution: %+v", out)
	}
}

func TestQureoSolveDeterministicBeforeModel(t *testing.T) {
	llm := &stubLLM{replies: []string{"```python\nprint(1)\n```"}}
	a := qureoAgent(t, llm)
	ex := exerciseMap(`Print the result of 3 + 4 * 2.`, "print")
	out, err := a.tools.Execute(context.Background(), "qureo.solve", &tools.Call{Args: map[string]any{"exercise": ex}})
	if err != nil {
		t.Fatalf("solve: %v", err)
	}
	if out["strategy"] != "deterministic:print-arithmetic" || out["code"] != "print(3+4*2)" {
		t.Fatalf("deterministic candidate expected, got %+v", out)
	}
	if len(llm.calls) != 0 {
		t.Fatalf("the model must not be called when the rules solve it (%d calls)", len(llm.calls))
	}
}

func TestQureoSolveEscalatesToGroundedModel(t *testing.T) {
	llm := &stubLLM{replies: []string{"```python\nn = 7\nif n % 2 == 0:\n    print(\"even\")\n```"}}
	a := qureoAgent(t, llm)
	ex := exerciseMap(`Read the visible number and print whether it is even.`, "condition")
	curriculum := map[string]any{"evidence": []any{map[string]any{"kind": "lesson", "snippet": "Use the modulo operator to test parity."}}}
	out, err := a.tools.Execute(context.Background(), "qureo.solve", &tools.Call{Args: map[string]any{"exercise": ex, "curriculum": curriculum}})
	if err != nil {
		t.Fatalf("solve: %v", err)
	}
	if out["strategy"] != "model:grounded" || out["source"] != "model" {
		t.Fatalf("model candidate expected, got %+v", out)
	}
	if prov, _ := out["_provider"].(map[string]any); prov["provider"] != "gemini" {
		t.Errorf("provider provenance missing: %+v", out["_provider"])
	}
	if len(llm.calls) != 1 {
		t.Fatalf("expected one model call, got %d", len(llm.calls))
	}
	prompt := llm.calls[0]
	for _, want := range []string{"print whether it is even", "Use the modulo operator"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the model prompt must be grounded in the visible statement and retrieved evidence; missing %q", want)
		}
	}
	// The doctrine names the rule ("never read cookies or storage"); what must never appear is an actual secret read.
	lower := strings.ToLower(prompt)
	for _, secret := range []string{"document.cookie", "cookie=", "localstorage.getitem", "authorization:"} {
		if strings.Contains(lower, secret) {
			t.Errorf("the prompt must never include browser secrets; found %q", secret)
		}
	}
}

func TestQureoSolveNeverRepeatsAFailedCandidate(t *testing.T) {
	llm := &stubLLM{replies: []string{"```python\nprint(3+4*2)\n```", "```python\nprint(3+4*2)\n```"}}
	a := qureoAgent(t, llm)
	ex := exerciseMap(`Print the result of 3 + 4 * 2.`, "print")
	task := &memory.Task{ID: "t-qureo", Goal: "QUREO", Lang: "en", Source: "test",
		Checkpoint: json.RawMessage(`{"outputs":{"gen":{"code":"print(3+4*2)","code_hash":"` + qureo.CodeHash("print(3+4*2)") + `"}}}`)}
	if err := a.store.CreateTask(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	_, err := a.tools.Execute(context.Background(), "qureo.solve", &tools.Call{TaskID: task.ID, Args: map[string]any{"exercise": ex}})
	if err == nil {
		t.Fatal("an identical candidate must never be returned again")
	}
	if !strings.Contains(err.Error(), "materially different") && !strings.Contains(err.Error(), "repeated") {
		t.Fatalf("error should name the repeat, got %v", err)
	}
}

func TestQureoSolveMultipleChoiceUsesVisibleOptions(t *testing.T) {
	llm := &stubLLM{replies: []string{"OPTION: 42"}}
	a := qureoAgent(t, llm)
	ex := exerciseMap(`Which value equals six times seven?`, "multiple_choice", "36", "42", "48")
	out, err := a.tools.Execute(context.Background(), "qureo.solve", &tools.Call{Args: map[string]any{"exercise": ex}})
	if err != nil {
		t.Fatalf("solve: %v", err)
	}
	if out["kind"] != "choice" || out["choice"] != "42" {
		t.Fatalf("choice candidate = %+v", out)
	}
}

func TestVerifyQureoAcceptsOnlyPlatformConfirmedSuccess(t *testing.T) {
	cases := []struct {
		kind string
		out  map[string]any
		want bool
	}{
		{"qureo_verdict", map[string]any{"status": "SOLVED", "verdict": "success"}, true},
		{"qureo_verdict", map[string]any{"status": "ATTEMPTED", "verdict": "unknown"}, false},
		{"qureo_verdict", map[string]any{"status": "FAILED", "verdict": "failure", "feedback": "Wrong output"}, false},
		{"qureo_candidate", map[string]any{"code": "print(1)", "kind": "code"}, true},
		{"qureo_candidate", map[string]any{"code": "", "choice": ""}, false},
		{"qureo_run", map[string]any{"clicked": true}, true},
		{"qureo_run", map[string]any{"selected": true}, true},
		{"qureo_run", map[string]any{"clicked": false, "selected": false}, false},
		{"qureo_editor", map[string]any{"verified": true}, true},
		{"qureo_editor", map[string]any{"verified": false, "mismatch": "line 1"}, false},
		{"qureo_validate", map[string]any{"ok": true}, true},
		{"qureo_validate", map[string]any{"ok": false, "summary": "syntax error"}, false},
		{"qureo_exercise", map[string]any{"exercise": map[string]any{"is_exercise": true, "statement": "Print 1", "editor": map[string]any{"type": "monaco"}}}, true},
		{"qureo_exercise", map[string]any{"exercise": map[string]any{"is_exercise": false, "reason": "no editor"}}, false},
	}
	for _, c := range cases {
		v, ok := verifyQureo(c.kind, c.out)
		if !ok {
			t.Fatalf("%s is not registered as a QUREO verify kind", c.kind)
		}
		if v.Passed != c.want {
			t.Errorf("%s %v → passed=%v, want %v (%s)", c.kind, c.out, v.Passed, c.want, v.Reason)
		}
	}
}

func TestQureoRepairIsBoundedAndEvidenceDriven(t *testing.T) {
	cp := &Checkpoint{Understanding: &planner.Understanding{Intent: planner.IntentQureo, Query: "QUREO"},
		Plan:    &planner.Plan{Steps: []planner.PlanStep{planner.QureoValidateStep(), planner.QureoFillStep(), planner.QureoVerifyStep()}},
		Outputs: map[string]map[string]any{}, Failed: map[string]int{}, Repairs: 0, States: []StepState{{}, {}, {}}}
	ver := planner.Verify{Kind: "qureo_verdict"}
	steps, why := qureoRepair(cp, cp.Plan.Steps[2], ActOutput{Output: map[string]any{"status": "FAILED", "feedback": "Wrong output"}}, VerifyOutput{Kind: ver.Kind})
	if steps == nil {
		t.Fatalf("a platform failure must be repaired from evidence")
	}
	if steps[0].Tool != "qureo.solve" || steps[0].From["feedback"] != "check" || steps[0].From["previous"] != "gen.code" {
		t.Fatalf("repair solve step = %+v", steps[0])
	}
	if !strings.Contains(why, "platform") {
		t.Errorf("repair reason = %q", why)
	}
	// An editor that did not hold the candidate is re-solved with the read-back as feedback, and the whole tail is
	// replayed so the repair cannot leave a stale editor entry behind.
	fillSteps, why := qureoRepair(cp, cp.Plan.Steps[1], ActOutput{Output: map[string]any{"verified": false, "mismatch": "line 1"}}, VerifyOutput{Kind: "qureo_editor"})
	if fillSteps == nil || fillSteps[0].From["feedback"] != "fill" {
		t.Fatalf("editor repair = %+v (%s)", fillSteps, why)
	}
	var order []string
	for _, st := range fillSteps {
		order = append(order, st.Tool)
	}
	if strings.Join(order, " ") != "qureo.solve qureo.validate qureo.fill_editor qureo.run qureo.verify" {
		t.Fatalf("repair must replay the whole tail, got %v", order)
	}
	// Bounded: no further repair once the limit is reached.
	ag := qureoAgent(t, nil)
	cp.Repairs = ag.opts.MaxRepairs
	if steps, _ := ag.repairFor(cp, cp.Plan.Steps[2], ActOutput{Output: map[string]any{"status": "FAILED"}}, VerifyOutput{}); steps != nil {
		t.Errorf("repair must stop at the configured limit (%d)", ag.opts.MaxRepairs)
	}
}

func TestComposeQureoSeparatesAutomationFromMastery(t *testing.T) {
	code := `print("Hi")`
	hash := qureo.CodeHash(code)
	statement := `Print "Hi"`
	cp := &Checkpoint{Understanding: &planner.Understanding{Intent: planner.IntentQureo}, Repairs: 1, Failed: map[string]int{},
		Outputs: map[string]map[string]any{
			"ex":    {"exercise": exerciseMap(statement, "print")},
			"gen":   {"code": code, "language": "python", "strategy": "deterministic:print-literal", "source": "deterministic rules", "fingerprint": qureo.ExerciseFingerprint("print", statement), "_provider": map[string]any{"provider": "gemini", "model": "gemini-2.5-flash"}},
			"val":   {"ok": true, "ast_ok": true, "tested": true, "code_hash": hash, "summary": "1/1 local checks passed"},
			"fill":  {"verified": true, "code_hash": hash, "read_method": "monaco.editor#getValue"},
			"exec":  {"clicked": true, "code_hash": hash, "wait_ms": 900.0},
			"check": {"status": "SOLVED", "verdict": "success", "feedback": "Correct!", "code_hash": hash, "matched": []any{"Correct!"}, "checks": map[string]any{}},
			"rec":   {"recorded": true},
		}}
	var sb strings.Builder
	q := composeQureo(cp, false, &sb)
	if q["status"] != "SOLVED" || q["automated_completion"] != true || q["human_mastery"] != false {
		t.Fatalf("compose status = %+v", q)
	}
	text := sb.String()
	for _, want := range []string{"QUREO: SOLVED", "Local validation", "Repair attempts", "not evidence that the lesson was learned"} {
		if !strings.Contains(text, want) {
			t.Errorf("report is missing %q:\n%s", want, text)
		}
	}
	if q["fingerprint"] != qureo.ExerciseFingerprint("print", statement) {
		t.Error("the report must carry the exercise fingerprint")
	}
	if q["ast_ok"] != true || q["validated"] != true {
		t.Error("the report must carry the AST validation status")
	}
}

func TestQureoProgressExposesLiveWorkflowState(t *testing.T) {
	code := `print("Hi")`
	hash := qureo.CodeHash(code)
	cp := Checkpoint{Version: 1, Understanding: &planner.Understanding{Intent: planner.IntentQureo},
		Plan: &planner.Plan{Steps: []planner.PlanStep{{Ref: "ex", Tool: "qureo.read_exercise"}, {Ref: "gen", Tool: "qureo.solve"},
			{Ref: "val", Tool: "qureo.validate"}, {Ref: "fill", Tool: "qureo.fill_editor"}, {Ref: "exec", Tool: "qureo.run"}, {Ref: "check", Tool: "qureo.verify"}}},
		States:  []StepState{{Status: memory.StepSucceeded}, {Status: memory.StepSucceeded}, {Status: memory.StepSucceeded}, {Status: memory.StepSucceeded}, {Status: memory.StepSucceeded}, {Status: memory.StepFailed}},
		Repairs: 1, Failed: map[string]int{},
		Outputs: map[string]map[string]any{
			"ex":    {"exercise": exerciseMap(`Print "Hi"`, "print")},
			"gen":   {"code": code, "strategy": "deterministic:print-literal", "_provider": map[string]any{"provider": "groq", "model": "llama", "fallbacks": []any{"gemini"}}},
			"val":   {"ok": true, "ast_ok": true},
			"fill":  {"verified": true, "code_hash": hash},
			"exec":  {"clicked": true, "wait_ms": 900.0, "preliminary_verdict": "failure"},
			"check": {"status": "FAILED", "verdict": "failure", "feedback": "Wrong output", "code_hash": hash},
		}}
	raw, _ := json.Marshal(cp)
	task := &memory.Task{ID: "t1", State: memory.StateRunning, Checkpoint: raw}
	v := QureoProgress(task, nil)
	if v == nil {
		t.Fatal("QUREO view must exist for a QUREO task")
	}
	if v.Prompt != `Print "Hi"` || v.Provider != "groq" || v.Retries != 1 || v.Verified != "FAILED" {
		t.Fatalf("view = %+v", v)
	}
	if v.HumanLevel || v.Automated {
		t.Error("a failed attempt is neither automated completion nor mastery")
	}
	if len(v.Fallbacks) != 1 || v.Fallbacks[0] != "gemini" {
		t.Errorf("fallback history = %v", v.Fallbacks)
	}
	if v.Validated == nil || !*v.Validated || v.AST != "true" {
		t.Errorf("AST status = %v / validated=%v", v.AST, v.Validated)
	}
	if fmt.Sprint(v.Run) != "run control pressed once" {
		t.Errorf("run status = %v", v.Run)
	}
	if len(v.Stages) != len(QureoStages) {
		t.Errorf("stage strip = %v", v.Stages)
	}
}

// A run with no verdict (the platform answers later, or only after another control) must not trigger a repair that
// overwrites the entered program.
func TestQureoNoVerdictIsNotRepaired(t *testing.T) {
	a := qureoAgent(t, nil)
	p := planner.Build(planner.Understand("QUREO"))
	cp := &Checkpoint{Understanding: planner.Understand("QUREO"), Plan: p, Outputs: map[string]map[string]any{}}
	var verify planner.PlanStep
	for _, s := range p.Steps {
		if s.Tool == "qureo.verify" {
			verify = s
		}
	}
	for _, st := range []string{"ATTEMPTED", "UNVERIFIED"} {
		if steps, why := qureoRepair(cp, verify, ActOutput{Output: map[string]any{"status": st, "verdict": "unknown", "feedback": "59"}}, VerifyOutput{Kind: "qureo_verdict"}); steps != nil {
			t.Fatalf("%s triggered a repair (%s)", st, why)
		}
	}
	if steps, _ := qureoRepair(cp, verify, ActOutput{Output: map[string]any{"status": "FAILED", "verdict": "failure", "feedback": "Wrong output"}}, VerifyOutput{Kind: "qureo_verdict"}); steps == nil {
		t.Fatal("an explicit platform failure must still be repaired")
	}
	_ = a
}
