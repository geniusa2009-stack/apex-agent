package tools

// Browser-service mocks for QUREO mode: editor detection, code entry, the run action, a success result, an error
// result, and the refusal to run a candidate that was not verified. Everything here is a fake HTTP service: no
// real browser, platform or model is involved.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/apex-agent/apex/internal/browser"
	"github.com/apex-agent/apex/internal/execution"
	"github.com/apex-agent/apex/internal/qureo"
)

// fakeBrowser is a scripted browser service. Each request is recorded, and /v1/observe returns pages in order.
type fakeBrowser struct {
	mu                sync.Mutex
	requests          []map[string]any
	pages             []map[string]any
	editor            map[string]any
	acts              int
	failAct           string // when set, /v1/act fails with this code
	multiLineCollapse bool
	lockedOnce        bool             // the editor is locked until the page's reset control is pressed
	sections          []map[string]any // /v1/section responses, consumed in order (last one repeats)
	navOutcome        string           // /v1/nav interact outcome (default "completed")
	srv               *httptest.Server
}

func newFakeBrowser(t *testing.T, pages ...map[string]any) *fakeBrowser {
	f := &fakeBrowser{pages: pages}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var in map[string]any
		_ = json.Unmarshal(body, &in)
		f.mu.Lock()
		in["_path"] = r.URL.Path
		f.requests = append(f.requests, in)
		f.mu.Unlock()
		switch r.URL.Path {
		case "/v1/observe":
			f.mu.Lock()
			page := map[string]any{"url": "https://me-tp.qureo.education/lesson/1", "title": "Loops", "text": "", "controls": []any{}, "editors": []any{}}
			if len(f.pages) > 0 {
				page = f.pages[0]
				if len(f.pages) > 1 {
					f.pages = f.pages[1:]
				}
			}
			f.mu.Unlock()
			writeJSON(w, map[string]any{"mode": "full", "page": page})
		case "/v1/editor":
			f.mu.Lock()
			ed := f.editor
			collapse := f.multiLineCollapse
			f.mu.Unlock()
			if f.lockedOnce && in["op"] == "set" {
				f.lockedOnce = false
				writeJSON(w, map[string]any{"editor": map[string]any{"type": "ace", "index": float64(0)}, "verified": false,
					"locked": true, "strategy": "none", "attempts": []any{"locked: editor is read-only"}, "read_method": "ace#getReadOnly"})
				return
			}
			if collapse && strings.Contains(fmt.Sprint(in["code"]), "\n") {
				writeJSON(w, map[string]any{"editor": map[string]any{"type": "textarea", "index": float64(0)}, "verified": false, "strategy": "fill",
					"attempts": []any{"fill: mismatch"}, "read_method": "inputValue"})
				return
			}
			if ed == nil {
				ed = map[string]any{"type": "monaco", "index": float64(0), "verified": true, "strategy": "clipboard-paste", "read_method": "monaco.editor#getValue",
					"code_hash": qureo.CodeHash(fmt.Sprint(in["code"]))}
			}
			writeJSON(w, ed)
		case "/v1/section":
			f.mu.Lock()
			sec := map[string]any{"found": true, "url": "https://me-tp.qureo.education/lesson/1", "title": "Practice", "text": "",
				"controls": []any{}, "editor": map[string]any{"index": float64(0), "type": "ace", "text": "", "locked": false, "value_source": "ace#getValue"}}
			if len(f.sections) > 0 {
				sec = f.sections[0]
				if len(f.sections) > 1 {
					f.sections = f.sections[1:]
				}
			}
			f.mu.Unlock()
			writeJSON(w, sec)
		case "/v1/act":
			f.mu.Lock()
			f.acts++
			fail := f.failAct
			f.mu.Unlock()
			if fail != "" {
				f.mu.Lock()
				f.failAct = ""
				f.mu.Unlock()
				writeStatus(w, 404, map[string]any{"code": fail, "message": "no matching element"})
				return
			}
			writeJSON(w, map[string]any{"ok": true, "locator": "role=radio[name=\"42\"]"})
		case "/v1/visual":
			writeJSON(w, map[string]any{"matches": []any{}})
		case "/v1/nav":
			o := f.navOutcome
			if o == "" {
				o = "completed"
			}
			writeJSON(w, map[string]any{"outcome": o, "reason": "fake navigation engine"})
		default:
			writeStatus(w, 404, map[string]any{"code": "not_found", "message": "unknown route"})
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func writeStatus(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeBrowser) lastRequest(path string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.requests) - 1; i >= 0; i-- {
		if f.requests[i]["_path"] == path {
			return f.requests[i]
		}
	}
	return nil
}

func (f *fakeBrowser) count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.requests {
		if r["_path"] == path {
			n++
		}
	}
	return n
}

// qureoRegistry builds a registry with the QUREO tools against the fake services.
func qureoRegistry(t *testing.T, fb *fakeBrowser, q *qureo.Client) *Registry {
	t.Helper()
	r := NewRegistry(nil, nil, nil, nil)
	RegisterBuiltins(r, Deps{Browser: browser.New(fb.srv.URL), Qureo: q})
	return r
}

func TestQureoFillAdaptsToASingleLineEditor(t *testing.T) {
	// The page answers the press with visible output, so exactly one press is expected.
	ready := map[string]any{"url": "https://me-tp.qureo.education/lesson/1", "title": "Loops", "text": "Print it", "controls": []any{map[string]any{"role": "button", "name": "Run"}},
		"editors": []any{map[string]any{"type": "textarea", "index": float64(0)}}}
	ran := map[string]any{"url": "https://me-tp.qureo.education/lesson/1", "title": "Loops", "text": "Print it\n10\nتمت طباعة \"10\".", "controls": []any{map[string]any{"role": "button", "name": "Run"}},
		"editors": []any{map[string]any{"type": "textarea", "index": float64(0)}}}
	fb := newFakeBrowser(t, ready, ran)
	// This page keeps exactly one line: a multi-line fill is rejected, a single-line program verifies.
	fb.editor = nil
	fb.multiLineCollapse = true
	sb := &execution.Sandbox{Python: "python3", Dir: "../../python"}
	r := NewRegistry(nil, nil, nil, nil)
	RegisterBuiltins(r, Deps{Browser: browser.New(fb.srv.URL), Sandbox: sb})
	code := "apples = 2\napples += 8\nprint(apples)"
	out, err := r.Execute(context.Background(), "qureo.fill_editor", &Call{Args: map[string]any{"code": code, "editor": map[string]any{"type": "textarea"}, "kind": "code", "language": "python"}})
	if err != nil {
		t.Fatalf("fill_editor: %v", err)
	}
	if out["verified"] != true || out["adapted_single_line"] != true {
		t.Fatalf("fill output = %+v", out)
	}
	if out["adapted_code"] != "apples = 2; apples += 8; print(apples)" {
		t.Fatalf("adapted code = %v", out["adapted_code"])
	}
	// The run uses the adapted program's hash and presses the control once.
	run, err := r.Execute(context.Background(), "qureo.run", &Call{Args: map[string]any{"code": code, "kind": "code",
		"editor_check": out, "control": map[string]any{"role": "button", "name": "Run", "kind": "run"}, "timeout_s": 3.0}})
	if err != nil {
		t.Fatalf("run after adaptation: %v", err)
	}
	if run["code_hash"] != qureo.CodeHash("apples = 2; apples += 8; print(apples)") {
		t.Fatalf("run hash = %v, want the adapted program's hash", run["code_hash"])
	}
	if fb.acts != 1 {
		t.Fatalf("run control pressed %d times, want 1", fb.acts)
	}
}

func TestQureoSingleLineJoinRefusesBlocks(t *testing.T) {
	for _, code := range []string{
		"if x:\n    print(x)",
		"def f(a):\n    return a",
		"# note\nprint(1)",
		"print(1)",
	} {
		if joined, ok := singleLineJoin(code); ok {
			t.Errorf("singleLineJoin(%q) = %q, want refusal", code, joined)
		}
	}
	if joined, ok := singleLineJoin("a = 1\nb = 2"); !ok || joined != "a = 1; b = 2" {
		t.Errorf("straight-line join = %q ok=%v", joined, ok)
	}
}

func exercisePayload(statement, language string, controls []any, choices []any) map[string]any {
	return map[string]any{"is_exercise": true, "reason": "visible code editor", "url": "https://me-tp.qureo.education/lesson/1", "title": "Loops",
		"statement": statement, "examples": []any{}, "language": language, "exercise_type": "print", "editor": map[string]any{"type": "monaco", "index": float64(0)},
		"run_control": map[string]any{"role": "button", "name": "Run", "kind": "run"}, "candidates": controls, "choices": choices,
		"fingerprint": qureo.ExerciseFingerprint("print", statement)}
}

func TestQureoReadExerciseDetectsEditorAndStarterCode(t *testing.T) {
	fb := newFakeBrowser(t, map[string]any{"url": "https://me-tp.qureo.education/lesson/1", "title": "Loops",
		"text": "Write a program that prints \"Hi\"\nRun", "controls": []any{map[string]any{"role": "button", "name": "Run"}},
		"editors": []any{map[string]any{"type": "monaco", "index": float64(0), "name": "Code editor"}}})
	fb.editor = map[string]any{"editor": map[string]any{"type": "monaco", "index": float64(0)}, "text": "print(\"starter\")\n", "method": "monaco.editor#getValue"}
	r := qureoRegistry(t, fb, nil)

	out, err := r.Execute(context.Background(), "qureo.read_exercise", &Call{Args: map[string]any{"hint_language": "python"}})
	if err != nil {
		t.Fatalf("read_exercise: %v", err)
	}
	ex, _ := out["exercise"].(map[string]any)
	if ex["is_exercise"] != true || ex["language"] != "python" {
		t.Fatalf("exercise = %+v", ex)
	}
	if got := fmt.Sprint(ex["starter_code"]); !strings.Contains(got, "print(\"starter\")") {
		t.Errorf("starter code = %q", got)
	}
	if rc, _ := ex["run_control"].(map[string]any); rc["kind"] != "run" {
		t.Errorf("run control = %+v", ex["run_control"])
	}
	if fb.lastRequest("/v1/editor")["op"] != "read" {
		t.Error("the starter code must be read from the editor, not guessed")
	}
}

func TestQureoFillEditorEntersCodeThroughTheEditor(t *testing.T) {
	fb := newFakeBrowser(t)
	r := qureoRegistry(t, fb, nil)
	code := "print(\"Hi\")"
	out, err := r.Execute(context.Background(), "qureo.fill_editor", &Call{Args: map[string]any{"code": code,
		"editor": map[string]any{"type": "monaco", "index": float64(0)}, "kind": "code"}})
	if err != nil {
		t.Fatalf("fill_editor: %v", err)
	}
	if out["verified"] != true || out["code_hash"] != qureo.CodeHash(code) {
		t.Fatalf("fill output = %+v", out)
	}
	req := fb.lastRequest("/v1/editor")
	if req["op"] != "set" || req["code"] != code {
		t.Fatalf("editor request = %+v", req)
	}
	if ed, _ := req["editor"].(map[string]any); ed["type"] != "monaco" {
		t.Errorf("the detected editor must be targeted: %+v", req["editor"])
	}
}

func TestQureoFillEditorSelectsVisibleOption(t *testing.T) {
	before := map[string]any{"url": "https://me-tp.qureo.education/quiz/2", "title": "Quiz", "text": "What is 6 * 7?",
		"controls": []any{map[string]any{"role": "radio", "name": "42"}, map[string]any{"role": "radio", "name": "36"}}, "editors": []any{}}
	after := map[string]any{"url": "https://me-tp.qureo.education/quiz/2", "title": "Quiz", "text": "What is 6 * 7?",
		"controls": []any{map[string]any{"role": "radio", "name": "42", "checked": true}, map[string]any{"role": "radio", "name": "36"}}, "editors": []any{}}
	fb := newFakeBrowser(t, before, after)
	r := qureoRegistry(t, fb, nil)
	out, err := r.Execute(context.Background(), "qureo.fill_editor", &Call{Args: map[string]any{"code": "42", "kind": "choice"}})
	if err != nil {
		t.Fatalf("fill_editor choice: %v", err)
	}
	if out["verified"] != true || out["selection_hash"] != qureo.CodeHash("choice:42") {
		t.Fatalf("choice output = %+v", out)
	}
	// selected through the navigation engine (label click for drawn radios, verified on the input itself)
	nav := fb.lastRequest("/v1/nav")
	if nav["action"] != "check" {
		t.Errorf("the option must be selected through a normal input action: %+v", nav)
	}
	if target, _ := nav["target"].(map[string]any); target["name"] != "42" || target["role"] != "radio" {
		t.Errorf("wrong option target: %+v", nav["target"])
	}
	if fb.count("/v1/act") != 0 {
		t.Errorf("no fallback action when the engine selected the option")
	}
}

func TestQureoFillEditorFallsBackToClickForNonCheckboxOptions(t *testing.T) {
	after := map[string]any{"url": "https://me-tp.qureo.education/quiz/2", "title": "Quiz", "text": "Pick one",
		"controls": []any{map[string]any{"role": "radio", "name": "B", "checked": true}}, "editors": []any{}}
	fb := newFakeBrowser(t, after, after)
	fb.navOutcome = "not_found" // the engine finds no radio named B: the generic action is the fallback
	fb.failAct = "not_found"
	r := qureoRegistry(t, fb, nil)
	if _, err := r.Execute(context.Background(), "qureo.fill_editor", &Call{Args: map[string]any{"code": "B", "kind": "choice"}}); err != nil {
		t.Fatalf("fill_editor must fall back to a click: %v", err)
	}
	if fb.count("/v1/act") != 2 {
		t.Fatalf("expected a check attempt then a click, got %d act calls", fb.count("/v1/act"))
	}
}

func TestQureoRunRefusesUnverifiedEditor(t *testing.T) {
	fb := newFakeBrowser(t)
	r := qureoRegistry(t, fb, nil)
	code := "print(1)"
	// The gate: nothing was verified in the editor for this code, so the platform must not be touched.
	_, err := r.Execute(context.Background(), "qureo.run", &Call{Args: map[string]any{"code": code,
		"control": map[string]any{"role": "button", "name": "Run", "kind": "run"}, "editor_check": map[string]any{"verified": false}}})
	if err == nil || !strings.Contains(err.Error(), "not verified") {
		t.Fatalf("run must refuse an unverified editor, got %v", err)
	}
	// A verified entry for different code is still refused: retry prevention.
	_, err = r.Execute(context.Background(), "qureo.run", &Call{Args: map[string]any{"code": code,
		"control":      map[string]any{"role": "button", "name": "Run", "kind": "run"},
		"editor_check": map[string]any{"verified": true, "code_hash": qureo.CodeHash("print(2)")}}})
	if err == nil {
		t.Fatal("run must refuse a hash that does not match the candidate")
	}
	if fb.count("/v1/act") != 0 {
		t.Fatal("no control may be pressed when the entry is not verified")
	}
}

func TestQureoRunSuccessResult(t *testing.T) {
	before := map[string]any{"url": "https://me-tp.qureo.education/lesson/1", "title": "Loops", "text": "Write a program that prints 7", "controls": []any{}, "editors": []any{}, "success": []any{}}
	after := map[string]any{"url": "https://me-tp.qureo.education/lesson/1", "title": "Loops", "text": "Write a program that prints 7\nCorrect! All tests passed",
		"controls": []any{}, "editors": []any{}, "success": []any{"Correct!"}}
	fb := newFakeBrowser(t, before, after, after)
	r := qureoRegistry(t, fb, nil)
	code := "print(7)"
	out, err := r.Execute(context.Background(), "qureo.run", &Call{Args: map[string]any{"code": code,
		"control":      map[string]any{"role": "button", "name": "Run", "kind": "run"},
		"editor_check": map[string]any{"verified": true, "code_hash": qureo.CodeHash(code)}, "timeout_s": 3.0}})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if out["clicked"] != true || out["code_hash"] != qureo.CodeHash(code) {
		t.Fatalf("run output = %+v", out)
	}
	if out["preliminary_verdict"] != "success" {
		t.Fatalf("preliminary verdict = %v (evidence %+v)", out["preliminary_verdict"], out["evidence"])
	}
	if fb.count("/v1/act") != 1 {
		t.Fatalf("the run control must be pressed exactly once, got %d", fb.count("/v1/act"))
	}
}

func TestQureoRunErrorResult(t *testing.T) {
	before := map[string]any{"url": "https://me-tp.qureo.education/lesson/1", "title": "Loops", "text": "Write a program that prints 7", "controls": []any{}, "editors": []any{}}
	after := map[string]any{"url": "https://me-tp.qureo.education/lesson/1", "title": "Loops", "text": "Write a program that prints 7\nSyntaxError: invalid syntax",
		"controls": []any{}, "editors": []any{}, "errors": []any{"SyntaxError: invalid syntax"}}
	fb := newFakeBrowser(t, before, after, after)
	r := qureoRegistry(t, fb, nil)
	code := "print(7"
	out, err := r.Execute(context.Background(), "qureo.run", &Call{Args: map[string]any{"code": code,
		"control":      map[string]any{"role": "button", "name": "Run", "kind": "run"},
		"editor_check": map[string]any{"verified": true, "code_hash": qureo.CodeHash(code)}, "timeout_s": 3.0}})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if out["preliminary_verdict"] != "failure" {
		t.Fatalf("preliminary verdict = %v (evidence %+v)", out["preliminary_verdict"], out["evidence"])
	}
}

func TestQureoVerifyRequiresThisExactCandidate(t *testing.T) {
	page := map[string]any{"url": "https://me-tp.qureo.education/lesson/1", "title": "Loops", "text": "Correct!", "controls": []any{}, "editors": []any{}, "success": []any{"Correct!"}}
	fb := newFakeBrowser(t, page)
	r := qureoRegistry(t, fb, nil)
	code := "print(7)"
	run := map[string]any{"clicked": true, "code_hash": qureo.CodeHash(code), "url_before": "https://me-tp.qureo.education/lesson/1", "wait_ms": 800.0,
		"evidence": map[string]any{"new_success": []any{"Correct!"}, "new_lines": []any{"Correct!"}}}
	fill := map[string]any{"verified": true, "code_hash": qureo.CodeHash(code), "strategy": "clipboard-paste", "read_method": "monaco.editor#getValue"}
	ex := exercisePayload(`Write a program that prints 7`, "python", nil, nil)

	out, err := r.Execute(context.Background(), "qureo.verify", &Call{Args: map[string]any{"code": code, "run": run, "fill": fill, "exercise": ex, "kind": "code"}})
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if out["status"] != "SOLVED" || out["record_result"] != "verified" {
		t.Fatalf("verified output = %+v", out)
	}
	// A success banner that cannot be tied to this candidate is not proof.
	staleFill := map[string]any{"verified": true, "code_hash": qureo.CodeHash("print(8)")}
	out, err = r.Execute(context.Background(), "qureo.verify", &Call{Args: map[string]any{"code": code, "run": run, "fill": staleFill, "exercise": ex, "kind": "code"}})
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if out["status"] == "SOLVED" {
		t.Fatalf("a stale editor hash must not count as proof: %+v", out)
	}
}

func TestQureoVerifyFailureAndChoice(t *testing.T) {
	page := map[string]any{"url": "https://me-tp.qureo.education/quiz/2", "title": "Quiz", "text": "Incorrect", "controls": []any{}, "editors": []any{}, "errors": []any{"Incorrect"}}
	fb := newFakeBrowser(t, page)
	r := qureoRegistry(t, fb, nil)
	ex := map[string]any{"is_exercise": true, "exercise_type": "multiple_choice", "statement": "What is 6 * 7?", "url": "https://me-tp.qureo.education/quiz/2",
		"fingerprint": qureo.ExerciseFingerprint("multiple_choice", "What is 6 * 7?"), "choices": []any{map[string]any{"name": "36"}, map[string]any{"name": "42"}}}
	sel := "36"
	fill := map[string]any{"verified": true, "selection_hash": qureo.CodeHash("choice:" + sel), "kind": "choice"}
	run := map[string]any{"selected": true, "clicked": false, "code_hash": qureo.CodeHash("choice:" + sel), "url_before": "https://me-tp.qureo.education/quiz/2",
		"evidence": map[string]any{"new_errors": []any{"Incorrect"}}}
	out, err := r.Execute(context.Background(), "qureo.verify", &Call{Args: map[string]any{"code": sel, "run": run, "fill": fill, "exercise": ex, "kind": "choice"}})
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if out["status"] != "FAILED" || out["record_result"] != "rejected" || out["kind"] != "choice" {
		t.Fatalf("choice failure output = %+v", out)
	}
	if out["fingerprint"] != ex["fingerprint"] {
		t.Errorf("the exercise fingerprint must be carried into the verdict: %v", out["fingerprint"])
	}
}

func TestQureoVerifyMatchesEchoedOutputAgainstTheVisibleExpectedResult(t *testing.T) {
	// This exercise has no pass/fail verdict: the platform echoes stdout, and the page shows the expected result.
	page := map[string]any{"url": "https://me-tp.qureo.education/chapter/511004/lecture/511004010", "title": "Practice", "text": "10\nتمت طباعة \"10\".",
		"controls": []any{}, "editors": []any{}}
	fb := newFakeBrowser(t, page)
	r := qureoRegistry(t, fb, nil)
	code := "apples = 2; apples = apples + 8; print(apples)"
	ex := map[string]any{"is_exercise": true, "exercise_type": "print", "statement": "اطبع قيمة apples", "url": "https://me-tp.qureo.education/chapter/511004/lecture/511004010",
		"fingerprint": qureo.ExerciseFingerprint("print", "اطبع قيمة apples"), "examples": []any{map[string]any{"input": "", "output": "10"}}}
	fill := map[string]any{"verified": true, "code_hash": qureo.CodeHash(code), "kind": "code"}
	run := map[string]any{"clicked": true, "code_hash": qureo.CodeHash(code), "url_before": "https://me-tp.qureo.education/chapter/511004/lecture/511004010",
		"evidence": map[string]any{"new_lines": []any{"10", "تمت طباعة \"10\"."}}}
	out, err := r.Execute(context.Background(), "qureo.verify", &Call{Args: map[string]any{"code": code, "run": run, "fill": fill, "exercise": ex, "kind": "code"}})
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if out["status"] != "SOLVED" || out["verified_by"] != "platform_output_matches_expected" {
		t.Fatalf("verify output = %+v", out)
	}
	// A different printed value is not success: the echoed output must equal the visible expected result.
	run["evidence"] = map[string]any{"new_lines": []any{"200"}}
	out, err = r.Execute(context.Background(), "qureo.verify", &Call{Args: map[string]any{"code": code, "run": run, "fill": fill, "exercise": ex, "kind": "code"}})
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if out["status"] == "SOLVED" {
		t.Fatalf("a different output must not count as success: %+v", out)
	}
}

func TestQureoRunRecoversTheControlFromTheLivePageWhenThePlanHasNone(t *testing.T) {
	page := map[string]any{"url": "https://me-tp.qureo.education/chapter/511004/lecture/511004010", "title": "Practice", "text": "",
		"controls": []any{map[string]any{"role": "button", "name": "تشغيل الكود", "kind": "run"}},
		"editors":  []any{map[string]any{"type": "ace", "index": float64(0)}}}
	fb := newFakeBrowser(t, page)
	code := "apples = 2; apples = apples + 8; print(apples)"
	fill := map[string]any{"verified": true, "code_hash": qureo.CodeHash(code), "kind": "code"}
	out, err := qureoRegistry(t, fb, nil).Execute(context.Background(), "qureo.run", &Call{Args: map[string]any{"code": code, "editor_check": fill, "kind": "code", "timeout_s": 1.0}})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if out["clicked"] != true {
		t.Fatalf("the page's run control was not pressed: %+v", out)
	}
}

func TestQureoReadExerciseWaitsForASinglePageAppToRender(t *testing.T) {
	// The navigation reports load before the app mounts the editor and statement: the first observation is a shell.
	shell := map[string]any{"url": "https://me-tp.qureo.education/chapter/511004/lecture/511004010", "title": "Practice", "text": "",
		"controls": []any{}, "editors": []any{}}
	rendered := map[string]any{"url": "https://me-tp.qureo.education/chapter/511004/lecture/511004010", "title": "Practice",
		"text":     "أنشئ برنامجا كما يلي.\n(1) أسند 2 إلى apples\n(3) اطبع قيمة apples في وحدة التحكم",
		"controls": []any{map[string]any{"role": "button", "name": "تشغيل الكود", "kind": "run"}},
		"editors":  []any{map[string]any{"type": "ace", "index": float64(0)}}}
	fb := newFakeBrowser(t, shell, rendered)
	fb.editor = map[string]any{"type": "ace", "index": float64(0), "text": "", "method": "ace#getValue"}
	r := qureoRegistry(t, fb, nil)
	out, err := r.Execute(context.Background(), "qureo.read_exercise", &Call{Args: map[string]any{}})
	if err != nil {
		t.Fatalf("read_exercise: %v", err)
	}
	ex, _ := out["exercise"].(map[string]any)
	if ex["is_exercise"] != true {
		t.Fatalf("the exercise was not read after the app rendered: %+v", out)
	}
	if fmt.Sprint(out["editors_seen"]) != "1" {
		t.Fatalf("editors_seen = %v, want the rendered editor", out["editors_seen"])
	}
	// The widget only mounts once it is scrolled into view, so the wait must scroll the page.
	scrolled := false
	for _, req := range fb.requests {
		if req["_path"] == "/v1/act" && req["action"] == "scroll" {
			scrolled = true
		}
	}
	if !scrolled {
		t.Fatalf("the page was never scrolled while waiting for the exercise: %+v", fb.requests)
	}
}

// A locked editor is reported, never "unlocked" by pressing the page's retry/reset control: on a completed exercise
// that control restarts it and erases the learner's progress.
func TestQureoFillEditorNeverPressesResetWhenTheEditorIsLocked(t *testing.T) {
	page := map[string]any{"url": "https://me-tp.qureo.education/chapter/511004/lecture/511004010", "title": "Practice", "text": "",
		"controls": []any{map[string]any{"role": "button", "name": "أعد المحاولة", "kind": "button"}},
		"editors":  []any{map[string]any{"type": "ace", "index": float64(0)}}}
	fb := newFakeBrowser(t, page)
	fb.lockedOnce = true
	r := qureoRegistry(t, fb, nil)
	out, err := r.Execute(context.Background(), "qureo.fill_editor", &Call{Args: map[string]any{"code": "apples = 2\nprint(apples)"}})
	if err != nil {
		t.Fatalf("fill_editor: %v", err)
	}
	if out["verified"] == true || out["locked"] != true || fmt.Sprint(out["locked_reason"]) == "" {
		t.Fatalf("a locked editor must be reported as locked: %+v", out)
	}
	for _, req := range fb.requests {
		if req["_path"] == "/v1/act" {
			t.Fatalf("no control may be pressed for a locked editor: %+v", req)
		}
	}
}

func TestQureoRecordRefusesWithoutVisibleVerdict(t *testing.T) {
	r := qureoRegistry(t, newFakeBrowser(t), nil)
	out, err := r.Execute(context.Background(), "qureo.record_attempt", &Call{Args: map[string]any{"check": map[string]any{"status": "ATTEMPTED"},
		"exercise": map[string]any{"statement": "q"}, "code": "print(1)", "kind": "code"}})
	if err != nil {
		t.Fatalf("record_attempt: %v", err)
	}
	if out["recorded"] != false || !strings.Contains(fmt.Sprint(out["reason"]), "no visible platform verdict") {
		t.Fatalf("record output = %+v", out)
	}
	if out["human_mastery"] != false {
		t.Error("an automated attempt is never human mastery")
	}
}

func TestQureoRecordSendsVerifiedAttemptToEngine(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer local-token" {
			t.Errorf("missing service token")
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
		if strings.Contains(strings.ToLower(string(body)), "cookie") || strings.Contains(strings.ToLower(string(body)), "password") {
			t.Error("browser secrets must never be forwarded")
		}
		writeStatus(w, 201, map[string]any{"recorded": true, "fingerprint": got["fingerprint"], "verification_result": "verified",
			"verified_solution_saved": true, "human_mastery": false})
	}))
	defer srv.Close()
	r := qureoRegistry(t, newFakeBrowser(t), qureo.New(srv.URL, "local-token"))
	code := "print(7)"
	check := map[string]any{"status": "SOLVED", "feedback": "Correct!", "fingerprint": qureo.ExerciseFingerprint("print", "Print 7"), "verdict": "success"}
	out, err := r.Execute(context.Background(), "qureo.record_attempt", &Call{TaskID: "task-1", Args: map[string]any{"check": check, "code": code, "kind": "code",
		"exercise": map[string]any{"statement": "Print 7", "exercise_type": "print", "url": "https://me-tp.qureo.education/lesson/1"},
		"provider": map[string]any{"provider": "gemini", "model": "gemini-2.5-flash"}, "strategy": "deterministic:print-literal", "duration_ms": 900.0}})
	if err != nil {
		t.Fatalf("record_attempt: %v", err)
	}
	if out["recorded"] != true || out["human_mastery"] != false {
		t.Fatalf("record output = %+v", out)
	}
	if got["verification_result"] != "verified" || got["fingerprint"] != qureo.ExerciseFingerprint("print", "Print 7") {
		t.Fatalf("engine request = %+v", got)
	}
	if got["strategy"] != "deterministic:print-literal" || got["provider"] != "gemini" {
		t.Errorf("provenance must be recorded: %+v", got)
	}
}

func TestQureoDoctrineToolReportsRulesAndSectionPolicy(t *testing.T) {
	r := qureoRegistry(t, newFakeBrowser(t), nil)
	out, err := r.Execute(context.Background(), "qureo.doctrine", &Call{Args: map[string]any{"lang": "ar"}})
	if err != nil {
		t.Fatalf("qureo.doctrine: %v", err)
	}
	rules, _ := out["rules"].([]any)
	if len(rules) < 12 || out["count"] != len(rules) {
		t.Fatalf("doctrine rules = %v (count %v)", len(rules), out["count"])
	}
	if text, _ := out["text"].(string); !strings.Contains(text, "عقيدة QUREO") {
		t.Fatalf("the Arabic doctrine text is missing: %q", text)
	}
	// A read-only example run is executed as shown, never rewritten.
	out, err = r.Execute(context.Background(), "qureo.doctrine", &Call{Args: map[string]any{"section_text": "دون تعديل البرنامج\nجرّب كتابة الكود!",
		"editor_locked": true, "run_enabled": true, "is_exercise": true}})
	if err != nil {
		t.Fatalf("qureo.doctrine policy: %v", err)
	}
	pol, _ := out["policy"].(map[string]any)
	if pol["kind"] != "readonly_example_run" || pol["action"] != "run_as_is" {
		t.Fatalf("read-only example policy = %+v", pol)
	}
}

func TestQureoRevealExampleOpensThePanelAndReadsItsResult(t *testing.T) {
	fb := newFakeBrowser(t)
	fb.sections = []map[string]any{
		{"found": true, "url": "https://me-tp.qureo.education/lesson/1", "title": "Practice", "text": "جرّب كتابة الكود!\n(1) أسند 2 إلى apples\n(3) اطبع قيمة apples\nتشغيل الكود",
			"controls": []any{map[string]any{"role": "button", "name": "مثال: النتيجة"}, map[string]any{"role": "button", "name": "تشغيل الكود"}},
			"editor":   map[string]any{"index": float64(0), "type": "ace", "text": "", "locked": false}},
		{"found": true, "url": "https://me-tp.qureo.education/lesson/1", "title": "Practice", "text": "جرّب كتابة الكود!\n(1) أسند 2 إلى apples\nمثال: النتيجة\n\n10\n\nPython",
			"controls": []any{map[string]any{"role": "button", "name": "مثال: النتيجة"}, map[string]any{"role": "button", "name": "تشغيل الكود"}},
			"editor":   map[string]any{"index": float64(0), "type": "ace", "text": "", "locked": false}},
	}
	r := qureoRegistry(t, fb, nil)
	out, err := r.Execute(context.Background(), "qureo.reveal_example", &Call{Args: map[string]any{"editor_index": 0.0}})
	if err != nil {
		t.Fatalf("reveal: %v", err)
	}
	if out["found"] != true || out["opened"] != true {
		t.Fatalf("the panel was not opened: %+v", out)
	}
	exp, _ := out["expected"].([]any)
	if len(exp) != 1 {
		t.Fatalf("expected one revealed result, got %+v", out["expected"])
	}
	if e, _ := exp[0].(map[string]any); e["output"] != "10" {
		t.Fatalf("the revealed result is wrong: %+v", e)
	}
	clicked := false
	for _, req := range fb.requests {
		if req["_path"] == "/v1/act" {
			clicked = true
			if req["scope_editor"] != float64(0) {
				t.Fatalf("the panel must be opened inside the exercise's own section: %+v", req)
			}
		}
	}
	if !clicked {
		t.Fatal("the panel control was never pressed")
	}
}

func TestQureoRevealExampleSaysSoWhenThereIsNoPanel(t *testing.T) {
	fb := newFakeBrowser(t)
	fb.sections = []map[string]any{{"found": true, "url": "u", "title": "t", "text": "جرّب كتابة الكود!\n(1) اطبع \"x\"",
		"controls": []any{map[string]any{"role": "button", "name": "تشغيل الكود"}},
		"editor":   map[string]any{"index": float64(0), "type": "ace", "text": "", "locked": false}}}
	r := qureoRegistry(t, fb, nil)
	out, err := r.Execute(context.Background(), "qureo.reveal_example", &Call{Args: map[string]any{"editor_index": 0.0}})
	if err != nil {
		t.Fatalf("reveal: %v", err)
	}
	if out["found"] != false || fmt.Sprint(out["reason"]) == "" {
		t.Fatalf("a page without a panel must say so: %+v", out)
	}
}

func TestQureoFillNeverConfirmsAResetDialog(t *testing.T) {
	dialog := map[string]any{"url": "https://me-tp.qureo.education/lesson/1", "title": "Practice", "text": "هل تريد إعادة تعيين الكود؟",
		"dialogs":  []any{map[string]any{"name": "Reset code", "text": "Reset?", "buttons": []any{"إلغاء", "إعادة تعيين"}}},
		"controls": []any{map[string]any{"role": "button", "name": "إعادة تعيين الكود"}, map[string]any{"role": "button", "name": "إعادة تعيين"}},
		"editors":  []any{map[string]any{"type": "ace", "index": float64(0)}}}
	fb := newFakeBrowser(t, dialog)
	fb.lockedOnce = true
	r := qureoRegistry(t, fb, nil)
	if _, err := r.Execute(context.Background(), "qureo.fill_editor", &Call{Args: map[string]any{"code": "print(1)"}}); err != nil {
		t.Fatalf("fill_editor: %v", err)
	}
	var actions []string
	for _, req := range fb.requests {
		if req["_path"] == "/v1/act" {
			tgt, _ := req["target"].(map[string]any)
			actions = append(actions, fmt.Sprint(tgt["name"]))
		}
	}
	if len(actions) != 0 {
		t.Fatalf("no reset or confirmation control may be pressed: %v", actions)
	}
}

func TestQureoRevealDoesNotToggleAnAlreadyOpenPanel(t *testing.T) {
	fb := newFakeBrowser(t)
	fb.sections = []map[string]any{{"found": true, "url": "u", "title": "t",
		"text":     "جرّب كتابة الكود!\n(1) اطبع قيمة apples\nمثال: النتيجة\n\n10\n\nPython",
		"controls": []any{map[string]any{"role": "button", "name": "مثال: النتيجة"}},
		"editor":   map[string]any{"index": float64(0), "type": "ace", "text": "", "locked": false}}}
	r := qureoRegistry(t, fb, nil)
	out, err := r.Execute(context.Background(), "qureo.reveal_example", &Call{Args: map[string]any{"editor_index": 0.0}})
	if err != nil {
		t.Fatalf("reveal: %v", err)
	}
	if out["found"] != true || out["opened"] != false {
		t.Fatalf("an open panel must be read, not toggled shut: %+v", out)
	}
	for _, req := range fb.requests {
		if req["_path"] == "/v1/act" {
			t.Fatalf("the panel control was pressed although it was already open: %+v", req)
		}
	}
}

func TestQureoFillBlanksFillsOnlyWhatTheShownProgramDetermines(t *testing.T) {
	fb := newFakeBrowser(t)
	filled := []string{}
	fb.sections = []map[string]any{
		{"found": true, "url": "u", "title": "t", "text": "أدخل البرنامج نفسه\nprint(3 + 4)\nتشغيل الكود",
			"controls": []any{map[string]any{"role": "button", "name": "تشغيل الكود"}},
			"blanks":   []any{map[string]any{"index": float64(0), "value": "", "placeholder": ""}},
			"editor":   map[string]any{"index": float64(0), "type": "ace", "text": "", "locked": false}},
		{"found": true, "url": "u", "title": "t", "text": "أدخل البرنامج نفسه\nprint(3 + 4)\nتشغيل الكود",
			"controls": []any{map[string]any{"role": "button", "name": "تشغيل الكود"}},
			"blanks":   []any{map[string]any{"index": float64(0), "value": "+", "placeholder": ""}},
			"editor":   map[string]any{"index": float64(0), "type": "ace", "text": "", "locked": false}},
	}
	r := qureoRegistry(t, fb, nil)
	out, err := r.Execute(context.Background(), "qureo.fill_blanks", &Call{Args: map[string]any{"editor_index": 0.0}})
	if err != nil {
		t.Fatalf("fill_blanks: %v", err)
	}
	if out["filled"] != true || out["value"] != "+" {
		t.Fatalf("the blank was not filled from the shown program: %+v", out)
	}
	for _, req := range fb.requests {
		if req["_path"] == "/v1/act" && req["action"] == "fill" {
			filled = append(filled, fmt.Sprint(req["value"]))
		}
	}
	if len(filled) != 1 || filled[0] != "+" {
		t.Fatalf("unexpected fills: %v", filled)
	}
}

func TestQureoFillBlanksRefusesToGuess(t *testing.T) {
	fb := newFakeBrowser(t)
	fb.sections = []map[string]any{{"found": true, "url": "u", "title": "t", "text": "أكمل البرنامج\nاطبع النتيجة",
		"controls": []any{map[string]any{"role": "button", "name": "تشغيل الكود"}},
		"blanks":   []any{map[string]any{"index": float64(0), "value": "", "placeholder": ""}},
		"editor":   map[string]any{"index": float64(0), "type": "ace", "text": "", "locked": false}}}
	r := qureoRegistry(t, fb, nil)
	out, err := r.Execute(context.Background(), "qureo.fill_blanks", &Call{Args: map[string]any{"editor_index": 0.0}})
	if err != nil {
		t.Fatalf("fill_blanks: %v", err)
	}
	if out["filled"] == true {
		t.Fatalf("a blank the page does not determine must never be filled: %+v", out)
	}
	for _, req := range fb.requests {
		if req["_path"] == "/v1/act" && req["action"] == "fill" {
			t.Fatalf("an action was taken on an undetermined blank: %+v", req)
		}
	}
}
