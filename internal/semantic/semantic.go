// Package semantic implements hybrid memory retrieval: exact fingerprints + SQLite FTS + normalized key terms +
// local embeddings (Ollama, no external API required) + verification history, with a relevant-difference check
// before any reuse.
package semantic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/apex-agent/apex/internal/memory"
	"github.com/apex-agent/apex/internal/planner"
)

// Embedder turns texts into vectors.
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
	Model() string
}

// OllamaEmbedder uses a local Ollama embedding model (default embeddinggemma).
type OllamaEmbedder struct {
	BaseURL   string
	ModelName string
	Client    *http.Client
}

func (o *OllamaEmbedder) Model() string { return o.ModelName }

func (o *OllamaEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	body, _ := json.Marshal(map[string]any{"model": o.ModelName, "input": texts})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(o.BaseURL, "/")+"/api/embed", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	c := o.Client
	if c == nil {
		c = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("ollama embed: HTTP %d", resp.StatusCode)
	}
	var out struct {
		Embeddings [][]float32 `json:"embeddings"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if len(out.Embeddings) != len(texts) {
		return nil, errors.New("ollama embed: wrong number of vectors")
	}
	return out.Embeddings, nil
}

// Match is a retrieval result.
type Match struct {
	Solution    *memory.Solution `json:"solution"`
	Type        string           `json:"match_type"` // exact|similar|similar_with_differences
	Score       float64          `json:"score"`
	Cosine      float64          `json:"cosine"`
	BM25        float64          `json:"bm25"`
	Jaccard     float64          `json:"keyword_overlap"`
	Differences []string         `json:"differences,omitempty"`
	Reusable    bool             `json:"reusable"` // trusted + no relevant differences + same category + strong match
}

// Options tune the hybrid ranking (exposed for evaluation).
type Options struct {
	UseEmbeddings bool
	UseFTS        bool
	UseKeywords   bool
	ReuseScore    float64 // minimum score for a non-exact match to be reusable
}

// DefaultOptions are the production settings.
var DefaultOptions = Options{UseEmbeddings: true, UseFTS: true, UseKeywords: true, ReuseScore: 0.5}

// Retriever performs hybrid retrieval over solutions.
type Retriever struct {
	Store    *memory.Store
	Embedder Embedder // optional; nil → FTS + keywords only
	mu       sync.Mutex
	vecs     map[int64][]float32
	loaded   bool
}

// Canonical is the text embedded for a request: an English gloss for Arabic, the text itself otherwise.
func Canonical(text string) string {
	if g := planner.NormalizeIntent(text); g != "" {
		return g
	}
	return strings.ToLower(text)
}

func (r *Retriever) load(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.loaded || r.Embedder == nil {
		return nil
	}
	v, err := r.Store.LoadEmbeddings(ctx, "solutions", r.Embedder.Model())
	if err != nil {
		return err
	}
	r.vecs, r.loaded = v, true
	return nil
}

// Index computes and stores the normalized intent, key terms and embedding of a solution.
func (r *Retriever) Index(ctx context.Context, sol *memory.Solution) error {
	canon := Canonical(sol.InputDescription)
	if sol.NormalizedIntent != "" {
		canon = sol.NormalizedIntent
	}
	terms := planner.KeyTerms(sol.InputDescription)
	if err := r.Store.SetSolutionMeta(ctx, sol.ID, canon, terms); err != nil {
		return err
	}
	if r.Embedder == nil {
		return nil
	}
	vecs, err := r.Embedder.Embed(ctx, []string{canon})
	if err != nil {
		return err
	}
	if err := r.Store.SaveEmbedding(ctx, "solutions", sol.ID, r.Embedder.Model(), vecs[0]); err != nil {
		return err
	}
	_ = r.load(ctx)
	r.mu.Lock()
	if r.vecs != nil {
		r.vecs[sol.ID] = vecs[0]
	}
	r.mu.Unlock()
	return nil
}

func cosine(a, b []float32) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / math.Sqrt(na*nb)
}

func jaccard(a, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	set := map[string]bool{}
	for _, x := range a {
		set[x] = true
	}
	inter := 0
	for _, y := range b {
		if set[y] {
			inter++
		}
	}
	return float64(inter) / float64(len(a)+len(b)-inter)
}

// Qualifier words → (group, canonical value). Different values in the same group change what a solution must do.
var qualifiers = map[string][2]string{
	"descending": {"order", "desc"}, "decreasing": {"order", "desc"}, "ascending": {"order", "asc"}, "increasing": {"order", "asc"},
	"recursive": {"approach", "recursive"}, "recursion": {"approach", "recursive"}, "iterative": {"approach", "iterative"}, "iteration": {"approach", "iterative"}, "loop": {"approach", "iterative"},
	"even": {"parity", "even"}, "odd": {"parity", "odd"},
	"insensitive": {"case", "insensitive"}, "sensitive": {"case", "sensitive"},
	"unique": {"uniqueness", "unique"}, "distinct": {"uniqueness", "unique"}, "duplicate": {"uniqueness", "unique"}, "repeated": {"uniqueness", "unique"},
	"maximum": {"extreme", "max"}, "largest": {"extreme", "max"}, "max": {"extreme", "max"}, "biggest": {"extreme", "max"}, "highest": {"extreme", "max"},
	"minimum": {"extreme", "min"}, "smallest": {"extreme", "min"}, "min": {"extreme", "min"}, "lowest": {"extreme", "min"}, "second": {"rank", "second"},
	"inplace": {"mutation", "inplace"},
	"without": {"negation", "neg"}, "not": {"negation", "neg"}, "except": {"negation", "neg"}, "excluding": {"negation", "neg"}, "بدون": {"negation", "neg"}, "غير": {"negation", "neg"},
	"word": {"unit", "word"}, "character": {"unit", "char"}, "letter": {"unit", "char"}, "char": {"unit", "char"}, "line": {"unit", "line"}, "sentence": {"unit", "sentence"},
	"sum": {"aggregate", "sum"}, "total": {"aggregate", "sum"}, "average": {"aggregate", "avg"}, "mean": {"aggregate", "avg"}, "count": {"aggregate", "count"},
	"product": {"aggregate", "product"}, "frequency": {"aggregate", "frequency"}, "frequencie": {"aggregate", "frequency"}, "occurrence": {"aggregate", "frequency"},
	"sorted": {"sortedness", "sorted"}, "unsorted": {"sortedness", "unsorted"},
	"read": {"io", "read"}, "load": {"io", "read"}, "parse": {"io", "read"}, "write": {"io", "write"}, "save": {"io", "write"}, "dump": {"io", "write"},
	"get": {"method", "get"}, "post": {"method", "post"}, "put": {"method", "put"}, "patch": {"method", "patch"},
	"string": {"element", "text"}, "text": {"element", "text"}, "number": {"element", "number"}, "integer": {"element", "number"}, "int": {"element", "number"},
	"ignore": {"negation", "neg"}, "ignoring": {"negation", "neg"}, "skip": {"negation", "neg"}, "only": {"scope", "only"}, "onelevel": {"depth", "one"},
	"modulo": {"modulo", "mod"}, "mod": {"modulo", "mod"},
	"lowercase": {"casexform", "lower"}, "uppercase": {"casexform", "upper"}, "capitalize": {"casexform", "capital"}, "capital": {"casexform", "capital"},
	"shallow": {"copydepth", "shallow"}, "deep": {"copydepth", "deep"},
	"vowel": {"letterclass", "vowel"}, "consonant": {"letterclass", "consonant"},
	"divisor": {"gcdlcm", "gcd"}, "gcd": {"gcdlcm", "gcd"}, "multiple": {"gcdlcm", "lcm"}, "lcm": {"gcdlcm", "lcm"},
	"linear": {"searchalgo", "linear"}, "binary": {"searchalgo", "binary"},
	"email": {"contact", "email"}, "phone": {"contact", "phone"}, "url": {"contact", "url"},
	"transpose": {"matrixop", "transpose"}, "multiplie": {"matrixop", "multiply"}, "multiply": {"matrixop", "multiply"},
	"substring": {"granularity", "substring"},
	"groups":    {"shape", "groups"}, "all": {"shape", "all"}, "below": {"bound", "below"}, "under": {"bound", "below"}, "equal": {"partition", "equal"},
}

// units whose ORDER matters in conversions ("A to B" vs "B to A").
var convUnits = []string{"celsius", "fahrenheit", "kelvin", "json", "yaml", "xml", "csv", "binary", "decimal", "hexadecimal", "bytes", "seconds", "minutes", "miles", "km"}

func unitOrder(text string) []string {
	low := strings.ToLower(text + " " + planner.NormalizeIntent(text))
	type pos struct {
		u string
		i int
	}
	var ps []pos
	for _, u := range convUnits {
		if i := strings.Index(low, u); i >= 0 {
			ps = append(ps, pos{u, i})
		}
	}
	sort.Slice(ps, func(a, b int) bool { return ps[a].i < ps[b].i })
	var out []string
	for _, p := range ps {
		out = append(out, p.u)
	}
	return out
}

// Groups where mentioning a qualifier on only one side already changes the requirement.
var strictGroups = map[string]bool{"order": true, "approach": true, "negation": true, "mutation": true, "parity": true, "rank": true,
	"scope": true, "depth": true, "modulo": true, "granularity": true, "shape": true, "bound": true, "partition": true,
	"unit": true, // a request about words/lines/characters is not the same task as an unqualified one (safety over recall)
}

var numRe = regexp.MustCompile(`\b\d+(\.\d+)?\b`)

// stem is a tiny English stemmer sufficient for requirement words (reverses→reverse, recursively→recursive).
func stem(w string) string {
	for _, suf := range []string{"ively", "ly"} {
		if strings.HasSuffix(w, suf) && len(w) > len(suf)+3 {
			if suf == "ively" {
				return strings.TrimSuffix(w, "ly")
			}
			return strings.TrimSuffix(w, suf)
		}
	}
	if strings.HasSuffix(w, "ies") && len(w) > 4 {
		return strings.TrimSuffix(w, "s")
	}
	if strings.HasSuffix(w, "es") && (strings.HasSuffix(w, "ses") || strings.HasSuffix(w, "xes")) {
		return strings.TrimSuffix(w, "es")
	}
	if strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && len(w) > 3 {
		return strings.TrimSuffix(w, "s")
	}
	return w
}

func qualifierValues(text string) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	low := strings.ToLower(text + " " + planner.NormalizeIntent(text))
	low = strings.ReplaceAll(low, "in place", "inplace")
	low = strings.ReplaceAll(low, "in-place", "inplace")
	low = strings.ReplaceAll(low, "one level", "onelevel")
	for _, w := range strings.FieldsFunc(low, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r > 127) }) {
		for _, cand := range []string{w, stem(w)} {
			if q, ok := qualifiers[cand]; ok {
				if out[q[0]] == nil {
					out[q[0]] = map[string]bool{}
				}
				out[q[0]][q[1]] = true
				break
			}
		}
	}
	return out
}

// Differences lists requirement-level differences between a new request and a stored one.
func Differences(query, stored string) []string {
	var diffs []string
	ga, gb := qualifierValues(query), qualifierValues(stored)
	for grp, va := range ga {
		vb := gb[grp]
		switch {
		case vb == nil:
			if strictGroups[grp] {
				diffs = append(diffs, fmt.Sprintf("new request specifies %s (%s)", grp, keys(va)))
			}
		case keys(va) != keys(vb):
			diffs = append(diffs, fmt.Sprintf("%s differs: %s vs %s", grp, keys(va), keys(vb)))
		}
	}
	for grp, vb := range gb {
		if ga[grp] == nil && strictGroups[grp] {
			diffs = append(diffs, fmt.Sprintf("stored solution specifies %s (%s)", grp, keys(vb)))
		}
	}
	if ua, ub := unitOrder(query), unitOrder(stored); len(ua) >= 2 && len(ub) >= 2 && strings.Join(ua, ">") != strings.Join(ub, ">") {
		sa, sb := append([]string(nil), ua...), append([]string(nil), ub...)
		sort.Strings(sa)
		sort.Strings(sb)
		if strings.Join(sa, ",") == strings.Join(sb, ",") {
			diffs = append(diffs, fmt.Sprintf("direction differs: %s vs %s", strings.Join(ua, "→"), strings.Join(ub, "→")))
		}
	}
	na, nb := numRe.FindAllString(query, -1), numRe.FindAllString(stored, -1)
	sort.Strings(na)
	sort.Strings(nb)
	if strings.Join(na, ",") != strings.Join(nb, ",") {
		diffs = append(diffs, fmt.Sprintf("numbers differ: [%s] vs [%s]", strings.Join(na, ","), strings.Join(nb, ",")))
	}
	sort.Strings(diffs)
	return diffs
}

func keys(m map[string]bool) string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	sort.Strings(k)
	return strings.Join(k, "+")
}

// Search returns ranked matches for a request within a category (language). Rejected/superseded entries are excluded.
func (r *Retriever) Search(ctx context.Context, category, query string, k int, opt Options) ([]Match, error) {
	if k <= 0 {
		k = 5
	}
	fp := memory.Fingerprint(category, query)
	cands := map[int64]*Match{}
	add := func(sol *memory.Solution) *Match {
		if m, ok := cands[sol.ID]; ok {
			return m
		}
		if sol.Invalidated || sol.TrustLevel == memory.TrustRejected || sol.TrustLevel == memory.TrustSuperseded {
			return nil
		}
		m := &Match{Solution: sol}
		cands[sol.ID] = m
		return m
	}
	exact, err := r.Store.FindExact(ctx, fp)
	if err != nil {
		return nil, err
	}
	for _, sol := range exact {
		if m := add(sol); m != nil {
			m.Type = "exact"
		}
	}
	canon := Canonical(query)
	if opt.UseFTS {
		for _, q := range []string{query, canon} {
			hits, _ := r.Store.Search(ctx, q, 20)
			maxS := 0.0
			for _, h := range hits {
				maxS = math.Max(maxS, h.Score)
			}
			for _, h := range hits {
				if h.Solution == nil {
					continue
				}
				if m := add(h.Solution); m != nil && maxS > 0 {
					m.BM25 = math.Max(m.BM25, h.Score/maxS)
				}
			}
		}
	}
	var qvec []float32
	if opt.UseEmbeddings && r.Embedder != nil {
		if err := r.load(ctx); err == nil {
			if v, err := r.Embedder.Embed(ctx, []string{canon}); err == nil {
				qvec = v[0]
				r.mu.Lock()
				type sc struct {
					id int64
					c  float64
				}
				var all []sc
				for id, vec := range r.vecs {
					all = append(all, sc{id, cosine(qvec, vec)})
				}
				r.mu.Unlock()
				sort.Slice(all, func(i, j int) bool { return all[i].c > all[j].c })
				for _, x := range all[:min(len(all), 20)] {
					if m, ok := cands[x.id]; ok {
						m.Cosine = x.c
						continue
					}
					sol, err := r.Store.GetSolution(ctx, x.id)
					if err != nil {
						continue
					}
					if m := add(sol); m != nil {
						m.Cosine = x.c
					}
				}
			}
		}
	}
	qTerms := planner.KeyTerms(query)
	var out []Match
	for _, m := range cands {
		sol := m.Solution
		if category != "" && sol.Category != category {
			continue
		}
		if opt.UseKeywords {
			stored := strings.Fields(sol.KeyTerms)
			if len(stored) == 0 {
				stored = planner.KeyTerms(sol.InputDescription)
			}
			m.Jaccard = jaccard(qTerms, stored)
		}
		if m.Cosine == 0 && qvec != nil {
			r.mu.Lock()
			if v, ok := r.vecs[sol.ID]; ok {
				m.Cosine = cosine(qvec, v)
			}
			r.mu.Unlock()
		}
		// Weighted hybrid score; weights redistribute when a signal is disabled/unavailable.
		w := map[string]float64{}
		if qvec != nil {
			w["cos"] = 0.70
		}
		if opt.UseFTS {
			w["bm25"] = 0.10
		}
		if opt.UseKeywords {
			w["kw"] = 0.20
		}
		total := 0.0
		for _, x := range w {
			total += x
		}
		if total > 0 {
			// Embeddings of short texts sit around 0.5-0.6 even when unrelated: rescale cosine to [0,1] from 0.55.
			cosAdj := math.Max(0, (m.Cosine-0.55)/0.45)
			m.Score = (w["cos"]*cosAdj + w["bm25"]*m.BM25 + w["kw"]*m.Jaccard) / total
		}
		if memory.Trusted(sol.TrustLevel) {
			m.Score += 0.03
		}
		m.Score = math.Round(m.Score*1000) / 1000
		if m.Type == "exact" {
			m.Score = 1
		} else {
			m.Differences = Differences(query, sol.InputDescription)
			m.Type = "similar"
			if len(m.Differences) > 0 {
				m.Type = "similar_with_differences"
			}
		}
		m.Reusable = memory.Trusted(sol.TrustLevel) && sol.Reusable && (m.Type == "exact" || (m.Type == "similar" && m.Score >= opt.ReuseScore))
		if m.Score > 0.05 || m.Type == "exact" {
			out = append(out, *m)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if len(out) > k {
		out = out[:k]
	}
	return out, nil
}
