package agent

// qureo.solve is the solving stage of QUREO mode. It produces a candidate in a strict ladder:
// 1. a verified solution is reused only when its exercise fingerprint AND visible prompt both match;
// 2. the deterministic rules in internal/qureo run next (print, arithmetic, variables, if/else, loops,
//    functions, lists, visible multiple-choice);
// 3. only then is a grounded model call made (llm.qureo_solve), at most twice.
// Every candidate is checked against the candidates already tried for this exercise, so an identical failed
// attempt can never be submitted twice.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/apex-agent/apex/internal/memory"
	"github.com/apex-agent/apex/internal/qureo"
	"github.com/apex-agent/apex/internal/security"
	"github.com/apex-agent/apex/internal/tools"
)

func (a *Agent) registerQureoSolver(r *tools.Registry) {
	r.Register(&tools.Tool{Name: "qureo.solve", Description: "QUREO mode, Solving: reuse a verified solution only when fingerprint and prompt match, else solve deterministically, else ask a grounded model. Never returns a candidate that was already tried and failed.",
		Input: tools.Obj([]string{"exercise"}, map[string]*tools.Schema{
			"exercise": tools.Any("exercise from qureo.read_exercise"), "curriculum": tools.Any("qureo.current_context output"),
			"search": tools.Any("qureo.search_curriculum results"), "request": tools.Str("the user's command", 2000),
			"attempt": tools.Num("repair attempt number", 0, 9), "feedback": tools.Any("visible feedback for the previous candidate"),
			"previous": tools.Str("the previous candidate", 200000),
		}),
		Timeout: 4 * time.Minute, Permission: security.PermCompute, Idempotent: true,
		Handler: a.qureoSolve})
}

func (a *Agent) qureoSolve(ctx context.Context, c *tools.Call) (map[string]any, error) {
	exm := agentMap(c.Args["exercise"])
	if exm == nil {
		return nil, fmt.Errorf("qureo.solve needs the exercise from qureo.read_exercise")
	}
	ex := decodeExercise(exm)
	if !ex.IsExercise {
		return nil, fmt.Errorf("no exercise was read from the page: %s", ex.Reason)
	}
	tried := a.attemptedCandidates(ctx, c.TaskID)
	prev, _ := c.Args["previous"].(string)
	kind := map[bool]string{true: "choice", false: "code"}[ex.ExerciseType == "multiple_choice"]
	if strings.TrimSpace(prev) != "" {
		tried[candidateHash(kind, prev)] = true
	}
	attempt := int(agentNum(c.Args, "attempt", 0))

	if attempt == 0 {
		if cand, ok := reuseStored(ex, agentMap(c.Args["curriculum"])); ok && !tried[candidateHash(cand.Kind, candidateText(cand))] {
			return candidateOut(cand, ex, "stored curriculum evidence"), nil
		}
		if sol, ok := a.reuseMemory(ctx, ex); ok {
			cand := qureo.Candidate{Kind: "code", Code: sol, Language: "python", Strategy: "reused-verified-solution",
				Confidence: 0.9, Explanation: "a previously platform-verified solution for this exact exercise prompt"}
			if !tried[candidateHash(cand.Kind, candidateText(cand))] {
				return candidateOut(cand, ex, "APEX memory"), nil
			}
		}
	}
	if cand, ok := qureo.Deterministic(ex); ok && !tried[candidateHash(cand.Kind, candidateText(cand))] {
		return candidateOut(cand, ex, "deterministic rules"), nil
	}

	cand, prov, err := a.qureoSolveWithModel(ctx, c, ex, exm, tried, prev)
	if err != nil {
		return nil, err
	}
	out := candidateOut(cand, ex, "model")
	out["_provider"] = prov
	return out, nil
}

func candidateText(c qureo.Candidate) string {
	if c.Kind == "choice" {
		return c.Choice
	}
	return c.Code
}

func candidateHash(kind, text string) string {
	if kind == "choice" {
		return qureo.CodeHash("choice:" + strings.TrimSpace(text))
	}
	return qureo.CodeHash(text)
}

func candidateOut(c qureo.Candidate, ex qureo.PageExercise, source string) map[string]any {
	if c.Language == "" && c.Kind == "code" {
		c.Language = ex.Language
	}
	if c.Kind == "code" {
		c.Code = compactLike(c.Code, ex.StarterCode) // before hashing: every later step sees the same program
	}
	code := c.Code
	if c.Kind == "choice" && strings.TrimSpace(code) == "" {
		// the downstream steps (validate, select, run, verify) take the option text as their "code"
		code = c.Choice
	}
	out := map[string]any{"kind": c.Kind, "code": code, "choice": c.Choice, "language": c.Language, "strategy": c.Strategy,
		"confidence": c.Confidence, "rule": c.Rule, "explanation": c.Explanation, "source": source,
		"fingerprint": ex.Fingerprint, "exercise_type": ex.ExerciseType}
	out["code_hash"] = candidateHash(c.Kind, candidateText(c))
	return out
}

// decodeExercise converts the tool output map back into a PageExercise.
func decodeExercise(m map[string]any) qureo.PageExercise {
	b, _ := json.Marshal(m)
	var ex qureo.PageExercise
	_ = json.Unmarshal(b, &ex)
	return ex
}

// reuseStored returns a verified QUREO solution only when the stored exercise has the same fingerprint and
// describes the same visible prompt.
func reuseStored(ex qureo.PageExercise, curriculum map[string]any) (qureo.Candidate, bool) {
	if curriculum == nil {
		return qureo.Candidate{}, false
	}
	var stored []qureo.Exercise
	if b, err := json.Marshal(curriculum["exercises"]); err == nil {
		_ = json.Unmarshal(b, &stored)
	}
	match, ok := qureo.MatchStored(ex, stored)
	if !ok {
		return qureo.Candidate{}, false
	}
	code := strings.TrimSpace(match.VerifiedSolution)
	if code == "" {
		return qureo.Candidate{}, false
	}
	if ex.ExerciseType == "multiple_choice" {
		return qureo.Candidate{}, false
	}
	return qureo.Candidate{Kind: "code", Code: code, Language: "python", Strategy: "reused-verified-solution",
		Confidence: 0.95, Explanation: "a verified solution stored for this exact exercise fingerprint and prompt"}, true
}

// reuseMemory looks for a platform-verified solution for this exercise prompt in APEX memory.
func (a *Agent) reuseMemory(ctx context.Context, ex qureo.PageExercise) (string, bool) {
	if a.store == nil || ex.ExerciseType == "multiple_choice" {
		return "", false
	}
	hits, err := a.store.FindExact(ctx, memory.Fingerprint("qureo", ex.Statement))
	if err != nil {
		return "", false
	}
	for _, s := range hits {
		if s.Verified && !s.Invalidated && strings.TrimSpace(s.Solution) != "" {
			return s.Solution, true
		}
	}
	return "", false
}

// attemptedCandidates is every candidate already tried for this task: the per-step records (which survive
// repairs) plus the current outputs.
func (a *Agent) attemptedCandidates(ctx context.Context, taskID string) map[string]bool {
	seen := map[string]bool{}
	t, err := a.store.GetTask(ctx, taskID)
	if err != nil {
		return seen
	}
	cp := loadCheckpoint(t.Checkpoint)
	states := map[string]map[string]any{}
	for i, st := range cp.States {
		states[fmt.Sprintf("state-%d", i)] = st.Output
	}
	for k, v := range qureo.AttemptedHashes(states) {
		seen[k] = v
	}
	for k, v := range qureo.AttemptedHashes(cp.Outputs) {
		seen[k] = v
	}
	return seen
}

// qureoSolveWithModel asks the configured providers for a grounded candidate through llm.qureo_solve, at most
// twice, and refuses to return a candidate that was already tried.
func (a *Agent) qureoSolveWithModel(ctx context.Context, c *tools.Call, ex qureo.PageExercise, exm map[string]any, tried map[string]bool, prev string) (qureo.Candidate, map[string]any, error) {
	feedback := c.Args["feedback"]
	source := "local sandbox validation"
	if f, ok := feedback.(map[string]any); ok {
		if _, isCheck := f["checks"]; isCheck {
			source = "platform's visible result"
		}
	}
	curriculum := map[string]any{}
	if cur := agentMap(c.Args["curriculum"]); cur != nil {
		for k, v := range cur {
			curriculum[k] = v
		}
	}
	if srch := agentMap(c.Args["search"]); srch != nil {
		curriculum["results"] = srch["results"]
	}
	args := map[string]any{"exercise": exm, "request": agentStr(c.Args, "request"), "attempt": float64(int(agentNum(c.Args, "attempt", 0)) + 1),
		"feedback": feedback, "feedback_source": source, "curriculum": curriculum}
	if prev != "" {
		args["previous_code"] = prev
	}
	var last error
	for round := 0; round < 2; round++ {
		out, err := a.tools.Execute(ctx, "llm.qureo_solve", &tools.Call{TaskID: c.TaskID, StepID: c.StepID, Args: args})
		if err != nil {
			last = err
			if !errors.Is(err, ErrSameCode) {
				return qureo.Candidate{}, nil, err
			}
			// The model repeated the rejected candidate: ask once more for a materially different approach.
			args["attempt"] = float64(round + 2)
			args["feedback"] = appendFeedback(feedback, "Your previous reply repeated a solution that already failed on the platform. Produce a materially different solution (different structure or approach).")
			continue
		}
		if out == nil {
			last = fmt.Errorf("llm.qureo_solve returned nothing")
			continue
		}
		var cand qureo.Candidate
		if ex.ExerciseType == "multiple_choice" {
			choice, _ := out["choice"].(string)
			if choice == "" {
				choice = chooseVisibleOption(out, ex)
			}
			if choice == "" {
				last = fmt.Errorf("the model did not name one of the visible options")
				args["feedback"] = appendFeedback(feedback, "Reply with `OPTION: <text exactly as shown>` for one of the visible options.")
				continue
			}
			cand = qureo.Candidate{Kind: "choice", Choice: choice, Confidence: 0.6, Explanation: agentStr(out, "explanation")}
		} else {
			code, _ := out["code"].(string)
			if strings.TrimSpace(code) == "" {
				last = fmt.Errorf("the model reply contained no code block")
				continue
			}
			cand = qureo.Candidate{Kind: "code", Code: code, Language: "python", Confidence: 0.6, Explanation: agentStr(out, "explanation")}
		}
		if tried[candidateHash(cand.Kind, candidateText(cand))] {
			last = fmt.Errorf("the model repeated a candidate that already failed")
			args["previous_code"] = prev
			args["attempt"] = float64(round + 2)
			args["feedback"] = appendFeedback(feedback, "Your previous reply repeated a solution that already failed on the platform. Produce a materially different solution.")
			continue
		}
		cand.Strategy = "model:grounded"
		if round > 0 {
			cand.Strategy = "model:grounded-regenerated"
		}
		prov, _ := out["_provider"].(map[string]any)
		return cand, prov, nil
	}
	if last == nil {
		last = fmt.Errorf("no candidate was produced")
	}
	return qureo.Candidate{}, nil, fmt.Errorf("no materially different grounded candidate could be produced (%v); stopping instead of retrying an identical attempt", last)
}

// parseOptionReply reads a `OPTION: <text>` line and maps it onto a visible option.
func parseOptionReply(text string, ex map[string]any) (string, string) {
	choices, _ := ex["choices"].([]any)
	var prose strings.Builder
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if !strings.HasPrefix(strings.ToUpper(t), "OPTION:") {
			continue
		}
		want := strings.Trim(strings.TrimSpace(t[len("OPTION:"):]), "`\"' ")
		for _, ch := range choices {
			cm, _ := ch.(map[string]any)
			name := strings.TrimSpace(fmt.Sprint(cm["name"]))
			if strings.EqualFold(name, want) || (want != "" && strings.Contains(strings.ToLower(name), strings.ToLower(want))) {
				return name, ""
			}
		}
	}
	prose.WriteString("")
	return "", ""
}

func appendFeedback(feedback any, extra string) string {
	b, _ := json.Marshal(feedback)
	return strings.TrimSpace(string(b)) + "\n" + extra
}

// chooseVisibleOption maps a model reply onto one of the visible options.
func chooseVisibleOption(out map[string]any, ex qureo.PageExercise) string {
	if opt := strings.TrimSpace(agentStr(out, "option")); opt != "" {
		for _, ch := range ex.Choices {
			if strings.EqualFold(strings.TrimSpace(ch.Name), opt) {
				return ch.Name
			}
		}
	}
	return ""
}

func agentStr(v map[string]any, k string) string {
	s, _ := v[k].(string)
	return s
}

func agentMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func agentNum(v map[string]any, k string, def float64) float64 {
	if f, ok := v[k].(float64); ok {
		return f
	}
	return def
}

// compactLike drops blank lines from a solution when the exercise's own program has none: the platform compares the
// program's layout as well as its output (live: an extra blank line got "let's review the code"). Programs with
// triple-quoted strings are left untouched.
func compactLike(code, starter string) string {
	if strings.Contains(starter, "\n\n") || strings.Contains(code, `"""`) || strings.Contains(code, "'''") {
		return code
	}
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(code, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}
