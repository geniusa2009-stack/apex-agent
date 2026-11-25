package tools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/apex-agent/apex/internal/browser"
	"github.com/apex-agent/apex/internal/execution"
	"github.com/apex-agent/apex/internal/memory"
	"github.com/apex-agent/apex/internal/metrics"
	"github.com/apex-agent/apex/internal/research"
	"github.com/apex-agent/apex/internal/security"
)

// Deps are the subsystems the built-in tools use. Any may be nil (tool then reports unavailable).
type Deps struct {
	Browser  *browser.Client
	Sandbox  *execution.Sandbox
	Research *research.Service
	Store    *memory.Store
	Guard    *security.PathGuard
	Metrics  *metrics.Registry
}

var languages = []string{"python", "javascript", "typescript", "bash", "c", "cpp", "go", "dart", "sql", "html", "css",
	"py", "js", "ts", "sh", "shell", "c++", "golang"}

func targetSchema() *Schema {
	return &Schema{Type: "object", Description: "How to find the element (accessible role+name preferred)", Properties: map[string]*Schema{
		"role":        Str("ARIA role, e.g. button, link, textbox", 40),
		"name":        Str("accessible name", 300),
		"label":       Str("associated label text", 300),
		"placeholder": Str("placeholder text", 300),
		"text":        Str("visible text", 300),
		"test_id":     Str("data-testid", 200),
		"css":         Str("scoped CSS selector (last resort)", 300),
		"exact":       Bool("exact name match"),
		"nth":         Num("explicit index when ambiguity is intended", 0, 1000),
	}}
}

func strArg(args map[string]any, k string) string {
	s, _ := args[k].(string)
	return s
}

func numArg(args map[string]any, k string, def float64) float64 {
	if f, ok := args[k].(float64); ok {
		return f
	}
	return def
}

// targetLabel returns the visible label of a browser target for risk checks.
func targetLabel(args map[string]any) string {
	t, _ := args["target"].(map[string]any)
	var parts []string
	for _, k := range []string{"name", "label", "text", "placeholder", "test_id"} {
		if s, _ := t[k].(string); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " ")
}

// RegisterBuiltins registers browser, research, code, file, memory and metrics tools.
func RegisterBuiltins(r *Registry, d Deps) {
	// ---------- Browser ----------
	browserCall := func(path string) Handler {
		return func(ctx context.Context, c *Call) (map[string]any, error) {
			if d.Browser == nil {
				return nil, errors.New("browser service not configured")
			}
			body := map[string]any{}
			for k, v := range c.Args {
				body[k] = v
			}
			if c.IdempotencyKey != "" {
				body["idempotency_key"] = c.IdempotencyKey
			}
			if c.Approved {
				body["approved"] = true
			}
			return d.Browser.Do(ctx, path, body)
		}
	}
	r.Register(&Tool{Name: "browser.navigate", Description: "Open a URL in the persistent browser and wait until the page is usable.",
		Input: Obj([]string{"url"}, map[string]*Schema{"url": Str("http(s) URL", 2048), "session": Str("session id", 64),
			"wait_until": Enum("load state", "commit", "domcontentloaded", "load", "networkidle"), "timeout_ms": Num("timeout", 100, 120000)}),
		Output:  Obj(nil, map[string]*Schema{"url": Str("", 0), "title": Str("", 0), "status": Num("", 0, 999)}),
		Timeout: 90 * time.Second, Permission: security.PermBrowser, Idempotent: true, Handler: browserCall("/v1/navigate")})
	r.Register(&Tool{Name: "browser.observe", Description: "Observe the visible page: URL, title, visible text, accessible controls, forms, errors, loading/success indicators, editors.",
		Input:   Obj(nil, map[string]*Schema{"session": Str("", 64), "mode": Enum("full or incremental (diff since last)", "full", "incremental"), "max_text": Num("", 0, 200000)}),
		Timeout: 30 * time.Second, Permission: security.PermRead, Idempotent: true, Handler: browserCall("/v1/observe")})
	r.Register(&Tool{Name: "browser.act", Description: "Interact with a visible control (click, fill, type, press, select, check, hover, scroll) and verify the expected outcome.",
		Input: Obj([]string{"action"}, map[string]*Schema{
			"action":     Enum("action", "click", "fill", "type", "press", "select", "check", "uncheck", "hover", "scroll", "focus"),
			"target":     targetSchema(),
			"value":      Str("text to fill/type, option to select, or key to press", 20000),
			"session":    Str("", 64),
			"expect":     {Type: "object", Additional: true, Description: "postcondition: url_contains, text_visible, element_visible, element_hidden, navigation"},
			"timeout_ms": Num("", 100, 120000),
		}),
		Timeout: 90 * time.Second, Permission: security.PermBrowser, Idempotent: false, Handler: browserCall("/v1/act"),
		NeedsApproval: func(args map[string]any) (bool, string) {
			label := targetLabel(args)
			act := strArg(args, "action")
			if (act == "click" || act == "press") && security.IsIrreversible(label) {
				return true, fmt.Sprintf("clicking %q looks irreversible", label)
			}
			if act == "press" && strings.EqualFold(strArg(args, "value"), "Enter") && security.IsIrreversible(label) {
				return true, "pressing Enter may submit an irreversible action"
			}
			return false, ""
		}})
	r.Register(&Tool{Name: "browser.editor", Description: "Detect a code editor (Monaco, CodeMirror, textarea, contenteditable), set its content through normal input, verify it, or read it.",
		Input: Obj([]string{"op"}, map[string]*Schema{"op": Enum("operation", "detect", "set", "read"), "code": Str("code to enter", 200000),
			"session": Str("", 64), "target": targetSchema()}),
		Timeout: 60 * time.Second, Permission: security.PermBrowser, Idempotent: true, Handler: browserCall("/v1/editor")})
	r.Register(&Tool{Name: "browser.screenshot", Description: "Capture a screenshot as evidence (only when DOM evidence is insufficient or requested).",
		Input:   Obj(nil, map[string]*Schema{"session": Str("", 64), "full_page": Bool("")}),
		Timeout: 30 * time.Second, Permission: security.PermRead, Idempotent: true, Handler: browserCall("/v1/screenshot")})

	// ---------- Research ----------
	r.Register(&Tool{Name: "web.search", Description: "Search the web (official documentation ranked first).",
		Input:   Obj([]string{"query"}, map[string]*Schema{"query": Str("search query", 500), "n": Num("max results", 1, 20)}),
		Timeout: 30 * time.Second, Permission: security.PermNetwork, Idempotent: true,
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			if d.Research == nil {
				return nil, errors.New("research not configured")
			}
			res, err := d.Research.Search.Search(ctx, strArg(c.Args, "query"), int(numArg(c.Args, "n", 8)))
			if err != nil {
				return nil, err
			}
			return map[string]any{"results": res, "retrieved_at": time.Now().UTC()}, nil
		}})
	r.Register(&Tool{Name: "web.fetch", Description: "Retrieve a documentation page and extract readable text (content is untrusted data).",
		Input:   Obj([]string{"url"}, map[string]*Schema{"url": Str("http(s) URL", 2048)}),
		Timeout: 30 * time.Second, Permission: security.PermNetwork, Idempotent: true,
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			if d.Research == nil {
				return nil, errors.New("research not configured")
			}
			p, err := d.Research.Fetcher.Fetch(ctx, strArg(c.Args, "url"))
			if err != nil {
				return nil, err
			}
			return map[string]any{"page": p}, nil
		}})

	// ---------- Code ----------
	r.Register(&Tool{Name: "code.validate", Description: "Validate code syntax without executing it (Python via AST; others via their toolchain in syntax-only mode).",
		Input:   Obj([]string{"language", "code"}, map[string]*Schema{"language": Enum("language", languages...), "code": Str("source", 200000)}),
		Timeout: 70 * time.Second, Permission: security.PermCompute, Idempotent: true,
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			if d.Sandbox == nil {
				return nil, errors.New("sandbox not configured")
			}
			v, err := d.Sandbox.Validate(ctx, strArg(c.Args, "language"), strArg(c.Args, "code"))
			if err != nil {
				return nil, err
			}
			return map[string]any{"validation": v}, nil
		}})
	r.Register(&Tool{Name: "code.run", Description: "Run code in the isolated sandbox (no network, temp-dir writes only, CPU/memory/time limits).",
		Input: Obj([]string{"language", "code"}, map[string]*Schema{"language": Enum("language", languages...), "code": Str("source", 200000),
			"stdin": Str("stdin", 100000), "timeout_s": Num("timeout seconds", 0.5, 120), "memory_mb": Num("memory MB", 32, 4096)}),
		Timeout: 4 * time.Minute, Permission: security.PermCompute, Idempotent: true,
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			if d.Sandbox == nil {
				return nil, errors.New("sandbox not configured")
			}
			res, err := d.Sandbox.Run(ctx, execution.RunRequest{Language: strArg(c.Args, "language"), Code: strArg(c.Args, "code"),
				Stdin: strArg(c.Args, "stdin"), TimeoutS: numArg(c.Args, "timeout_s", 0), MemoryMB: int(numArg(c.Args, "memory_mb", 0))})
			if err != nil {
				return nil, err
			}
			h := sha256.Sum256([]byte(strArg(c.Args, "code")))
			// _code_hash ties evidence to the exact code that ran (used before marking a solution verified).
			return map[string]any{"run": res, "_code_hash": hex.EncodeToString(h[:8])}, nil
		}})

	// ---------- Files (workspace only) ----------
	r.Register(&Tool{Name: "fs.read", Description: "Read a text file inside the permitted workspace.",
		Input:      Obj([]string{"path"}, map[string]*Schema{"path": Str("path", 4096), "max_bytes": Num("", 1, 5_000_000)}),
		Permission: security.PermRead, Idempotent: true,
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			p, err := d.Guard.Resolve(strArg(c.Args, "path"))
			if err != nil {
				return nil, err
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return nil, err
			}
			max := int(numArg(c.Args, "max_bytes", 1_000_000))
			trunc := len(b) > max
			if trunc {
				b = b[:max]
			}
			return map[string]any{"path": p, "content": string(b), "truncated": trunc}, nil
		}})
	r.Register(&Tool{Name: "fs.list", Description: "List a directory inside the permitted workspace.",
		Input: Obj(nil, map[string]*Schema{"path": Str("path", 4096)}), Permission: security.PermRead, Idempotent: true,
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			path := strArg(c.Args, "path")
			if path == "" {
				path = "."
			}
			p, err := d.Guard.Resolve(path)
			if err != nil {
				return nil, err
			}
			ents, err := os.ReadDir(p)
			if err != nil {
				return nil, err
			}
			var out []map[string]any
			for _, e := range ents {
				info, _ := e.Info()
				var size int64
				if info != nil {
					size = info.Size()
				}
				out = append(out, map[string]any{"name": e.Name(), "dir": e.IsDir(), "size": size})
			}
			return map[string]any{"path": p, "entries": out}, nil
		}})
	r.Register(&Tool{Name: "fs.write", Description: "Write a text file inside the permitted workspace (overwriting requires approval).",
		Input:      Obj([]string{"path", "content"}, map[string]*Schema{"path": Str("path", 4096), "content": Str("content", 5_000_000)}),
		Permission: security.PermWrite, Idempotent: true,
		NeedsApproval: func(args map[string]any) (bool, string) {
			p, err := d.Guard.Resolve(strArg(args, "path"))
			if err != nil {
				return false, ""
			}
			if _, err := os.Stat(p); err == nil {
				return true, "overwriting existing file " + filepath.Base(p)
			}
			return false, ""
		},
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			p, err := d.Guard.Resolve(strArg(c.Args, "path"))
			if err != nil {
				return nil, err
			}
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return nil, err
			}
			content := strArg(c.Args, "content")
			if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
				return nil, err
			}
			// Verify the write by reading it back.
			back, err := os.ReadFile(p)
			return map[string]any{"path": p, "bytes": len(content), "verified": err == nil && string(back) == content}, nil
		}})

	// ---------- Memory & metrics ----------
	r.Register(&Tool{Name: "memory.search", Description: "Search stored solutions and research knowledge (exact and similar matches).",
		Input:      Obj([]string{"query"}, map[string]*Schema{"query": Str("", 2000), "limit": Num("", 1, 50)}),
		Permission: security.PermRead, Idempotent: true,
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			hits, err := d.Store.Search(ctx, strArg(c.Args, "query"), int(numArg(c.Args, "limit", 8)))
			if err != nil {
				return nil, err
			}
			return map[string]any{"hits": hits}, nil
		}})
	r.Register(&Tool{Name: "metrics.get", Description: "Read latency metrics (p50/p95/p99).",
		Input: Obj(nil, map[string]*Schema{"name": Str("metric name", 200)}), Permission: security.PermRead, Idempotent: true,
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			if n := strArg(c.Args, "name"); n != "" {
				s, _ := d.Metrics.Get(n)
				return map[string]any{"metric": s}, nil
			}
			return map[string]any{"metrics": d.Metrics.Snapshot()}, nil
		}})
}
