package planner

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
)

// Verify describes how a step's outcome is checked.
type Verify struct {
	Kind   string         `json:"kind"` // none|exit_zero|valid|non_empty|has_results|page_loaded|expect|written|answer
	Params map[string]any `json:"params,omitempty"`
}

// PlanStep is one typed step. Args may reference earlier outputs via From: {"arg": "ref.key"}.
type PlanStep struct {
	Ref      string            `json:"ref"`
	Tool     string            `json:"tool"`
	Args     map[string]any    `json:"args"`
	From     map[string]string `json:"from,omitempty"`
	Purpose  string            `json:"purpose"`
	Verify   Verify            `json:"verify"`
	Optional bool              `json:"optional,omitempty"`
	// Status/attempt bookkeeping lives in the checkpoint, keyed by index.
}

// Plan is the PLAN stage output.
type Plan struct {
	Strategy string     `json:"strategy"`
	Summary  string     `json:"summary"` // concise decision summary (no hidden reasoning)
	Steps    []PlanStep `json:"steps"`
}

// IndependentTests enables the spec-derived independent test stage (disable only for A/B evaluation).
var IndependentTests = os.Getenv("APEX_DISABLE_INDEPENDENT_TESTS") != "1"

// runnable languages can be executed in the sandbox.
var runnable = map[string]bool{"python": true, "javascript": true, "typescript": true, "bash": true, "c": true, "cpp": true, "go": true, "dart": true, "sql": true}

// IsRunnable reports whether code in the language can be executed.
func IsRunnable(lang string) bool { return runnable[lang] }

// Build produces the initial plan for an understanding. LLM-backed steps (llm.*) are tools registered by the agent.
func Build(u *Understanding) *Plan {
	p := &Plan{}
	add := func(s PlanStep) { p.Steps = append(p.Steps, s) }
	switch u.Intent {
	case IntentGreeting:
		p.Strategy, p.Summary = "respond", "Greeting: reply directly, no tools needed."
		add(PlanStep{Ref: "answer", Tool: "answer.compose", Args: map[string]any{"kind": "greeting"}, Purpose: "reply", Verify: Verify{Kind: "answer"}})

	case IntentCodeProject:
		p.Strategy = "inspect-plan-edit-verify"
		p.Summary = "Inspect the project, run the baseline tests, retrieve relevant files, propose minimal search/replace edits, preview diffs, apply with a rollback point, run the project's tests, repair only from real failures."
		ws := u.Workspace
		add(PlanStep{Ref: "ws", Tool: "workspace.inspect", Args: map[string]any{"path": ws}, Purpose: "understand the project", Verify: Verify{Kind: "none"}})
		add(PlanStep{Ref: "base", Tool: "workspace.test", Args: map[string]any{"path": ws, "phase": "baseline"}, Purpose: "baseline build/tests before editing", Verify: Verify{Kind: "none"}, Optional: true})
		add(PlanStep{Ref: "ctx", Tool: "workspace.context", Args: map[string]any{"path": ws, "query": u.Query}, Purpose: "read the relevant files", Verify: Verify{Kind: "none"}})
		add(PlanStep{Ref: "gen", Tool: "llm.project_edit", Args: map[string]any{"request": u.Query}, From: map[string]string{"info": "ws.info", "files": "ctx.files", "baseline": "base.run"},
			Purpose: "plan and write minimal edits", Verify: Verify{Kind: "non_empty", Params: map[string]any{"key": "edits"}}})
		add(PlanStep{Ref: "prev", Tool: "workspace.preview", Args: map[string]any{"path": ws}, From: map[string]string{"edits": "gen.edits"}, Purpose: "validate paths and show the diff", Verify: Verify{Kind: "none"}})
		add(PlanStep{Ref: "apply", Tool: "workspace.apply", Args: map[string]any{}, From: map[string]string{"changeset_id": "prev.changeset_id"}, Purpose: "apply with a rollback point", Verify: Verify{Kind: "none"}})
		add(PlanStep{Ref: "test", Tool: "workspace.test", Args: map[string]any{"path": ws, "phase": "verify"}, From: map[string]string{"after": "apply.changeset_id"},
			Purpose: "run the project's tests after the change", Verify: Verify{Kind: "exit_zero"}})
		add(PlanStep{Ref: "answer", Tool: "answer.compose", Args: map[string]any{"kind": "project"}, Purpose: "report changed files, diffs and test results", Verify: Verify{Kind: "answer"}})

	case IntentQureo:
		p.Strategy, p.Summary = qureoPlan(u, add)

	case IntentCodeValidate:
		p.Strategy, p.Summary = "validate", fmt.Sprintf("Validate %s code statically; no execution.", nz(u.Language, "the"))
		add(PlanStep{Ref: "val", Tool: "code.validate", Args: map[string]any{"language": nz(u.Language, "python"), "code": u.Code}, Purpose: "syntax validation", Verify: Verify{Kind: "none"}})
		add(PlanStep{Ref: "answer", Tool: "answer.compose", Args: map[string]any{"kind": "validation"}, Purpose: "report validation result", Verify: Verify{Kind: "answer"}})

	case IntentCodeRun:
		lang := nz(u.Language, "python")
		p.Strategy, p.Summary = "execute", fmt.Sprintf("Validate then run the %s code in the sandbox; report actual output.", lang)
		add(PlanStep{Ref: "val", Tool: "code.validate", Args: map[string]any{"language": lang, "code": u.Code}, Purpose: "validate before running", Verify: Verify{Kind: "none"}})
		add(PlanStep{Ref: "run", Tool: "code.run", Args: map[string]any{"language": lang, "code": u.Code, "stdin": u.Stdin}, Purpose: "execute in sandbox", Verify: Verify{Kind: "none"}})
		add(PlanStep{Ref: "answer", Tool: "answer.compose", Args: map[string]any{"kind": "run"}, Purpose: "report real output", Verify: Verify{Kind: "answer"}})

	case IntentCodeGenerate:
		lang := nz(u.Language, "python")
		p.Strategy = "generate-test-repair"
		p.Summary = fmt.Sprintf("Check memory for a verified %s solution; otherwise generate code, validate, run self-tests in the sandbox, repair on failure (bounded).", lang)
		add(PlanStep{Ref: "mem", Tool: "memory.lookup", Args: map[string]any{"category": lang, "input": u.Query}, Purpose: "reuse verified solution if one exists", Verify: Verify{Kind: "none"}})
		add(PlanStep{Ref: "gen", Tool: "llm.code", Args: map[string]any{"language": lang, "request": u.Query, "normalized": u.Normalized}, From: map[string]string{"memory": "mem.match"},
			Purpose: "generate code with self-tests", Verify: Verify{Kind: "non_empty", Params: map[string]any{"key": "code"}}})
		if runnable[lang] {
			add(PlanStep{Ref: "run", Tool: "code.run", Args: map[string]any{"language": lang}, From: map[string]string{"code": "gen.code"}, Purpose: "run the program's self-tests", Verify: Verify{Kind: "exit_zero"}})
			if (lang == "python" || lang == "javascript") && IndependentTests {
				// Independent edge-case tests written from the specification + signatures only (not the implementation).
				add(PlanStep{Ref: "gen", Tool: "llm.tests", Args: map[string]any{"language": lang, "request": u.Query, "normalized": u.Normalized}, From: map[string]string{"code": "gen.code", "from_memory": "gen.from_memory", "match_type": "gen.match_type"},
					Purpose: "write independent edge/boundary/negative tests from the specification", Verify: Verify{Kind: "non_empty", Params: map[string]any{"key": "tests"}}, Optional: true})
				add(PlanStep{Ref: "run_ind", Tool: "code.run", Args: map[string]any{"language": lang, "require_append": true}, From: map[string]string{"code": "gen.code", "append": "gen.tests"},
					Purpose: "run independent tests against the program", Verify: Verify{Kind: "exit_zero"}, Optional: true})
			}
		} else {
			add(PlanStep{Ref: "val", Tool: "code.validate", Args: map[string]any{"language": lang}, From: map[string]string{"code": "gen.code"}, Purpose: "validate generated code", Verify: Verify{Kind: "valid"}})
		}
		add(PlanStep{Ref: "answer", Tool: "answer.compose", Args: map[string]any{"kind": "code"}, Purpose: "present code with honest test status", Verify: Verify{Kind: "answer"}})

	case IntentCodeDebug:
		lang := nz(u.Language, "python")
		p.Strategy = "reproduce-fix-verify"
		p.Summary = "Reproduce the failure in the sandbox, propose a fix, then re-run to verify the fix."
		if u.Code != "" && runnable[lang] {
			add(PlanStep{Ref: "repro", Tool: "code.run", Args: map[string]any{"language": lang, "code": u.Code, "stdin": u.Stdin}, Purpose: "reproduce the failure", Verify: Verify{Kind: "none"}})
		}
		add(PlanStep{Ref: "gen", Tool: "llm.fix", Args: map[string]any{"language": lang, "code": u.Code, "request": u.Query, "error": u.ErrorText},
			From: map[string]string{"run_result": "repro.run"}, Purpose: "diagnose and fix", Verify: Verify{Kind: "non_empty", Params: map[string]any{"key": "code"}}})
		if u.Code != "" && runnable[lang] {
			add(PlanStep{Ref: "run", Tool: "code.run", Args: map[string]any{"language": lang, "stdin": u.Stdin}, From: map[string]string{"code": "gen.code"}, Purpose: "verify the fix", Verify: Verify{Kind: "exit_zero"}})
		}
		add(PlanStep{Ref: "answer", Tool: "answer.compose", Args: map[string]any{"kind": "code"}, Purpose: "explain root cause and verified fix", Verify: Verify{Kind: "answer"}})

	case IntentCodeExplain:
		lang := nz(u.Language, "python")
		p.Strategy = "analyse"
		p.Summary = fmt.Sprintf("Validate the code, then produce a %s grounded in the validation result.", nz(u.SubType, "explanation"))
		if u.Code != "" {
			add(PlanStep{Ref: "val", Tool: "code.validate", Args: map[string]any{"language": lang, "code": u.Code}, Purpose: "ground the analysis in a real syntax check", Verify: Verify{Kind: "none"}, Optional: true})
		}
		add(PlanStep{Ref: "gen", Tool: "llm.answer", Args: map[string]any{"mode": nz(u.SubType, "explain"), "request": u.Query, "code": u.Code, "language": lang},
			From: map[string]string{"validation": "val.validation"}, Purpose: "analyse code", Verify: Verify{Kind: "non_empty", Params: map[string]any{"key": "text"}}})
		if (u.SubType == "tests" || u.SubType == "refactor" || u.SubType == "performance") && runnable[lang] && u.Code != "" {
			purpose := "run the generated tests"
			if u.SubType != "tests" {
				purpose = "verify unchanged behaviour (differential test against the original) and measure"
			}
			add(PlanStep{Ref: "run", Tool: "code.run", Args: map[string]any{"language": lang}, From: map[string]string{"code": "gen.code"}, Purpose: purpose, Verify: Verify{Kind: "exit_zero"}, Optional: true})
		}
		add(PlanStep{Ref: "answer", Tool: "answer.compose", Args: map[string]any{"kind": "analysis"}, Purpose: "deliver analysis", Verify: Verify{Kind: "answer"}})

	case IntentResearch:
		p.Strategy = "search-read-cite"
		p.Summary = "Check memory, search the web (official docs first), read top sources, answer with citations; distinguish confirmed facts from assumptions."
		add(PlanStep{Ref: "mem", Tool: "memory.search", Args: map[string]any{"query": u.Query, "limit": 5.0}, Purpose: "check stored knowledge", Verify: Verify{Kind: "none"}, Optional: true})
		add(PlanStep{Ref: "search", Tool: "research.gather", Args: map[string]any{"query": u.Query, "k": 3.0}, Purpose: "search and read sources", Verify: Verify{Kind: "has_results"}})
		add(PlanStep{Ref: "gen", Tool: "llm.summarize", Args: map[string]any{"question": u.Query}, From: map[string]string{"gathered": "search.gathered"}, Purpose: "synthesise cited answer", Verify: Verify{Kind: "non_empty", Params: map[string]any{"key": "text"}}})
		add(PlanStep{Ref: "answer", Tool: "answer.compose", Args: map[string]any{"kind": "research"}, Purpose: "deliver cited answer", Verify: Verify{Kind: "answer"}})

	case IntentBrowse:
		if u.Qureo && u.StartCurrent {
			p.Strategy = "qureo-evidence-first"
			p.Summary = "Observe the current visible QUREO page, retrieve only collected curriculum evidence, and answer from that evidence. No hidden state, automatic submission, or generic autopilot is used."
			add(PlanStep{Ref: "obs", Tool: "browser.observe", Args: map[string]any{"mode": "full", "max_text": 20000.0, "focus": u.Objective}, Purpose: "observe visible QUREO lesson and exercise", Verify: Verify{Kind: "none"}})
			// browser.observe returns its full visible state under "page".
			add(PlanStep{Ref: "ctx", Tool: "qureo.current_context", Args: map[string]any{}, From: map[string]string{"url": "obs.page.url", "title": "obs.page.title", "text": "obs.page.text"}, Purpose: "retrieve matched collected lesson context", Verify: Verify{Kind: "none"}})
			add(PlanStep{Ref: "search", Tool: "qureo.search_curriculum", Args: map[string]any{"query": u.Objective, "limit": 8.0}, Purpose: "retrieve relevant curriculum evidence", Verify: Verify{Kind: "none"}, Optional: true})
			add(PlanStep{Ref: "gen", Tool: "llm.answer", Args: map[string]any{"mode": "browse", "request": u.Objective}, From: map[string]string{"visible_page": "obs", "curriculum_context": "ctx", "curriculum_search": "search.results"}, Purpose: "explain only from visible and retrieved evidence", Verify: Verify{Kind: "non_empty", Params: map[string]any{"key": "text"}}})
			add(PlanStep{Ref: "answer", Tool: "answer.compose", Args: map[string]any{"kind": "qureo_evidence"}, Purpose: "report evidence-grounded answer", Verify: Verify{Kind: "answer"}})
			break
		}
		if u.Autonomous {
			p.Strategy = "autonomous-browse"
			start := first(u.URLs)
			where := start
			if u.StartCurrent {
				where = "the current page"
			}
			p.Summary = fmt.Sprintf("Autonomously browse from %s: observe → decide (deterministic first, model only when ambiguous) → act → verify each transition, until the objective is met; then answer from collected evidence.", where)
			args := map[string]any{"objective": u.Objective}
			if start != "" && !u.StartCurrent {
				args["start_url"] = start
			}
			add(PlanStep{Ref: "auto", Tool: "browser.autopilot", Args: args, Purpose: "achieve the browsing objective", Verify: Verify{Kind: "autopilot"}})
			add(PlanStep{Ref: "gen", Tool: "llm.answer", Args: map[string]any{"mode": "browse", "request": u.Objective}, From: map[string]string{"evidence": "auto.evidence"},
				Purpose: "answer from collected page evidence", Verify: Verify{Kind: "non_empty", Params: map[string]any{"key": "text"}}, Optional: true})
			add(PlanStep{Ref: "answer", Tool: "answer.compose", Args: map[string]any{"kind": "browse_auto"}, Purpose: "report trajectory, evidence and answer", Verify: Verify{Kind: "answer"}})
			break
		}
		p.Strategy = "navigate-observe-act-verify"
		p.Summary = fmt.Sprintf("Open %s, observe visible state, perform %d requested interaction(s) with verification, then report.", first(u.URLs), len(u.Actions))
		add(PlanStep{Ref: "nav", Tool: "browser.navigate", Args: map[string]any{"url": first(u.URLs)}, Purpose: "open page", Verify: Verify{Kind: "page_loaded"}})
		add(PlanStep{Ref: "obs0", Tool: "browser.observe", Args: map[string]any{"mode": "full"}, Purpose: "understand the page", Verify: Verify{Kind: "none"}})
		for i, a := range u.Actions {
			args := map[string]any{"action": a.Action}
			if a.Target != nil {
				args["target"] = a.Target
			}
			if a.Value != "" {
				args["value"] = a.Value
			}
			if a.Expect != nil {
				args["expect"] = a.Expect
			}
			add(PlanStep{Ref: fmt.Sprintf("act%d", i+1), Tool: "browser.act", Args: args, Purpose: fmt.Sprintf("%s %v", a.Action, a.Target), Verify: Verify{Kind: "expect"}})
		}
		if len(u.Actions) > 0 {
			add(PlanStep{Ref: "obs1", Tool: "browser.observe", Args: map[string]any{"mode": "incremental"}, Purpose: "verify resulting state", Verify: Verify{Kind: "none"}})
		}
		add(PlanStep{Ref: "answer", Tool: "answer.compose", Args: map[string]any{"kind": "browse"}, Purpose: "report page state and outcomes", Verify: Verify{Kind: "answer"}})

	case IntentMemory:
		p.Strategy, p.Summary = "recall", "Search persistent memory and report matches with their verification status."
		add(PlanStep{Ref: "mem", Tool: "memory.search", Args: map[string]any{"query": u.Query, "limit": 8.0}, Purpose: "search memory", Verify: Verify{Kind: "none"}})
		add(PlanStep{Ref: "answer", Tool: "answer.compose", Args: map[string]any{"kind": "memory"}, Purpose: "report", Verify: Verify{Kind: "answer"}})

	default:
		p.Strategy, p.Summary = "answer", "Answer directly with the best available model; use memory for context."
		add(PlanStep{Ref: "mem", Tool: "memory.search", Args: map[string]any{"query": u.Query, "limit": 3.0}, Purpose: "context from memory", Verify: Verify{Kind: "none"}, Optional: true})
		add(PlanStep{Ref: "gen", Tool: "llm.answer", Args: map[string]any{"mode": nz(u.SubType, "general"), "request": u.Query}, From: map[string]string{"memory": "mem.hits"},
			Purpose: "answer", Verify: Verify{Kind: "non_empty", Params: map[string]any{"key": "text"}}})
		add(PlanStep{Ref: "answer", Tool: "answer.compose", Args: map[string]any{"kind": "general"}, Purpose: "deliver", Verify: Verify{Kind: "answer"}})
	}
	return p
}

func nz(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func first(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

// ActionFingerprint identifies a tool call (tool + canonical args) to avoid repeating identical failed actions.
func ActionFingerprint(tool string, args map[string]any) string {
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	sb.WriteString(tool)
	for _, k := range keys {
		b, _ := json.Marshal(args[k])
		sb.WriteString("|" + k + "=" + string(b))
	}
	h := sha256.Sum256([]byte(sb.String()))
	return hex.EncodeToString(h[:12])
}
