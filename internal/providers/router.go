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
	RecordProviderHealthTyped(provider, model, taskType string, ok bool, status int, errClass string, latencyMS float64)
}

// taskStat is a measured success-rate EWMA for (provider, task type).
type taskStat struct {
	rate float64
	n    int
}

type health struct {
	consecutive int
	openUntil   time.Time
	openReason  string
	latencyEWMA float64
	successes   int64
	failures    int64
	lastError   string
	lastStatus  int
	lastOK      time.Time
	probedOK    bool
	probed      bool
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
	Enabled             bool         `json:"enabled"`
	// Operational is true only after at least one real successful call in this process (never assumed from config).
	Operational bool               `json:"operational"`
	TaskStats   map[string]float64 `json:"success_rate_by_task,omitempty"`
}

// RouterOptions tunes retry and circuit behaviour.
type RouterOptions struct {
	MaxRetries       int           // retries per provider for retryable errors
	BaseBackoff      time.Duration // first backoff
	MaxBackoff       time.Duration
	FailureThreshold int           // consecutive failures before the circuit opens
	Cooldown         time.Duration // base open duration
	AuthCooldown     time.Duration // circuit duration after auth failure
	Order            []string      // configured preference order
	MaxCostClass     string        // free|low|medium|high: providers above this class are not used
	CallTimeout      time.Duration // optional per-attempt timeout on top of adapter HTTP timeouts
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
	disabled  map[string]bool
	stats     map[string]*taskStat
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
	r := &Router{providers: ps, health: map[string]*health{}, opts: opts, metrics: m, sink: sink, log: log, now: time.Now, sleep: sleepCtx,
		disabled: map[string]bool{}, stats: map[string]*taskStat{}}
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
	if !p.Configured() || r.disabled[p.Name()] {
		return false
	}
	h := r.health[p.Name()]
	if h.probed && !h.probedOK && r.now().Before(h.openUntil) {
		return false
	}
	return !r.now().Before(h.openUntil)
}

var costRank = map[string]int{"free": 0, "low": 1, "medium": 2, "high": 3, "": 2}

// score ranks a provider for a request: capability for the task type, measured success rate for that task type,
// latency (weighted by difficulty), health, and configured preference.
func (r *Router) score(p Provider, req Request) float64 {
	c := p.Capabilities()
	cap := 0.6
	switch req.TaskType {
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
	capW, latW := 10.0, 1.0
	switch req.Difficulty {
	case "simple":
		capW, latW = 6, 2.5 // fast and cheap is good enough
	case "hard":
		capW, latW = 14, 0.5 // capability dominates
	}
	s := cap * capW
	if st := r.stats[p.Name()+"|"+req.TaskType]; st != nil && st.n >= 3 {
		s += (st.rate - 0.5) * 6 // measured outcomes for this task type override priors
	}
	switch c.SpeedClass {
	case "fast":
		s += 0.6 * latW
	case "slow":
		s -= 0.6 * latW
	}
	if h.latencyEWMA > 0 {
		s -= math.Min(h.latencyEWMA/2000, 4) * latW / 2
	}
	s -= float64(h.consecutive) * 1.5
	for i, name := range r.opts.Order {
		if name == p.Name() || strings.HasPrefix(p.Name(), name+"/") {
			s += float64(len(r.opts.Order)-i) * 0.3
		}
	}
	return s
}

// Rank returns providers ordered for the task type (kept for callers/tests that only know the task type).
func (r *Router) Rank(taskType, prefer string) []Provider {
	return r.RankFor(Request{TaskType: taskType, Prefer: prefer})
}

// RankFor orders providers for a concrete request. Providers that cannot fit the request's context or exceed the
// configured cost class are excluded entirely.
func (r *Router) RankFor(req Request) []Provider {
	r.mu.Lock()
	defer r.mu.Unlock()
	type sc struct {
		p Provider
		s float64
	}
	need := EstimateTokens(req)
	var list []sc
	for _, p := range r.providers {
		c := p.Capabilities()
		if c.ContextTokens > 0 && need > c.ContextTokens {
			continue
		}
		if r.opts.MaxCostClass != "" && costRank[c.CostClass] > costRank[r.opts.MaxCostClass] {
			continue
		}
		s := r.score(p, req)
		if p.Name() == req.Prefer {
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

// SetEnabled enables/disables a provider at runtime.
func (r *Router) SetEnabled(name string, enabled bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.providers {
		if p.Name() == name {
			r.disabled[name] = !enabled
			return true
		}
	}
	return false
}

// TaskStat seeds measured success rates (e.g. loaded from SQLite history at startup).
type TaskStat struct {
	Provider, TaskType string
	Rate               float64
	N                  int
}

// LoadStats seeds per-task-type success statistics.
func (r *Router) LoadStats(stats []TaskStat) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, st := range stats {
		r.stats[st.Provider+"|"+st.TaskType] = &taskStat{rate: st.Rate, n: st.N}
	}
}

func (r *Router) updateStat(name, taskType string, ok bool) {
	k := name + "|" + taskType
	st := r.stats[k]
	if st == nil {
		st = &taskStat{rate: 0.5}
		r.stats[k] = st
	}
	v := 0.0
	if ok {
		v = 1
	}
	st.rate = 0.8*st.rate + 0.2*v
	st.n++
}

// Chat routes a request through providers with retries, circuit breaking and fallback.
func (r *Router) Chat(ctx context.Context, req Request) (*Response, error) {
	start := r.now()
	var tried []string
	var lastErrs []string
	attempts := 0
	invalidOnce := false
	for _, p := range r.RankFor(req) {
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
			// Every attempt is bounded: the provider's own timeout, capped by the router's call timeout.
			limit := r.opts.CallTimeout
			if tp, ok := p.(Timeouter); ok && tp.CallTimeout() > 0 && (limit <= 0 || tp.CallTimeout() < limit) {
				limit = tp.CallTimeout()
			}
			if limit <= 0 {
				limit = 150 * time.Second
			}
			callCtx, cancel := context.WithTimeout(ctx, limit)
			if req.Observer != nil {
				req.Observer(name, p.Model(req.TaskType), "calling", attempt+1)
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
			if pe.Class == ClassBadRequest {
				// An intrinsically invalid request is not retried against every provider: at most one other provider,
				// and only when the error looks provider-specific (context length / unsupported parameter).
				low := strings.ToLower(pe.Msg)
				providerSpecific := strings.Contains(low, "context") || strings.Contains(low, "token") || strings.Contains(low, "too long") || strings.Contains(low, "not supported") || strings.Contains(low, "model")
				if invalidOnce || !providerSpecific {
					r.metrics.Observe("provider.chat_total", float64(r.now().Sub(start).Microseconds())/1000, false, nil)
					return nil, fmt.Errorf("%w: %s", ErrInvalidRequest, pe.Error())
				}
				invalidOnce = true
			}
			if !pe.Retryable() || attempt == r.opts.MaxRetries {
				break
			}
			if req.Observer != nil {
				req.Observer(name, p.Model(req.TaskType), "retry_wait", attempt+1)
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
	r.mu.Lock()
	r.updateStat(p.Name(), taskType, true)
	r.mu.Unlock()
	if r.sink != nil {
		r.sink.RecordProviderHealthTyped(p.Name(), p.Model(taskType), taskType, true, 200, "", lat)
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
	if pe.Class != ClassRateLimit && pe.Class != ClassCancelled {
		r.mu.Lock()
		r.updateStat(p.Name(), taskType, false)
		r.mu.Unlock()
	}
	if r.sink != nil {
		r.sink.RecordProviderHealthTyped(p.Name(), p.Model(taskType), taskType, false, pe.Status, pe.Class, lat)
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
			Failures: h.failures, LastError: h.lastError, LastStatus: h.lastStatus, Capabilities: p.Capabilities(), CircuitReason: h.openReason,
			Enabled: !r.disabled[p.Name()], Operational: h.successes > 0 && r.availableLocked(p)}
		for k, v := range r.stats {
			if strings.HasPrefix(k, p.Name()+"|") && v.n > 0 {
				if st.TaskStats == nil {
					st.TaskStats = map[string]float64{}
				}
				st.TaskStats[strings.TrimPrefix(k, p.Name()+"|")] = math.Round(v.rate*100) / 100
			}
		}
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
