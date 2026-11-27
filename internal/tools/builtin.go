package tools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	"github.com/apex-agent/apex/internal/qureo"
	"github.com/apex-agent/apex/internal/research"
	"github.com/apex-agent/apex/internal/security"
	"github.com/apex-agent/apex/internal/workspace"
)

// Deps are the subsystems the built-in tools use. Any may be nil (tool then reports unavailable).
type Deps struct {
	Browser   *browser.Client
	Sandbox   *execution.Sandbox
	Research  *research.Service
	Store     *memory.Store
	Guard     *security.PathGuard
	Metrics   *metrics.Registry
	Workspace *workspace.Manager
	Qureo     *qureo.Client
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
		"ref":         Str("element ref from the latest observation (e.g. e12)", 12),
		"within":      Str("region/section/dialog name or heading that contains the element", 200),
		"row":         Str("text of the table row / list item that contains the element", 200),
		"visual":      Bool("locate by on-screen text (OCR) only"),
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
	// ---------- QUREO curriculum service ----------
	// These tools only exchange bounded, visible-page evidence with the local
	// QUREO backend. Browser credentials and cookies never cross this boundary.
	toMap := func(v any) (map[string]any, error) {
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		var out map[string]any
		err = json.Unmarshal(b, &out)
		return out, err
	}
	registerQureoMode(r, d)
	needQureo := func() error {
		if d.Qureo == nil || !d.Qureo.Configured() {
			return errors.New("QUREO curriculum service is not configured")
		}
		return nil
	}
	r.Register(&Tool{Name: "qureo.current_context", Description: "Match the currently visible QUREO page to collected curriculum evidence. Send visible URL, title, and bounded visible text only.",
		Input:   Obj([]string{"url"}, map[string]*Schema{"url": Str("visible QUREO URL", 2048), "title": Str("visible page title", 500), "text": Str("visible page text", 20000)}),
		Timeout: 15 * time.Second, Permission: security.PermRead, Idempotent: true, Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			if err := needQureo(); err != nil {
				return nil, err
			}
			out, err := d.Qureo.CurrentContext(ctx, strArg(c.Args, "url"), strArg(c.Args, "title"), strArg(c.Args, "text"))
			if err != nil {
				return nil, err
			}
			return toMap(out)
		}})
	r.Register(&Tool{Name: "qureo.search_curriculum", Description: "Search stored, user-accessible QUREO curriculum passages. Results are evidence, not answers.",
		Input:   Obj([]string{"query"}, map[string]*Schema{"query": Str("grounded question or visible exercise text", 300), "topic": Str("optional topic", 120), "chapter_id": Num("optional chapter id", 0, 1e12), "limit": Num("result limit", 1, 25)}),
		Timeout: 15 * time.Second, Permission: security.PermRead, Idempotent: true, Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			if err := needQureo(); err != nil {
				return nil, err
			}
			out, err := d.Qureo.SearchCurriculum(ctx, strArg(c.Args, "query"), strArg(c.Args, "topic"), int64(numArg(c.Args, "chapter_id", 0)), int(numArg(c.Args, "limit", 8)))
			if err != nil {
				return nil, err
			}
			return toMap(map[string]any{"results": out})
		}})
	r.Register(&Tool{Name: "qureo.lesson_evidence", Description: "Retrieve bounded, source-grounded evidence for a collected lesson by ID.",
		Input:   Obj([]string{"lesson_id"}, map[string]*Schema{"lesson_id": Num("collected lesson id", 1, 1e12), "query": Str("visible exercise terms", 300)}),
		Timeout: 15 * time.Second, Permission: security.PermRead, Idempotent: true, Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			if err := needQureo(); err != nil {
				return nil, err
			}
			out, err := d.Qureo.LessonEvidence(ctx, int64(numArg(c.Args, "lesson_id", 0)), strArg(c.Args, "query"))
			if err != nil {
				return nil, err
			}
			return toMap(out)
		}})
	r.Register(&Tool{Name: "qureo.record_automated_attempt", Description: "Record a platform-verified automated attempt. This never counts as human mastery.",
		Input:   Obj([]string{"question_text", "proposed_solution", "verification_result"}, map[string]*Schema{"fingerprint": Str("optional SHA-256 exercise fingerprint", 64), "exercise_type": Str("exercise type", 80), "question_text": Str("visible exercise text", 4000), "proposed_solution": Str("candidate code or option", 20000), "verification_result": Enum("visible result", "verified", "rejected", "failed", "unverified"), "failure_reason": Str("visible feedback", 2000), "execution_duration_ms": Num("visible run time", 0, 1800000), "provider": Str("chosen provider", 200), "model": Str("chosen model", 200), "strategy": Str("grounded strategy", 200), "source_url": Str("visible lesson URL", 2048)}),
		Timeout: 15 * time.Second, Permission: security.PermWrite, Idempotent: false, Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			if err := needQureo(); err != nil {
				return nil, err
			}
			in := qureo.Attempt{Fingerprint: strArg(c.Args, "fingerprint"), ExerciseType: strArg(c.Args, "exercise_type"), QuestionText: strArg(c.Args, "question_text"), ProposedSolution: strArg(c.Args, "proposed_solution"), VerificationResult: strArg(c.Args, "verification_result"), FailureReason: strArg(c.Args, "failure_reason"), ExecutionDurationMS: numArg(c.Args, "execution_duration_ms", 0), Provider: strArg(c.Args, "provider"), Model: strArg(c.Args, "model"), Strategy: strArg(c.Args, "strategy"), SourceURL: strArg(c.Args, "source_url")}
			out, err := d.Qureo.RecordAttempt(ctx, in)
			if err != nil {
				return nil, err
			}
			return toMap(out)
		}})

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
			if files, ok := c.Args["files"].([]any); ok {
				var resolved []string
				for _, f := range files {
					p, err := d.Guard.Resolve(fmt.Sprint(f))
					if err != nil {
						return nil, fmt.Errorf("upload %v: %w", f, err)
					}
					resolved = append(resolved, p)
				}
				body["files"] = resolved
			}
			if c.IdempotencyKey != "" {
				body["idempotency_key"] = c.IdempotencyKey
			}
			if c.Approved {
				body["approved"] = true
			}
			out, err := d.Browser.Do(ctx, path, body)
			var be *browser.Error
			if errors.As(err, &be) && be.Code == "approval_required" {
				// The browser service recognised an irreversible control (e.g. a ref-targeted "Delete"): pause for approval.
				return nil, &ErrApprovalRequired{Reason: be.Message}
			}
			return out, err
		}
	}
	r.Register(&Tool{Name: "browser.navigate", Description: "Open a URL in the persistent browser and wait until the page is usable.",
		Input: Obj([]string{"url"}, map[string]*Schema{"url": Str("http(s) URL", 2048), "session": Str("session id", 64),
			"wait_until": Enum("load state", "commit", "domcontentloaded", "load", "networkidle"), "timeout_ms": Num("timeout", 100, 120000),
			"force": Bool("reload even when already on this URL")}),
		Output:  Obj(nil, map[string]*Schema{"url": Str("", 0), "title": Str("", 0), "status": Num("", 0, 999)}),
		Timeout: 90 * time.Second, Permission: security.PermBrowser, Idempotent: true, Handler: browserCall("/v1/navigate")})
	r.Register(&Tool{Name: "browser.prepare", Description: "Prepare a lazily-rendered page: bring the tab forward, walk it to the bottom in steps so every section mounts, revisit sections that stayed empty, then return to the top. Reports what is still unrendered.",
		Input: Obj(nil, map[string]*Schema{"session": Str("", 64), "step_px": Num("scroll step in pixels", 120, 2000),
			"max_steps": Num("step cap", 1, 200), "settle_ms": Num("pause after each step", 0, 5000)}),
		Timeout: 120 * time.Second, Permission: security.PermBrowser, Idempotent: true, Handler: browserCall("/v1/prepare")})
	r.Register(&Tool{Name: "browser.quiz", Description: "Read an assessment question (question text, options with their real labels, which one is selected, the control that moves on) or select one option through its own label and verify the platform registered it.",
		Input: Obj(nil, map[string]*Schema{"op": Enum("state, choose, advance or start", "state", "choose", "advance", "start"),
			"option": Str("option text exactly as shown", 2000), "index": Num("option index", 0, 200), "settle_ms": Num("pause after a step", 100, 3000), "session": Str("", 64)}),
		Timeout: 60 * time.Second, Permission: security.PermBrowser, Idempotent: false, Handler: browserCall("/v1/quiz")})
	r.Register(&Tool{Name: "browser.nav", Description: "Adaptive navigation engine: inspect scroll containers/overlays/iframes, reach a target that is off-screen, nested, lazy-loaded, virtualised, hidden or obscured (diagnosing and switching strategy after three failed scrolls), interact with it through alternative methods with verification, or advance to the next question/lesson and verify the transition.",
		Input: Obj([]string{"op"}, map[string]*Schema{"op": Enum("operation", "inspect", "reach", "interact", "advance", "state", "describe"),
			"target": {Type: "object", Additional: true, Description: "text, role, name, css, exact"}, "action": Enum("interaction", "click", "check", "uncheck", "select", "expand", "tab", "fill"),
			"value": Str("option for select, or text/code for fill", 20000), "replace": Bool("fill on a code editor: replace existing content (otherwise it is preserved)"),
			"policy":     Enum("autonomous: never touch sign-out, account, header, destructive, reset or assessment controls (stricter than the default)", "operator", "autonomous"),
			"area":       Str("only act on an element inside this landmark (e.g. main, dialog, navigation:Breadcrumb)", 80),
			"timeout_ms": Num("", 1000, 120000), "visual": Bool("allow OCR as last resort (default true)"), "task_state": Str("", 80), "session": Str("", 64)}),
		Timeout: 3 * time.Minute, Permission: security.PermBrowser, Idempotent: false, Handler: browserCall("/v1/nav"),
		NeedsApproval: func(args map[string]any) (bool, string) {
			if op := strArg(args, "op"); op != "interact" && op != "advance" {
				return false, ""
			}
			t, _ := args["target"].(map[string]any)
			label := strings.TrimSpace(fmt.Sprint(t["name"], " ", t["text"]))
			if (strArg(args, "action") == "" || strArg(args, "action") == "click") && security.IsIrreversible(label) {
				return true, fmt.Sprintf("clicking %q looks irreversible", label)
			}
			return false, ""
		}})
	r.Register(&Tool{Name: "browser.gate", Description: "Complete a screen that waits behind a checkbox: find an unchecked box with a visible label that shares a container with a disabled button, tick it through a real click, verify the state, then press the button that became enabled. A disabled box is reported, never forced.",
		Input:   Obj(nil, map[string]*Schema{"dry_run": Bool("only inspect, change nothing"), "settle_ms": Num("pause after each step", 100, 3000), "session": Str("", 64)}),
		Timeout: 60 * time.Second, Permission: security.PermBrowser, Idempotent: false, Handler: browserCall("/v1/gate")})
	r.Register(&Tool{Name: "browser.links", Description: "List the page's own visible links and enabled buttons (text, href, whether in view), optionally filtered by pattern, so navigation targets come from the page instead of a guess.",
		Input: Obj(nil, map[string]*Schema{"pattern": Str("regular expression over text or href", 300), "limit": Num("", 1, 500),
			"include_buttons": Bool("also list enabled buttons"), "origin_only": Bool("same origin only"), "session": Str("", 64)}),
		Timeout: 30 * time.Second, Permission: security.PermRead, Idempotent: true, Handler: browserCall("/v1/links")})
	r.Register(&Tool{Name: "browser.observe", Description: "Observe the visible page: URL, title, visible text, accessible controls, forms, errors, loading/success indicators, editors.",
		Input: Obj(nil, map[string]*Schema{"session": Str("", 64), "mode": Enum("full, incremental (diff since last) or compact (bounded, relevance-ranked text with refs)", "full", "incremental", "compact"),
			"max_text": Num("", 0, 200000), "max_controls": Num("", 1, 600), "focus": Str("objective terms used to rank controls", 500), "include_aria": Bool("")}),
		Timeout: 30 * time.Second, Permission: security.PermRead, Idempotent: true, Handler: browserCall("/v1/observe")})
	r.Register(&Tool{Name: "browser.act", Description: "Interact with a visible control (click, fill, type, press, select, check, hover, scroll) and verify the expected outcome.",
		Input: Obj([]string{"action"}, map[string]*Schema{
			"action":          Enum("action", "click", "dblclick", "fill", "type", "press", "select", "check", "uncheck", "hover", "scroll", "focus", "upload", "select_text", "read_text"),
			"files":           Arr("absolute paths to upload (must be inside the workspace)", Str("", 4096)),
			"allow_download":  Bool("save a download triggered by this action (requires approval)"),
			"follow_new_tab":  Bool("switch to a tab opened by this action (default true)"),
			"visual_fallback": Bool("allow OCR-based clicking when no DOM element matches (default true)"),
			"target":          targetSchema(),
			"value":           Str("text to fill/type, option to select, or key to press", 20000),
			"session":         Str("", 64),
			"expect":          {Type: "object", Additional: true, Description: "postcondition: url_contains, text_visible, element_visible, element_hidden, navigation"},
			"timeout_ms":      Num("", 100, 120000),
		}),
		Timeout: 90 * time.Second, Permission: security.PermBrowser, Idempotent: false, Handler: browserCall("/v1/act"),
		NeedsApproval: func(args map[string]any) (bool, string) {
			label := targetLabel(args)
			act := strArg(args, "action")
			if dl, _ := args["allow_download"].(bool); dl {
				return true, "saving a downloaded file"
			}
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
			"replace": Bool("authorize replacing content already in the editor (its previous content is returned)"),
			"session": Str("", 64), "target": targetSchema()}),
		Timeout: 60 * time.Second, Permission: security.PermBrowser, Idempotent: true, Handler: browserCall("/v1/editor")})
	r.Register(&Tool{Name: "browser.history", Description: "Go back, forward or reload in the active tab.",
		Input:   Obj([]string{"op"}, map[string]*Schema{"op": Enum("history op", "back", "forward", "reload"), "session": Str("", 64)}),
		Timeout: 60 * time.Second, Permission: security.PermBrowser, Idempotent: false, Handler: browserCall("/v1/history")})
	r.Register(&Tool{Name: "browser.tabs", Description: "List, open, switch or close tabs.",
		Input: Obj([]string{"op"}, map[string]*Schema{"op": Enum("tab op", "list", "open", "switch", "close"), "url": Str("", 2048), "index": Num("", 0, 100),
			"url_contains": Str("", 500), "session": Str("", 64)}),
		Timeout: 60 * time.Second, Permission: security.PermBrowser, Idempotent: false, Handler: browserCall("/v1/tabs")})
	r.Register(&Tool{Name: "browser.extract", Description: "Targeted extraction: a region/section by name or heading, a table by index, or text around a phrase.",
		Input:   Obj(nil, map[string]*Schema{"within": Str("", 200), "table": Num("", 0, 50), "contains": Str("", 300), "max_text": Num("", 100, 60000), "session": Str("", 64)}),
		Timeout: 30 * time.Second, Permission: security.PermRead, Idempotent: true, Handler: browserCall("/v1/extract")})
	r.Register(&Tool{Name: "browser.visual", Description: "Visual grounding with OCR of the viewport (only when DOM/accessibility data is insufficient).",
		Input:   Obj([]string{"op"}, map[string]*Schema{"op": Enum("visual op", "ocr", "find_text"), "text": Str("", 300), "session": Str("", 64)}),
		Timeout: 60 * time.Second, Permission: security.PermRead, Idempotent: true, Handler: browserCall("/v1/visual")})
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
			"stdin": Str("stdin", 100000), "timeout_s": Num("timeout seconds", 0.5, 120), "memory_mb": Num("memory MB", 32, 4096),
			"append":         Str("extra code appended before running (e.g. independent tests)", 100000),
			"require_append": Bool("fail when there is nothing to append (independent-test runs)")}),
		Timeout: 4 * time.Minute, Permission: security.PermCompute, Idempotent: true,
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			if d.Sandbox == nil {
				return nil, errors.New("sandbox not configured")
			}
			code := strArg(c.Args, "code")
			if extra := strArg(c.Args, "append"); extra != "" {
				code += "\n\n# ---- independent tests ----\n" + extra + "\n"
				if l := strArg(c.Args, "language"); l != "python" && l != "py" {
					code = strings.Replace(code, "# ---- independent tests ----", "// ---- independent tests ----", 1)
				}
			} else if req, _ := c.Args["require_append"].(bool); req {
				return nil, errors.New("no independent tests were generated")
			}
			res, err := d.Sandbox.Run(ctx, execution.RunRequest{Language: strArg(c.Args, "language"), Code: code,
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

	// ---------- Workspace engineering ----------
	ws := func() (*workspace.Manager, error) {
		if d.Workspace == nil {
			return nil, errors.New("workspace engineering not configured")
		}
		return d.Workspace, nil
	}
	r.Register(&Tool{Name: "workspace.inspect", Description: "Inspect a project: tree, languages, frameworks, manifests, build/test commands, git status.",
		Input: Obj([]string{"path"}, map[string]*Schema{"path": Str("workspace directory", 4096)}), Permission: security.PermRead, Idempotent: true,
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			m, err := ws()
			if err != nil {
				return nil, err
			}
			info, err := m.Inspect(ctx, strArg(c.Args, "path"))
			if err != nil {
				return nil, err
			}
			return map[string]any{"info": info}, nil
		}})
	r.Register(&Tool{Name: "workspace.context", Description: "Retrieve the files most relevant to a request (contents within a size budget).",
		Input:      Obj([]string{"path", "query"}, map[string]*Schema{"path": Str("", 4096), "query": Str("", 20000), "max_files": Num("", 1, 40)}),
		Permission: security.PermRead, Idempotent: true,
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			m, err := ws()
			if err != nil {
				return nil, err
			}
			files, err := m.Relevant(ctx, strArg(c.Args, "path"), strArg(c.Args, "query"), int(numArg(c.Args, "max_files", 8)), 60000)
			if err != nil {
				return nil, err
			}
			return map[string]any{"files": files}, nil
		}})
	r.Register(&Tool{Name: "workspace.test", Description: "Run the project's test (or build) command in the sandbox on a copy of the workspace.",
		Input: Obj([]string{"path"}, map[string]*Schema{"path": Str("", 4096), "kind": Enum("command kind", "test", "build", "lint"), "phase": Str("baseline|verify", 20),
			"after": Str("change set this run verifies (makes re-tests after new changes distinct actions)", 64)}),
		Timeout: 10 * time.Minute, Permission: security.PermCompute, Idempotent: true,
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			m, err := ws()
			if err != nil {
				return nil, err
			}
			info, err := m.Inspect(ctx, strArg(c.Args, "path"))
			if err != nil {
				return nil, err
			}
			kind := strArg(c.Args, "kind")
			if kind == "" {
				kind = "test"
			}
			argv := info.Commands[kind]
			if len(argv) == 0 {
				argv = info.Commands["build"]
			}
			if len(argv) == 0 {
				return nil, fmt.Errorf("no %s command detected for this project", kind)
			}
			res, err := d.Sandbox.ProjectRun(ctx, info.Root, argv, 5*time.Minute)
			if err != nil && res == nil {
				return nil, err
			}
			return map[string]any{"run": res, "phase": strArg(c.Args, "phase"), "command": strings.Join(argv, " ")}, nil
		}})
	r.Register(&Tool{Name: "workspace.preview", Description: "Parse proposed edits (FILE/NEW FILE/DELETE FILE with SEARCH/REPLACE blocks), validate paths, and produce unified diffs without writing.",
		Input:      Obj([]string{"path", "edits"}, map[string]*Schema{"path": Str("", 4096), "edits": Str("edit text", 400000)}),
		Permission: security.PermRead, Idempotent: true,
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			m, err := ws()
			if err != nil {
				return nil, err
			}
			edits, err := workspace.ParseEdits(strArg(c.Args, "edits"))
			if err != nil {
				return nil, err
			}
			cs, err := m.Preview(strArg(c.Args, "path"), edits)
			if err != nil {
				return nil, err
			}
			return map[string]any{"changeset_id": cs.ID, "changes": cs.Files, "deletes": cs.Deletes}, nil
		}})
	r.Register(&Tool{Name: "workspace.apply", Description: "Apply a previewed change set: re-checks files for user modifications, creates a rollback point, writes atomically. Deletions require approval.",
		Input:      Obj([]string{"changeset_id"}, map[string]*Schema{"changeset_id": Str("", 64), "deletes": Num("", 0, 10000)}),
		Permission: security.PermWrite, Idempotent: true,
		NeedsApproval: func(args map[string]any) (bool, string) {
			if d.Workspace != nil {
				if cs := d.Workspace.Pending(strArg(args, "changeset_id")); cs != nil && cs.Deletes > 0 {
					return true, fmt.Sprintf("change set deletes %d file(s)", cs.Deletes)
				}
			}
			return false, ""
		},
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			m, err := ws()
			if err != nil {
				return nil, err
			}
			cs, err := m.Apply(strArg(c.Args, "changeset_id"))
			if err != nil {
				return nil, err
			}
			var paths []string
			for _, f := range cs.Files {
				paths = append(paths, f.Op+" "+f.Path)
			}
			return map[string]any{"applied": true, "changeset_id": cs.ID, "files": paths, "rollback_id": cs.ID}, nil
		}})
	r.Register(&Tool{Name: "workspace.rollback", Description: "Restore the files of an applied change set from its rollback point.",
		Input: Obj([]string{"changeset_id"}, map[string]*Schema{"changeset_id": Str("", 64)}), Permission: security.PermWrite, Idempotent: true,
		Handler: func(ctx context.Context, c *Call) (map[string]any, error) {
			m, err := ws()
			if err != nil {
				return nil, err
			}
			if err := m.Rollback(strArg(c.Args, "changeset_id")); err != nil {
				return nil, err
			}
			return map[string]any{"rolled_back": strArg(c.Args, "changeset_id")}, nil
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
