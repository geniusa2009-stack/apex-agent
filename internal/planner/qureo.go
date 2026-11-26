package planner

import (
	"regexp"
	"strings"
)

// IntentQureo is the dedicated QUREO programming-exercise mode: read the exercise on the current page, solve it,
// validate locally, enter the code in the page's editor, run it, read the platform's result and verify.
const IntentQureo = "qureo"

// qureoName matches the product name in Latin and common Arabic spellings.
var qureoName = regexp.MustCompile(`(?i)\bqureo\b|كيريو|كيوريو|كوريو`)

// qureoBare is the command on its own ("QUREO", "كيريو", "QUREO!").
var qureoBare = regexp.MustCompile(`(?i)^[\s\p{P}]*(?:qureo|كيريو|كيوريو|كوريو)(?:\s+mode)?[\s\p{P}]*$`)

// qureoAction marks a request to actually do the exercise (not only describe it).
var qureoAction = regexp.MustCompile(`(?i)\b(solve|start|run|execute|enter|type|fill|complete|finish|attempt|do|mode|submit)\b|حل|حلّ|حلها|شغل|شغّل|نفذ|نفّذ|ابدأ|ابدا|وضع|اكتب|اكمل|أكمل|جاوب`)

// IsQureoCommand reports whether text activates QUREO mode: the bare trigger, or the product name together with a
// request to solve/run/start the exercise. "Explain the exercise on the current QUREO page" alone is not a command;
// it keeps the evidence-first explanation workflow.
func IsQureoCommand(text string) bool {
	t := strings.TrimSpace(text)
	if !qureoName.MatchString(t) {
		return false
	}
	if qureoBare.MatchString(t) {
		return true
	}
	return qureoAction.MatchString(qureoName.ReplaceAllString(t, " "))
}

// qureoPlan builds the dedicated workflow. Every step calls a real module and returns evidence; the verdict comes
// only from what the platform displays after the run. The solving ladder (verified reuse → deterministic rules →
// grounded model) lives inside qureo.solve, and every candidate must pass qureo.validate before it is entered.
func qureoPlan(u *Understanding, add func(PlanStep)) (string, string) {
	if len(u.URLs) > 0 {
		add(PlanStep{Ref: "nav", Tool: "browser.navigate", Args: map[string]any{"url": u.URLs[0], "wait_until": "load"}, Purpose: "open the exercise page", Verify: Verify{Kind: "page_loaded"}})
	}
	add(PlanStep{Ref: "obs", Tool: "browser.observe", Args: map[string]any{"mode": "full", "max_text": 20000.0, "focus": u.Objective},
		Purpose: "Observe: read the visible QUREO page state", Verify: Verify{Kind: "observed"}})
	add(PlanStep{Ref: "ctx", Tool: "qureo.current_context", Args: map[string]any{},
		From:    map[string]string{"url": "obs.page.url", "title": "obs.page.title", "text": "obs.page.text"},
		Purpose: "Retrieve matched collected curriculum context for the visible page", Verify: Verify{Kind: "none"}, Optional: true})
	add(PlanStep{Ref: "search", Tool: "qureo.search_curriculum", Args: map[string]any{"query": u.Objective, "limit": 8.0},
		Purpose: "Retrieve relevant curriculum evidence", Verify: Verify{Kind: "none"}, Optional: true})
	add(PlanStep{Ref: "ex", Tool: "qureo.read_exercise", Args: map[string]any{"hint_language": u.Language, "request": u.Query},
		Purpose: "Reading: identify the visible exercise type, instructions, editor, options and run control", Verify: Verify{Kind: "qureo_exercise"}})
	add(PlanStep{Ref: "gen", Tool: "qureo.solve", Args: map[string]any{"request": u.Query, "attempt": 0.0},
		From:    map[string]string{"exercise": "ex.exercise", "curriculum": "ctx", "search": "search"},
		Purpose: "Solving: reuse a verified solution only on an exact fingerprint+prompt match, else deterministic rules, else a grounded model", Verify: Verify{Kind: "qureo_candidate"}})
	add(QureoValidateStep())
	add(QureoFillStep())
	add(PlanStep{Ref: "exec", Tool: "qureo.run", Args: map[string]any{},
		From:    map[string]string{"code": "gen.code", "choice": "gen.choice", "kind": "gen.kind", "control": "ex.exercise.run_control", "editor_check": "fill"},
		Purpose: "Running: press the platform's visible run/check control once and wait for its visible result", Verify: Verify{Kind: "qureo_run"}})
	add(QureoVerifyStep())
	add(QureoRecordStep())
	add(PlanStep{Ref: "answer", Tool: "answer.compose", Args: map[string]any{"kind": "qureo"}, Purpose: "Report: SOLVED / ATTEMPTED / FAILED / UNVERIFIED with the evidence that proves it", Verify: Verify{Kind: "answer"}})
	return "qureo-solve", "QUREO mode: observe the visible page, retrieve curriculum evidence, identify the exercise, reuse or solve it (deterministic first, grounded model second), validate locally with Python AST, enter the code (verified by read-back), run once on the platform, read the visible result, verify and record. Success is reported only when the platform confirms it."
}

// QureoValidateStep, QureoFillStep, QureoVerifyStep and QureoRecordStep are shared by the initial plan and by repairs.
func QureoValidateStep() PlanStep {
	return PlanStep{Ref: "val", Tool: "qureo.validate", Args: map[string]any{},
		From:    map[string]string{"code": "gen.code", "language": "gen.language", "exercise": "ex.exercise", "kind": "gen.kind"},
		Purpose: "Validating: Python AST check plus the visible examples in the sandbox, before anything is entered", Verify: Verify{Kind: "qureo_validate"}}
}

func QureoFillStep() PlanStep {
	return PlanStep{Ref: "fill", Tool: "qureo.fill_editor", Args: map[string]any{},
		From:    map[string]string{"code": "gen.code", "editor": "ex.exercise.editor", "kind": "gen.kind", "choice": "gen.choice", "language": "gen.language"},
		Purpose: "Editor: enter the code in the page's editor and verify it by reading it back (or select the visible option)", Verify: Verify{Kind: "qureo_editor"}}
}

func QureoVerifyStep() PlanStep {
	return PlanStep{Ref: "check", Tool: "qureo.verify", Args: map[string]any{},
		From:    map[string]string{"code": "gen.code", "choice": "gen.choice", "kind": "gen.kind", "run": "exec", "exercise": "ex.exercise", "fill": "fill", "provider": "gen._provider"},
		Purpose: "Verifying: re-read the page and classify the platform's visible result for this exact candidate", Verify: Verify{Kind: "qureo_verdict"}}
}

func QureoRecordStep() PlanStep {
	return PlanStep{Ref: "rec", Tool: "qureo.record_attempt", Args: map[string]any{"kind": "code"},
		From: map[string]string{"check": "check", "exercise": "ex.exercise", "code": "gen.code", "choice": "gen.choice", "kind": "gen.kind",
			"duration_ms": "exec.wait_ms", "provider": "gen._provider", "strategy": "gen.strategy"},
		Purpose: "Recording: store the platform-verified outcome in QUREO and a verified solution in APEX memory (never human mastery)", Verify: Verify{Kind: "qureo_record"}, Optional: true}
}
