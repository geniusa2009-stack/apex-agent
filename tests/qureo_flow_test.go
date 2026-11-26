package tests

// QUREO mode end-to-end: the real plan, real tools, the real Python sandbox and a fake browser service and QUREO
// engine. It proves observe → read → solve → validate → enter → run once → verify → record, including a
// failure that is repaired with a materially different candidate.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/apex-agent/apex/internal/memory"
	"github.com/apex-agent/apex/internal/providers"
	"github.com/apex-agent/apex/internal/qureo"
)

// platform is a scripted QUREO exercise page: a code editor, one Run button, and a result that appears after the
// control is pressed. failFirst makes the first run fail so repair can be exercised.
type platform struct {
	mu        sync.Mutex
	clicks    int
	failFirst bool
	statement string
	engine    *engineRecorder
	written   []string
	srv       *httptest.Server
}

type engineRecorder struct {
	mu       sync.Mutex
	attempts []map[string]any
	srv      *httptest.Server
}

func newEngine(t *testing.T) *engineRecorder {
	e := &engineRecorder{}
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("QUREO engine call without the service token: %s", r.URL.Path)
		}
		var in map[string]any
		_ = json.Unmarshal(body, &in)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/service/context":
			io.WriteString(w, `{"matched":false,"match_strategy":"none","topics":[],"exercises":[],"evidence":[],"note":"automated attempts are not mastery"}`)
		case "/api/v1/service/curriculum/search":
			io.WriteString(w, `{"results":[{"lesson_id":3,"title":"Variables","snippet":"Use print to show a variable value.","score":0.4}]}`)
		case "/api/v1/service/attempts":
			e.mu.Lock()
			e.attempts = append(e.attempts, in)
			e.mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			out, _ := json.Marshal(map[string]any{"recorded": true, "fingerprint": in["fingerprint"], "verification_result": in["verification_result"],
				"verified_solution_saved": in["verification_result"] == "verified", "human_mastery": false, "note": "automated attempts are not mastery"})
			w.Write(out)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(e.srv.Close)
	return e
}

func newPlatform(t *testing.T, statement string, failFirst bool, engine *engineRecorder) *platform {
	p := &platform{failFirst: failFirst, statement: statement, engine: engine}
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var in map[string]any
		_ = json.Unmarshal(body, &in)
		w.Header().Set("Content-Type", "application/json")
		write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		switch r.URL.Path {
		case "/v1/health":
			write(map[string]any{"connected": true, "current_url": "https://me-tp.qureo.education/chapter/511003/lecture/511003020", "title": "Practice"})
		case "/v1/observe":
			write(map[string]any{"mode": "full", "page": p.page()})
		case "/v1/editor":
			if in["op"] == "read" {
				write(map[string]any{"editor": map[string]any{"type": "monaco", "index": 0}, "text": "# write your program here\n", "method": "monaco.editor#getValue"})
				return
			}
			p.mu.Lock()
			p.written = append(p.written, strings.TrimSpace(fmtString(in["code"])))
			p.mu.Unlock()
			write(map[string]any{"editor": map[string]any{"type": "monaco", "index": 0}, "verified": true, "strategy": "clipboard-paste",
				"read_method": "monaco.editor#getValue", "code_hash": qureo.CodeHash(fmtString(in["code"]))})
		case "/v1/act":
			p.mu.Lock()
			p.clicks++
			p.mu.Unlock()
			write(map[string]any{"ok": true, "action": in["action"], "verified": true, "locator": `role(button, "Run")`})
		case "/v1/visual":
			write(map[string]any{"matches": []any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
			write(map[string]any{"code": "not_found", "message": "unknown path"})
		}
	}))
	t.Cleanup(p.srv.Close)
	return p
}

func fmtString(v any) string {
	s, _ := v.(string)
	return s
}

func (p *platform) page() map[string]any {
	text := p.statement + "\nRun"
	success := []any{}
	errors := []any{}
	p.mu.Lock()
	clicks := p.clicks
	p.mu.Unlock()
	if clicks >= 1 {
		if p.failFirst && clicks == 1 {
			text += "\nخطأ في المخرجات: Wrong output"
			errors = append(errors, "Wrong output")
		} else {
			text += "\nCorrect! All tests passed"
			success = append(success, "Correct!")
		}
	}
	return map[string]any{"url": "https://me-tp.qureo.education/chapter/511003/lecture/511003020", "title": "التدرب على المتغيرات",
		"page_type": "exercise", "state": "ready", "text": text, "headings": []any{"التدرب على المتغيرات"},
		"controls": []any{map[string]any{"ref": "e1", "role": "button", "name": "تشغيل الكود", "tag": "button"}},
		"editors":  []any{map[string]any{"type": "monaco", "index": 0, "name": "code"}},
		"success":  success, "errors": errors, "loading": []any{}, "dialogs": []any{}, "tables": []any{}, "regions": []any{}, "menus": []any{},
		"code_blocks": 1}
}

func solveReply(code string) *providers.Mock {
	return providers.NewMock("mockllm", providers.Capabilities{Code: 0.9, Reasoning: 0.8}, providers.MockStep{Text: codeReply("python", code)})
}

func TestQureoModeSolvesValidatesEntersRunsAndRecords(t *testing.T) {
	engine := newEngine(t)
	t.Setenv("QUREO_ENGINE_URL", engine.srv.URL)
	t.Setenv("QUREO_ENGINE_TOKEN", "test-token")
	p := newPlatform(t, `Print the result of 3 + 4 * 2.`, false, engine)
	e := newEnv(t, envOpts{browserURL: p.srv.URL, providers: []providers.Provider{solveReply("print(1)")}})

	task := e.submit("QUREO")
	e.wait(task.ID, 60*time.Second)

	got, err := e.app.Store.GetTask(e.ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != memory.StateCompleted {
		t.Fatalf("task state = %s (%s)", got.State, got.StateReason)
	}
	cp := loadCP(t, got)
	check := cp.Outputs["check"]
	if check["status"] != "SOLVED" {
		t.Fatalf("platform status = %v; result:\n%s", check["status"], got.Result)
	}
	// The deterministic rules solved it, so the model was never called.
	gen := cp.Outputs["gen"]
	if gen["strategy"] != "deterministic:print-arithmetic" || gen["code"] != "print(3+4*2)" {
		t.Fatalf("candidate = %v / %v", gen["strategy"], gen["code"])
	}
	// The code was entered and the run control pressed exactly once.
	if p.clicks != 1 {
		t.Fatalf("run control pressed %d times, want 1", p.clicks)
	}
	if len(p.written) != 1 || p.written[0] != "print(3+4*2)" {
		t.Fatalf("entered code = %v", p.written)
	}
	// The verified outcome reached the QUREO engine, marked as an automated attempt.
	engine.mu.Lock()
	if len(engine.attempts) != 1 {
		t.Fatalf("engine attempts = %d, want 1", len(engine.attempts))
	}
	att := engine.attempts[0]
	engine.mu.Unlock()
	if att["verification_result"] != "verified" || att["strategy"] != "deterministic:print-arithmetic" {
		t.Fatalf("recorded attempt = %+v", att)
	}
	if fp, _ := att["fingerprint"].(string); len(fp) != 64 {
		t.Errorf("the attempt must carry the 64-character exercise fingerprint, got %q", fp)
	}
	if att["human_mastery"] == true {
		t.Error("an automated attempt is never mastery")
	}
	if rec := cp.Outputs["rec"]; rec["recorded"] != true {
		t.Errorf("record step = %+v", rec)
	}
	// Automated completion is reported separately from mastery.
	if !strings.Contains(got.Result, "QUREO: SOLVED") || !strings.Contains(got.Result, "not evidence that the lesson was learned") {
		t.Errorf("report:\n%s", got.Result)
	}
	var meta map[string]any
	_ = json.Unmarshal(got.ResultMeta, &meta)
	q, _ := meta["qureo"].(map[string]any)
	if q == nil || q["human_mastery"] != false || q["automated_completion"] != true {
		t.Errorf("result meta must separate automated completion from mastery: %v", meta["qureo"])
	}
}

func TestQureoModeRepairsFromPlatformFeedbackWithoutRepeating(t *testing.T) {
	engine := newEngine(t)
	t.Setenv("QUREO_ENGINE_URL", engine.srv.URL)
	t.Setenv("QUREO_ENGINE_TOKEN", "test-token")
	p := newPlatform(t, `Print the result of 3 + 4 * 2.`, true, engine)
	e := newEnv(t, envOpts{browserURL: p.srv.URL, providers: []providers.Provider{solveReply("print(11)")}})

	task := e.submit("QUREO")
	e.wait(task.ID, 90*time.Second)

	got, err := e.app.Store.GetTask(e.ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	cp := loadCP(t, got)
	if cp.Repairs != 1 {
		t.Fatalf("repairs = %d, want exactly 1", cp.Repairs)
	}
	if cp.Outputs["check"]["status"] != "SOLVED" {
		t.Fatalf("final status = %v (%s)", cp.Outputs["check"]["status"], got.StateReason)
	}
	// Two materially different candidates were entered, and the run control was pressed once per attempt.
	if len(p.written) != 2 || p.written[0] == p.written[1] {
		t.Fatalf("entered code = %v (a repeated candidate must never be re-entered)", p.written)
	}
	if p.clicks != 2 {
		t.Fatalf("run control pressed %d times, want 2 (one per candidate)", p.clicks)
	}
	if cp.Outputs["gen"]["strategy"] != "model:grounded" {
		t.Errorf("the repair should come from the grounded model, got %v", cp.Outputs["gen"]["strategy"])
	}
	// The repair is a new solve step in the plan, carrying the previous candidate and the platform feedback.
	solves := 0
	for _, s := range cp.Plan.Steps {
		if s.Tool == "qureo.solve" {
			solves++
			if s.From["feedback"] != "" && s.From["previous"] == "" {
				t.Errorf("repair solve step must carry the previous candidate: %v", s.From)
			}
		}
	}
	if solves != 2 {
		t.Errorf("plan has %d solve steps, want 2 (initial + one repair)", solves)
	}
	if !strings.Contains(got.Result, "QUREO: SOLVED") {
		t.Errorf("report:\n%s", got.Result)
	}
}

func loadCP(t *testing.T, task *memory.Task) *checkpointView {
	t.Helper()
	var cp checkpointView
	if err := json.Unmarshal(task.Checkpoint, &cp); err != nil {
		t.Fatal(err)
	}
	return &cp
}

type checkpointView struct {
	Outputs map[string]map[string]any `json:"outputs"`
	Repairs int                       `json:"repairs"`
	Plan    struct {
		Steps []struct {
			Tool string            `json:"tool"`
			Ref  string            `json:"ref"`
			From map[string]string `json:"from"`
		} `json:"steps"`
	} `json:"plan"`
}
