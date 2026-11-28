package tools

// QUREO mode tools: Reading, Validating, Editor, Running, Verifying and Recording stages. Each one calls a real
// module (browser service, sandbox, QUREO engine) and returns the evidence it saw. Solving is qureo.solve in the
// agent package. Nothing here touches answer keys, hidden state, cookies or private APIs.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/apex-agent/apex/internal/browser"
	"github.com/apex-agent/apex/internal/execution"
	"github.com/apex-agent/apex/internal/memory"
	"github.com/apex-agent/apex/internal/planner"
	"github.com/apex-agent/apex/internal/qureo"
	"github.com/apex-agent/apex/internal/security"
)

func asMap(v any) map[string]any {
	b, _ := json.Marshal(v)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

func mapArg(args map[string]any, k string) map[string]any {
	m, _ := args[k].(map[string]any)
	return m
}

// observePage returns the browser service's full PageState of the active tab.
func observePage(ctx context.Context, b *browser.Client, session string) (map[string]any, error) {
	body := map[string]any{"mode": "full", "max_text": 20000.0, "max_controls": 300.0}
	if session != "" {
		body["session"] = session
	}
	out, err := b.Do(ctx, "/v1/observe", body)
	if err != nil {
		return nil, err
	}
	page, _ := out["page"].(map[string]any)
	if page == nil {
		return nil, errors.New("browser observation returned no page")
	}
	return page, nil
}

var codeEditorName = regexp.MustCompile(`(?i)code|editor|source|program|コード|エディタ|كود|محرر`)

// chooseEditor prefers a rich code editor, then a field named like a code editor, then the first one.
func chooseEditor(page map[string]any) map[string]any {
	m, _ := chooseEditorAt(page)
	return m
}

// chooseEditorAt is chooseEditor plus the editor's position in the page's editor list (the index a section read
// takes). An editable editor always wins over a read-only one: a lesson shows its example program in a locked editor
// right above the exercise, and the exercise is the editable one (often a fill-in-the-blank block).
func chooseEditorAt(page map[string]any) (map[string]any, int) {
	eds, _ := page["editors"].([]any)
	for _, editableOnly := range []bool{true, false} {
		first, named := -1, -1
		for i, e := range eds {
			m, _ := e.(map[string]any)
			if m == nil || (editableOnly && m["locked"] == true) {
				continue
			}
			if first < 0 {
				first = i
			}
			switch m["type"] {
			case "monaco", "codemirror6", "codemirror5":
				return m, i
			}
			if named < 0 && codeEditorName.MatchString(fmt.Sprint(m["name"])) {
				named = i
			}
		}
		if named >= 0 {
			return eds[named].(map[string]any), named
		}
		if first >= 0 {
			if !editableOnly {
				// every editor is locked: in a lesson that reveals itself step by step the active one is the newest,
				// at the bottom (an example waiting to be run), not the first example on the page
				for i := len(eds) - 1; i >= 0; i-- {
					if m, _ := eds[i].(map[string]any); m != nil {
						return m, i
					}
				}
			}
			return eds[first].(map[string]any), first
		}
	}
	return nil, -1
}

func editorTarget(ed map[string]any) map[string]any {
	if ed == nil {
		return nil
	}
	t := map[string]any{"type": ed["type"]}
	if i, ok := ed["index"].(float64); ok {
		t["index"] = i
	}
	return t
}

var readsInput = regexp.MustCompile(`\binput\s*\(|sys\.stdin|readline|process\.stdin|scanf|cin\s*>>|bufio\.NewScanner|fs\.readFileSync\(\s*(0|['"]/dev/stdin)`)

func normOut(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		lines = append(lines, strings.TrimRight(l, " \t"))
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n")
}

// normValue compares printed values loosely across languages (quotes, spacing, None/null, True/true).
func normValue(s string) string {
	s = strings.TrimSpace(s)
	s = strings.NewReplacer("'", `"`, " ", "", "None", "null", "True", "true", "False", "false", "undefined", "null").Replace(s)
	return s
}

// selectionHash ties a multiple-choice selection to the option that was clicked.
func selectionHash(choice string) string {
	return qureo.CodeHash("choice:" + strings.TrimSpace(choice))
}

// singleLineJoin rewrites a simple multi-statement program as one line joined by "; ". It is only used when the
// page's editor provably keeps a single line (multi-line input collapses), and only for straight-line code: a block
// (indented body, ":" header, comment-only line) is never rewritten.
func singleLineJoin(code string) (string, bool) {
	var stmts []string
	for _, raw := range strings.Split(strings.ReplaceAll(code, "\r\n", "\n"), "\n") {
		line := strings.TrimRight(raw, " \t")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			return "", false // indented: part of a block
		}
		if strings.HasSuffix(strings.TrimSpace(line), ":") {
			return "", false // block header
		}
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			return "", false // a standalone comment line would swallow the rest
		}
		stmts = append(stmts, line)
	}
	if len(stmts) < 2 {
		return "", false
	}
	return strings.Join(stmts, "; "), true
}

// findChoiceState reports whether a visible choice with this exact name is selected/checked.
func findChoiceState(page map[string]any, name string) (found, checked bool) {
	ctrls, _ := page["controls"].([]any)
	for _, c := range ctrls {
		m, _ := c.(map[string]any)
		if strings.EqualFold(strings.TrimSpace(fmt.Sprint(m["name"])), strings.TrimSpace(name)) {
			found = true
			if m["checked"] == true {
				checked = true
			}
		}
	}
	return found, checked
}

func registerQureoMode(r *Registry, d Deps) {
	needBrowser := func() error {
		if d.Browser == nil {
			return errors.New("browser service not configured")
		}
		return nil
	}

	r.Register(&Tool{Name: "qureo.doctrine", Description: "QUREO mode, Doctrine: the unified instruction set the agent follows, each rule with where it came from, plus the policy decision for a section when one is supplied.",
		Input: Obj(nil, map[string]*Schema{"section_text": Str("visible text of one exercise section", 20000), "editor_locked": Bool("the section's editor is read-only"),
			"run_enabled": Bool("the section's run control is enabled"), "has_blanks": Bool("the section has fill-in-the-blank inputs"),
			"choices": Num("visible options", 0, 50), "is_exercise": Bool("the section is an exercise"), "lang": Str("en|ar", 8)}),
		Timeout: 10 * time.Second, Permission: security.PermRead, Idempotent: true,
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			doctrine := qureo.Doctrine()
			rules := make([]any, 0, len(doctrine))
			for _, r := range doctrine {
				rules = append(rules, map[string]any{"id": r.ID, "text": r.Text, "origin": r.Origin})
			}
			out := map[string]any{"rules": rules, "count": len(rules), "text": qureo.DoctrineText(strArg(c.Args, "lang"))}
			if txt, ok := c.Args["section_text"].(string); ok && txt != "" {
				pol := qureo.ClassifySection(txt, boolArg(c.Args, "editor_locked"), boolArg(c.Args, "run_enabled"), boolArg(c.Args, "has_blanks"),
					int(numArg(c.Args, "choices", 0)), boolArgDefault(c.Args, "is_exercise", true))
				out["policy"] = map[string]any{"kind": string(pol.Kind), "action": string(pol.Action), "reason": pol.Reason}
			}
			return out, nil
		}})

	r.Register(&Tool{Name: "qureo.read_exercise", Description: "QUREO mode, Reading: observe the current page and extract the exercise (statement, examples, constraints, language, exercise type, editor, starter code, run control, multiple-choice options). Visible content only.",
		Input: Obj(nil, map[string]*Schema{"session": Str("", 64), "hint_language": Str("language named by the user", 40), "request": Str("the user's command", 2000),
			"editor_index": Num("read only the exercise section that owns this editor", -1, 1000)}),
		Timeout: 60 * time.Second, Permission: security.PermRead, Idempotent: true,
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			if err := needBrowser(); err != nil {
				return nil, err
			}
			session := strArg(c.Args, "session")
			// A single-page app mounts the editor and the statement after the navigation reports load: keep observing
			// boundedly until the exercise is actually on screen instead of reading an empty shell.
			var page, ed map[string]any
			var ex qureo.PageExercise
			var err error
			// A page can hold several exercises: read only the section that owns the requested editor.
			scope := int(numArg(c.Args, "editor_index", -1))
			starter, readMethod := "", ""
			deadline := time.Now().Add(qureoReadSettle())
			for {
				if scope >= 0 {
					page, ed, err = readSection(ctx, d.Browser, session, scope)
				} else {
					page, err = observePage(ctx, d.Browser, session)
					if err == nil {
						var pos int
						ed, pos = chooseEditorAt(page)
						// A fill-in-the-blank block, or an exercise below a shown example, is read as its own section:
						// its blanks, its template and its own run control.
						if ed != nil && pos >= 0 && (ed["type"] == "blanks" || pos > 0) {
							if p2, e2, err2 := readSection(ctx, d.Browser, session, pos); err2 == nil {
								page, ed, scope = p2, e2, pos
							}
						}
					}
				}
				if err != nil {
					return nil, err
				}
				starter, readMethod = "", ""
				if ed != nil && ed["type"] == "blanks" {
					// the template, with each blank shown as ⟦____⟧
					starter, readMethod = fmt.Sprint(page["program"]), "static-code-with-inputs"
				} else if ed != nil {
					if rd, err := d.Browser.Do(ctx, "/v1/editor", map[string]any{"op": "read", "editor": editorTarget(ed), "session": session}); err == nil {
						starter, _ = rd["text"].(string)
						readMethod, _ = rd["method"].(string)
					}
				}
				ex = qureo.ParseExercise(page, ed, starter, strArg(c.Args, "hint_language"))
				// A conversation can hold several questions: the open one is the last, and the earlier ones (with the
				// platform's feedback on them) would mislead the solver.
				if ex.ExerciseType == "multiple_choice" {
					ex.Statement = lastQuestion(ex.Statement)
				}
				// The exercise's own example panel ("example: result"), when the section shows it, states the expected
				// output: verification can then compare the platform's printed result with it.
				if len(ex.Examples) == 0 {
					if t := strings.TrimSpace(fmt.Sprint(page["example_text"])); t != "" && t != "<nil>" {
						ex.Examples = qureo.ExamplesFromText(t)
					}
				}
				// An example that repeats one line a different number of times than the statement says is not this
				// task's expected output (live: the panel showed the lesson's range(20) result for a "100 times" task,
				// and local validation rejected the correct program because of it).
				ex.Examples = dropConflictingRepeats(ex.Statement, ex.Examples)
				// An exercise without its execution control is only half-rendered: the control mounts with the widget.
				complete := ex.IsExercise && (ex.RunControl != nil || len(ex.Choices) > 0) && qureo.StatementReady(ex)
				if complete || time.Now().After(deadline) {
					break
				}
				// The exercise widget sits below the fold and only mounts once it is scrolled into view: bring a visible
				// execution control into view, else walk the page down, so a long lesson reaches its exercise.
				act := map[string]any{"action": "scroll", "value": 800.0, "session": session}
				if tgt := runTarget(page); tgt != nil {
					act = map[string]any{"action": "scroll", "target": tgt, "session": session}
				}
				if _, err := d.Browser.Do(ctx, "/v1/act", act); err != nil {
					if ctx.Err() != nil {
						return nil, ctx.Err()
					}
				}
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(600 * time.Millisecond):
				}
			}
			visual := ""
			if ex.IsExercise && ex.RunControl == nil && len(ex.Choices) == 0 {
				// No DOM control looks like Run: fall back to on-screen text (OCR) for drawn buttons.
				for _, word := range []string{"Run", "実行", "تشغيل", "Check", "判定"} {
					v, err := d.Browser.Do(ctx, "/v1/visual", map[string]any{"op": "find_text", "text": word, "session": session})
					if err != nil {
						visual = "visual search unavailable: " + err.Error()
						break
					}
					if len(asSlice(v["matches"])) > 0 {
						ex.RunControl = &qureo.Control{Text: word, Kind: qureo.ClassifyControl(word), Source: "ocr"}
						visual = "run control found by OCR: " + word
						break
					}
				}
			}
			locked := ed != nil && ed["locked"] == true
			runEnabled := false
			if ex.RunControl != nil {
				runEnabled = controlEnabled(page, ex.RunControl.Name)
			}
			blanks := asSlice(page["blanks"])
			pol := qureo.ClassifySection(fmt.Sprint(page["text"]), locked, runEnabled, len(blanks) > 0, len(ex.Choices), ex.IsExercise)
			out := map[string]any{"exercise": asMap(ex), "url": ex.URL, "title": ex.Title, "editor_read_method": readMethod,
				"policy": map[string]any{"kind": string(pol.Kind), "action": string(pol.Action), "reason": pol.Reason}, "editor_locked": locked, "run_enabled": runEnabled, "blanks": len(blanks),
				"page_state": page["state"], "controls_seen": len(asSlice(page["controls"])), "editors_seen": len(asSlice(page["editors"])),
				"section_text": fmt.Sprint(page["text"])}
			if visual != "" {
				out["visual"] = visual
			}
			return out, nil
		}})

	// qureo.fill_blanks fills a visible fill-in-the-blank exercise, but only when the page's own example uniquely
	// determines the value: the doctrine forbids guessing a hidden answer.
	r.Register(&Tool{Name: "qureo.fill_blanks", Description: "QUREO mode, Editor: fill the exercise's visible blank inputs only when the page's own shown program uniquely determines the value.",
		Input:   Obj([]string{"editor_index"}, map[string]*Schema{"editor_index": Num("which exercise section", 0, 1000), "session": Str("", 64), "exercise": Any("exercise from qureo.read_exercise")}),
		Timeout: 60 * time.Second, Permission: security.PermBrowser, Idempotent: true,
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			if err := needBrowser(); err != nil {
				return nil, err
			}
			idx := int(numArg(c.Args, "editor_index", 0))
			session := strArg(c.Args, "session")
			page, _, err := readSection(ctx, d.Browser, session, idx)
			if err != nil {
				return nil, err
			}
			blanks := asSlice(page["blanks"])
			if len(blanks) == 0 {
				return map[string]any{"found": false, "filled": false, "reason": "this exercise shows no blank inputs"}, nil
			}
			value, source := blankValue(fmt.Sprint(page["text"]), len(blanks))
			if value == "" {
				return map[string]any{"found": true, "filled": false, "blanks": len(blanks),
					"reason": "the page's visible program does not uniquely determine the blank, so nothing was filled"}, nil
			}
			for i := 0; i < len(blanks); i++ {
				act := map[string]any{"action": "fill", "target": map[string]any{"role": "textbox", "nth": float64(i)}, "value": value, "session": session, "scope_editor": float64(idx)}
				if _, err := d.Browser.Do(ctx, "/v1/act", act); err != nil {
					return nil, fmt.Errorf("filling blank %d: %w", i+1, err)
				}
			}
			after, _, err := readSection(ctx, d.Browser, session, idx)
			if err != nil {
				return nil, err
			}
			filled := 0
			for _, raw := range asSlice(after["blanks"]) {
				b, _ := raw.(map[string]any)
				if strings.TrimSpace(fmt.Sprint(b["value"])) == value {
					filled++
				}
			}
			return map[string]any{"found": true, "filled": filled == len(blanks), "blanks": len(blanks), "value": value,
				"source": source, "verified": filled == len(blanks)}, nil
		}})

	// qureo.reveal_example opens the exercise's own example panel and reads the expected result from the page.
	// Nothing is inferred: when the panel is absent or empty, the tool says so and verification stays inconclusive.
	r.Register(&Tool{Name: "qureo.reveal_example", Description: "QUREO mode, Evidence: open the exercise's own \"example: result\" panel through the real page control and read the expected result it reveals.",
		Input:   Obj(nil, map[string]*Schema{"editor_index": Num("which exercise section", -1, 1000), "session": Str("", 64), "exercise": Any("exercise from qureo.read_exercise")}),
		Timeout: 60 * time.Second, Permission: security.PermBrowser, Idempotent: true,
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			if err := needBrowser(); err != nil {
				return nil, err
			}
			session := strArg(c.Args, "session")
			idx := int(numArg(c.Args, "editor_index", -1))
			if idx < 0 {
				return nil, errors.New("qureo.reveal_example needs editor_index")
			}
			page, _, err := readSection(ctx, d.Browser, session, idx)
			if err != nil {
				return nil, err
			}
			// The panel may already be open: read it first and never toggle a panel that is already showing its result.
			// The panel's own container is preferred: the section text also carries the hint list that follows it.
			if open := qureo.ExamplesFromText(sectionExampleText(page)); len(open) > 0 {
				expected := make([]any, 0, len(open))
				for _, e := range open {
					if strings.TrimSpace(e.Output) != "" {
						expected = append(expected, map[string]any{"input": e.Input, "output": e.Output})
					}
				}
				if len(expected) > 0 {
					return map[string]any{"found": true, "opened": false, "expected": expected, "section_text": fmt.Sprint(page["text"]),
						"reason": "the example result was already visible"}, nil
				}
			}
			toggle, role := "", ""
			ctrls, _ := page["controls"].([]any)
			for _, raw := range ctrls {
				cm, _ := raw.(map[string]any)
				n := strings.TrimSpace(fmt.Sprint(cm["name"]))
				if exampleToggleRe.MatchString(n) {
					toggle, role = n, fmt.Sprint(cm["role"])
					break
				}
			}
			if toggle == "" {
				return map[string]any{"found": false, "opened": false, "reason": "this exercise shows no example-result panel"}, nil
			}
			act := map[string]any{"action": "click", "target": map[string]any{"name": toggle, "role": role}, "session": session, "scope_editor": float64(idx)}
			if c.IdempotencyKey != "" {
				act["idempotency_key"] = c.IdempotencyKey
			}
			if _, err := d.Browser.Do(ctx, "/v1/act", act); err != nil {
				return nil, fmt.Errorf("opening the example panel %q: %w", toggle, err)
			}
			// Read what the panel actually revealed.
			var examples []qureo.Example
			var text string
			for attempt := 0; attempt < 6; attempt++ {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(300 * time.Millisecond):
				}
				re, _, err := readSection(ctx, d.Browser, session, idx)
				if err != nil {
					continue
				}
				text = fmt.Sprint(re["text"])
				examples = qureo.ExamplesFromText(sectionExampleText(re))
				if len(examples) > 0 {
					break
				}
			}
			expected := make([]any, 0, len(examples))
			for _, e := range examples {
				if strings.TrimSpace(e.Output) != "" {
					expected = append(expected, map[string]any{"input": e.Input, "output": e.Output})
				}
			}
			out := map[string]any{"found": len(expected) > 0, "opened": true, "control": toggle, "expected": expected, "section_text": text}
			if len(expected) == 0 {
				out["reason"] = "the panel opened but shows no readable expected result"
			}
			return out, nil
		}})

	r.Register(&Tool{Name: "qureo.validate", Description: "QUREO mode, Validating: syntax-check the candidate (Python AST via the sandbox) and run the exercise's visible examples locally before anything is entered on the platform.",
		Input: Obj([]string{"code"}, map[string]*Schema{"code": Str("candidate solution or selected option", 200000), "language": Str("", 40), "exercise": Any("exercise from qureo.read_exercise"),
			"kind": Str("code|choice", 20)}),
		Timeout: 3 * time.Minute, Permission: security.PermCompute, Idempotent: true,
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			code, lang := strArg(c.Args, "code"), strArg(c.Args, "language")
			ex := mapArg(c.Args, "exercise")
			if strArg(c.Args, "kind") == "choice" {
				out := map[string]any{"kind": "choice", "ok": true, "tested": false, "ast_ok": nil, "code_hash": selectionHash(code)}
				known := false
				if choices, ok := ex["choices"].([]any); ok {
					for _, ch := range choices {
						cm, _ := ch.(map[string]any)
						if strings.EqualFold(strings.TrimSpace(fmt.Sprint(cm["name"])), strings.TrimSpace(code)) {
							known = true
						}
					}
				}
				out["ok"] = known
				out["summary"] = map[bool]string{true: "the selected option is visible on the page", false: "the selected option is not visible on the page"}[known]
				return out, nil
			}
			if d.Sandbox == nil {
				return nil, errors.New("sandbox not configured")
			}
			if lang == "" {
				lang, _ = ex["language"].(string)
			}
			out := map[string]any{"language": lang, "code_hash": qureo.CodeHash(code)}
			typed := decodePageExercise(ex)
			if ref, ok := qureo.ShownProgram(typed); ok && !qureo.SameProgram(ref, code) {
				out["ok"], out["tested"], out["summary"] = false, false, "candidate does not preserve the explicitly shown reference program"
				return out, nil
			}
			v, err := d.Sandbox.Validate(ctx, lang, code)
			if err != nil {
				return nil, err
			}
			out["validation"] = v
			out["ast_ok"] = v.OK
			if v.OK != nil && !*v.OK {
				out["ok"], out["stage"] = false, "syntax"
				out["summary"] = "syntax errors found"
				return out, nil
			}
			if !planner.IsRunnable(lang) {
				out["ok"], out["tested"], out["summary"] = true, false, fmt.Sprintf("syntax checked (%s cannot be executed in the sandbox)", lang)
				return out, nil
			}
			if _, ok := qureo.CheckRandomReferenceOutput(typed, code, ""); ok {
				passed := true
				var checks []map[string]any
				for i := 0; i < 3; i++ {
					res, e := d.Sandbox.Run(ctx, execution.RunRequest{Language: lang, Code: code, TimeoutS: 5})
					if e != nil {
						return nil, e
					}
					propertyOK, _ := qureo.CheckRandomReferenceOutput(typed, code, res.Stdout)
					pass := res.OK && propertyOK
					passed = passed && pass
					checks = append(checks, map[string]any{"kind": "random-output-properties", "passed": pass, "got": res.Stdout, "exit_code": res.ExitCode})
				}
				out["ok"], out["tested"], out["tests"], out["summary"] = passed, true, checks, "source requirements and three sandbox property checks; illustrative random samples are not exact expectations"
				return out, nil
			}
			examples, _ := ex["examples"].([]any)
			var tests []map[string]any
			ok := true
			run := func(src, stdin string) (*execution.RunResult, error) {
				return d.Sandbox.Run(ctx, execution.RunRequest{Language: lang, Code: src, Stdin: stdin, TimeoutS: 10})
			}
			for i, e := range examples {
				if i >= 5 {
					break
				}
				em, _ := e.(map[string]any)
				want, _ := em["output"].(string)
				if call, _ := em["call"].(string); call != "" {
					var src string
					switch lang {
					case "python":
						src = code + "\n\nprint(repr(" + call + "))\n"
					case "javascript", "typescript":
						src = code + "\n\nconsole.log(JSON.stringify(" + call + "));\n"
					default:
						continue
					}
					res, err := run(src, "")
					if err != nil {
						return nil, err
					}
					got := strings.TrimSpace(res.Stdout)
					if lines := strings.Split(got, "\n"); len(lines) > 0 {
						got = lines[len(lines)-1]
					}
					pass := res.OK && normValue(got) == normValue(want)
					ok = ok && pass
					tests = append(tests, map[string]any{"kind": "call", "call": call, "expected": want, "got": got, "passed": pass, "exit_code": res.ExitCode, "stderr": trunc(res.Stderr, 1500)})
					continue
				}
				in, _ := em["input"].(string)
				res, err := run(code, in+"\n")
				if err != nil {
					return nil, err
				}
				pass := res.OK && normOut(res.Stdout) == normOut(want)
				ok = ok && pass
				tests = append(tests, map[string]any{"kind": "io", "input": in, "expected": want, "got": trunc(res.Stdout, 1500), "passed": pass, "exit_code": res.ExitCode, "timed_out": res.TimedOut, "stderr": trunc(res.Stderr, 1500)})
			}
			if len(tests) == 0 {
				// No usable example: still prove the program runs, unless it waits for input we do not have.
				if readsInput.MatchString(code) {
					out["ok"], out["tested"], out["tests"] = true, false, tests
					out["summary"] = "syntax valid; not executed (it reads input and the page shows no example input)"
					return out, nil
				}
				res, err := run(code, "")
				if err != nil {
					return nil, err
				}
				ok = res.OK
				tests = append(tests, map[string]any{"kind": "smoke", "got": trunc(res.Stdout, 1500), "passed": res.OK, "exit_code": res.ExitCode, "timed_out": res.TimedOut, "stderr": trunc(res.Stderr, 1500)})
			}
			passed := 0
			for _, t := range tests {
				if t["passed"] == true {
					passed++
				}
			}
			out["ok"], out["tested"], out["tests"] = ok, true, tests
			out["summary"] = fmt.Sprintf("%d/%d local checks passed in the sandbox", passed, len(tests))
			if !ok {
				out["stage"] = "examples"
			}
			return out, nil
		}})

	r.Register(&Tool{Name: "qureo.fill_editor", Description: "QUREO mode, Editor: enter the code in the page's code editor (verified by reading it back), or select the chosen option of a visible multiple-choice question.",
		Input: Obj([]string{"code"}, map[string]*Schema{"code": Str("solution or option text", 200000), "choice": Str("selected option text", 2000),
			"editor": Any("editor from qureo.read_exercise"), "kind": Str("code|choice", 20), "language": Str("", 40), "session": Str("", 64)}),
		Timeout: 90 * time.Second, Permission: security.PermBrowser, Idempotent: true,
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			if err := needBrowser(); err != nil {
				return nil, err
			}
			code, session := strArg(c.Args, "code"), strArg(c.Args, "session")
			if strArg(c.Args, "kind") == "choice" {
				before, err := observePage(ctx, d.Browser, session)
				if err != nil {
					return nil, err
				}
				act := map[string]any{"action": "check", "target": map[string]any{"name": code, "exact": true}, "session": session, "timeout_ms": 15000.0}
				if c.IdempotencyKey != "" {
					act["idempotency_key"] = c.IdempotencyKey
				}
				// A radio drawn by CSS keeps its input at 0x0: the navigation engine selects it through its label and
				// verifies the state on that very input. The generic action is the fallback for other option widgets.
				sel, selErr := d.Browser.Do(ctx, "/v1/nav", map[string]any{"op": "interact", "action": "check", "target": map[string]any{"role": "radio", "name": code, "exact": true, "enabled": true}, "session": session, "timeout_ms": 15000.0})
				if selErr == nil && (sel["outcome"] == "completed" || sel["outcome"] == "no_action_needed") {
					// selected and verified by the engine
				} else if _, err := d.Browser.Do(ctx, "/v1/act", act); err != nil {
					// Some quizzes use options that are not checkboxes: a click is the normal user action there.
					var be *browser.Error
					if errors.As(err, &be) && (be.Code == "not_found" || be.Code == "unsupported") {
						act["action"] = "click"
						if _, err := d.Browser.Do(ctx, "/v1/act", act); err != nil {
							return nil, fmt.Errorf("selecting option %q: %w", code, err)
						}
					} else {
						return nil, fmt.Errorf("selecting option %q: %w", code, err)
					}
				}
				after, err := observePage(ctx, d.Browser, session)
				if err != nil {
					return nil, err
				}
				found, checked := findChoiceState(after, code)
				bs, as := qureo.SnapshotOf(before), qureo.SnapshotOf(after)
				ev := qureo.Diff(bs, as, "")
				return map[string]any{"kind": "choice", "selected": true, "verified": found && checked, "option_found": found,
					"selection_hash": selectionHash(code), "evidence": asMap(ev), "url_before": bs.URL, "url_after": as.URL,
					"visible_success": as.Success, "visible_errors": as.Errors}, nil
			}
			// A fill-in-the-blank exercise takes only the values of its blanks, aligned from the solved program.
			if ed := mapArg(c.Args, "editor"); ed != nil && fmt.Sprint(ed["type"]) == "blanks" {
				idx, _ := ed["index"].(float64)
				return fillBlanksFromCode(ctx, d.Browser, session, int(idx), code)
			}
			// A locked editor that already holds exactly this program (an example to run as shown): nothing is
			// written; its own read-back is the proof of what will run.
			if ed := mapArg(c.Args, "editor"); ed != nil && ed["locked"] == true {
				if rd, err := d.Browser.Do(ctx, "/v1/editor", map[string]any{"op": "read", "editor": editorTarget(ed), "session": session}); err == nil &&
					sameProgram(fmt.Sprint(rd["text"]), code) {
					return map[string]any{"kind": "code", "verified": true, "unchanged": true, "code_hash": qureo.CodeHash(code), "editor": ed,
						"read_method": rd["method"], "strategy": "run-as-shown"}, nil
				}
			}
			// Entering the solution into the exercise's own editor is the authorized replacement of its content.
			body := map[string]any{"op": "set", "code": code, "session": session, "replace": true}
			if ed := editorTarget(mapArg(c.Args, "editor")); ed != nil {
				body["editor"] = ed
			}
			out, err := d.Browser.Do(ctx, "/v1/editor", body)
			// An editor that refuses input is reported, never "fixed" by pressing a reset/retry control: that control
			// can restart a completed exercise and erase the learner's progress.
			if lockedFill(out, err) && err == nil {
				out["locked_reason"] = "the editor is read-only (a shown example, or an exercise the platform locked); no reset or retry control is pressed"
			}
			if err != nil {
				return nil, err
			}
			if out["verified"] != true {
				// The page kept only one line: enter the equivalent single-line program, but only when the sandbox
				// confirms it is syntactically valid Python.
				if joined, ok := singleLineJoin(code); ok && d.Sandbox != nil {
					lang := strArg(c.Args, "language")
					if lang == "" {
						lang = "python"
					}
					if v, err := d.Sandbox.Validate(ctx, lang, joined); err == nil && (v.OK == nil || *v.OK) {
						body["code"] = joined
						if r2, err := d.Browser.Do(ctx, "/v1/editor", body); err == nil && r2["verified"] == true {
							r2["code_hash"] = qureo.CodeHash(joined)
							r2["kind"] = "code"
							r2["adapted_single_line"] = true
							r2["adapted_code"] = joined
							r2["original_code"] = code
							r2["original_hash"] = qureo.CodeHash(code)
							r2["ast_ok"] = true
							return r2, nil
						}
					}
				}
			}
			out["code_hash"] = qureo.CodeHash(code)
			out["kind"] = "code"
			return out, nil
		}})

	r.Register(&Tool{Name: "qureo.run", Description: "QUREO mode, Running: press the platform's visible run/check control for the verified editor content (or the selected option) once, and wait boundedly for the platform's visible result.",
		Input: Obj([]string{"code"}, map[string]*Schema{"code": Str("solution or option that was entered", 200000), "choice": Str("selected option text", 2000),
			"control": Any("run control from qureo.read_exercise"), "editor_check": Any("qureo.fill_editor output"), "kind": Str("code|choice", 20),
			"timeout_s": Num("max seconds to wait for the result", 1, 300), "session": Str("", 64)}),
		Timeout: 6 * time.Minute, Permission: security.PermBrowser, Idempotent: false,
		NeedsApproval: func(args map[string]any) (bool, string) {
			ctl := mapArg(args, "control")
			label := strings.TrimSpace(fmt.Sprint(ctl["name"], " ", ctl["text"]))
			if ctl["kind"] == "submit" {
				return true, fmt.Sprintf("the only execution control is %q, which submits the answer to the platform", label)
			}
			if security.IsIrreversible(label) {
				return true, fmt.Sprintf("clicking %q looks irreversible", label)
			}
			return false, ""
		},
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			if err := needBrowser(); err != nil {
				return nil, err
			}
			code, session := strArg(c.Args, "code"), strArg(c.Args, "session")
			kind := strArg(c.Args, "kind")
			fill := mapArg(c.Args, "editor_check")
			// When the editor only keeps one line, the entered program is the adapted single-line form.
			if fill["adapted_single_line"] == true {
				if adapted, _ := fill["adapted_code"].(string); strings.TrimSpace(adapted) != "" {
					code = adapted
				}
			}
			hash := qureo.CodeHash(code)
			if kind == "choice" {
				hash = selectionHash(code)
				if fill["verified"] != true || fill["selection_hash"] != hash {
					return nil, errors.New("the selected option was not verified on the page; refusing to run")
				}
			} else if fill["verified"] != true || fill["code_hash"] != hash {
				return nil, errors.New("the editor content was not verified for this code; refusing to run")
			}
			ctl := mapArg(c.Args, "control")
			timeout := time.Duration(numArg(c.Args, "timeout_s", qureoResultTimeout().Seconds()) * float64(time.Second))
			// A multiple-choice selection can already be the answer: never press the control twice.
			alreadySubmitted := kind == "choice" && ctl == nil
			ev := qureo.RunEvidence{}
			if kind == "choice" {
				if b, err := json.Marshal(fill["evidence"]); err == nil {
					_ = json.Unmarshal(b, &ev)
				}
			}
			if kind == "choice" && ctl != nil && ctl["kind"] == "submit" {
				v := qureo.Classify(ev)
				alreadySubmitted = ev.Navigated || v.Verdict == "success" || v.Verdict == "failure"
			}
			clicks := false
			waitStart := time.Now()
			if !alreadySubmitted {
				// The control mounts with the widget and only enables once the editor holds code, so read it from the
				// live page, waiting briefly for it to become enabled.
				for deadline := time.Now().Add(6 * time.Second); ctl == nil; {
					if page, err := observePage(ctx, d.Browser, session); err == nil {
						if found := runTargets(page); len(found) > 0 && (len(found) == 1 || editorIndex(fill) >= 0) {
							ctl = found[0]
							break
						}
					}
					if time.Now().After(deadline) {
						break
					}
					select {
					case <-ctx.Done():
						return nil, ctx.Err()
					case <-time.After(500 * time.Millisecond):
					}
				}
				if ctl == nil {
					return nil, errors.New("no run or check control was found on the page")
				}
				beforePage, err := observePage(ctx, d.Browser, session)
				if err != nil {
					return nil, err
				}
				before := qureo.SnapshotOf(beforePage)
				target := map[string]any{}
				if n, _ := ctl["name"].(string); n != "" {
					target["name"] = n
					if r, _ := ctl["role"].(string); r != "" {
						target["role"] = r
					}
				} else {
					target["text"] = ctl["text"]
				}
				act := map[string]any{"action": "click", "target": target, "session": session}
				// One page can hold several exercises with identical control labels: click the one in this section.
				if i := editorIndex(fill); i >= 0 {
					act["scope_editor"] = i
				}
				if c.IdempotencyKey != "" {
					act["idempotency_key"] = c.IdempotencyKey
				}
				if c.Approved {
					act["approved"] = true
				}
				clicked, err := d.Browser.Do(ctx, "/v1/act", act)
				var be *browser.Error
				if errors.As(err, &be) && be.Code == "approval_required" {
					return nil, &ErrApprovalRequired{Reason: be.Message}
				}
				if err != nil && ctx.Err() == nil && runControlUnreachable(err) {
					// The control exists but could not be clicked as it stood (off-screen in a nested region, covered by a
					// sticky bar or an overlay): bring it into reach with the navigation engine, then press it once more.
					if r, rerr := d.Browser.Do(ctx, "/v1/nav", map[string]any{"op": "reach", "target": target, "session": session, "visual": false, "timeout_ms": 15000.0}); rerr == nil {
						if o := fmt.Sprint(r["outcome"]); o == "reached" || o == "no_action_needed" {
							clicked, err = d.Browser.Do(ctx, "/v1/act", act)
						}
					}
				}
				if err != nil {
					return nil, fmt.Errorf("pressing %v: %w", target, err)
				}
				clicks = true
				// Wait for the platform's result: stop when new evidence is visible, nothing is loading, and two
				// consecutive observations agree. Bounded by timeout_s and by the task's context (cancellation).
				lastKey, stable, polls := "", 0, 0
				sawLoading := false
				deadline := time.Now().Add(timeout)
				for time.Now().Before(deadline) {
					select {
					case <-ctx.Done():
						return nil, ctx.Err()
					case <-time.After(400 * time.Millisecond):
					}
					page, err := observePage(ctx, d.Browser, session)
					if err != nil {
						if ctx.Err() != nil {
							return nil, ctx.Err()
						}
						continue // the page may be navigating; observe again
					}
					polls++
					after := qureo.SnapshotOf(page)
					if len(after.Loading) > 0 {
						sawLoading = true
						lastKey, stable = "", 0
						continue
					}
					ev = qureo.Diff(before, after, code)
					if ev.Empty() {
						continue
					}
					if k := ev.Key(); k == lastKey {
						stable++
					} else {
						lastKey, stable = k, 0
					}
					if stable >= 1 {
						break
					}
				}
				// A press that lands while the widget re-renders can leave the program never executed, and that shows
				// as no visible result at all. Pressing again is safe only then: nothing ran the first time.
				if ev.Empty() && ctx.Err() == nil {
					if repress, rerr := d.Browser.Do(ctx, "/v1/act", act); rerr == nil {
						clicks, clicked = true, repress
						deadline = time.Now().Add(timeout)
						lastKey, stable = "", 0
						for time.Now().Before(deadline) {
							select {
							case <-ctx.Done():
								return nil, ctx.Err()
							case <-time.After(400 * time.Millisecond):
							}
							page, err := observePage(ctx, d.Browser, session)
							if err != nil {
								if ctx.Err() != nil {
									return nil, ctx.Err()
								}
								continue
							}
							polls++
							after := qureo.SnapshotOf(page)
							if len(after.Loading) > 0 {
								sawLoading = true
								lastKey, stable = "", 0
								continue
							}
							ev = qureo.Diff(before, after, code)
							if ev.Empty() {
								continue
							}
							if k := ev.Key(); k == lastKey {
								stable++
							} else {
								lastKey, stable = k, 0
							}
							if stable >= 1 {
								break
							}
						}
					}
				}
				v := classifyRun(ev)
				return map[string]any{"clicked": clicks, "selected": kind == "choice", "control": ctl, "click": map[string]any{"verification": clicked["verification"], "locator": clicked["locator"]},
					"code_hash": hash, "evidence": asMap(ev), "preliminary_verdict": v.Verdict, "timed_out": ev.Empty(),
					"result_stable": !ev.Empty(), "saw_loading": sawLoading, "polls": polls, "wait_ms": time.Since(waitStart).Milliseconds(),
					"url_before": before.URL, "baseline_success": before.Success}, nil
			}
			// The selection itself was the submission: only watch for the platform's answer, no second click.
			lastKey, stable, polls := "", 0, 0
			deadline := time.Now().Add(timeout)
			for time.Now().Before(deadline) {
				if !ev.Empty() && stable >= 1 {
					break
				}
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(400 * time.Millisecond):
				}
				page, err := observePage(ctx, d.Browser, session)
				if err != nil {
					if ctx.Err() != nil {
						return nil, ctx.Err()
					}
					continue
				}
				polls++
				after := qureo.SnapshotOf(page)
				if len(after.Loading) > 0 {
					lastKey, stable = "", 0
					continue
				}
				if ev2 := qureo.Diff(qureo.Snapshot{URL: fmt.Sprint(fill["url_before"]), Success: asStrings(fill["visible_success"]), Errors: asStrings(fill["visible_errors"])}, after, ""); !ev2.Empty() {
					ev = ev2
				}
				if k := ev.Key(); k == lastKey {
					stable++
				} else {
					lastKey, stable = k, 0
				}
			}
			v := classifyRun(ev)
			return map[string]any{"clicked": false, "selected": true, "control": ctl, "code_hash": hash, "evidence": asMap(ev),
				"preliminary_verdict": v.Verdict, "timed_out": ev.Empty(), "result_stable": !ev.Empty(), "polls": polls,
				"wait_ms": time.Since(waitStart).Milliseconds(), "url_before": fill["url_before"]}, nil
		}})

	r.Register(&Tool{Name: "qureo.verify", Description: "QUREO mode, Verifying: classify the platform's visible result for the exact code (or option) that was entered and run, re-read the page, and report SOLVED / FAILED / ATTEMPTED / UNVERIFIED.",
		Input: Obj([]string{"code"}, map[string]*Schema{"code": Str("solution or option", 200000), "choice": Str("selected option text", 2000),
			"run": Any("qureo.run output"), "fill": Any("qureo.fill_editor output"), "exercise": Any(""),
			"kind": Str("code|choice", 20), "provider": Any("model provenance"), "session": Str("", 64)}),
		Timeout: 60 * time.Second, Permission: security.PermRead, Idempotent: true,
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			code, session, kind := strArg(c.Args, "code"), strArg(c.Args, "session"), strArg(c.Args, "kind")
			run, fill, ex := mapArg(c.Args, "run"), mapArg(c.Args, "fill"), mapArg(c.Args, "exercise")
			hash := qureo.CodeHash(code)
			if fill["adapted_single_line"] == true {
				if adapted, _ := fill["adapted_code"].(string); strings.TrimSpace(adapted) != "" {
					hash = qureo.CodeHash(adapted)
				}
			}
			if kind == "choice" {
				hash = selectionHash(code)
			}
			evm := mapArg(run, "evidence")
			var ev qureo.RunEvidence
			if b, err := json.Marshal(evm); err == nil {
				_ = json.Unmarshal(b, &ev)
			}
			v := classifyRun(ev)
			checks := map[string]any{"editor_verified": fill["verified"] == true, "run_hash_matches": run["code_hash"] == hash, "entered": fill["verified"] == true,
				"entry_adapted_single_line": fill["adapted_single_line"] == true}
			if kind == "choice" {
				checks["option_verified"] = fill["selection_hash"] == hash
				checks["submitted"] = run["selected"] == true
			} else {
				checks["editor_hash_matches"] = fill["code_hash"] == hash
				checks["run_clicked"] = run["clicked"] == true
			}
			consistent := checks["editor_verified"] == true && checks["run_hash_matches"] == true
			if kind == "choice" {
				consistent = consistent && checks["option_verified"] == true && checks["submitted"] == true
			} else {
				consistent = consistent && checks["editor_hash_matches"] == true && checks["run_clicked"] == true
			}
			if v.Verdict == "success" && !consistent {
				v.Verdict = "unknown" // a success banner that cannot be tied to this exact candidate is not proof
			}
			// A statement requirement the code visibly misses is not something a visible verdict can override.
			gaps := qureo.StatementGap(decodePageExercise(ex), code)
			if len(gaps) > 0 {
				if v.Verdict == "success" {
					v.Verdict = "unknown"
				}
				v.Feedback = strings.Join(gaps, "; ")
			}
			// Some exercises have no pass/fail verdict: the platform only echoes what the program printed. There the
			// strongest visible evidence is that echoed output equalling the exercise's own visible expected output.
			if v.Verdict == "unknown" && consistent && len(gaps) == 0 {
				if want, ok := qureo.MatchExpectedOutput(decodePageExercise(ex), ev); ok {
					v.Verdict = "success"
					v.Matched = []string{"platform output matches the expected result: " + strings.SplitN(want, "\n", 2)[0]}
					_ = want
				}
			}
			// QUREO locks an exercise once it accepts a run (a rejected run, "let's review the code", leaves it
			// editable): a lock that appears right after this exact, verified entry and run is the platform's acceptance.
			if v.Verdict == "unknown" && consistent && len(gaps) == 0 && kind != "choice" && d.Browser != nil && run["clicked"] == true {
				if idx := editorIndex(fill); idx >= 0 {
					if sec, ed, err := readSection(ctx, d.Browser, session, int(idx)); err == nil && sectionLocked(sec, ed) {
						v.Verdict = "success"
						v.Matched = []string{"the platform locked the exercise after this run (accepted)"}
					}
				}
			}
			verifiedBy := "platform_verdict"
			if v.Verdict == "success" && len(v.Matched) > 0 && strings.Contains(v.Matched[0], "expected result") {
				verifiedBy = "platform_output_matches_expected"
			}
			if v.Verdict == "success" && len(v.Matched) > 0 && strings.Contains(v.Matched[0], "locked the exercise") {
				verifiedBy = "platform_locked_after_run"
			}
			if v.Verdict == "unknown" || v.Verdict == "none" {
				verifiedBy = ""
			}
			out := map[string]any{"verdict": v.Verdict, "status": qureo.StatusFor(v.Verdict), "matched": v.Matched, "feedback": v.Feedback, "verified_by": verifiedBy, "statement_gaps": gaps,
				"checks": checks, "code_hash": hash, "kind": map[bool]string{true: "choice", false: "code"}[kind == "choice"],
				"fingerprint": fmt.Sprint(ex["fingerprint"]), "exercise_type": fmt.Sprint(ex["exercise_type"]), "url": fmt.Sprint(ex["url"])}
			switch v.Verdict {
			case "success":
				out["record_result"] = "verified"
			case "failure":
				out["record_result"] = "rejected"
			}
			// Re-read the page: is the result still visible, and does the editor still hold the code that ran?
			if d.Browser != nil {
				if page, err := observePage(ctx, d.Browser, session); err == nil {
					now := qureo.SnapshotOf(page)
					visible := 0
					all := strings.Join(now.Lines, "\n") + "\n" + strings.Join(now.Success, "\n") + "\n" + strings.Join(now.Errors, "\n")
					for _, m := range v.Matched {
						if strings.Contains(all, m) {
							visible++
						}
					}
					out["recheck"] = map[string]any{"url": now.URL, "matched_still_visible": visible, "success": now.Success, "errors": now.Errors}
					if ed := chooseEditor(page); ed != nil && now.URL == fmt.Sprint(run["url_before"]) {
						if i := editorIndex(fill); i >= 0 {
							ed["index"] = i
						}
						if rd, err := d.Browser.Do(ctx, "/v1/editor", map[string]any{"op": "read", "editor": editorTarget(ed), "session": session}); err == nil {
							got, _ := rd["text"].(string)
							out["recheck"].(map[string]any)["editor_still_holds_code"] = qureo.CodeHash(got) == hash
						}
					}
				}
			}
			return out, nil
		}})

	// qureo.record_attempt is the only writer: it refuses to record anything the platform did not visibly answer,
	// and keeps APEX memory separate from QUREO's automated-attempt telemetry.
	r.Register(&Tool{Name: "qureo.record_attempt", Description: "QUREO mode, Recording: record the platform-verified outcome in the QUREO engine and, separately, a verified solution in APEX memory. Refuses to record without a visible verdict; never counts as human mastery.",
		Input: Obj([]string{"check"}, map[string]*Schema{"check": Any("qureo.verify output"), "exercise": Any("exercise from qureo.read_exercise"),
			"code": Str("solution or option that ran", 200000), "choice": Str("selected option text", 2000), "kind": Str("code|choice", 20), "duration_ms": Num("visible run time", 0, 1800000),
			"provider": Any("model provenance"), "strategy": Str("how the candidate was produced", 200)}),
		Timeout: 30 * time.Second, Permission: security.PermWrite, Idempotent: false,
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			check, ex := mapArg(c.Args, "check"), mapArg(c.Args, "exercise")
			status := fmt.Sprint(check["status"])
			code := strArg(c.Args, "code")
			out := map[string]any{"human_mastery": false, "status": status}
			if status != "SOLVED" && status != "FAILED" {
				out["recorded"] = false
				out["reason"] = "no visible platform verdict for this run; nothing was recorded"
				return out, nil
			}
			exerciseType := fmt.Sprint(ex["exercise_type"])
			if exerciseType == "" || exerciseType == "<nil>" {
				exerciseType = map[bool]string{true: "multiple_choice", false: "code"}[strArg(c.Args, "kind") == "choice"]
			}
			statement, _ := ex["statement"].(string)
			if assessmentAnswerContext(fmt.Sprint(ex["url"]), statement) {
				out["recorded"], out["memory_saved"] = false, false
				out["reason"] = "assessment answers are excluded from reusable memory and knowledge-engine recording"
				return out, nil
			}
			prov := mapArg(c.Args, "provider")
			verification := map[string]string{"SOLVED": "verified", "FAILED": "rejected"}[status]
			if d.Qureo != nil && d.Qureo.Configured() {
				rec, err := d.Qureo.RecordAttempt(ctx, qureo.Attempt{
					Fingerprint: fmt.Sprint(check["fingerprint"]), ExerciseType: exerciseType, QuestionText: trunc(statement, 4000),
					ProposedSolution: code, VerificationResult: verification, FailureReason: trunc(fmt.Sprint(check["feedback"]), 2000),
					ExecutionDurationMS: numArg(c.Args, "duration_ms", 0), Provider: fmt.Sprint(prov["provider"]), Model: fmt.Sprint(prov["model"]),
					Strategy: strArg(c.Args, "strategy"), SourceURL: fmt.Sprint(ex["url"])})
				if err != nil {
					out["qureo_error"] = err.Error()
				} else {
					out["qureo"] = asMap(rec)
					out["recorded"] = rec.Recorded
				}
			} else {
				out["qureo_error"] = "QUREO engine is not configured"
			}
			// APEX memory is written separately and only for a platform-verified solution.
			if status == "SOLVED" {
				ev, _ := json.Marshal(map[string]any{"verified": true, "kind": "platform", "status": status, "url": fmt.Sprint(ex["url"]),
					"feedback": trunc(fmt.Sprint(check["feedback"]), 1000), "fingerprint": fmt.Sprint(check["fingerprint"])})
				var note error
				if d.Store != nil {
					if _, propertySkill := qureo.CheckRandomReferenceOutput(decodePageExercise(ex), code, ""); propertySkill {
						id, e := d.Store.SaveKnowledge(ctx, "programming-skill: source requirements versus stochastic sample output", "Verified principle: preserve source; validate stochastic properties",
							"An illustrative result is not a program. Under an explicit copy-program instruction, preserve the visible reference and required starter imports. Validate syntax and required calls. For supported random(), randint() and uniform() calls, compare output count, finite numeric bounds and integer constraints across bounded sandbox runs instead of exact sample equality. Promotion here follows real platform verification. This principle is not an assessment answer or evidence of human mastery.", true, c.TaskID, []memory.Source{{URL: "https://docs.python.org/3.13/library/random.html", Title: "Python random documentation", Official: true}})
						if e != nil {
							out["principle_memory_error"] = e.Error()
						} else {
							out["learned_principle_id"] = id
						}
					}
					note = d.Store.SaveSolution(ctx, &memory.Solution{Category: "qureo", InputDescription: trunc(statement, 2000), Solution: code,
						Outcome: "success", Verified: true, Evidence: ev, Provider: fmt.Sprint(prov["provider"]), Model: fmt.Sprint(prov["model"]),
						Confidence: 1, Reusable: true, TrustLevel: memory.TrustExternal, TaskID: c.TaskID,
						Notes: "platform-verified QUREO exercise solution (automated, not human mastery)"})
				}
				if note != nil {
					out["memory_error"] = note.Error()
				} else {
					out["memory_saved"] = true
				}
			}
			out["note"] = "Automated completion is recorded separately from human mastery."
			return out, nil
		}})
}

// controlEnabled reports whether the page's control with this name is enabled.
func controlEnabled(page map[string]any, name string) bool {
	ctrls, _ := page["controls"].([]any)
	for _, raw := range ctrls {
		c, _ := raw.(map[string]any)
		if strings.TrimSpace(fmt.Sprint(c["name"])) != strings.TrimSpace(name) {
			continue
		}
		return c["disabled"] != true
	}
	return false
}

// readSection reads one exercise section (the one that owns the given editor) as a page state.
func readSection(ctx context.Context, br *browser.Client, session string, index int) (map[string]any, map[string]any, error) {
	sec, err := br.Do(ctx, "/v1/section", map[string]any{"editor_index": float64(index), "session": session})
	if err != nil {
		return nil, nil, err
	}
	edState, _ := sec["editor"].(map[string]any)
	ed := map[string]any{"type": fmt.Sprint(edState["type"]), "index": float64(index), "name": "", "locked": edState["locked"] == true}
	page := map[string]any{"url": sec["url"], "title": sec["title"], "text": sec["text"], "controls": sec["controls"],
		"editors": []any{ed}, "sectioned": true, "blanks": sec["blanks"], "example_text": sec["example_text"], "program": edState["text"]}
	return page, ed, nil
}

// sectionExampleText is the exercise's own example panel when the page shows one, falling back to the whole section
// text on a page whose section read does not separate it.
func sectionExampleText(page map[string]any) string {
	if t := strings.TrimSpace(fmt.Sprint(page["example_text"])); t != "" && t != "<nil>" {
		return t
	}
	return fmt.Sprint(page["text"])
}

// editorIndex is the editor a fill targeted, or -1 when the result does not say.
func editorIndex(out map[string]any) float64 {
	ed, _ := out["editor"].(map[string]any)
	if i, ok := ed["index"].(float64); ok {
		return i
	}
	return -1
}

// runTargets returns every visible control that executes a program, in page order.
func runTargets(page map[string]any) []map[string]any {
	ctrls, _ := page["controls"].([]any)
	var found []map[string]any
	for _, raw := range ctrls {
		c, _ := raw.(map[string]any)
		name, _ := c["name"].(string)
		kind := qureo.ClassifyControl(name)
		if kind != "run" && kind != "check" {
			continue
		}
		found = append(found, map[string]any{"name": name, "kind": kind, "role": fmt.Sprint(c["role"])})
	}
	return found
}

// runTarget returns the single visible control that executes the program, or nil when it is ambiguous.
func runTarget(page map[string]any) map[string]any {
	if found := runTargets(page); len(found) == 1 {
		return found[0]
	}
	return nil
}

// resetControl matches the visible controls that unlock an already-attempted exercise.
// blankValue returns the value a fill-in-the-blank exercise's own shown program determines, and the line it came
// from. It applies the doctrine's narrow rule: every blank must be the same operator the visible example prints, and
// that operator's count must equal the number of blanks. Anything else returns "" and nothing is filled.
func blankValue(text string, blanks int) (string, string) {
	if blanks <= 0 {
		return "", ""
	}
	candidates := map[string]int{}
	lines := map[string]string{}
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || len(line) == 0 {
			continue
		}
		for _, op := range []string{"+", "-", "*", "/"} {
			if strings.Count(line, op) != blanks {
				continue
			}
			// The line must be an expression, not prose: it has to mention a value or a call.
			if !strings.ContainsAny(line, "0123456789()") {
				continue
			}
			candidates[op]++
			lines[op] = line
		}
	}
	// Exactly one operator type must be supported by the visible program, and it must be the only candidate shape.
	best, count := "", 0
	for op, n := range candidates {
		if n > count {
			best, count = op, n
		}
	}
	if best == "" || count == 0 {
		return "", ""
	}
	if len(candidates) > 1 {
		return "", ""
	}
	return best, lines[best]
}

// confirmControl returns the visible confirmation control of an open dialog, or "".
func confirmControl(page map[string]any) string {
	dialogs, _ := page["dialogs"].([]any)
	if len(dialogs) == 0 {
		return ""
	}
	ctrls, _ := page["controls"].([]any)
	for _, raw := range ctrls {
		c, _ := raw.(map[string]any)
		n := strings.TrimSpace(fmt.Sprint(c["name"]))
		if confirmRe.MatchString(n) {
			return n
		}
	}
	return ""
}

// confirmRe matches a dialog's affirmative control.
var confirmRe = regexp.MustCompile(`(?i)^\s*(إعادة تعيين|تأكيد|موافق|نعم|reset|confirm|ok)\s*$`)

// exampleToggleRe matches the control that reveals an exercise's example result.
var exampleToggleRe = regexp.MustCompile(`(?i)(مثال\s*[:：]?\s*النتيجة|مثال\s*[:：]?\s*الناتج|example\s*[:：]?\s*result|サンプル|例の実行結果)`)

var resetControl = regexp.MustCompile(`(?i)(try again|reset|restart|start over|retry|أعد المحاولة|إعادة المحاولة|إعادة تعيين|اعادة تعيين|من جديد)`)

// lockedFill reports whether a fill failed because the editor refused input (locked after an earlier attempt).
func lockedFill(out map[string]any, err error) bool {
	if out["locked"] == true {
		return true
	}
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "timeout") || strings.Contains(msg, "not editable") || strings.Contains(msg, "read-only")
}

// pressExerciseReset presses the exercise's own visible reset control when the editor is locked.
func pressExerciseReset(ctx context.Context, br *browser.Client, session string, editorIndex float64) (bool, string) {
	page, err := observePage(ctx, br, session)
	if err != nil {
		return false, ""
	}
	ctrls, _ := page["controls"].([]any)
	for _, raw := range ctrls {
		c, _ := raw.(map[string]any)
		name := strings.TrimSpace(fmt.Sprint(c["name"]) + " " + fmt.Sprint(c["text"]))
		if !resetControl.MatchString(name) {
			continue
		}
		target := map[string]any{}
		if n, _ := c["name"].(string); n != "" {
			target["name"] = n
			if r, _ := c["role"].(string); r != "" {
				target["role"] = r
			}
		} else {
			target["text"] = c["text"]
		}
		act := map[string]any{"action": "click", "target": target, "session": session}
		if editorIndex >= 0 {
			act["scope_editor"] = editorIndex
		}
		if _, err := br.Do(ctx, "/v1/act", act); err != nil {
			continue
		}
		// Some reset controls ask for confirmation in a dialog before they act.
		if confirm := confirmControl(page); confirm != "" {
			_, _ = br.Do(ctx, "/v1/act", map[string]any{"action": "click", "target": map[string]any{"name": confirm, "role": "button"}, "session": session})
		}
		return true, name
	}
	return false, ""
}

// boolArg reads a boolean argument (false when absent).
func boolArg(args map[string]any, k string) bool { v, _ := args[k].(bool); return v }

// boolArgDefault reads a boolean argument with a fallback when it is absent.
func boolArgDefault(args map[string]any, k string, def bool) bool {
	if v, ok := args[k].(bool); ok {
		return v
	}
	return def
}

// decodePageExercise converts the tool's exercise map back into the typed exercise.
func decodePageExercise(m map[string]any) qureo.PageExercise {
	b, _ := json.Marshal(m)
	var ex qureo.PageExercise
	_ = json.Unmarshal(b, &ex)
	return ex
}

func asStrings(v any) []string {
	a, _ := v.([]any)
	var out []string
	for _, x := range a {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// qureoReadSettle is how long Reading waits for a single-page app to render the exercise (APEX_QUREO_READ_SETTLE).
func qureoReadSettle() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("APEX_QUREO_READ_SETTLE")); err == nil && d > 0 {
		return d
	}
	return 10 * time.Second
}

// qureoResultTimeout is how long Running waits for the platform's result (APEX_QUREO_RESULT_TIMEOUT, default 45s).
func qureoResultTimeout() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("APEX_QUREO_RESULT_TIMEOUT")); err == nil && d > 0 {
		return d
	}
	return 45 * time.Second
}

func asSlice(v any) []any {
	a, _ := v.([]any)
	return a
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// runControlUnreachable reports a click failure caused by where the control is (not found in view, covered, not
// visible, timed out), which the navigation engine can fix, as opposed to a refusal or an approval requirement.
func runControlUnreachable(err error) bool {
	var be *browser.Error
	if errors.As(err, &be) {
		switch be.Code {
		case "not_found", "not_visible", "obscured", "timeout", "not_actionable", "intercepted":
			return true
		}
	}
	m := strings.ToLower(err.Error())
	return strings.Contains(m, "intercept") || strings.Contains(m, "not visible") || strings.Contains(m, "outside of the viewport") || strings.Contains(m, "timeout")
}

var blankMark = regexp.MustCompile(`⟦[^⟧]*⟧`)

// blankValuesFromSolution aligns a solved program with a fill-in-the-blank template (blanks shown as ⟦…⟧) and
// returns each blank's value. It returns nil when the program does not fit the template exactly (outside the
// blanks, only whitespace may differ), so nothing is entered that the solution does not determine.
func blankValuesFromSolution(template, code string) []string {
	parts := blankMark.Split(template, -1)
	if len(parts) < 2 {
		return nil
	}
	ws := regexp.MustCompile(`\s+`)
	var b strings.Builder
	b.WriteString(`(?s)^\s*`)
	for i, p := range parts {
		for j, w := range ws.Split(strings.TrimSpace(p), -1) {
			if j > 0 {
				b.WriteString(`\s*`)
			}
			b.WriteString(regexp.QuoteMeta(w))
		}
		if i < len(parts)-1 {
			b.WriteString(`\s*(.+?)\s*`)
		}
	}
	b.WriteString(`\s*$`)
	re, err := regexp.Compile(b.String())
	if err != nil {
		return nil
	}
	m := re.FindStringSubmatch(code)
	if m == nil {
		return nil
	}
	vals := make([]string, 0, len(m)-1)
	for _, v := range m[1:] {
		v = strings.TrimSpace(v)
		if v == "" || strings.Contains(v, "\n") {
			return nil
		}
		vals = append(vals, v)
	}
	return vals
}

// fillBlanksFromCode enters a solved program into a fill-in-the-blank exercise: each blank gets the value the
// program has in its place, typed through the page's own input and verified by reading it back.
func fillBlanksFromCode(ctx context.Context, br *browser.Client, session string, idx int, code string) (map[string]any, error) {
	page, ed, err := readSection(ctx, br, session, idx)
	if err != nil {
		return nil, err
	}
	blanks := asSlice(page["blanks"])
	tmpl := fmt.Sprint(page["program"])
	vals := blankValuesFromSolution(tmpl, code)
	if len(blanks) == 0 || len(vals) != len(blanks) {
		return map[string]any{"kind": "blanks", "verified": false, "entered": false, "editor": ed, "blanks": len(blanks), "template": tmpl,
			"reason": "the solved program does not fit this exercise's template, so no blank was filled"}, nil
	}
	for i, v := range vals {
		bm, _ := blanks[i].(map[string]any)
		sel, _ := bm["selector"].(string)
		if sel == "" {
			return map[string]any{"kind": "blanks", "verified": false, "entered": false, "editor": ed, "reason": "the blank input could not be addressed exactly, so nothing was typed"}, nil
		}
		// the navigation engine fills the exact input and verifies its value by reading it back
		r, err := br.Do(ctx, "/v1/nav", map[string]any{"op": "interact", "action": "fill", "target": map[string]any{"css": sel}, "value": v, "session": session})
		if err != nil {
			return nil, fmt.Errorf("filling blank %d: %w", i+1, err)
		}
		if o := fmt.Sprint(r["outcome"]); o != "completed" && o != "no_action_needed" {
			return map[string]any{"kind": "blanks", "verified": false, "entered": false, "editor": ed, "values": vals,
				"reason": fmt.Sprintf("blank %d did not take the value: %s %v", i+1, o, r["reason"])}, nil
		}
	}
	after, _, err := readSection(ctx, br, session, idx)
	if err != nil {
		return nil, err
	}
	ok := 0
	for i, raw := range asSlice(after["blanks"]) {
		bm, _ := raw.(map[string]any)
		if i < len(vals) && strings.TrimSpace(fmt.Sprint(bm["value"])) == vals[i] {
			ok++
		}
	}
	out := map[string]any{"kind": "blanks", "verified": ok == len(vals), "entered": ok == len(vals), "editor": ed, "blanks": len(vals),
		"values": vals, "program": fmt.Sprint(after["program"]), "strategy": "blank-values-from-solution"}
	if ok == len(vals) {
		// the values were aligned from this program against the template, so template + values is this program
		out["code_hash"] = qureo.CodeHash(code)
	}
	return out, nil
}

var questionMarker = regexp.MustCompile(`(?m)^\s*(سؤال|Question|問題|質問)\s*[0-9０-９]*\s*[:：]?\s*$`)

// lastQuestion keeps the text after the last question marker when a statement holds several questions.
func lastQuestion(statement string) string {
	locs := questionMarker.FindAllStringIndex(statement, -1)
	if len(locs) < 2 {
		return statement
	}
	if q := strings.TrimSpace(statement[locs[len(locs)-1][1]:]); q != "" {
		return q
	}
	return statement
}

// reviewRe is a platform asking the learner to look at the code again after a run: the program was not accepted,
// even when its printed output looks right (live: QUREO checks the program's layout too).
var reviewRe = regexp.MustCompile(`(?i)لنراجع الكود|راجع الكود|let'?s review (the|your) code|review your code|コードを見直`)

// classifyRun is qureo.Classify plus the platform's "review the code" response, which is a failure.
func classifyRun(ev qureo.RunEvidence) qureo.Verdict {
	v := qureo.Classify(ev)
	if v.Verdict == "failure" {
		return v
	}
	for _, l := range append(append([]string{}, ev.NewErrors...), ev.NewLines...) {
		if reviewRe.MatchString(l) {
			v.Verdict, v.Matched = "failure", []string{strings.TrimSpace(l)}
			if v.Feedback == "" {
				v.Feedback = strings.TrimSpace(l)
			}
			return v
		}
	}
	return v
}

// sectionLocked reports whether an exercise section no longer accepts input: its editor is read-only, or every one
// of its blanks is disabled.
func sectionLocked(sec, ed map[string]any) bool {
	if ed != nil && ed["locked"] == true {
		return true
	}
	blanks := asSlice(sec["blanks"])
	if len(blanks) == 0 {
		return false
	}
	for _, raw := range blanks {
		if b, _ := raw.(map[string]any); b == nil || b["disabled"] != true {
			return false
		}
	}
	return true
}

// sameProgram compares two programs ignoring line-ending style, trailing spaces and non-breaking spaces.
func sameProgram(a, b string) bool {
	norm := func(s string) string {
		s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\u00a0", " ")
		lines := strings.Split(s, "\n")
		for i, l := range lines {
			lines[i] = strings.TrimRight(l, " \t")
		}
		return strings.TrimSpace(strings.Join(lines, "\n"))
	}
	return norm(a) != "" && norm(a) == norm(b)
}

var repeatCountRe = regexp.MustCompile(`(?i)(\d+)\s*(?:مرة|مرات|times|回)`)

// dropConflictingRepeats removes examples whose output is a single line repeated k times when the statement asks for a
// different number of repetitions.
func dropConflictingRepeats(statement string, examples []qureo.Example) []qureo.Example {
	m := repeatCountRe.FindStringSubmatch(statement)
	if m == nil || len(examples) == 0 {
		return examples
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return examples
	}
	var kept []qureo.Example
	for _, e := range examples {
		lines := strings.Split(strings.TrimSpace(e.Output), "\n")
		same := len(lines) > 1
		for _, l := range lines {
			if strings.TrimSpace(l) != strings.TrimSpace(lines[0]) {
				same = false
				break
			}
		}
		if same && len(lines) != n {
			continue
		}
		kept = append(kept, e)
	}
	return kept
}
