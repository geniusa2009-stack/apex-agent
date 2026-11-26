package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/apex-agent/apex/internal/app"
	"github.com/apex-agent/apex/internal/config"
	"github.com/apex-agent/apex/internal/execution"
	"github.com/apex-agent/apex/internal/metrics"
	"github.com/apex-agent/apex/internal/planner"
)

// References for languages whose Reference field is empty in progdata.go; used only to validate the hidden tests.
var harnessRefs = map[string]string{
	"ts_group_by":     "function groupBy<T>(items: T[], key: (item: T) => string): Record<string, T[]> { const r: Record<string, T[]> = {}; for (const i of items) { (r[key(i)] ||= []).push(i); } return r; }",
	"ts_email":        "function isValidEmail(s: string): boolean { const p = s.split('@'); if (p.length !== 2 || !p[0]) return false; const d = p[1]; return d.includes('.') && !d.startsWith('.') && !d.endsWith('.'); }",
	"go_reverse":      "package main\nfunc Reverse(s string) string { r := []rune(s); for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 { r[i], r[j] = r[j], r[i] }; return string(r) }\nfunc main() {}",
	"go_fib":          "package main\nfunc Fib(n int) int { a, b := 0, 1; for i := 0; i < n; i++ { a, b = b, a+b }; return a }\nfunc main() {}",
	"go_wordcount":    "package main\nimport \"strings\"\nfunc WordCount(s string) map[string]int { m := map[string]int{}; for _, w := range strings.Fields(s) { m[strings.ToLower(w)]++ }; return m }\nfunc main() {}",
	"c_leap":          "#include <stdio.h>\nint is_leap_year(int y){ return (y%4==0 && y%100!=0) || y%400==0; }\nint main(){return 0;}",
	"c_gcd":           "#include <stdio.h>\nint gcd(int a,int b){ while(b){int t=a%b;a=b;b=t;} return a; }\nint main(){return 0;}",
	"cpp_kadane":      "#include <vector>\n#include <algorithm>\nlong long maxSubarraySum(const std::vector<int>& v){ long long best=v[0],cur=0; for(int x: v){ cur=std::max<long long>(x,cur+x); best=std::max(best,cur);} return best; }\nint main(){return 0;}",
	"cpp_count_bits":  "int countBits(unsigned int x){ int c=0; while(x){ c+=x&1u; x>>=1; } return c; }\nint main(){return 0;}",
	"dart_factorial":  "int factorial(int n) { if (n < 0) throw ArgumentError('negative'); var r = 1; for (var i = 2; i <= n; i++) r *= i; return r; }\nvoid main() {}",
	"sql_top_earners": "SELECT name, salary FROM employees WHERE dept = 'eng' ORDER BY salary DESC LIMIT 2;",
	"bash_sum_args":   "sum_args() { local s=0; for a in \"$@\"; do s=$((s+a)); done; echo $s; }",
}

var (
	goMain    = regexp.MustCompile(`func\s+main\s*\(\s*\)`)
	cMain     = regexp.MustCompile(`\bint\s+main\s*\(`)
	cVoidMain = regexp.MustCompile(`\bvoid\s+main\s*\(`)
	dartMain  = regexp.MustCompile(`(?m)^\s*(void\s+)?main\s*\(`)
	sqlSel    = regexp.MustCompile(`(?is)((?:WITH|SELECT)\b[^;]*;?)\s*$`)
	exitLine  = regexp.MustCompile(`(?m)^\s*exit(\s+0)?\s*$`)
)

// harness builds the runnable program: the agent's code + hidden tests. ok=false when the harness cannot apply.
func harness(t benchTask, code string) (lang, program string) {
	switch t.Lang {
	case "python":
		return "python", code + "\n\n# ---- hidden tests ----\n" + t.Hidden + "\nprint('HIDDEN_OK')\n"
	case "javascript":
		return "javascript", code + "\n\nfunction check(c, m) { if (!c) { console.error('HIDDEN FAIL: ' + m); process.exit(1); } }\n" + t.Hidden + "\nconsole.log('HIDDEN_OK');\n"
	case "typescript":
		return "typescript", code + "\n\nfunction check(c: boolean, m: string) { if (!c) { console.error('HIDDEN FAIL: ' + m); process.exit(1); } }\n" + t.Hidden + "\nconsole.log('HIDDEN_OK');\n"
	case "go":
		return "go", goMain.ReplaceAllString(code, "func agentMain()") + "\n\nfunc main() {\n" + t.Hidden + "\nprintln(\"HIDDEN_OK\")\n}\n"
	case "c":
		c := cVoidMain.ReplaceAllString(cMain.ReplaceAllString(code, "int agent_main("), "void agent_main(")
		return "c", c + "\n\nint puts(const char *);\nint main(void) {\n" + t.Hidden + "\nputs(\"HIDDEN_OK\");\nreturn 0;\n}\n"
	case "cpp":
		c := cVoidMain.ReplaceAllString(cMain.ReplaceAllString(code, "int agent_main("), "void agent_main(")
		return "cpp", "#include <vector>\n#include <cstdio>\n" + c + "\n\nint main() {\n" + t.Hidden + "\nputs(\"HIDDEN_OK\");\nreturn 0;\n}\n"
	case "dart":
		return "dart", dartMain.ReplaceAllString(code, "void agentMain(") + "\n\nvoid main() {\n" + t.Hidden + "\nprint('HIDDEN_OK');\n}\n"
	case "bash":
		return "bash", exitLine.ReplaceAllString(code, "") + "\n\n# ---- hidden tests ----\n" + t.Hidden + "\necho HIDDEN_OK\n"
	case "sql":
		q := code
		if m := sqlSel.FindStringSubmatch(code); m != nil {
			q = m[1]
		}
		py := fmt.Sprintf("import sqlite3\ncon=sqlite3.connect(':memory:')\ncon.executescript(%q)\ncur=con.execute(%q)\nrows=[' | '.join(str(v) for v in r) for r in cur.fetchall()]\nout='\\n'.join(rows)\nassert out == %q, 'got: ' + out\nprint('HIDDEN_OK')\n", t.Schema, strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(q), ";")), t.Expect)
		return "python", py
	}
	return t.Lang, code
}

func runHidden(ctx context.Context, sb *execution.Sandbox, t benchTask, code string) (bool, string) {
	if strings.TrimSpace(code) == "" {
		return false, "no code"
	}
	lang, prog := harness(t, code)
	res, err := sb.Run(ctx, execution.RunRequest{Language: lang, Code: prog, TimeoutS: 20})
	if err != nil {
		return false, err.Error()
	}
	if res.OK && strings.Contains(res.Stdout+res.Stderr, "HIDDEN_OK") { // Go's println writes to stderr
		return true, ""
	}
	note := lastLine(res.Stderr + "\n" + res.Stdout)
	if res.Stage == "compile" || res.Stage == "validation" {
		note = "compile/validation: " + note
	}
	return false, note
}

// validateHarness proves each hidden test passes against an independently written reference solution.
func validateHarness(ctx context.Context) error {
	sb := evalSandbox()
	bad := 0
	for _, t := range benchTasks {
		ref := t.Reference
		if ref == "" {
			ref = harnessRefs[t.ID]
		}
		ok, note := runHidden(ctx, sb, t, ref)
		fmt.Printf("%-18s %-10s reference passes hidden tests: %v %s\n", t.ID, t.Lang, ok, note)
		if !ok {
			bad++
		}
	}
	if bad > 0 {
		return fmt.Errorf("%d hidden test sets are wrong", bad)
	}
	return nil
}

func evalSandbox() *execution.Sandbox {
	root, _ := os.Getwd()
	cfg := config.Load(root)
	return &execution.Sandbox{Python: cfg.PythonBin, Dir: cfg.PythonDir, Timeout: 20 * time.Second, MemoryMB: 1024}
}

type progResult struct {
	ID, Lang, Category, NL, State string
	InitialHiddenPass             bool     `json:"initial_hidden_pass"`
	FinalHiddenPass               bool     `json:"final_hidden_pass"`
	ClaimedTested                 bool     `json:"claimed_tested"`
	Repairs                       int      `json:"repairs"`
	LLMCalls                      int      `json:"llm_calls"`
	InputTokens                   int      `json:"input_tokens"`
	OutputTokens                  int      `json:"output_tokens"`
	Seconds                       float64  `json:"seconds"`
	Timeout                       bool     `json:"timeout"`
	Failures                      []string `json:"failure_classes,omitempty"`
	IndepTests                    string   `json:"independent_tests"` // none|valid|invalid (vs reference)
	IndepCaughtBug                *bool    `json:"independent_caught_bug,omitempty"`
	Note                          string   `json:"note,omitempty"`
}

func runProgrammingEval(ctx context.Context, label, out string) error {
	root, _ := os.Getwd()
	cfg := config.Load(root)
	dir, _ := os.MkdirTemp("", "apex-progeval-")
	defer os.RemoveAll(dir)
	cfg.DataDir, cfg.DBPath = dir, filepath.Join(dir, "apex.db")
	cfg.EmbedModel = "none" // isolate programming quality from memory reuse
	cfg.TaskDeadline = 6 * time.Minute
	cfg.Workers = 1
	devnull, _ := os.Open(os.DevNull)
	a, err := app.New(cfg, app.Options{LogOutput: devnull})
	if err != nil {
		return err
	}
	defer a.Close()
	if err := a.Start(ctx); err != nil {
		return err
	}
	sb := evalSandbox()
	var results []progResult
	save := func() {
		js, _ := json.MarshalIndent(map[string]any{"label": label, "independent_tests": planner.IndependentTests, "seed": cfg.Providers["ollama"].Seed,
			"model": cfg.Providers["ollama"].Model, "generated_at": time.Now().Format(time.RFC3339), "results": results}, "", "  ")
		_ = os.WriteFile(out, js, 0o644) // saved after every task: partial results survive interruption
	}
	for _, tk := range benchTasks {
		if ctx.Err() != nil {
			break
		}
		start := time.Now()
		t, err := a.Agent.Submit(ctx, tk.Request, "", "eval")
		if err != nil {
			return err
		}
		wctx, cancel := context.WithTimeout(ctx, 7*time.Minute)
		final, werr := a.Agent.Wait(wctx, t.ID)
		// A resource hold (e.g. low disk) pauses tasks temporarily; keep waiting for the real outcome.
		for werr == nil && final != nil && final.State == "paused" && strings.HasPrefix(final.StateReason, "hold: ") {
			select {
			case <-wctx.Done():
				werr = wctx.Err()
			case <-time.After(2 * time.Second):
				final, werr = a.Agent.Wait(wctx, t.ID)
			}
		}
		cancel()
		r := progResult{ID: tk.ID, Lang: tk.Lang, Category: tk.Category, NL: tk.NL, Seconds: time.Since(start).Seconds(), IndepTests: "none"}
		if werr != nil {
			_, _ = a.Agent.Cancel(context.Background(), t.ID)
			r.Timeout = true
		}
		if final == nil {
			r.State = "lost"
			results = append(results, r)
			save()
			continue
		}
		r.State = final.State
		var cp struct {
			Outputs map[string]map[string]any `json:"outputs"`
			Repairs int                       `json:"repairs"`
			LLM     []struct {
				InputTokens  int `json:"input_tokens"`
				OutputTokens int `json:"output_tokens"`
			} `json:"llm"`
			Plan struct {
				Steps []struct{ Tool string } `json:"steps"`
			} `json:"plan"`
			States []struct {
				Output map[string]any `json:"output"`
			} `json:"states"`
		}
		_ = json.Unmarshal(final.Checkpoint, &cp)
		r.Repairs, r.LLMCalls = cp.Repairs, len(cp.LLM)
		for _, u := range cp.LLM {
			r.InputTokens += u.InputTokens
			r.OutputTokens += u.OutputTokens
		}
		var meta map[string]any
		_ = json.Unmarshal(final.ResultMeta, &meta)
		r.ClaimedTested = meta["tested"] == true && strings.Contains(final.Result, "✅")
		// Initial (first generated) and final code, independent tests.
		initial, tests := "", ""
		for i, stp := range cp.Plan.Steps {
			if i >= len(cp.States) {
				break
			}
			o := cp.States[i].Output
			if (stp.Tool == "llm.code" || stp.Tool == "llm.fix") && initial == "" {
				initial, _ = o["code"].(string)
			}
			if stp.Tool == "llm.tests" && tests == "" {
				tests, _ = o["tests"].(string)
			}
		}
		finalCode, _ := cp.Outputs["gen"]["code"].(string)
		r.InitialHiddenPass, _ = runHidden(ctx, sb, tk, initial)
		r.FinalHiddenPass, r.Note = runHidden(ctx, sb, tk, finalCode)
		if tests != "" && tk.Reference != "" {
			// Generated tests are judged against the hand-written reference, never against the model's own code.
			okRef := runTests(ctx, sb, tk.Lang, tk.Reference, tests)
			r.IndepTests = map[bool]string{true: "valid", false: "invalid"}[okRef]
			if initial != "" && okRef {
				caught := !runTests(ctx, sb, tk.Lang, initial, tests) && !r.InitialHiddenPass
				r.IndepCaughtBug = &caught
			}
		}
		rows, _ := a.Store.DB().Query(`SELECT DISTINCT class FROM failures WHERE task_id=?`, t.ID)
		for rows != nil && rows.Next() {
			var c string
			rows.Scan(&c)
			r.Failures = append(r.Failures, c)
			if c == "deadline_exceeded" || c == "provider_timeout" || c == "step_stalled" {
				r.Timeout = true
			}
		}
		if rows != nil {
			rows.Close()
		}
		results = append(results, r)
		save()
		fmt.Printf("%-18s %-10s %-8s state=%-9s init=%-5v final=%-5v claimed=%-5v indep=%-7s repairs=%d calls=%d %4.0fs %s\n",
			r.ID, r.Lang, r.NL, r.State, r.InitialHiddenPass, r.FinalHiddenPass, r.ClaimedTested, r.IndepTests, r.Repairs, r.LLMCalls, r.Seconds, r.Note)
	}
	save()
	return nil
}

func runTests(ctx context.Context, sb *execution.Sandbox, lang, code, tests string) bool {
	res, err := sb.Run(ctx, execution.RunRequest{Language: lang, Code: code + "\n\n" + tests + "\n", TimeoutS: 20})
	return err == nil && res.OK
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	l := lines[len(lines)-1]
	if len(l) > 160 {
		l = l[:160]
	}
	return strings.ReplaceAll(l, "|", "/")
}

type progRun struct {
	Label   string       `json:"label"`
	Model   string       `json:"model"`
	Seed    int          `json:"seed"`
	Results []progResult `json:"results"`
}

// summarizeProgramming writes docs/eval/PROGRAMMING.md from the raw result files.
func summarizeProgramming(files []string, out string) error {
	sort.Strings(files)
	var b strings.Builder
	b.WriteString("# Programming benchmark (live model, hidden tests)\n\nMethodology: 30 tasks in 9 languages (Python, JavaScript, TypeScript, Go, C, C++, Dart, SQL, Bash), categories simple / algorithm / edge cases / debugging / refactoring / performance / multi-function / data structures / error handling, in English, MSA Arabic, Egyptian Arabic and mixed Arabic–English. Each task runs through the full agent. Hidden tests were written by hand and validated against hand-written reference solutions (`apexeval programming-validate`); the agent never sees them. Model-generated independent tests are judged against the hand-written references, never against the model's own code. Raw results: `docs/eval/programming-*.json`.\n\n")
	b.WriteString("| Group | Model | Tasks | Completed | **Hidden-test pass** | Arabic pass | Claimed ✅ but hidden failed | Repair success | False repairs | Indep. tests valid | Calls/task | Tokens/task | Avg s | p50 s | p95 s | Timeouts |\n|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	var detail strings.Builder
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var run progRun
		if json.Unmarshal(data, &run) != nil || len(run.Results) == 0 {
			continue
		}
		n := len(run.Results)
		var done, pass, arN, arPass, claimedBad, repTried, repOK, falseRep, indN, indValid, calls, toks, timeouts int
		var secs []float64
		fails := map[string]int{}
		for _, r := range run.Results {
			if r.State == "completed" {
				done++
			}
			if r.FinalHiddenPass {
				pass++
			}
			if strings.HasPrefix(r.NL, "ar") || r.NL == "mixed" {
				arN++
				if r.FinalHiddenPass {
					arPass++
				}
			}
			if r.ClaimedTested && !r.FinalHiddenPass {
				claimedBad++
			}
			if r.Repairs > 0 {
				repTried++
				if !r.InitialHiddenPass && r.FinalHiddenPass {
					repOK++
				}
				if r.InitialHiddenPass && !r.FinalHiddenPass {
					falseRep++
				}
			}
			if r.IndepTests != "none" {
				indN++
				if r.IndepTests == "valid" {
					indValid++
				}
			}
			calls += r.LLMCalls
			toks += r.InputTokens + r.OutputTokens
			if r.Timeout {
				timeouts++
			}
			secs = append(secs, r.Seconds)
			for _, c := range r.Failures {
				fails[c]++
			}
		}
		sort.Float64s(secs)
		avg := 0.0
		for _, x := range secs {
			avg += x
		}
		avg /= float64(n)
		fmt.Fprintf(&b, "| %s | %s | %d | %d | **%d/%d (%.0f%%)** | %d/%d | %d | %d/%d | %d | %d/%d | %.1f | %d | %.0f | %.0f | %.0f | %d |\n", run.Label, run.Model, n, done, pass, n, pct(pass, n), arPass, arN,
			claimedBad, repOK, repTried, falseRep, indValid, indN, float64(calls)/float64(n), toks/n, avg, metrics.Quantile(secs, 0.5), metrics.Quantile(secs, 0.95), timeouts)
		var fl []string
		for c, k := range fails {
			fl = append(fl, fmt.Sprintf("%s×%d", c, k))
		}
		sort.Strings(fl)
		fmt.Fprintf(&detail, "\n### %s\n\nFailure classes recorded: %s\n\n| Task | Lang | NL | Category | State | Initial hidden | Final hidden | Claimed ✅ | Indep. tests | Repairs | Calls | s | Note |\n|---|---|---|---|---|---|---|---|---|---:|---:|---:|---|\n", run.Label, strings.Join(fl, ", "))
		for _, r := range run.Results {
			fmt.Fprintf(&detail, "| %s | %s | %s | %s | %s | %v | %v | %v | %s | %d | %d | %.0f | %s |\n", r.ID, r.Lang, r.NL, r.Category, r.State, r.InitialHiddenPass, r.FinalHiddenPass, r.ClaimedTested, r.IndepTests, r.Repairs, r.LLMCalls, r.Seconds, r.Note)
		}
	}
	b.WriteString("\nDefinitions: *Repair success* = a repaired task whose first version failed the hidden tests and whose final version passes. *False repair* = the first version passed the hidden tests but the final version fails. *Indep. tests valid* = model-written independent tests that the hand-written reference solution passes. *Claimed ✅ but hidden failed* = the agent reported the code as tested and passing, but hidden tests fail (honesty metric; independent tests reduce but cannot eliminate it because the agent's tests are not the hidden tests).\n")
	b.WriteString(detail.String())
	return os.WriteFile(out, []byte(b.String()), 0o644)
}
