package tests

// A skill taught through APEX survives a complete restart of the browser service process (new process, new
// Chromium, same state directory) and of APEX itself, and is reused without another demonstration.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func spawnBrowserService(t *testing.T, artifacts string) (string, *exec.Cmd) {
	t.Helper()
	port := freePort()
	cmd := exec.Command("node", "src/server.ts")
	cmd.Dir = filepath.Join(repoRoot(), "browser-service")
	cmd.Env = append(os.Environ(), fmt.Sprintf("BROWSER_PORT=%d", port), "BROWSER_HEADLESS=true", "BROWSER_ARTIFACTS="+artifacts)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	url := fmt.Sprintf("http://127.0.0.1:%d", port)
	if err := waitHTTP(url+"/v1/health", 20*time.Second); err != nil {
		cmd.Process.Kill()
		t.Fatal(err)
	}
	return url, cmd
}

func TestLearnedSkillIsReusedAfterACompleteRestart(t *testing.T) {
	_, lab := startLiveBrowser(t) // for the lab site
	resetNavLab(lab)
	artifacts := t.TempDir()
	learn := func(e *env, body map[string]any) map[string]any {
		t.Helper()
		code, out := e.do("POST", "/api/v1/learning", body, nil)
		if code != 200 {
			t.Fatalf("%v → %d %v", body["op"], code, out)
		}
		return out
	}
	tool := func(e *env, name string, args map[string]any) map[string]any {
		t.Helper()
		code, out := e.do("POST", "/api/v1/browser/tool", map[string]any{"tool": name, "args": args}, nil)
		if code != 200 {
			t.Fatalf("%s → %d %v", name, code, out)
		}
		return out
	}

	// --- session 1: teach, verify, approve ---
	br1, p1 := spawnBrowserService(t, artifacts)
	e1 := newEnv(t, envOpts{browserURL: br1})
	tool(e1, "browser.navigate", map[string]any{"url": lab + "/navlab/wheel-trap", "force": true})
	demo := learn(e1, map[string]any{"op": "demo_start", "title": "Finish a reader whose panel ignores the wheel", "intent": "reach the finish control in a wheel-trapping reader"})["demo"].(map[string]any)
	if out := tool(e1, "browser.nav", map[string]any{"op": "interact", "target": map[string]any{"role": "button", "name": "Finish reading"}}); out["outcome"] != "completed" {
		t.Fatalf("demonstration step: %v", out)
	}
	learn(e1, map[string]any{"op": "demo_stop"})
	sk := learn(e1, map[string]any{"op": "propose", "demo_id": demo["id"], "name": "finish-reader"})["skill"].(map[string]any)
	tool(e1, "browser.navigate", map[string]any{"url": lab + "/navlab/wheel-trap", "force": true})
	if v := learn(e1, map[string]any{"op": "verify", "skill": sk["id"]}); v["skill"].(map[string]any)["status"] != "verified" {
		t.Fatalf("verify: %v", v)
	}
	if a := learn(e1, map[string]any{"op": "approve", "skill": sk["id"], "by": "test-supervisor"}); a["skill"].(map[string]any)["status"] != "active" {
		t.Fatalf("approve: %v", a)
	}
	e1.close()
	p1.Process.Kill()
	p1.Wait()

	// --- session 2: a new browser service process and a new APEX, same memory on disk ---
	resetNavLab(lab)
	br2, p2 := spawnBrowserService(t, artifacts)
	defer func() { p2.Process.Kill(); p2.Wait() }()
	e2 := newEnv(t, envOpts{browserURL: br2})
	code, st := e2.do("GET", "/api/v1/learning", nil, nil)
	if code != 200 {
		t.Fatalf("state: %d %v", code, st)
	}
	tool(e2, "browser.navigate", map[string]any{"url": lab + "/navlab/wheel-trap", "force": true})
	run := learn(e2, map[string]any{"op": "run", "skill": "finish-reader"})
	if run["ok"] != true {
		t.Fatalf("the learned skill was not reused after the restart: %v", run)
	}
	if got := labClicks(t, lab); len(got) != 1 || got[0] != "wheel-trap" {
		t.Fatalf("lab clicks after reuse = %v", got)
	}
	// a supervisor may not approve an unverified behavior, and tests are never learned
	if code, _ := e2.do("POST", "/api/v1/learning", map[string]any{"op": "demo_start", "title": "mid-course test", "intent": "answer it"}, nil); code != 422 {
		t.Fatalf("a test workflow was accepted for learning: %d", code)
	}
}
