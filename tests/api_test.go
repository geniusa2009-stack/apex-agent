package tests

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/apex-agent/apex/internal/config"
	"github.com/apex-agent/apex/internal/providers"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestChatEndpointEnglishAndArabic(t *testing.T) {
	e := newEnv(t, envOpts{})
	code, out := e.do("POST", "/api/v1/chat", map[string]any{"message": "hello"}, nil)
	if code != 200 || out["state"] != "completed" || !strings.Contains(out["result"].(string), "I'm APEX") {
		t.Fatalf("%d %v", code, out)
	}
	code, out = e.do("POST", "/api/v1/chat", map[string]any{"message": "مرحبا"}, nil)
	if code != 200 || out["lang"] != "ar" || !strings.Contains(out["result"].(string), "أنا APEX") {
		t.Fatalf("%d %v", code, out)
	}
	if steps, _ := out["steps"].([]any); len(steps) == 0 {
		t.Fatal("chat response should include steps")
	}
}

func TestTaskLifecycleEndpoints(t *testing.T) {
	llm := coder(providers.MockStep{Text: codeReply("python", fixed), Delay: 800 * time.Millisecond})
	e := newEnv(t, envOpts{providers: []providers.Provider{llm}})
	code, created := e.do("POST", "/api/v1/tasks", map[string]any{"goal": "Write a Python function that checks if a number is prime"}, nil)
	if code != 201 {
		t.Fatalf("%d %v", code, created)
	}
	id := created["id"].(string)
	time.Sleep(150 * time.Millisecond)
	if code, _ := e.do("POST", "/api/v1/tasks/"+id+"/pause", nil, nil); code != 200 {
		t.Fatalf("pause %d", code)
	}
	e.waitState(id, map[string]bool{"paused": true}, 10*time.Second)
	if code, out := e.do("POST", "/api/v1/tasks/"+id+"/pause", nil, nil); code != 409 || out["error"].(map[string]any)["code"] != "invalid_transition" {
		t.Fatalf("double pause should be 409: %d %v", code, out)
	}
	if code, _ := e.do("POST", "/api/v1/tasks/"+id+"/resume", nil, nil); code != 200 {
		t.Fatalf("resume %d", code)
	}
	e.wait(id, 30*time.Second)
	code, got := e.do("GET", "/api/v1/tasks/"+id, nil, nil)
	if code != 200 || got["state"] != "completed" || len(got["steps"].([]any)) < 4 || len(got["observations"].([]any)) == 0 {
		t.Fatalf("%d %v", code, got["state"])
	}
	code, list := e.do("GET", "/api/v1/tasks?state=completed&limit=5", nil, nil)
	if code != 200 || len(list["tasks"].([]any)) != 1 {
		t.Fatalf("%d %v", code, list)
	}
	if code, _ := e.do("POST", "/api/v1/tasks/"+id+"/cancel", nil, nil); code != 409 {
		t.Fatal("cancelling a completed task must be 409")
	}
}

func TestValidationAndErrorEnvelope(t *testing.T) {
	e := newEnv(t, envOpts{})
	cases := []struct {
		method, path string
		body         any
		hdr          map[string]string
		code         int
		errCode      string
	}{
		{"POST", "/api/v1/chat", map[string]any{"message": ""}, nil, 422, "validation_failed"},
		{"POST", "/api/v1/chat", map[string]any{"message": "x", "lang": "fr"}, nil, 422, "validation_failed"},
		{"POST", "/api/v1/chat", map[string]any{"message": "x", "unknown": 1}, nil, 400, "invalid_request"},
		{"POST", "/api/v1/tasks", map[string]any{"goal": strings.Repeat("a", 100001)}, nil, 422, "validation_failed"},
		{"GET", "/api/v1/tasks/nope", nil, nil, 404, "not_found"},
		{"GET", "/api/v1/tasks?state=bogus", nil, nil, 422, "validation_failed"},
		{"GET", "/api/v1/memory/search", nil, nil, 422, "validation_failed"},
		{"GET", "/api/v1/memory/solutions/abc", nil, nil, 422, "validation_failed"},
		{"GET", "/api/v1/memory/solutions/999", nil, nil, 404, "not_found"},
		{"GET", "/api/v1/does-not-exist", nil, nil, 404, "not_found"},
		{"POST", "/api/v1/tasks", map[string]any{"goal": "x"}, map[string]string{"Origin": "https://evil.example"}, 403, "forbidden_origin"},
	}
	for _, c := range cases {
		code, out := e.do(c.method, c.path, c.body, c.hdr)
		errObj, _ := out["error"].(map[string]any)
		if code != c.code || errObj == nil || errObj["code"] != c.errCode {
			t.Errorf("%s %s → %d %v; want %d %s", c.method, c.path, code, out, c.code, c.errCode)
		}
	}
	// Non-JSON bodies are rejected (CSRF hardening for a localhost service).
	req, _ := http.NewRequest("POST", e.http.URL+"/api/v1/tasks", strings.NewReader("goal=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, _ := http.DefaultClient.Do(req)
	if resp.StatusCode != 415 {
		t.Fatalf("form posts must be rejected, got %d", resp.StatusCode)
	}
}

func TestBearerTokenAuth(t *testing.T) {
	e := newEnv(t, envOpts{token: "test-token-123456"})
	if code, _ := e.do("GET", "/api/v1/health", nil, nil); code != 401 {
		t.Fatalf("expected 401 without token, got %d", code)
	}
	if code, _ := e.do("GET", "/api/v1/health", nil, map[string]string{"Authorization": "Bearer wrong"}); code != 401 {
		t.Fatal("wrong token accepted")
	}
	if code, _ := e.do("GET", "/api/v1/health", nil, map[string]string{"Authorization": "Bearer test-token-123456"}); code != 200 {
		t.Fatal("valid token rejected")
	}
}

func TestProvidersEndpointNeverExposesKeys(t *testing.T) {
	cfg := config.Load(t.TempDir())
	cfg.Providers["groq"] = config.ProviderConfig{Name: "groq", BaseURL: "http://127.0.0.1:1", Model: "m", APIKey: "gsk_SUPERSECRETKEY12345678", Timeout: time.Second}
	e := newEnv(t, envOpts{providers: []providers.Provider{providers.NewGroq(cfg.Providers["groq"])}})
	req, _ := http.NewRequest("GET", e.http.URL+"/api/v1/providers", nil)
	resp, _ := http.DefaultClient.Do(req)
	buf := new(strings.Builder)
	b := make([]byte, 1<<16)
	n, _ := resp.Body.Read(b)
	buf.Write(b[:n])
	if strings.Contains(buf.String(), "SUPERSECRET") {
		t.Fatal("API key exposed by /providers")
	}
	if !strings.Contains(buf.String(), `"configured":true`) {
		t.Fatalf("expected configured flag: %s", buf.String())
	}
}

func TestHealthMetricsToolsOpenAPIAndMemory(t *testing.T) {
	e := newEnv(t, envOpts{})
	e.wait(e.submit("run this:\n```python\nprint(1)\n```").ID, 30*time.Second)
	code, h := e.do("GET", "/api/v1/health", nil, nil)
	// "degraded" is acceptable only for the environmental low-disk reason (this machine may be short on disk).
	lowDiskOnly := h["status"] == "degraded" && fmt.Sprint(h["degraded_reasons"]) == "[low_disk]"
	if code != 200 || (h["status"] != "ok" && !lowDiskOnly) || h["browser_ok"] != true {
		t.Fatalf("%d %v", code, h)
	}
	if sb, _ := h["sandbox"].(map[string]any); sb["sandbox"] != "sandbox-exec" {
		t.Fatalf("sandbox runtime info missing: %v", h["sandbox"])
	}
	code, m := e.do("GET", "/api/v1/metrics", nil, nil)
	if code != 200 || len(m["core"].([]any)) == 0 {
		t.Fatalf("%d %v", code, m)
	}
	code, tl := e.do("GET", "/api/v1/tools", nil, nil)
	if code != 200 || len(tl["tools"].([]any)) < 15 {
		t.Fatalf("tools: %d", len(tl["tools"].([]any)))
	}
	for _, x := range tl["tools"].([]any) {
		tm := x.(map[string]any)
		if tm["input_schema"] == nil || tm["permission"] == "" || tm["timeout"] == nil {
			t.Fatalf("tool %v missing contract fields", tm["name"])
		}
	}
	if code, spec := e.do("GET", "/api/v1/openapi.json", nil, nil); code != 200 || spec["openapi"] != "3.1.0" {
		t.Fatal("openapi spec missing")
	}
	if code, ms := e.do("GET", "/api/v1/memory/search?q=anything", nil, nil); code != 200 || ms["hits"] == nil {
		t.Fatalf("%d %v", code, ms)
	}
	if code, l := e.do("PUT", "/api/v1/memory/learning", map[string]any{"topic": "recursion", "level": "beginner"}, nil); code != 200 {
		t.Fatalf("%d %v", code, l)
	}
}

func TestWebSocketEvents(t *testing.T) {
	e := newEnv(t, envOpts{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(e.http.URL, "http")+"/api/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	task := e.submit("hello")
	seen := map[string]bool{}
	for !(seen["task.created"] && seen["step.updated"] && seen["task.state.completed"]) {
		var ev map[string]any
		if err := wsjson.Read(ctx, c, &ev); err != nil {
			t.Fatalf("events so far %v: %v", seen, err)
		}
		if ev["task_id"] != task.ID {
			continue
		}
		typ := ev["type"].(string)
		if typ == "task.state" {
			if d, ok := ev["data"].(map[string]any); ok {
				typ += "." + d["state"].(string)
			}
		}
		seen[typ] = true
	}
}

// Every route registered in internal/api/api.go must be documented in /api/v1/openapi.json.
func TestOpenAPICoversEveryRoute(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRoot(), "internal", "api", "api.go"))
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, envOpts{})
	_, spec := e.do("GET", "/api/v1/openapi.json", nil, nil)
	paths, _ := spec["paths"].(map[string]any)
	re := regexp.MustCompile(`HandleFunc\("(GET|POST|PUT|PATCH|DELETE) (/api/v1/[^"]+)"`)
	n := 0
	for _, m := range re.FindAllStringSubmatch(string(src), -1) {
		n++
		p, ok := paths[m[2]].(map[string]any)
		if !ok || p[strings.ToLower(m[1])] == nil {
			t.Errorf("%s %s is not in the OpenAPI document", m[1], m[2])
		}
	}
	if n < 30 {
		t.Fatalf("found only %d routes; regex out of date?", n)
	}
}
