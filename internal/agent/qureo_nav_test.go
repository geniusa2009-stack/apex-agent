package agent

// The QUREO session falls back to the adaptive navigation engine only when its own page walk finds nothing: an
// exercise editor hidden in a nested or lazily mounted region, and a forward control the walk could not see.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/apex-agent/apex/internal/browser"
	"github.com/apex-agent/apex/internal/memory"
	"github.com/apex-agent/apex/internal/qureo"
	"github.com/apex-agent/apex/internal/tools"
)

type navFake struct {
	mu        sync.Mutex
	calls     []string
	navBodies []map[string]any
	revealed  bool
	advanced  bool
	advanceOK bool
	gateReady bool
	srv       *httptest.Server
}

func newNavFake(t *testing.T, advanceOK bool) *navFake {
	f := &navFake{advanceOK: advanceOK}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &in)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		out := map[string]any{}
		url := "https://lab.test/chapter/5/lesson/1"
		if f.advanced {
			url = "https://lab.test/chapter/5/lesson/2"
		}
		switch r.URL.Path {
		case "/v1/observe":
			eds := []any{}
			if f.revealed {
				eds = append(eds, map[string]any{"type": "ace", "index": 0.0})
			}
			out["page"] = map[string]any{"url": url, "title": "Lesson", "text": "lesson text", "controls": []any{}, "editors": eds}
		case "/v1/gate":
			out = map[string]any{"found": f.gateReady, "actionable": f.gateReady, "completed": f.gateReady, "navigated": f.gateReady}
		case "/v1/prepare":
			out = map[string]any{"ready": true}
		case "/v1/links":
			out = map[string]any{"items": []any{}}
		case "/v1/nav":
			f.navBodies = append(f.navBodies, in)
			switch in["op"] {
			case "reach":
				f.revealed = true
				out = map[string]any{"outcome": "reached", "via": "search_wheel"}
			case "advance":
				if f.advanceOK {
					f.advanced = true
					out = map[string]any{"outcome": "completed", "transition": map[string]any{"changed": true, "to": "https://lab.test/chapter/5/lesson/2"}}
				} else {
					out = map[string]any{"outcome": "not_found"}
				}
			}
		default:
			w.WriteHeader(404)
			out = map[string]any{"code": "not_found", "message": "unknown"}
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func navAgent(t *testing.T, f *navFake) *Agent {
	t.Helper()
	store, err := memory.Open(filepath.Join(t.TempDir(), "apex.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	reg := tools.NewRegistry(store, nil, nil, nil)
	bc := browser.New(f.srv.URL)
	tools.RegisterBuiltins(reg, tools.Deps{Browser: bc})
	return New(Deps{Store: store, Tools: reg, Browser: bc, SessionDir: t.TempDir()}, Options{MaxRetries: 1})
}

func TestQureoObservePageFindsAHiddenEditorThroughTheNavigationEngine(t *testing.T) {
	f := newNavFake(t, true)
	a := navAgent(t, f)
	pg, err := a.qureoObservePage(context.Background(), &qureo.Session{ID: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if eds, _ := pg["editors"].([]any); len(eds) != 1 {
		t.Fatalf("the editor was not found after the engine searched: %+v (calls %v)", pg, f.calls)
	}
	if len(f.navBodies) != 1 || f.navBodies[0]["op"] != "reach" {
		t.Fatalf("expected one engine reach, got %v", f.navBodies)
	}
	tgt, _ := f.navBodies[0]["target"].(map[string]any)
	if !strings.Contains(tgt["css"].(string), ".ace_editor") {
		t.Fatalf("engine target = %v", tgt)
	}
	// the page walk was tried first: the engine is a fallback, not a replacement
	if strings.Index(strings.Join(f.calls, ","), "/v1/prepare") > strings.Index(strings.Join(f.calls, ","), "/v1/nav") {
		t.Fatalf("engine used before the page walk: %v", f.calls)
	}
}

func TestQureoAdvanceUsesTheEngineWhenThePageShowsNoForwardLink(t *testing.T) {
	f := newNavFake(t, true)
	a := navAgent(t, f)
	if !a.qureoAdvance(context.Background(), &qureo.Session{ID: "t"}) {
		t.Fatalf("advance failed; calls %v", f.calls)
	}
	if len(f.navBodies) == 0 || f.navBodies[len(f.navBodies)-1]["op"] != "advance" {
		t.Fatalf("engine advance not used: %v", f.navBodies)
	}
}

func TestQureoAdvanceReportsNoProgressWhenTheEngineFindsNothing(t *testing.T) {
	f := newNavFake(t, false)
	a := navAgent(t, f)
	if a.qureoAdvance(context.Background(), &qureo.Session{ID: "t"}) {
		t.Fatal("advance claimed progress although the engine found no forward control")
	}
}

func TestQureoAdvanceKeepsNewlyRevealedExerciseOnCurrentPage(t *testing.T) {
	f := newNavFake(t, false)
	f.revealed = true
	a := navAgent(t, f)
	s := qureo.NewSession(qureo.DefaultLimits())
	if !a.qureoAdvance(context.Background(), s) {
		t.Fatal("new editor was mistaken for end of lesson")
	}
	for _, body := range f.navBodies {
		if body["op"] == "advance" {
			t.Fatal("left a page with unfinished work")
		}
	}
}
func TestQureoAdvanceDoesNotRepeatCompletedEditor(t *testing.T) {
	f := newNavFake(t, false)
	f.revealed = true
	a := navAgent(t, f)
	s := qureo.NewSession(qureo.DefaultLimits())
	s.RecordSolved(qureo.Outcome{URL: "https://lab.test/chapter/5/lesson/1", EditorIndex: 0})
	if a.qureoAdvance(context.Background(), s) {
		t.Fatal("completed editor counted as fresh work")
	}
}
func TestSessionDurationIsAJSONNumber(t *testing.T) {
	for _, v := range []any{int64(450), int(450), float64(450)} {
		if sessionDurationMS(v) != float64(450) {
			t.Fatalf("duration lost for %T", v)
		}
	}
	if sessionDurationMS(nil) != 0 {
		t.Fatal("missing timing")
	}
}

func TestQureoAdvanceRechecksGateAfterLazyContentSearch(t *testing.T) {
	f := newNavFake(t, false)
	f.gateReady = true
	a := navAgent(t, f)
	s := qureo.NewSession(qureo.DefaultLimits())
	if !a.qureoAdvance(context.Background(), s) {
		t.Fatal("late completion gate mistaken for end of available work")
	}
	if f.calls[len(f.calls)-1] != "/v1/gate" {
		t.Fatalf("did not recheck gate: %v", f.calls)
	}
}

func TestCurrentChapterLessonAvoidsCompletedSidebarAndOtherChapters(t *testing.T) {
	before := "https://lab.test/chapter/12"
	items := []any{map[string]any{"kind": "button", "text": "1 Intro PERFECT"}, map[string]any{"kind": "link", "text": "Old lesson", "href": "https://lab.test/chapter/1/lecture/10"}, map[string]any{"kind": "link", "text": "New lesson", "href": before + "/lecture/120"}}
	if got := currentChapterLesson(before, items); got != before+"/lecture/120" {
		t.Fatal(got)
	}
	if got := currentChapterLesson(before+"/test/result", items); got != "" {
		t.Fatal("result page treated as chapter")
	}
	if !completedCard.MatchString("1 Intro PERFECT") || !completedCard.MatchString("2 Variables CLEAR") {
		t.Fatal("completion markers ignored")
	}
}

func TestNextExerciseSkipsLockedExamplesAndPreservesGlobalIndex(t *testing.T) {
	a := navAgent(t, newNavFake(t, false))
	s := qureo.NewSession(qureo.DefaultLimits())
	url := "https://lab.test/lesson"
	eds := []any{map[string]any{"locked": true}, map[string]any{"locked": false}, map[string]any{"locked": true}, map[string]any{"locked": false}}
	if idx := a.qureoNextEditableExercise(s, url, eds); idx != 1 {
		t.Fatalf("selected %d", idx)
	}
	s.RecordSolved(qureo.Outcome{URL: url, EditorIndex: 1})
	if idx := a.qureoNextEditableExercise(s, url, eds); idx != 3 {
		t.Fatalf("lost global editor index: %d", idx)
	}
	s.RecordSolved(qureo.Outcome{URL: url, EditorIndex: 3})
	if idx := a.qureoNextEditableExercise(s, url, eds); idx != -1 {
		t.Fatal("attempted completed or read-only content", idx)
	}
}
