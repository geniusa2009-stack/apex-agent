// Package app wires all subsystems together. Used by cmd/apexd and by integration tests.
package app

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/apex-agent/apex/internal/agent"
	"github.com/apex-agent/apex/internal/api"
	"github.com/apex-agent/apex/internal/browser"
	"github.com/apex-agent/apex/internal/config"
	"github.com/apex-agent/apex/internal/events"
	"github.com/apex-agent/apex/internal/execution"
	"github.com/apex-agent/apex/internal/memory"
	"github.com/apex-agent/apex/internal/metrics"
	"github.com/apex-agent/apex/internal/providers"
	"github.com/apex-agent/apex/internal/research"
	"github.com/apex-agent/apex/internal/security"
	"github.com/apex-agent/apex/internal/tools"
)

// App is a fully wired APEX instance.
type App struct {
	Cfg      *config.Config
	Log      *slog.Logger
	Store    *memory.Store
	Router   *providers.Router
	Agent    *agent.Agent
	Tools    *tools.Registry
	Bus      *events.Bus
	Metrics  *metrics.Registry
	Browser  *browser.Client
	Server   *api.Server
	Redactor *security.Redactor
}

// Options let tests inject providers/search.
type Options struct {
	Providers []providers.Provider
	Searcher  research.Searcher
	Fetcher   *research.Fetcher
	LogOutput *os.File
	RouterOpt *providers.RouterOptions
	AgentOpt  *agent.Options
}

// New builds the app.
func New(cfg *config.Config, o Options) (*App, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return nil, err
	}
	red := security.NewRedactor(cfg.Secrets()...)
	out := o.LogOutput
	if out == nil {
		out = os.Stderr
	}
	level := slog.LevelInfo
	switch strings.ToLower(cfg.LogLevel) {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	log := slog.New(security.NewRedactingHandler(slog.NewJSONHandler(out, &slog.HandlerOptions{Level: level}), red))

	store, err := memory.Open(cfg.DBPath)
	if err != nil {
		return nil, err
	}
	m := metrics.New()
	bus := events.New()
	ps := o.Providers
	if ps == nil {
		ps = providers.FromConfig(cfg)
	}
	ropt := providers.RouterOptions{MaxRetries: cfg.MaxRetries, Order: cfg.ProviderOrder}
	if o.RouterOpt != nil {
		ropt = *o.RouterOpt
	}
	router := providers.NewRouter(ps, ropt, m, store, log)

	bc := browser.New(cfg.BrowserURL)
	sandbox := &execution.Sandbox{Python: cfg.PythonBin, Dir: cfg.PythonDir, Timeout: cfg.ExecTimeout, MemoryMB: cfg.ExecMemoryMB}
	searcher := o.Searcher
	if searcher == nil {
		engines := []research.Searcher{&research.Wikipedia{}}
		switch cfg.SearchProvider {
		case "searxng":
			if cfg.SearXNGURL != "" {
				engines = append([]research.Searcher{&research.SearXNG{BaseURL: cfg.SearXNGURL}}, engines...)
			}
		case "none":
			engines = nil
		default:
			engines = append([]research.Searcher{&research.DuckDuckGo{}}, engines...)
		}
		searcher = &research.Multi{Engines: engines}
	}
	fetcher := o.Fetcher
	if fetcher == nil {
		fetcher = &research.Fetcher{}
	}
	rs := &research.Service{Search: searcher, Fetcher: fetcher}
	reg := tools.NewRegistry(store, m, bus, log)
	tools.RegisterBuiltins(reg, tools.Deps{Browser: bc, Sandbox: sandbox, Research: rs, Store: store, Guard: security.NewPathGuard(cfg.WorkspacePaths), Metrics: m})
	aopt := agent.Options{Workers: cfg.Workers}
	if o.AgentOpt != nil {
		aopt = *o.AgentOpt
	}
	ag := agent.New(agent.Deps{Store: store, Tools: reg, LLM: router, Bus: bus, Metrics: m, Log: log, Sandbox: sandbox, Research: rs, Browser: bc}, aopt)
	srv := &api.Server{Agent: ag, Store: store, Router: router, Tools: reg, Browser: bc, Metrics: m, Bus: bus, Log: log, Token: cfg.APIToken,
		AllowedOrigins: cfg.AllowedOrigins, DashboardDir: cfg.DashboardDir, ChatWait: cfg.ChatWait, Started: time.Now(), Runtimes: cachedRuntimes(sandbox)}
	return &App{Cfg: cfg, Log: log, Store: store, Router: router, Agent: ag, Tools: reg, Bus: bus, Metrics: m, Browser: bc, Server: srv, Redactor: red}, nil
}

func cachedRuntimes(sb *execution.Sandbox) func(ctx context.Context) (map[string]any, error) {
	var cached map[string]any
	var at time.Time
	return func(ctx context.Context) (map[string]any, error) {
		if cached != nil && time.Since(at) < 5*time.Minute {
			return cached, nil
		}
		rt, err := sb.Runtimes(ctx)
		if err == nil {
			cached, at = rt, time.Now()
		}
		return rt, err
	}
}

// Start starts the agent workers and background probes.
func (a *App) Start(ctx context.Context) error {
	a.Router.ProbeAll(ctx)
	go func() {
		t := time.NewTicker(60 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				a.Router.ProbeAll(ctx)
			}
		}
	}()
	return a.Agent.Start(ctx)
}

// HTTPServer returns a configured http.Server.
func (a *App) HTTPServer() *http.Server {
	return &http.Server{Addr: a.Cfg.Addr, Handler: a.Server.Handler(), ReadHeaderTimeout: 10 * time.Second}
}

// Close shuts everything down.
func (a *App) Close() {
	a.Agent.Shutdown(10 * time.Second)
	a.Store.Close()
}

// RepoRoot finds the repository root (directory containing go.mod) from the executable or cwd.
func RepoRoot() string {
	if r := os.Getenv("APEX_HOME"); r != "" {
		return r
	}
	candidates := []string{}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Dir(exe))
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, wd)
	}
	for _, c := range candidates {
		d := c
		for i := 0; i < 6; i++ {
			if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
				if _, err := os.Stat(filepath.Join(d, "python", "apex_exec")); err == nil {
					return d
				}
			}
			d = filepath.Dir(d)
		}
	}
	wd, _ := os.Getwd()
	return wd
}
