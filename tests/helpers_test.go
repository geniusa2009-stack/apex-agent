// Package tests holds end-to-end tests. Providers are MOCKED (deterministic); the Python sandbox is REAL;
// the browser service is a FAKE HTTP server here (real Playwright tests live in browser-service/test).
package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/apex-agent/apex/internal/agent"
	"github.com/apex-agent/apex/internal/app"
	"github.com/apex-agent/apex/internal/config"
	"github.com/apex-agent/apex/internal/memory"
	"github.com/apex-agent/apex/internal/providers"
	"github.com/apex-agent/apex/internal/research"
)

func repoRoot() string {
	wd, _ := os.Getwd()
	return filepath.Dir(wd)
}

type env struct {
	t       *testing.T
	app     *app.App
	cfg     *config.Config
	browser *fakeBrowser
	http    *httptest.Server
	ctx     context.Context
	cancel  context.CancelFunc
}

type envOpts struct {
	providers  []providers.Provider
	searcher   research.Searcher
	dbPath     string
	token      string
	noStart    bool
	browserURL string
	routerOpt  *providers.RouterOptions
	agentOpt   *agent.Options
}

func newEnv(t *testing.T, o envOpts) *env {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Load(dir)
	cfg.DataDir = dir
	cfg.DBPath = filepath.Join(dir, "apex.db")
	if o.dbPath != "" {
		cfg.DBPath = o.dbPath
	}
	cfg.PythonDir = filepath.Join(repoRoot(), "python")
	cfg.WorkspacePaths = []string{filepath.Join(dir, "ws")}
	cfg.DashboardDir = ""
	cfg.APIToken = o.token
	cfg.Workers = 2
	cfg.EmbedModel = "none" // deterministic tests: no live embedding calls
	fb := newFakeBrowser()
	t.Cleanup(fb.srv.Close)
	cfg.BrowserURL = fb.srv.URL
	if o.browserURL != "" {
		cfg.BrowserURL = o.browserURL
	}
	ps := o.providers
	if ps == nil {
		ps = []providers.Provider{}
	}
	searcher := o.searcher
	if searcher == nil {
		searcher = &research.Multi{}
	}
	devnull, _ := os.Open(os.DevNull)
	ropt := &providers.RouterOptions{MaxRetries: 1, BaseBackoff: time.Millisecond}
	if o.routerOpt != nil {
		ropt = o.routerOpt
	}
	aopt := &agent.Options{Workers: 2, RetryBackoff: 10 * time.Millisecond}
	if o.agentOpt != nil {
		aopt = o.agentOpt
	}
	a, err := app.New(cfg, app.Options{Providers: ps, Searcher: searcher, Fetcher: &research.Fetcher{AllowPrivate: true}, LogOutput: devnull,
		RouterOpt: ropt, AgentOpt: aopt})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := &env{t: t, app: a, cfg: cfg, browser: fb, ctx: ctx, cancel: cancel}
	if !o.noStart {
		if err := a.Start(ctx); err != nil {
			t.Fatal(err)
		}
	}
	e.http = httptest.NewServer(a.Server.Handler())
	t.Cleanup(func() { e.close() })
	return e
}

func (e *env) close() {
	if e.http != nil {
		e.http.Close()
		e.http = nil
	}
	if e.app != nil {
		e.app.Close()
		e.cancel()
		e.app = nil
	}
}

func (e *env) submit(goal string) *memory.Task {
	e.t.Helper()
	t, err := e.app.Agent.Submit(e.ctx, goal, "", "test")
	if err != nil {
		e.t.Fatal(err)
	}
	return t
}

func (e *env) wait(id string, timeout time.Duration) *memory.Task {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(e.ctx, timeout)
	defer cancel()
	t, err := e.app.Agent.Wait(ctx, id)
	if err != nil {
		e.t.Fatalf("wait %s: %v (state=%v)", id, err, stateOf(t))
	}
	return t
}

func stateOf(t *memory.Task) string {
	if t == nil {
		return "<nil>"
	}
	return t.State + " " + t.StateReason
}

func (e *env) waitState(id string, states map[string]bool, timeout time.Duration) *memory.Task {
	e.t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		t, err := e.app.Store.GetTask(e.ctx, id)
		if err == nil && states[t.State] {
			return t
		}
		time.Sleep(20 * time.Millisecond)
	}
	t, _ := e.app.Store.GetTask(e.ctx, id)
	e.t.Fatalf("task %s did not reach %v; now %s", id, states, stateOf(t))
	return nil
}

func (e *env) do(method, path string, body any, hdr map[string]string) (int, map[string]any) {
	e.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.http.URL+path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func checkpoint(t *memory.Task) map[string]any {
	var cp map[string]any
	json.Unmarshal(t.Checkpoint, &cp)
	return cp
}

// ---------------- Fake browser service (HTTP contract of browser-service/) ----------------

type fakeBrowser struct {
	mu       sync.Mutex
	srv      *httptest.Server
	acts     []map[string]any
	controls []string
	// notFoundNames: targets by accessible name that "don't exist" (text locator works).
	notFoundNames map[string]bool
	actDelay      time.Duration
	failNext      map[string]int // path → number of injected failures ("503" crash)
	dropNext      map[string]int // path → number of dropped connections (network failure)
}

func newFakeBrowser() *fakeBrowser {
	fb := &fakeBrowser{notFoundNames: map[string]bool{}, failNext: map[string]int{}, dropNext: map[string]int{}}
	fb.srv = httptest.NewServer(http.HandlerFunc(fb.handle))
	return fb
}

func (fb *fakeBrowser) actCount() int { fb.mu.Lock(); defer fb.mu.Unlock(); return len(fb.acts) }

func (fb *fakeBrowser) handle(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	json.NewDecoder(r.Body).Decode(&body)
	fb.mu.Lock()
	drop := fb.dropNext[r.URL.Path] > 0
	if drop {
		fb.dropNext[r.URL.Path]--
	}
	crash := fb.failNext[r.URL.Path] > 0
	if crash {
		fb.failNext[r.URL.Path]--
	}
	fb.mu.Unlock()
	if drop {
		if hj, ok := w.(http.Hijacker); ok {
			conn, _, _ := hj.Hijack()
			conn.Close() // simulated network failure
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	if crash {
		w.WriteHeader(503)
		json.NewEncoder(w).Encode(map[string]any{"code": "browser_disconnected", "message": "injected browser crash"})
		return
	}
	write := func(status int, v any) { w.WriteHeader(status); json.NewEncoder(w).Encode(v) }
	switch r.URL.Path {
	case "/v1/health":
		write(200, map[string]any{"connected": true, "current_url": "http://site.test/", "title": "Site"})
	case "/v1/metrics":
		write(200, map[string]any{"metrics": []any{}})
	case "/v1/navigate":
		write(200, map[string]any{"ok": true, "url": body["url"], "title": "Example Domain", "status": 200})
	case "/v1/observe":
		write(200, map[string]any{"page": map[string]any{"url": "http://site.test/", "title": "Example Domain", "text": "Example Domain. This domain is for use in examples.",
			"errors": []any{}}})
	case "/v1/act":
		fb.mu.Lock()
		fb.acts = append(fb.acts, body)
		delay := fb.actDelay
		fb.mu.Unlock()
		if delay > 0 {
			time.Sleep(delay)
		}
		target, _ := body["target"].(map[string]any)
		if name, _ := target["name"].(string); fb.notFoundNames[name] {
			write(404, map[string]any{"code": "not_found", "message": "no visible element matches role/name " + name})
			return
		}
		write(200, map[string]any{"ok": true, "action": body["action"], "verified": true, "verification_detail": "postcondition satisfied", "locator": "role"})
	case "/v1/control":
		fb.mu.Lock()
		fb.controls = append(fb.controls, body["op"].(string))
		fb.mu.Unlock()
		write(200, map[string]any{"ok": true})
	default:
		write(404, map[string]any{"code": "unknown", "message": "unknown path"})
	}
}

// ---------------- Mock LLM helpers ----------------

func codeReply(lang, code string) string {
	return "```" + lang + "\n" + code + "\n```\nExplanation: done."
}

func coder(steps ...providers.MockStep) *providers.Mock {
	return providers.NewMock("mockllm", providers.Capabilities{Code: 0.9, Reasoning: 0.9, Arabic: 0.9, JSONMode: true}, steps...)
}

func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }
