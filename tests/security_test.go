package tests

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/apex-agent/apex/internal/tools"
	"github.com/coder/websocket"
)

func TestDNSRebindingHostIsRejected(t *testing.T) {
	e := newEnv(t, envOpts{})
	req, _ := http.NewRequest("GET", e.http.URL+"/api/v1/health", nil)
	req.Host = "evil.example:7070"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 421 {
		t.Fatalf("foreign Host must be rejected, got %d", resp.StatusCode)
	}
}

func TestWebSocketAuthorization(t *testing.T) {
	e := newEnv(t, envOpts{token: "ws-secret-token-123"})
	ws := "ws" + strings.TrimPrefix(e.http.URL, "http") + "/api/v1/events"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if c, _, err := websocket.Dial(ctx, ws, nil); err == nil {
		c.CloseNow()
		t.Fatal("WebSocket without token must be rejected")
	}
	if c, _, err := websocket.Dial(ctx, ws+"?token=ws-secret-token-123", &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {"https://evil.example"}}}); err == nil {
		c.CloseNow()
		t.Fatal("WebSocket from a foreign origin must be rejected even with a token")
	}
	c, _, err := websocket.Dial(ctx, ws+"?token=ws-secret-token-123", nil)
	if err != nil {
		t.Fatalf("authorized WebSocket rejected: %v", err)
	}
	c.CloseNow()
}

func TestCORSPreflightFromForeignOrigin(t *testing.T) {
	e := newEnv(t, envOpts{})
	req, _ := http.NewRequest("OPTIONS", e.http.URL+"/api/v1/stop", nil)
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Access-Control-Request-Method", "POST")
	resp, _ := http.DefaultClient.Do(req)
	if resp.StatusCode != 403 || resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("foreign preflight must be refused: %d %q", resp.StatusCode, resp.Header.Get("Access-Control-Allow-Origin"))
	}
}

func TestPastedSecretsAreNotPersisted(t *testing.T) {
	e := newEnv(t, envOpts{})
	secret := "sk-live-ABCDEFGHIJKLMNOPQRSTUV123456"
	task := e.wait(e.submit("run this, my key is "+secret+" password=hunter22\n```python\nprint('x')\n```").ID, 30*time.Second)
	var leaks int
	for _, q := range []string{`SELECT COUNT(*) FROM tasks WHERE goal LIKE ? OR checkpoint LIKE ? OR result LIKE ?`,
		`SELECT COUNT(*) FROM observations WHERE summary LIKE ? OR data LIKE ? OR data LIKE ?`,
		`SELECT COUNT(*) FROM tool_executions WHERE input LIKE ? OR output LIKE ? OR error LIKE ?`} {
		var n int
		e.app.Store.DB().QueryRow(q, "%ABCDEFGHIJKLMNOP%", "%ABCDEFGHIJKLMNOP%", "%hunter22%").Scan(&n)
		leaks += n
	}
	if leaks != 0 {
		t.Fatalf("secret persisted in %d rows", leaks)
	}
	if task.State != "completed" {
		t.Fatalf("task should still run: %s", task.State)
	}
}

func TestDatabaseFileIsPrivate(t *testing.T) {
	e := newEnv(t, envOpts{})
	st, err := os.Stat(e.cfg.DBPath)
	if err != nil || st.Mode().Perm()&0o077 != 0 {
		t.Fatalf("database must be 0600, got %v", st.Mode().Perm())
	}
}

func TestRollbackPathTraversalAndSQLInjection(t *testing.T) {
	e := newEnv(t, envOpts{})
	code, _ := e.do("POST", "/api/v1/workspace/rollback/"+url.PathEscape("../../etc"), nil, nil)
	if code == 200 {
		t.Fatal("rollback id traversal accepted")
	}
	code, _ = e.do("GET", "/api/v1/memory/search?q="+url.QueryEscape(`'; DROP TABLE tasks; --`), nil, nil)
	if code != 200 {
		t.Fatalf("search failed: %d", code)
	}
	var n int
	if err := e.app.Store.DB().QueryRow(`SELECT COUNT(*) FROM tasks`).Scan(&n); err != nil {
		t.Fatalf("tasks table damaged: %v", err)
	}
}

func TestSandboxDoesNotInheritSecretsAndUploadsAreConfined(t *testing.T) {
	os.Setenv("GROQ_API_KEY", "gsk_SHOULDNOTLEAK1234567890")
	defer os.Unsetenv("GROQ_API_KEY")
	e := newEnv(t, envOpts{})
	out, err := e.app.Tools.Execute(e.ctx, "code.run", &tools.Call{Args: map[string]any{"language": "python", "code": "import os\nprint(sorted(os.environ))\nprint(os.environ.get('GROQ_API_KEY'))"}})
	if err != nil {
		t.Fatal(err)
	}
	run := out["run"]
	if s := strings.ToUpper(strings.Join(strings.Fields(toJSON(run)), "")); strings.Contains(s, "SHOULDNOTLEAK") || strings.Contains(s, "GROQ") {
		t.Fatalf("sandbox environment leaked a secret: %s", toJSON(run))
	}
	_, err = e.app.Tools.Execute(e.ctx, "browser.act", &tools.Call{Args: map[string]any{"action": "upload", "target": map[string]any{"label": "File"}, "files": []any{"/etc/hosts"}}})
	if err == nil || !strings.Contains(err.Error(), "outside the permitted workspace") {
		t.Fatalf("upload outside the workspace must be refused before reaching the browser: %v", err)
	}
}

func toJSON(v any) string {
	b, _ := jsonMarshal(v)
	return string(b)
}
