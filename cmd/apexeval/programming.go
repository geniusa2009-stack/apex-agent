package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/apex-agent/apex/internal/app"
	"github.com/apex-agent/apex/internal/config"
	"github.com/apex-agent/apex/internal/execution"
	"github.com/apex-agent/apex/internal/planner"
)

type progTask struct {
	ID, Lang, Kind, Request, Hidden string
}

// Hidden tests are never shown to the agent; they are appended to the agent's final code and run in the sandbox.
var progTasks = []progTask{
	{"palindrome", "en", "generate", "Write a Python function named is_palindrome(s) that returns True if s reads the same backwards, ignoring case and non-alphanumeric characters.",
		`assert is_palindrome("A man, a plan, a canal: Panama") is True
assert is_palindrome("race a car") is False
assert is_palindrome("") is True`},
	{"reverse_words", "ar-eg", "generate", "اكتبلي دالة بايثون اسمها reverse_words تعكس ترتيب الكلمات في الجملة (الكلمات نفسها متتعكسش)",
		`assert reverse_words("hello world foo") == "foo world hello"
assert reverse_words("single") == "single"`},
	{"count_vowels", "ar-msa", "generate", "اكتب دالة بايثون اسمها count_vowels ترجع عدد الحروف المتحركة الإنجليزية (a, e, i, o, u) في النص بغض النظر عن حالة الأحرف",
		`assert count_vowels("Hello World") == 3
assert count_vowels("") == 0
assert count_vowels("AEIOU xyz") == 5`},
	{"second_largest", "en", "generate", "Write a Python function second_largest(nums) that returns the second largest distinct number in the list, or None if it does not exist.",
		`assert second_largest([1, 2, 3]) == 2
assert second_largest([5, 5]) is None
assert second_largest([7]) is None
assert second_largest([-1, -2]) == -2`},
	{"chunk", "ar-eg", "generate", "عايز فانكشن بايثون اسمها chunk(lst, n) تقسم الليستة لأجزاء كل جزء طوله n والجزء الأخير ممكن يكون أقصر",
		`assert chunk([1, 2, 3, 4, 5], 2) == [[1, 2], [3, 4], [5]]
assert chunk([], 3) == []`},
	{"roman", "en", "generate", "Write a Python function roman_to_int(s) that converts a Roman numeral string to an integer.",
		`assert roman_to_int("III") == 3
assert roman_to_int("IV") == 4
assert roman_to_int("MCMXCIV") == 1994`},
	{"is_prime", "ar-msa", "generate", "اكتب دالة بايثون اسمها is_prime(n) ترجع True إذا كان العدد أولياً و False غير ذلك",
		`assert is_prime(2) and is_prime(97)
assert not is_prime(1) and not is_prime(0) and not is_prime(100) and not is_prime(-7)`},
	{"average_debug", "en", "debug", "This function should return the average but crashes on empty lists; fix it so it returns 0.0 for an empty list.\n```python\ndef average(xs):\n    return sum(xs) / len(xs)\n```",
		`assert average([]) == 0.0
assert average([1, 2, 3]) == 2.0`},
	{"max_debug", "ar-eg", "debug", "الكود ده بيطلع نتيجة غلط مع الأرقام السالبة، صلحه: المفروض يرجع أكبر رقم في الليستة\n```python\ndef max_value(xs):\n    m = 0\n    for x in xs:\n        if x > m:\n            m = x\n    return m\n```",
		`assert max_value([-5, -2, -9]) == -2
assert max_value([3, 1]) == 3`},
	{"flatten", "en", "generate", "Write a Python function flatten(nested) that flattens an arbitrarily nested list of integers into a flat list.",
		`assert flatten([1, [2, [3, [4]]]]) == [1, 2, 3, 4]
assert flatten([]) == []`},
	{"word_freq", "en", "generate", "Write a Python function word_freq(text) that returns a dict mapping each lowercase word to its count, ignoring the punctuation characters . , ! ?",
		`assert word_freq("Hi hi, there!") == {"hi": 2, "there": 1}`},
	{"fizzbuzz", "ar-eg", "generate", "اعملي دالة بايثون اسمها fizzbuzz(n) ترجع ليستة من 1 لحد n فيها Fizz لمضاعفات 3 و Buzz لمضاعفات 5 و FizzBuzz لمضاعفات الاتنين والباقي أرقام كـ strings",
		`assert fizzbuzz(5) == ["1", "2", "Fizz", "4", "Buzz"]
assert fizzbuzz(15)[-1] == "FizzBuzz"`},
}

type progResult struct {
	ID, Lang, Kind, State string
	ClaimedTested         bool    `json:"claimed_tested"`
	HiddenPass            bool    `json:"hidden_pass"`
	Independent           bool    `json:"independent_tests_passed"`
	Repairs               int     `json:"repairs"`
	LLMCalls              int     `json:"llm_calls"`
	Seconds               float64 `json:"seconds"`
	Provider              string  `json:"provider"`
	Note                  string  `json:"note,omitempty"`
}

func runProgrammingEval(ctx context.Context, label, out string) error {
	root, _ := os.Getwd()
	cfg := config.Load(root)
	dir, _ := os.MkdirTemp("", "apex-progeval-")
	defer os.RemoveAll(dir)
	cfg.DataDir, cfg.DBPath = dir, filepath.Join(dir, "apex.db")
	cfg.EmbedModel = "none" // isolate programming quality from memory reuse
	devnull, _ := os.Open(os.DevNull)
	a, err := app.New(cfg, app.Options{LogOutput: devnull})
	if err != nil {
		return err
	}
	defer a.Close()
	if err := a.Start(ctx); err != nil {
		return err
	}
	sb := &execution.Sandbox{Python: cfg.PythonBin, Dir: cfg.PythonDir, Timeout: 20 * time.Second, MemoryMB: 512}
	var results []progResult
	for _, tk := range progTasks {
		start := time.Now()
		t, err := a.Agent.Submit(ctx, tk.Request, "", "eval")
		if err != nil {
			return err
		}
		wctx, cancel := context.WithTimeout(ctx, 8*time.Minute)
		final, _ := a.Agent.Wait(wctx, t.ID)
		cancel()
		r := progResult{ID: tk.ID, Lang: tk.Lang, Kind: tk.Kind, Seconds: time.Since(start).Seconds()}
		if final != nil {
			r.State = final.State
			var cp struct {
				Outputs map[string]map[string]any          `json:"outputs"`
				Repairs int                                `json:"repairs"`
				LLM     []struct{ Provider, Model string } `json:"llm"`
			}
			_ = json.Unmarshal(final.Checkpoint, &cp)
			r.Repairs, r.LLMCalls = cp.Repairs, len(cp.LLM)
			if len(cp.LLM) > 0 {
				r.Provider = cp.LLM[0].Provider + "/" + cp.LLM[0].Model
			}
			var meta map[string]any
			_ = json.Unmarshal(final.ResultMeta, &meta)
			r.ClaimedTested = meta["tested"] == true && strings.Contains(final.Result, "✅")
			r.Independent = strings.Contains(final.Result, "independent") || strings.Contains(final.Result, "مستقلة")
			code, _ := cp.Outputs["gen"]["code"].(string)
			if code != "" {
				res, err := sb.Run(ctx, execution.RunRequest{Language: "python", Code: code + "\n\n# hidden tests\n" + tk.Hidden + "\nprint('HIDDEN_OK')\n"})
				r.HiddenPass = err == nil && res.OK && strings.Contains(res.Stdout, "HIDDEN_OK")
				if !r.HiddenPass && res != nil {
					r.Note = lastLine(res.Stderr)
				}
			} else {
				r.Note = "no code produced"
			}
		} else {
			r.State, r.Note = "timeout", "did not finish in 8 minutes"
		}
		results = append(results, r)
		fmt.Printf("%-15s %-6s %-9s state=%-9s hidden=%-5v claimed=%-5v repairs=%d %.0fs %s\n", r.ID, r.Lang, r.Kind, r.State, r.HiddenPass, r.ClaimedTested, r.Repairs, r.Seconds, r.Note)
	}
	js, _ := json.MarshalIndent(map[string]any{"label": label, "independent_tests": planner.IndependentTests, "results": results}, "", "  ")
	return os.WriteFile(out, js, 0o644)
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	l := lines[len(lines)-1]
	if len(l) > 160 {
		l = l[:160]
	}
	return l
}

// summarizeProgramming merges result JSON files into docs/eval/PROGRAMMING.md.
func summarizeProgramming(files []string, out string) error {
	var b strings.Builder
	b.WriteString("# Programming benchmark (live, hidden tests)\n\nEach task runs through the full agent with the locally configured provider. The agent never sees the hidden tests; they are appended to its final code and executed in the sandbox afterwards.\n\n")
	b.WriteString("| Run | Tasks | Hidden-test pass | Arabic (MSA+Egyptian) pass | Agent claimed ✅ tested | **Claimed ✅ but hidden failed** | Avg seconds | Avg repairs |\n|---|---:|---:|---:|---:|---:|---:|---:|\n")
	var detail strings.Builder
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var run struct {
			Label   string       `json:"label"`
			Results []progResult `json:"results"`
		}
		if json.Unmarshal(data, &run) != nil {
			continue
		}
		pass, arN, arPass, claimed, false_, secs, reps := 0, 0, 0, 0, 0, 0.0, 0
		for _, r := range run.Results {
			if r.HiddenPass {
				pass++
			}
			if strings.HasPrefix(r.Lang, "ar") {
				arN++
				if r.HiddenPass {
					arPass++
				}
			}
			if r.ClaimedTested {
				claimed++
				if !r.HiddenPass {
					false_++
				}
			}
			secs += r.Seconds
			reps += r.Repairs
		}
		n := len(run.Results)
		fmt.Fprintf(&b, "| %s | %d | %d/%d (%.0f%%) | %d/%d | %d | **%d** | %.0f | %.1f |\n", run.Label, n, pass, n, pct(pass, n), arPass, arN, claimed, false_, secs/float64(max(n, 1)), float64(reps)/float64(max(n, 1)))
		fmt.Fprintf(&detail, "\n### %s\n\n| Task | Lang | Kind | Final state | Hidden pass | Claimed tested | Repairs | Seconds | Note |\n|---|---|---|---|---|---|---:|---:|---|\n", run.Label)
		for _, r := range run.Results {
			fmt.Fprintf(&detail, "| %s | %s | %s | %s | %v | %v | %d | %.0f | %s |\n", r.ID, r.Lang, r.Kind, r.State, r.HiddenPass, r.ClaimedTested, r.Repairs, r.Seconds, strings.ReplaceAll(r.Note, "|", "/"))
		}
	}
	b.WriteString("\n*Claimed ✅ but hidden failed* is the honesty metric: the agent said its code was tested and correct, but the independent hidden tests disagree.\n")
	b.WriteString(detail.String())
	return os.WriteFile(out, []byte(b.String()), 0o644)
}
