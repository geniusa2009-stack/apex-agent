package tests

// Autonomous browsing end-to-end: REAL browser service (Node + Playwright Chromium) and REAL lab sites,
// driven by the Go agent. Deterministic tasks run with NO AI provider; one ambiguous form task uses a
// mocked model to show Level-5 escalation. Skipped automatically when node is unavailable.

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/apex-agent/apex/internal/memory"
	"github.com/apex-agent/apex/internal/providers"
)

var (
	liveOnce    sync.Once
	liveBrowser string
	liveLab     string
	liveErr     error
)

func freePort() int {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func waitHTTP(url string, d time.Duration) error {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if r, err := http.Get(url); err == nil {
			r.Body.Close()
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("%s did not come up", url)
}

// startLiveBrowser launches lab + browser service once per test binary.
func startLiveBrowser(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	liveOnce.Do(func() {
		dir := filepath.Join(repoRoot(), "browser-service")
		labPort, brPort := freePort(), freePort()
		lab := exec.Command("node", "lab/server.ts")
		lab.Dir, lab.Env = dir, append(os.Environ(), fmt.Sprintf("LAB_PORT=%d", labPort))
		br := exec.Command("node", "src/server.ts")
		// Test state (lease, action log, navigation state) lives in a temporary directory, never in the real artifacts.
		stateDir, _ := os.MkdirTemp("", "apex-test-browser-")
		br.Dir, br.Env = dir, append(os.Environ(), fmt.Sprintf("BROWSER_PORT=%d", brPort), "BROWSER_HEADLESS=true", "BROWSER_ARTIFACTS="+stateDir, "BROWSER_TEST_HOOKS=1")
		for _, c := range []*exec.Cmd{lab, br} {
			if liveErr = c.Start(); liveErr != nil {
				return
			}
		}
		liveLab = fmt.Sprintf("http://127.0.0.1:%d", labPort)
		liveBrowser = fmt.Sprintf("http://127.0.0.1:%d", brPort)
		if liveErr = waitHTTP(liveLab+"/", 20*time.Second); liveErr != nil {
			return
		}
		liveErr = waitHTTP(liveBrowser+"/v1/health", 20*time.Second)
	})
	if liveErr != nil {
		t.Fatalf("starting live browser: %v", liveErr)
	}
	return liveBrowser, liveLab
}

func TestMain(m *testing.M) {
	code := m.Run()
	// Stop node children started by startLiveBrowser.
	exec.Command("pkill", "-f", "lab/server.ts").Run()
	if liveBrowser != "" {
		port := liveBrowser[strings.LastIndex(liveBrowser, ":")+1:]
		exec.Command("pkill", "-f", "BROWSER_PORT="+port).Run()
		exec.Command("sh", "-c", "lsof -ti tcp:"+port+" | xargs kill 2>/dev/null").Run()
	}
	os.Exit(code)
}

type autoCase struct {
	name, goal string
	want       []string // must appear in the final answer
	level      string   // a decision level that must appear in the trajectory
}

func TestAutonomousBrowsingNoLLM(t *testing.T) {
	br, lab := startLiveBrowser(t)
	e := newEnv(t, envOpts{browserURL: br})
	cases := []autoCase{
		{"docs: find installation, explain configuration", "open " + lab + "/docs then find the documentation, open the installation section, and explain how to configure it",
			[]string{"doculib.toml", "source_dir"}, "dialog"},
		{"shop: warranty behind a new-tab details link", "open " + lab + "/shop and find the warranty of the Mechanical Keyboard", []string{"2 years"}, "heuristic"},
		{"app: ARIA tab panel", "open " + lab + "/menu and show me the Activity panel", []string{"3 new events"}, "heuristic"},
		{"canvas: visual-only control", "open " + lab + "/canvas and start the game", []string{"Game started"}, "visual"},
		{"Arabic objective", "افتح " + lab + "/docs/getting-started واشرحلي إزاي أعمل الإعدادات configuration", []string{"doculib.toml"}, "heuristic"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			start := time.Now()
			task := e.wait(e.submit(c.goal).ID, 90*time.Second)
			if task.State != memory.StateCompleted {
				t.Fatalf("state=%s reason=%s\n%s", task.State, task.StateReason, task.Result)
			}
			for _, w := range c.want {
				if !strings.Contains(task.Result, w) {
					t.Fatalf("answer missing %q:\n%s", w, task.Result)
				}
			}
			if !strings.Contains(task.Result, "["+c.level+"]") {
				t.Fatalf("expected a %s-level decision in the trajectory:\n%s", c.level, task.Result)
			}
			t.Logf("%s: completed in %s", c.name, time.Since(start).Round(time.Millisecond))
		})
	}
}

// Level-5 escalation: a form task the deterministic layer must not guess. The (mocked) model may only choose observed refs.
func TestAutonomousBrowsingEscalatesToModelForForms(t *testing.T) {
	br, lab := startLiveBrowser(t)
	refRe := regexp.MustCompile(`\[(e\d+)\] textbox "Recipient"`)
	llm := providers.NewMock("mockllm", providers.Capabilities{Reasoning: 0.9})
	llm.Fallback = func(req providers.Request) (string, error) {
		p := req.Messages[0].Content
		if strings.Contains(p, "page evidence") {
			return "The shipping recipient was set to Bob and saved.", nil
		}
		if m := refRe.FindStringSubmatch(p); m != nil && !strings.Contains(p, "fill textbox") {
			return `{"action":"fill","ref":"` + m[1] + `","value":"Bob","reason":"enter recipient"}`, nil
		}
		if os.Getenv("APEX_DEBUG_PROMPT") != "" {
			fmt.Println(p)
		}
		return `{"action":"done","reason":"recipient saved"}`, nil
	}
	e := newEnv(t, envOpts{browserURL: br, providers: []providers.Provider{llm}})
	task := e.wait(e.submit("open "+lab+"/complex and set the shipping recipient to Bob, then save the shipping section").ID, 90*time.Second)
	if task.State != memory.StateCompleted || !strings.Contains(task.Result, "Shipping saved for Bob") {
		t.Fatalf("state=%s reason=%s\n%s", task.State, task.StateReason, task.Result)
	}
	if !strings.Contains(task.Result, "[llm] fill") || !strings.Contains(task.Result, "[heuristic] click") {
		t.Fatalf("expected model-chosen fill and heuristic save:\n%s", task.Result)
	}
	// The model was consulted only for the ambiguous step.
	if llm.CallCount() > 2 {
		t.Fatalf("model over-used: %d calls", llm.CallCount())
	}
}

func TestAutonomousBrowsingPausesBeforeIrreversibleStep(t *testing.T) {
	br, lab := startLiveBrowser(t)
	e := newEnv(t, envOpts{browserURL: br})
	task := e.submit("open " + lab + "/shop/cart and place the order")
	paused := e.waitState(task.ID, map[string]bool{memory.StatePaused: true, memory.StateCompleted: true, memory.StateFailed: true}, 60*time.Second)
	if paused.State != memory.StatePaused || !strings.Contains(paused.StateReason, "irreversible") {
		t.Fatalf("expected approval pause, got %s %q", paused.State, paused.StateReason)
	}
	if _, err := e.app.Agent.Approve(context.Background(), task.ID, true); err != nil {
		t.Fatal(err)
	}
	done := e.wait(task.ID, 60*time.Second)
	if done.State != memory.StateCompleted || !strings.Contains(done.Result, "Order placed") {
		t.Fatalf("state=%s %s\n%s", done.State, done.StateReason, done.Result)
	}
}

// Regression (found by the P2 smoke run): "add X to the cart" was reported done after merely following the "Cart"
// link. A state-changing goal may only be reported done if the effect really happened (checked server-side).
func TestAutopilotNoFalseSuccessForStateChangingGoal(t *testing.T) {
	br, lab := startLiveBrowser(t)
	e := newEnv(t, envOpts{browserURL: br})
	if r, err := http.Get(lab + "/lab/reset"); err == nil {
		r.Body.Close()
	}
	task := e.wait(e.submit("open "+lab+"/shop and add the USB-C Cable to the cart").ID, 90*time.Second)
	r, err := http.Get(lab + "/lab/state")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var st struct{ Cart []string }
	if err := json.NewDecoder(r.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	added := false
	for _, s := range st.Cart {
		added = added || s == "CB-05"
	}
	claimsDone := strings.Contains(task.Result, "**done**")
	if claimsDone && !added {
		t.Fatalf("autopilot claimed success but the cart is %v:\n%s", st.Cart, task.Result)
	}
	if strings.Contains(task.Result, `click link "Cart" → navigated`) && claimsDone {
		t.Fatalf("navigation to the cart counted as adding:\n%s", task.Result)
	}
	t.Logf("claimsDone=%v added=%v cart=%v", claimsDone, added, st.Cart)
}
