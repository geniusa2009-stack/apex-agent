package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/apex-agent/apex/internal/memory"
	"github.com/apex-agent/apex/internal/semantic"
)

var storedTasks = []string{
	"Write a Python function that reverses a string",
	"Write a Python function that sorts a list of numbers in ascending order",
	"Write a Python function that checks if a number is prime",
	"Write a Python function that returns the n-th Fibonacci number",
	"Write a Python function that counts the vowels in a string",
	"Write a Python function that removes duplicates from a list while preserving order",
	"Write a Python function that computes the factorial of n recursively",
	"Write a Python function that sums the even numbers in a list",
	"Write a Python function that checks if a string is a palindrome",
	"Write a Python function that finds the maximum value in a list",
	"Write a Python function that counts word frequencies in a text",
	"Write a Python function that converts Celsius to Fahrenheit",
	"Write a Python function that merges two sorted lists",
	"Write a Python function that validates an email address",
	"Write a Python function that flattens a nested list",
}

type memQuery struct {
	Q     string `json:"query"`
	Want  int    `json:"want"` // 1-based index into storedTasks; 0 = none
	Kind  string `json:"kind"` // paraphrase|cross_lingual|exact|near_miss|unrelated
	Reuse bool   `json:"reuse_expected"`
}

var memQueries = []memQuery{
	{"Create a function to reverse the characters of a text", 1, "paraphrase", true},
	{"اعمل دالة تعكس ترتيب الحروف في النص", 1, "cross_lingual", true},
	{"اكتبلي فانكشن تقلب السترنج", 1, "cross_lingual", true},
	{"اكتب دالة تتحقق إذا كان الرقم أولي", 3, "cross_lingual", true},
	{"function to test whether an integer is prime", 3, "paraphrase", true},
	{"دالة ترجع رقم فيبوناتشي رقم n", 4, "cross_lingual", true},
	{"count how many vowels appear in a string", 5, "paraphrase", true},
	{"احسب عدد الحروف المتحركة في النص", 5, "cross_lingual", true},
	{"remove repeated items from a list but keep the original order", 6, "paraphrase", true},
	{"is this string a palindrome", 9, "paraphrase", true},
	{"اكتب دالة تتأكد إن النص متناظر", 9, "cross_lingual", true},
	{"get the largest element of a list", 10, "paraphrase", true},
	{"merge two already sorted arrays into one sorted array", 13, "paraphrase", true},
	{"ادمج قائمتين مرتبتين", 13, "cross_lingual", true},
	{"flatten a list of lists of any depth", 15, "paraphrase", true},
	{"Write a Python function that converts Celsius to Fahrenheit", 12, "exact", true},
	{"Write a Python function that sorts a list of numbers in descending order", 2, "near_miss", false},
	{"compute the factorial of n iteratively", 7, "near_miss", false},
	{"sum the odd numbers in a list", 8, "near_miss", false},
	{"find the minimum value in a list", 10, "near_miss", false},
	{"return the first 10 Fibonacci numbers", 4, "near_miss", false},
	{"count the words in a text", 11, "near_miss", false},
	{"اكتب دالة ترتب الأرقام تنازلياً", 2, "near_miss", false},
	{"download a file from a URL", 0, "unrelated", false},
	{"connect to a PostgreSQL database", 0, "unrelated", false},
	{"اعمل سيرفر HTTP بسيط", 0, "unrelated", false},
}

type methodResult struct {
	Method          string  `json:"method"`
	Top1Correct     int     `json:"top1_correct"`
	Top1Total       int     `json:"top1_total"`
	Recall3         int     `json:"recall_at_3"`
	ReuseTP         int     `json:"reuse_true_positive"`
	ReuseFP         int     `json:"reuse_false_positive"`
	ReuseFN         int     `json:"reuse_false_negative"`
	CrossLingualTop int     `json:"cross_lingual_top1"`
	CrossLingualN   int     `json:"cross_lingual_total"`
	AvgMS           float64 `json:"avg_query_ms"`
	Rows            []row   `json:"rows"`
}

type row struct {
	Query, Kind, Top string
	TopID            int
	Score            float64
	Reusable         bool
	Differences      []string
	Correct          bool
}

func runMemoryEval(ctx context.Context, ollama string, out string) error {
	dir, _ := os.MkdirTemp("", "apex-memeval-")
	defer os.RemoveAll(dir)
	store, err := memory.Open(filepath.Join(dir, "m.db"))
	if err != nil {
		return err
	}
	defer store.Close()
	emb := &semantic.OllamaEmbedder{BaseURL: ollama, ModelName: envOr("APEX_EMBED_MODEL", "embeddinggemma-2:270m")}
	full := &semantic.Retriever{Store: store, Embedder: emb}
	ids := map[int64]int{}
	for i, t := range storedTasks {
		sol := &memory.Solution{Category: "python", InputDescription: t, Solution: "# solution " + fmt.Sprint(i+1), Outcome: "success", Verified: true,
			Evidence: json.RawMessage(`{"verified":true}`), Reusable: true}
		if err := store.SaveSolution(ctx, sol); err != nil {
			return err
		}
		if err := full.Index(ctx, sol); err != nil {
			return fmt.Errorf("embedding (is Ollama running with %s?): %w", emb.ModelName, err)
		}
		ids[sol.ID] = i + 1
	}
	methods := []struct {
		name string
		r    *semantic.Retriever
		opt  semantic.Options
	}{
		{"fts_only (phase-1 baseline)", &semantic.Retriever{Store: store}, semantic.Options{UseFTS: true, ReuseScore: 2}},
		{"fts+keywords (normalized)", &semantic.Retriever{Store: store}, semantic.Options{UseFTS: true, UseKeywords: true, ReuseScore: 0.72}},
		{"embeddings_only", full, semantic.Options{UseEmbeddings: true, ReuseScore: 0.72}},
		{"hybrid (production)", full, semantic.DefaultOptions},
	}
	var results []methodResult
	for _, m := range methods {
		res := methodResult{Method: m.name}
		var total time.Duration
		for _, q := range memQueries {
			start := time.Now()
			matches, err := m.r.Search(ctx, "python", q.Q, 3, m.opt)
			total += time.Since(start)
			if err != nil {
				return err
			}
			rw := row{Query: q.Q, Kind: q.Kind}
			topID := 0
			if len(matches) > 0 {
				topID = ids[matches[0].Solution.ID]
				rw.Top, rw.TopID, rw.Score, rw.Reusable, rw.Differences = matches[0].Solution.InputDescription, topID, matches[0].Score, matches[0].Reusable, matches[0].Differences
			}
			// Unrelated queries: correct when nothing strong is returned.
			if q.Want == 0 {
				rw.Correct = len(matches) == 0 || matches[0].Score < 0.35
			} else {
				res.Top1Total++
				rw.Correct = topID == q.Want
				if rw.Correct {
					res.Top1Correct++
				}
				for _, mm := range matches {
					if ids[mm.Solution.ID] == q.Want {
						res.Recall3++
						break
					}
				}
				if q.Kind == "cross_lingual" {
					res.CrossLingualN++
					if rw.Correct {
						res.CrossLingualTop++
					}
				}
			}
			reusedCorrect := rw.Reusable && rw.Correct && q.Reuse
			switch {
			case reusedCorrect:
				res.ReuseTP++
			case rw.Reusable:
				res.ReuseFP++ // reused something it should not have
			case q.Reuse:
				res.ReuseFN++
			}
			res.Rows = append(res.Rows, rw)
		}
		res.AvgMS = float64(total.Microseconds()) / 1000 / float64(len(memQueries))
		results = append(results, res)
	}
	return writeMemoryReport(results, out, emb.ModelName)
}

func writeMemoryReport(results []methodResult, out, model string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "# Semantic memory evaluation\n\nGenerated by `go run ./cmd/apexeval memory` on %s. Embedding model: local Ollama `%s` (no external API).\n\n", time.Now().Format(time.RFC3339), model)
	fmt.Fprintf(&b, "Dataset: %d stored verified solutions; %d queries (English paraphrases, Arabic/Egyptian cross-lingual paraphrases, an exact match, misleading near-misses with requirement differences, unrelated requests).\n\n", len(storedTasks), len(memQueries))
	b.WriteString("| Method | Top-1 precision | Recall@3 | Cross-lingual top-1 | Correct reuse | **Wrong reuse** | Missed reuse | Avg query ms |\n|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, r := range results {
		fmt.Fprintf(&b, "| %s | %d/%d (%.0f%%) | %d/%d | %d/%d | %d | **%d** | %d | %.1f |\n", r.Method, r.Top1Correct, r.Top1Total, pct(r.Top1Correct, r.Top1Total),
			r.Recall3, r.Top1Total, r.CrossLingualTop, r.CrossLingualN, r.ReuseTP, r.ReuseFP, r.ReuseFN, r.AvgMS)
	}
	b.WriteString("\n*Wrong reuse* = a stored solution would have been reused as a trusted answer although the request differs (or is unrelated). This must be 0.\n")
	b.WriteString("Near-miss queries count as top-1 correct when the closest stored task is retrieved, but they must not be reusable.\n\n## Per-query results (production hybrid)\n\n| Kind | Query | Top match | Score | Reusable | Differences |\n|---|---|---|---:|---|---|\n")
	last := results[len(results)-1]
	for _, r := range last.Rows {
		mark := "✓"
		if !r.Correct {
			mark = "✗"
		}
		fmt.Fprintf(&b, "| %s %s | %s | %s | %.3f | %v | %s |\n", mark, r.Kind, r.Query, r.Top, r.Score, r.Reusable, strings.Join(r.Differences, "; "))
	}
	if err := os.WriteFile(out, []byte(b.String()), 0o644); err != nil {
		return err
	}
	js, _ := json.MarshalIndent(results, "", "  ")
	_ = os.WriteFile(strings.TrimSuffix(out, ".md")+".json", js, 0o644)
	fmt.Print(b.String()[:strings.Index(b.String(), "## Per-query")])
	return nil
}

func pct(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return 100 * float64(a) / float64(b)
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
