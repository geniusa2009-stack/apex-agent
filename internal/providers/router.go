package providers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/rand/v2"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/apex-agent/apex/internal/metrics"
)

// ErrAllUnavailable is returned when no provider could answer.
var ErrAllUnavailable = errors.New("all AI providers are unavailable")

// HealthSink persists provider outcomes (implemented by memory.Store).
type HealthSink interface {
	RecordProviderHealth(provider, model string, ok bool, status int, errClass string, latencyMS float64)
}

type health struct {
	consecutive  int
	openUntil    time.Time
	openReason   string
	latencyEWMA  float64
	successes    int64
	failures     int64
	lastError    string
	lastStatus   int
	lastOK       time.Time
	probedOK     bool
	probed       bool
}

// Status is the public view of a provider's health.
type Status struct {
	Name                string       `json:"name"`
	Model               string       `json:"model"`
	Configured          bool         `json:"configured"`
	Available           bool         `json:"available"`
	CircuitOpenUntil    *time.Time   `json:"circuit_open_until,omitempty"`
	CircuitReason       string       `json:"circuit_reason,omitempty"`
	ConsecutiveFailures int          `json:"consecutive_failures"`
	LatencyEWMAms       float64      `json:"latency_ewma_ms"`
	Successes           int64        `json:"successes"`
	Failures            int64        `json:"failures"`
	LastError           string       `json:"last_error,omitempty"`
	LastStatus          int          `json:"last_status,omitempty"`
	Capabilities        Capabilities `json:"capabilities"`
}

// RouterOptions tunes retry and circuit behaviour.
type RouterOptions struct {
	MaxRetries      int           // retries per provider for retryable errors
	BaseBackoff     time.Duration // first backoff
	MaxBackoff      time.Duration
	FailureThreshold int          // consecutive failures before the circuit opens
	Cooldown        time.Duration // base open duration
	AuthCooldown    time.Duration // circuit duration after auth failure
	Order           []string      // configured preference order
	CallTimeout     time.Duration // optional per-attempt timeout on top of adapter HTTP timeouts
}

// Router selects providers by task type, health and latency, with retries and fallback.
type Router struct {
	mu        sync.Mutex
	providers []Provider
	health    map[string]*health
	opts      RouterOptions
	metrics   *metrics.Registry
	sink      HealthSink
	log       *slog.Logger
	now       func() time.Time
	sleep     func(ctx context.Context, d time.Duration) error
}

// NewRouter builds a router.
func NewRouter(ps []Provider, opts RouterOptions, m *metrics.Registry, sink HealthSink, log *slog.Logger) *Router {
	if opts.BaseBackoff == 0 {
		opts.BaseBackoff = 400 * time.Millisecond
	}
	if opts.MaxBackoff == 0 {
		opts.MaxBackoff = 8 * time.Second
	}
	if opts.FailureThreshold == 0 {
		opts.FailureThreshold = 3
	}
	if opts.Cooldown == 0 {
		opts.Cooldown = 30 * time.Second
	}
	if opts.AuthCooldown == 0 {
		opts.AuthCooldown = 15 * time.Minute
	}
	if m == nil {
		m = metrics.New()
	}
	if log == nil {
		log = slog.Default()
	}
	r := &Router{providers: ps, health: map[string]*health{}, opts: opts, metrics: m, sink: sink, log: log, now: time.Now, sleep: sleepCtx}
	for _, p := range ps {
		r.health[p.Name()] = &health{}
	}
	return r
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Backoff returns exponential backoff with full jitter for attempt n (0-based).
func Backoff(base, max time.Duration, attempt int) time.Duration {
	ceil := float64(base) * math.Pow(2, float64(attempt))
	if ceil > float64(max) {
		ceil = float64(max)
	}
	// Full jitter, but never below 25% of the ceiling, so retries are not instantaneous.
	return time.Duration(ceil*0.25 + rand.Float64()*ceil*0.75)
}

// AnyAvailable reports whether at least one provider could currently be tried.
func (r *Router) AnyAvailable() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.providers {
		if r.availableLocked(p) {
			return true
		}
	}
	return false
}

func (r *Router) availableLocked(p Provider) bool {
	if !p.Configured() {
		return false
	}
	h := r.health[p.Name()]
	if h.probed && !h.probedOK && r.now().Before(h.openUntil) {
		return false
	}
	return !r.now().Before(h.openUntil)
}

func (r *Router) score(p Provider, taskType string) float64 {
	c := p.Capabilities()
	cap := 0.6
	switch taskType {
	case TaskCode:
		cap = c.Code
	case TaskReasoning:
		cap = c.Reasoning
	case TaskSummarize, TaskChat:
		cap = (c.Reasoning + c.Arabic) / 2
	case TaskClassify:
		cap = 0.7
	}
	h := r.health[p.Name()]
	s := cap * 10
	if h.latencyEWMA > 0 {
		s -= math.Min(h.latencyEWMA/2000, 4) // up to -4 for slow providers
	}
	s -= float64(h.consecutive) * 1.5
	for i, name := range r.opts.Order {
		if name == p.Name() {
			s += float64(len(r.opts.Order)-i) * 0.3
		}
	}
	return s
}

// Rank returns providers ordered for the task type (available first).
func (r *Router) Rank(taskType, prefer string) []Provider {
	r.mu.Lock()
	defer r.mu.Unlock()
	type sc struct {
		p Provider
		s float64
	}
	var list []sc
	for _, p := range r.providers {
		s := r.score(p, taskType)
		if p.Name() == prefer {
			s += 100
		}
		list = append(list, sc{p, s})
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].s > list[j].s })
	out := make([]Provider, len(list))
	for i, x := range list {
		out[i] = x.p
	}
	return out
}

// Chat routes a request through providers with retries, circuit breaking and fallback.
func (r *Router) Chat(ctx context.Context, req Request) (*Response, error) {
	start := r.now()
	var tried []string
	var lastErrs []string
	attempts := 0
	for _, p := range r.Rank(req.TaskType, req.Prefer) {
		name := p.Name()
		r.mu.Lock()
		avail := r.availableLocked(p)
		r.mu.Unlock()
		if !avail {
			continue
		}
		tried = append(tried, name)
		for attempt := 0; attempt <= r.opts.MaxRetries; attempt++ {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			attempts++
			callStart := r.now()
			callCtx, cancel := ctx, context.CancelFunc(func() {})
			if r.opts.CallTimeout > 0 {
				callCtx, cancel = context.WithTimeout(ctx, r.opts.CallTimeout)
			}
			resp, err := p.Chat(callCtx, req)
			cancel()
			if err != nil && ctx.Err() == nil && callCtx.Err() == context.DeadlineExceeded {
				err = &Error{Provider: name, Class: ClassTimeout, Msg: "attempt exceeded call timeout"}
			}
			lat := float64(r.now().Sub(callStart).Microseconds()) / 1000
			if err == nil {
				r.recordSuccess(p, req.TaskType, lat)
				resp.Attempts = attempts
				if len(tried) > 1 {
					resp.Fallbacks = tried[:len(tried)-1]
				}
				r.metrics.Observe("provider.chat_total", float64(r.now().Sub(start).Microseconds())/1000, true, nil)
				return resp, nil
			}
			pe := AsError(name, err)
			if pe.Class == ClassCancelled {
				return nil, ctx.Err()
			}
			r.recordFailure(p, req.TaskType, pe, lat)
			lastErrs = append(lastErrs, fmt.Sprintf("%s:%s", name, pe.Class))
			if !pe.Retryable() || attempt == r.opts.MaxRetries {
				break
			}
			if err := r.sleep(ctx, Backoff(r.opts.BaseBackoff, r.opts.MaxBackoff, attempt)); err != nil {
				return nil, err
			}
		}
		r.log.Info("provider fallback", "from", name, "errors", strings.Join(lastErrs, ","))
	}
	r.metrics.Observe("provider.chat_total", float64(r.now().Sub(start).Microseconds())/1000, false, nil)
	if len(tried) == 0 {
		return nil, fmt.Errorf("%w: no provider is configured and healthy", ErrAllUnavailable)
	}
	return nil, fmt.Errorf("%w: tried %s (%s)", ErrAllUnavailable, strings.Join(tried, ","), strings.Join(lastErrs, ","))
}

func (r *Router) recordSuccess(p Provider, taskType string, lat float64) {
	r.mu.Lock()
	h := r.health[p.Name()]
	h.consecutive = 0
	h.openUntil = time.Time{}
	h.openReason = ""
	h.successes++
	h.lastOK = r.now()
	h.lastError = ""
	if h.latencyEWMA == 0 {
		h.latencyEWMA = lat
	} else {
		h.latencyEWMA = 0.7*h.latencyEWMA + 0.3*lat
	}
	r.mu.Unlock()
	r.metrics.Observe("provider."+p.Name(), lat, true, nil)
	if r.sink != nil {
		r.sink.RecordProviderHealth(p.Name(), p.Model(taskType), true, 200, "", lat)
	}
}

func (r *Router) recordFailure(p Provider, taskType string, pe *Error, lat float64) {
	r.mu.Lock()
	h := r.health[p.Name()]
	h.consecutive++
	h.failures++
	h.lastError = pe.Class
	h.lastStatus = pe.Status
	now := r.now()
	switch {
	case pe.Class == ClassAuth:
		// Invalid/missing credentials will not fix themselves: stop calling for a long time.
		h.openUntil = now.Add(r.opts.AuthCooldown)
		h.openReason = "authentication failed"
	case pe.Class == ClassRateLimit:
		d := pe.RetryAfter
		if d <= 0 {
			d = Backoff(r.opts.Cooldown/4, r.opts.Cooldown, h.consecutive)
		}
		h.openUntil = now.Add(d)
		h.openReason = "rate limited"
	case h.consecutive >= r.opts.FailureThreshold:
		k := h.consecutive - r.opts.FailureThreshold
		d := time.Duration(float64(r.opts.Cooldown) * math.Pow(2, float64(k)))
		if d > 5*time.Minute {
			d = 5 * time.Minute
		}
		h.openUntil = now.Add(d)
		h.openReason = "repeated failures: " + pe.Class
	}
	r.mu.Unlock()
	r.metrics.Observe("provider."+p.Name(), lat, false, nil)
	if r.sink != nil {
		r.sink.RecordProviderHealth(p.Name(), p.Model(taskType), false, pe.Status, pe.Class, lat)
	}
}

// ProbeAll runs cheap reachability probes (e.g. Ollama /api/tags) and opens circuits for unreachable providers.
func (r *Router) ProbeAll(ctx context.Context) {
	for _, p := range r.providers {
		pr, ok := p.(Prober)
		if !ok || !p.Configured() {
			continue
		}
		err := pr.Probe(ctx)
		r.mu.Lock()
		h := r.health[p.Name()]
		h.probed = true
		h.probedOK = err == nil
		if err != nil {
			h.openUntil = r.now().Add(r.opts.Cooldown)
			h.openReason = "probe failed: " + AsError(p.Name(), err).Msg
			h.lastError = "probe_failed"
		} else if h.openReason != "" && strings.HasPrefix(h.openReason, "probe failed") {
			h.openUntil = time.Time{}
			h.openReason = ""
		}
		r.mu.Unlock()
	}
}

// Statuses reports every provider's health (never includes credentials).
func (r *Router) Statuses() []Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []Status
	for _, p := range r.providers {
		h := r.health[p.Name()]
		st := Status{Name: p.Name(), Model: p.Model(""), Configured: p.Configured(), Available: r.availableLocked(p),
			ConsecutiveFailures: h.consecutive, LatencyEWMAms: math.Round(h.latencyEWMA*10) / 10, Successes: h.successes,
			Failures: h.failures, LastError: h.lastError, LastStatus: h.lastStatus, Capabilities: p.Capabilities(), CircuitReason: h.openReason}
		if r.now().Before(h.openUntil) {
			t := h.openUntil
			st.CircuitOpenUntil = &t
		}
		out = append(out, st)
	}
	return out
}

// SetSleep replaces the backoff sleeper (tests).
func (r *Router) SetSleep(f func(ctx context.Context, d time.Duration) error) { r.sleep = f }

// SetClock replaces the clock (tests).
func (r *Router) SetClock(f func() time.Time) { r.now = f }
