package tests

// The adaptive navigation engine end to end through APEX: the Go tool, the API, the controller lease and action
// deduplication, against the REAL browser service and Chromium on the navigation lab.

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/apex-agent/apex/internal/tools"
)

func labClicks(t *testing.T, lab string) []string {
	t.Helper()
	r, err := http.Get(lab + "/navlab/api/state")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var st struct{ Clicks []string }
	_ = json.NewDecoder(r.Body).Decode(&st)
	return st.Clicks
}

func resetNavLab(lab string) {
	if r, err := http.Get(lab + "/navlab/api/reset"); err == nil {
		r.Body.Close()
	}
}

func TestNavigationEngineRecoversThroughApexToolAndAPI(t *testing.T) {
	br, lab := startLiveBrowser(t)
	resetNavLab(lab)
	e := newEnv(t, envOpts{browserURL: br})
	ctx := context.Background()
	if _, err := e.app.Tools.Execute(ctx, "browser.navigate", &tools.Call{Args: map[string]any{"url": lab + "/navlab/wheel-trap"}}); err != nil {
		t.Fatal(err)
	}
	out, err := e.app.Tools.Execute(ctx, "browser.nav", &tools.Call{Args: map[string]any{"op": "interact", "target": map[string]any{"role": "button", "name": "Finish reading"}}})
	if err != nil {
		t.Fatal(err)
	}
	if out["outcome"] != "completed" {
		t.Fatalf("outcome = %v: %v", out["outcome"], out["reason"])
	}
	if got := labClicks(t, lab); len(got) != 1 || got[0] != "wheel-trap" {
		t.Fatalf("lab clicks = %v", got)
	}
	code, nav := e.do("GET", "/api/v1/browser/navigation", nil, nil)
	if code != 200 {
		t.Fatalf("navigation state: %d %v", code, nav)
	}
	st, _ := nav["state"].(map[string]any)
	hist, _ := st["history"].([]any)
	diagnosed := false
	for _, h := range hist {
		if m, _ := h.(map[string]any); strings.Contains(fmtAny(m["diagnosis"]), "wheel") {
			diagnosed = true
		}
	}
	if !diagnosed || st["outcome"] != "completed" {
		t.Fatalf("the API does not show the diagnosed recovery: outcome=%v history=%v", st["outcome"], hist)
	}
}

func TestApexHoldsTheBrowserLeaseAndReleasesItOnShutdown(t *testing.T) {
	br, lab := startLiveBrowser(t)
	e := newEnv(t, envOpts{browserURL: br})
	if _, err := e.app.Tools.Execute(context.Background(), "browser.navigate", &tools.Call{Args: map[string]any{"url": lab + "/navlab/long"}}); err != nil {
		t.Fatal(err)
	}
	lease := getJSON(t, br+"/v1/lease")
	l, _ := lease["lease"].(map[string]any)
	if l["held"] != true || !strings.HasPrefix(fmtAny(l["owner"]), "apexd:") {
		t.Fatalf("APEX does not hold the lease: %v", lease)
	}
	// Another controller (no lease) is refused while APEX holds the browser.
	resp, err := http.Post(br+"/v1/navigate", "application/json", strings.NewReader(`{"url":"`+lab+`/navlab/boundary","force":true}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 423 {
		t.Fatalf("a foreign caller got %d, want 423", resp.StatusCode)
	}
	e.close()
	after := getJSON(t, br+"/v1/lease")
	if l2, _ := after["lease"].(map[string]any); l2["held"] != false {
		t.Fatalf("the lease was not released on shutdown: %v", after)
	}
}

func TestReplayedNavigationActionIsDeduplicated(t *testing.T) {
	br, lab := startLiveBrowser(t)
	resetNavLab(lab)
	e := newEnv(t, envOpts{browserURL: br})
	ctx := context.Background()
	if _, err := e.app.Tools.Execute(ctx, "browser.navigate", &tools.Call{Args: map[string]any{"url": lab + "/navlab/long"}}); err != nil {
		t.Fatal(err)
	}
	call := func() map[string]any {
		out, err := e.app.Tools.Execute(ctx, "browser.nav", &tools.Call{IdempotencyKey: "task-x-step-7", Args: map[string]any{"op": "interact", "target": map[string]any{"role": "button", "name": "Reach me"}}})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	first, second := call(), call()
	if first["outcome"] != "completed" || second["deduplicated"] != true {
		t.Fatalf("first=%v second dedup=%v", first["outcome"], second["deduplicated"])
	}
	if got := labClicks(t, lab); len(got) != 1 {
		t.Fatalf("the replay clicked again: %v", got)
	}
}

func getJSON(t *testing.T, url string) map[string]any {
	t.Helper()
	r, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(r.Body).Decode(&m)
	return m
}

func fmtAny(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func TestOperatorBrowserRouteGoesThroughApexAndRefusesUnsafeTools(t *testing.T) {
	br, lab := startLiveBrowser(t)
	resetNavLab(lab)
	e := newEnv(t, envOpts{browserURL: br})
	code, out := e.do("POST", "/api/v1/browser/tool", map[string]any{"tool": "browser.navigate", "args": map[string]any{"url": lab + "/navlab/long", "force": true}}, nil)
	if code != 200 {
		t.Fatalf("navigate: %d %v", code, out)
	}
	body := map[string]any{"tool": "browser.nav", "idempotency_key": "op-1", "args": map[string]any{"op": "interact", "target": map[string]any{"role": "button", "name": "Reach me"}}}
	if code, out = e.do("POST", "/api/v1/browser/tool", body, nil); code != 200 || out["outcome"] != "completed" {
		t.Fatalf("interact: %d %v", code, out)
	}
	if code, out = e.do("POST", "/api/v1/browser/tool", body, nil); code != 200 || out["deduplicated"] != true {
		t.Fatalf("replayed operator action was not deduplicated: %d %v", code, out)
	}
	if got := labClicks(t, lab); len(got) != 1 {
		t.Fatalf("clicked %d times: %v", len(got), got)
	}
	for _, bad := range []map[string]any{
		{"tool": "browser.quiz", "args": map[string]any{"op": "state"}},
		{"tool": "browser.editor", "args": map[string]any{"op": "submit", "code": "x"}},
		{"tool": "fs.write", "args": map[string]any{}},
	} {
		if code, _ := e.do("POST", "/api/v1/browser/tool", bad, nil); code != 403 {
			t.Fatalf("%v → %d, want 403", bad["tool"], code)
		}
	}
	// an irreversible-looking click needs approval and is never auto-approved here
	e.do("POST", "/api/v1/browser/tool", map[string]any{"tool": "browser.navigate", "args": map[string]any{"url": lab + "/irreversible"}}, nil)
	if code, out = e.do("POST", "/api/v1/browser/tool", map[string]any{"tool": "browser.nav", "args": map[string]any{"op": "interact", "target": map[string]any{"role": "button", "name": "Delete account"}}}, nil); code != 409 {
		t.Fatalf("irreversible click → %d %v, want 409", code, out)
	}
}

func TestDashboardPageIsAlwaysRevalidated(t *testing.T) {
	e := newEnv(t, envOpts{})
	dir := t.TempDir()
	_ = os.MkdirAll(dir+"/assets", 0o755)
	_ = os.WriteFile(dir+"/index.html", []byte("<html></html>"), 0o644)
	_ = os.WriteFile(dir+"/assets/app-abc123.js", []byte("x"), 0o644)
	e.app.Server.DashboardDir = dir
	for path, want := range map[string]string{"/": "no-cache", "/assets/app-abc123.js": "public, max-age=31536000, immutable"} {
		r, err := http.Get(e.http.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if got := r.Header.Get("Cache-Control"); got != want {
			t.Fatalf("%s: Cache-Control %q, want %q", path, got, want)
		}
	}
}
