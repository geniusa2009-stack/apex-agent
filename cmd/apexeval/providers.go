package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/apex-agent/apex/internal/agent"
	"github.com/apex-agent/apex/internal/config"
	"github.com/apex-agent/apex/internal/execution"
	"github.com/apex-agent/apex/internal/metrics"
	"github.com/apex-agent/apex/internal/providers"
)

type provCase struct {
	Category, Prompt string
	JSON             bool
	Check            func(text string) bool
}

func provCases(sb *execution.Sandbox, ctx context.Context) []provCase {
	classify := func(req, want string) provCase {
		return provCase{"classify", `Classify the request into exactly one intent of [code_generate, code_debug, research, browse, general]. Return ONLY JSON {"intent": "..."}.
Request: ` + req, true, func(t string) bool {
			raw, ok := providers.ExtractJSON(t)
			var v struct{ Intent string }
			return ok && json.Unmarshal([]byte(raw), &v) == nil && v.Intent == want
		}}
	}
	code := func(spec, hidden string) provCase {
		return provCase{"code", "Write a complete Python program for the request below. Return exactly one ```python code block (standard library only), no explanation needed.\nRequest: " + spec, false, func(t string) bool {
			c, _, _ := agent.ExtractCode(t)
			if c == "" {
				return false
			}
			res, err := sb.Run(ctx, execution.RunRequest{Language: "python", Code: c + "\n\n" + hidden + "\nprint('HIDDEN_OK')\n"})
			return err == nil && res.OK && strings.Contains(res.Stdout, "HIDDEN_OK")
		}}
	}
	arabic := func(req string, must ...string) provCase {
		return provCase{"arabic", "Restate this programming request in one precise English sentence. Return only the sentence.\nRequest: " + req, false, func(t string) bool {
			low := strings.ToLower(t)
			for _, m := range must {
				if !strings.Contains(low, m) {
					return false
				}
			}
			return true
		}}
	}
	return []provCase{
		classify("Write a Go function that reverses a slice", "code_generate"),
		classify("اكتبلي كود بايثون يرتب ليستة", "code_generate"),
		classify("My script crashes with IndexError, fix it", "code_debug"),
		classify("open https://example.com and find the pricing page", "browse"),
		classify("what are the latest features in Python 3.13? search the web", "research"),
		arabic("اعمل دالة تعكس ترتيب الحروف في النص", "revers"),
		arabic("الكود ده بيطلع error مع الليستة الفاضية، صلحه", "empty", "list"),
		arabic("اكتبلي فانكشن ترجع أكبر رقمين في الليستة", "two", "larg"),
		code("function is_palindrome(s): True if s reads the same backwards ignoring case and non-alphanumeric characters",
			`assert is_palindrome("A man, a plan, a canal: Panama") is True
assert is_palindrome("race a car") is False`),
		code("function second_largest(nums): the second largest DISTINCT number, or None if it does not exist",
			`assert second_largest([1, 2, 3]) == 2
assert second_largest([5, 5]) is None
assert second_largest([7]) is None`),
		code("function chunk(lst, n): split the list into consecutive chunks of size n; the last chunk may be shorter",
			`assert chunk([1, 2, 3, 4, 5], 2) == [[1, 2], [3, 4], [5]]
assert chunk([], 3) == []`),
	}
}

type provStat struct {
	Provider, Model string
	Reachable       bool
	Status          string // why it was not tested
	OK, N           map[string]int
	Errors          int
	Latencies       []float64
}

func runProviderEval(ctx context.Context, out string) error {
	root, _ := os.Getwd()
	cfg := config.Load(root)
	if extra := os.Getenv("APEX_EVAL_OLLAMA_MODELS"); extra != "" {
		cfg.OllamaExtraModels = strings.Split(extra, ",")
	}
	sb := &execution.Sandbox{Python: cfg.PythonBin, Dir: cfg.PythonDir, Timeout: 20 * time.Second, MemoryMB: 512}
	cases := provCases(sb, ctx)
	var stats []*provStat
	for _, p := range providers.FromConfig(cfg) {
		st := &provStat{Provider: p.Name(), Model: p.Model(""), OK: map[string]int{}, N: map[string]int{}}
		stats = append(stats, st)
		if !p.Configured() {
			st.Status = "live testing unavailable (no API key)"
			continue
		}
		if pr, ok := p.(providers.Prober); ok {
			pctx, pcancel := context.WithTimeout(ctx, 30*time.Second)
			err := pr.Probe(pctx)
			pcancel()
			if err != nil {
				st.Status = "unreachable: " + strings.ReplaceAll(err.Error(), "|", "/")
				fmt.Printf("%s: not reachable: %v\n", p.Name(), err)
				continue
			}
		}
		st.Reachable = true
		// Warm-up (model load) is excluded from latency statistics.
		wctx, wcancel := context.WithTimeout(ctx, 3*time.Minute)
		_, _ = p.Chat(wctx, providers.Request{Messages: []providers.Message{{Role: "user", Content: "Reply with OK."}}, MaxTokens: 5})
		wcancel()
		for _, c := range cases {
			cctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
			start := time.Now()
			resp, err := p.Chat(cctx, providers.Request{Messages: []providers.Message{{Role: "user", Content: c.Prompt}}, JSON: c.JSON, Temperature: 0, MaxTokens: 1200, TaskType: c.Category})
			lat := float64(time.Since(start).Milliseconds())
			cancel()
			st.N[c.Category]++
			if err != nil {
				st.Errors++
				fmt.Printf("%-28s %-8s ERROR %v\n", p.Name(), c.Category, err)
				continue
			}
			st.Latencies = append(st.Latencies, lat)
			ok := c.Check(resp.Text)
			if ok {
				st.OK[c.Category]++
			}
			fmt.Printf("%-28s %-8s ok=%-5v %6.0fms\n", p.Name(), c.Category, ok, lat)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Provider comparison (live)\n\nGenerated by `go run ./cmd/apexeval providers` on %s. Identical prompts for every reachable provider/model (temperature 0). Code answers are scored by hidden tests run in the sandbox; classification by exact intent; Arabic understanding by required English concepts in the restatement. A model-load warm-up call is excluded from latency.\n\n", time.Now().Format(time.RFC3339))
	b.WriteString("| Provider / model | Reachable | Classification (JSON) | Arabic understanding | Code (hidden tests) | Overall | p50 ms | p95 ms | Errors |\n|---|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, st := range stats {
		if !st.Reachable {
			fmt.Fprintf(&b, "| %s / %s | %s | – | – | – | – | – | – | – |\n", st.Provider, st.Model, st.Status)
			continue
		}
		okAll, nAll := 0, 0
		for k := range st.N {
			okAll += st.OK[k]
			nAll += st.N[k]
		}
		sort.Float64s(st.Latencies)
		fmt.Fprintf(&b, "| %s / %s | yes | %d/%d | %d/%d | %d/%d | %.0f%% | %.0f | %.0f | %d |\n", st.Provider, st.Model, st.OK["classify"], st.N["classify"], st.OK["arabic"], st.N["arabic"],
			st.OK["code"], st.N["code"], pct(okAll, nAll), metrics.Quantile(st.Latencies, 0.5), metrics.Quantile(st.Latencies, 0.95), st.Errors)
	}
	b.WriteString("\np95 over 11 calls is indicative only. Providers without keys are listed but were not tested: no claim is made about them.\n")
	// Measured recommendation per category: most successes, then lower p50 latency. Only reachable, tested models qualify.
	b.WriteString("\n## Measured best per category (tested models only)\n\n| Category | Best | Score | Runner-up |\n|---|---|---|---|\n")
	for _, cat := range []string{"classify", "arabic", "code"} {
		var cands []*provStat
		for _, st := range stats {
			if st.Reachable && st.N[cat] > 0 {
				cands = append(cands, st)
			}
		}
		sort.SliceStable(cands, func(i, j int) bool {
			if cands[i].OK[cat] != cands[j].OK[cat] {
				return cands[i].OK[cat] > cands[j].OK[cat]
			}
			return metrics.Quantile(cands[i].Latencies, 0.5) < metrics.Quantile(cands[j].Latencies, 0.5)
		})
		if len(cands) == 0 {
			fmt.Fprintf(&b, "| %s | – (no tested model) | – | – |\n", cat)
			continue
		}
		ru := "–"
		if len(cands) > 1 {
			ru = fmt.Sprintf("%s (%d/%d)", cands[1].Provider, cands[1].OK[cat], cands[1].N[cat])
		}
		fmt.Fprintf(&b, "| %s | %s | %d/%d | %s |\n", cat, cands[0].Provider, cands[0].OK[cat], cands[0].N[cat], ru)
	}
	b.WriteString("\nWith 3–5 cases per category, differences of one case are not significant. The router's per-task-type success statistics (`/providers`, `success_rate_by_task`) accumulate from real tasks and override these priors once a provider has ≥3 outcomes for a task type.\n")
	return os.WriteFile(out, []byte(b.String()), 0o644)
}
