// Package metrics records latency samples and reports p50/p95/p99.
package metrics

import (
	"math"
	"sort"
	"sync"
	"time"
)

const window = 2048

// Summary is a latency summary for one metric.
type Summary struct {
	Name   string  `json:"name"`
	Count  int64   `json:"count"`
	Errors int64   `json:"errors"`
	Mean   float64 `json:"mean_ms"`
	P50    float64 `json:"p50_ms"`
	P95    float64 `json:"p95_ms"`
	P99    float64 `json:"p99_ms"`
	Max    float64 `json:"max_ms"`
	// Sufficient is false when there are too few samples for p95/p99 to be meaningful.
	Sufficient bool `json:"sufficient_samples"`
}

type series struct {
	samples []float64
	next    int
	count   int64
	errors  int64
	sum     float64
}

// Registry is a concurrency-safe metric store.
type Registry struct {
	mu   sync.Mutex
	data map[string]*series
	sink func(name string, ms float64, labels map[string]string)
}

// New returns an empty registry.
func New() *Registry { return &Registry{data: map[string]*series{}} }

// SetSink sets an optional persistence callback.
func (r *Registry) SetSink(f func(name string, ms float64, labels map[string]string)) {
	r.mu.Lock()
	r.sink = f
	r.mu.Unlock()
}

// Observe records a duration in milliseconds.
func (r *Registry) Observe(name string, ms float64, ok bool, labels map[string]string) {
	r.mu.Lock()
	s := r.data[name]
	if s == nil {
		s = &series{}
		r.data[name] = s
	}
	if len(s.samples) < window {
		s.samples = append(s.samples, ms)
	} else {
		s.samples[s.next] = ms
		s.next = (s.next + 1) % window
	}
	s.count++
	s.sum += ms
	if !ok {
		s.errors++
	}
	sink := r.sink
	r.mu.Unlock()
	if sink != nil {
		sink(name, ms, labels)
	}
}

// Time returns a func that records the elapsed time when called.
func (r *Registry) Time(name string) func(ok bool) {
	start := time.Now()
	return func(ok bool) { r.Observe(name, float64(time.Since(start).Microseconds())/1000, ok, nil) }
}

// Snapshot returns summaries for all metrics sorted by name.
func (r *Registry) Snapshot() []Summary {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Summary, 0, len(r.data))
	for name, s := range r.data {
		out = append(out, summarize(name, s))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Get returns one summary.
func (r *Registry) Get(name string) (Summary, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.data[name]
	if !ok {
		return Summary{Name: name}, false
	}
	return summarize(name, s), true
}

func summarize(name string, s *series) Summary {
	sorted := append([]float64(nil), s.samples...)
	sort.Float64s(sorted)
	sum := Summary{Name: name, Count: s.count, Errors: s.errors, Sufficient: len(sorted) >= 20}
	if s.count > 0 {
		sum.Mean = round(s.sum / float64(s.count))
	}
	if len(sorted) > 0 {
		sum.P50 = round(Quantile(sorted, 0.50))
		sum.P95 = round(Quantile(sorted, 0.95))
		sum.P99 = round(Quantile(sorted, 0.99))
		sum.Max = round(sorted[len(sorted)-1])
	}
	return sum
}

// Quantile computes the q-quantile of sorted data with linear interpolation.
func Quantile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if len(sorted) == 1 {
		return sorted[0]
	}
	pos := q * float64(len(sorted)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	frac := pos - float64(lo)
	return sorted[lo] + (sorted[hi]-sorted[lo])*frac
}

func round(v float64) float64 { return math.Round(v*100) / 100 }
