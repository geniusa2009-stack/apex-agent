package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/apex-agent/apex/internal/memory"
	"github.com/apex-agent/apex/internal/semantic"
)

type q2 struct {
	Q, Cat, Kind string // kind: exact|paraphrase_en|msa|egyptian|mixed|near_miss|unrelated
	Want         int    // 1-based corpus id that is a correct (reusable) answer; 0 = none
	Related      int    // near-miss: the resembling item
}

func memTestQueries() []q2 {
	var qs []q2
	kinds := []string{"paraphrase_en", "msa", "egyptian", "mixed"}
	for i, it := range memCorpus {
		qs = append(qs, q2{Q: it.Text, Cat: it.Cat, Kind: "exact", Want: i + 1})
		for k, p := range it.Para {
			qs = append(qs, q2{Q: p, Cat: it.Cat, Kind: kinds[k], Want: i + 1})
		}
	}
	for _, n := range memNearMiss {
		qs = append(qs, q2{Q: n.Q, Cat: n.Cat, Kind: "near_miss", Related: n.Related})
	}
	for _, u := range memUnrelated {
		qs = append(qs, q2{Q: u, Cat: "python", Kind: "unrelated"})
	}
	return qs
}

type m2Result struct {
	Method                                string
	N, Positives                          int
	P1, P3, R1, R3, R5, MRR               float64
	WrongReuse, MissedReuse, CorrectReuse int
	ConflictDetected, ConflictTotal       int
	ByKind                                map[string][2]int // kind → [top1 correct, total]
	Calib                                 [][3]float64      // bucket lo, precision, count
	ECE                                   float64
	AvgMS                                 float64
	Errors                                []string
}

func runMemoryTest(ctx context.Context, ollama, out string) error {
	dir, _ := os.MkdirTemp("", "apex-memtest-")
	defer os.RemoveAll(dir)
	store, err := memory.Open(filepath.Join(dir, "m.db"))
	if err != nil {
		return err
	}
	defer store.Close()
	emb := &semantic.OllamaEmbedder{BaseURL: ollama, ModelName: envOr("APEX_EMBED_MODEL", "embeddinggemma-2:270m")}
	full := &semantic.Retriever{Store: store, Embedder: emb}
	ids := map[int64]int{}
	for i, it := range memCorpus {
		sol := &memory.Solution{Category: it.Cat, InputDescription: it.Text, Solution: fmt.Sprintf("# solution %d", i+1), Outcome: "success", Verified: true,
			Evidence: json.RawMessage(`{"verified":true}`), Reusable: true}
		if err := store.SaveSolution(ctx, sol); err != nil {
			return err
		}
		if err := full.Index(ctx, sol); err != nil {
			return fmt.Errorf("embedding: %w", err)
		}
		ids[sol.ID] = i + 1
	}
	qs := memTestQueries()
	methods := []struct {
		name string
		r    *semantic.Retriever
		opt  semantic.Options
	}{
		{"fts_only (phase-1)", &semantic.Retriever{Store: store}, semantic.Options{UseFTS: true, ReuseScore: 2}},
		{"embeddings_only", full, semantic.Options{UseEmbeddings: true, ReuseScore: semantic.DefaultOptions.ReuseScore}},
		{"hybrid (production, threshold from dev set)", full, semantic.DefaultOptions},
	}
	var results []m2Result
	var rows []string
	for mi, m := range methods {
		r := m2Result{Method: m.name, N: len(qs), ByKind: map[string][2]int{}}
		type cal struct {
			score   float64
			correct bool
		}
		var cals []cal
		var total time.Duration
		for _, q := range qs {
			start := time.Now()
			matches, err := m.r.Search(ctx, q.Cat, q.Q, 5, m.opt)
			total += time.Since(start)
			if err != nil {
				r.Errors = append(r.Errors, err.Error())
				continue
			}
			rank := 0
			for i, mm := range matches {
				if q.Want != 0 && ids[mm.Solution.ID] == q.Want {
					rank = i + 1
					break
				}
			}
			top1 := 0
			var topScore float64
			reusable := false
			var diffs []string
			if len(matches) > 0 {
				top1, topScore, reusable, diffs = ids[matches[0].Solution.ID], matches[0].Score, matches[0].Reusable, matches[0].Differences
			}
			k := r.ByKind[q.Kind]
			k[1]++
			correct := false
			switch q.Kind {
			case "near_miss":
				correct = !reusable
				if top1 == q.Related && q.Related != 0 {
					r.ConflictTotal++
					if len(diffs) > 0 || !reusable {
						r.ConflictDetected++
					}
				}
			case "unrelated":
				correct = !reusable
			default:
				r.Positives++
				correct = rank == 1
				if rank == 1 {
					r.P1++
				}
				if rank >= 1 && rank <= 3 {
					r.R3++
					r.P3 += 1.0 / 3 // one relevant item per query: precision@3 = hits/3
				}
				if rank == 1 {
					r.R1++
				}
				if rank >= 1 && rank <= 5 {
					r.R5++
					r.MRR += 1 / float64(rank)
				}
			}
			if reusable {
				if q.Want != 0 && top1 == q.Want {
					r.CorrectReuse++
				} else {
					r.WrongReuse++
				}
			} else if q.Want != 0 {
				r.MissedReuse++
			}
			if correct {
				k[0]++
			}
			r.ByKind[q.Kind] = k
			if len(matches) > 0 {
				cals = append(cals, cal{topScore, q.Want != 0 && top1 == q.Want})
			}
			if mi == len(methods)-1 && (!correct || (q.Want != 0 && !reusable)) {
				rows = append(rows, fmt.Sprintf("| %s | %s | %s | %.3f | %v | %s |", q.Kind, q.Q, func() string {
					if top1 == 0 {
						return "–"
					}
					return memCorpus[top1-1].Text
				}(), topScore, reusable, strings.Join(diffs, "; ")))
			}
		}
		p := float64(r.Positives)
		r.P1, r.P3, r.R1, r.R3, r.R5, r.MRR = r.P1/p, r.P3/p, r.R1/p, r.R3/p, r.R5/p, r.MRR/p
		r.AvgMS = float64(total.Microseconds()) / 1000 / float64(len(qs))
		// Calibration: does the top-1 score predict that the top match is the right memory?
		for lo := 0.0; lo < 1.0; lo += 0.2 {
			n, c := 0, 0
			for _, x := range cals {
				if x.score >= lo && (x.score < lo+0.2 || (lo >= 0.8 && x.score <= 1.0)) {
					n++
					if x.correct {
						c++
					}
				}
			}
			if n > 0 {
				prec := float64(c) / float64(n)
				r.Calib = append(r.Calib, [3]float64{lo, prec, float64(n)})
				r.ECE += float64(n) / float64(len(cals)) * math.Abs(prec-(lo+0.1))
			}
		}
		results = append(results, r)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Semantic memory evaluation (v2, held-out test set)\n\nGenerated by `go run ./cmd/apexeval memory-test` on %s. Embeddings: local Ollama `%s`.\n\n", time.Now().Format(time.RFC3339), emb.ModelName)
	b.WriteString("**Dataset separation.** Retrieval weights and the reuse threshold (0.5) were tuned in Phase 2 on the 26-query *dev* set (`apexeval memory`, results in `MEMORY-dev.md`). This 200-query *test* set (30 stored tasks × exact/English/MSA/Egyptian/mixed phrasings, 36 near-misses incl. other programming languages, 14 unrelated) was written afterwards and is not used for tuning. Caveat: the qualifier vocabulary of the difference check was extended (direction, element type, read/write, HTTP method, etc.) at the same time this set was written, from the requirement categories in the task specification; treat near-miss results as somewhat optimistic.\n\n")
	b.WriteString("| Method | P@1 | P@3 | R@1 | R@3 | R@5 | MRR | Correct reuse | **Wrong reuse** | Missed reuse | Conflict detection | ECE | ms/query |\n|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, r := range results {
		fmt.Fprintf(&b, "| %s | %.3f | %.3f | %.3f | %.3f | %.3f | %.3f | %d | **%d** | %d | %d/%d | %.3f | %.1f |\n", r.Method, r.P1, r.P3, r.R1, r.R3, r.R5, r.MRR, r.CorrectReuse, r.WrongReuse, r.MissedReuse,
			r.ConflictDetected, r.ConflictTotal, r.ECE, r.AvgMS)
	}
	b.WriteString("\nP@k/R@k/MRR are over the 150 positive queries (one correct memory each, so P@3 ≤ 0.333). *Wrong reuse* counts queries where a memory would have been reused as a trusted answer although it is not the right task (near-misses, unrelated, or a wrong top match). *Conflict detection* = near-misses whose top match is the resembling task and where reuse was blocked. ECE = expected calibration error of the top-1 score vs. the empirical probability that the top match is correct (lower is better).\n\n## Top-1 accuracy by query kind\n\n| Kind |")
	for _, r := range results {
		b.WriteString(" " + r.Method + " |")
	}
	b.WriteString("\n|---|" + strings.Repeat("---:|", len(results)) + "\n")
	kinds := []string{"exact", "paraphrase_en", "msa", "egyptian", "mixed", "near_miss", "unrelated"}
	for _, k := range kinds {
		fmt.Fprintf(&b, "| %s |", k)
		for _, r := range results {
			v := r.ByKind[k]
			fmt.Fprintf(&b, " %d/%d |", v[0], v[1])
		}
		b.WriteString("\n")
	}
	b.WriteString("\n(near_miss / unrelated count as correct when reuse is blocked.)\n\n## Calibration of the production hybrid score\n\n| Top-1 score bucket | Empirical precision | Queries |\n|---|---:|---:|\n")
	last := results[len(results)-1]
	for _, c := range last.Calib {
		fmt.Fprintf(&b, "| %.1f–%.1f | %.2f | %.0f |\n", c[0], c[0]+0.2, c[1], c[2])
	}
	b.WriteString("\n## Errors and missed reuse (production hybrid)\n\n| Kind | Query | Top match | Score | Reusable | Differences |\n|---|---|---|---:|---|---|\n")
	b.WriteString(strings.Join(rows, "\n") + "\n")
	if err := os.WriteFile(out, []byte(b.String()), 0o644); err != nil {
		return err
	}
	js, _ := json.MarshalIndent(results, "", "  ")
	_ = os.WriteFile(strings.TrimSuffix(out, ".md")+".json", js, 0o644)
	fmt.Print(b.String()[:strings.Index(b.String(), "## Top-1")])
	return nil
}
