package tests

// Continuous QUREO mode: one session must keep solving exercise after exercise, and across a lesson boundary,
// without a second command. The platform here is scripted: three exercises on the first lesson, one on the next,
// each echoing what the entered program prints. Nothing but that echo is taken as success.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/apex-agent/apex/internal/providers"
	"github.com/apex-agent/apex/internal/qureo"
)

type section struct {
	statement     string
	code          string
	echo          []string
	survey        bool
	exampleHidden string // revealed only after the panel is opened
	opened        bool
}

type multiPlatform struct {
	mu       sync.Mutex
	lesson   int
	sections [][]section
	clicks   int
	gate     bool // the lesson ends with the platform's own "فهمت" comprehension check
	lazy     bool // the lesson renders its exercises only after the page has been walked
	prepared bool
	srv      *httptest.Server
}

func newMultiPlatform(t *testing.T) *multiPlatform {
	p := &multiPlatform{
		sections: [][]section{
			{
				{statement: "جرّب كتابة الكود!\n(1) اطبع \"alpha\""},
				{statement: "جرّب كتابة الكود!\n(1) اطبع \"beta\""},
				{statement: "جرّب كتابة الكود!\n(1) اطبع \"gamma\""},
			},
			{{statement: "جرّب كتابة الكود!\n(1) اطبع \"delta\""}},
		},
	}
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var in map[string]any
		_ = json.Unmarshal(body, &in)
		w.Header().Set("Content-Type", "application/json")
		write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		p.mu.Lock()
		defer p.mu.Unlock()
		switch r.URL.Path {
		case "/v1/health":
			write(map[string]any{"connected": true, "current_url": p.url()})
		case "/v1/observe":
			write(map[string]any{"mode": "full", "page": p.page()})
		case "/v1/section":
			idx := int(num(in["editor_index"]))
			if idx < 0 || idx >= len(p.sections[p.lesson]) {
				w.WriteHeader(http.StatusNotFound)
				write(map[string]any{"code": "no_editor", "message": "no such editor"})
				return
			}
			s := p.sections[p.lesson][idx]
			controls := []any{map[string]any{"role": "button", "name": "تشغيل الكود"}}
			text := s.statement
			if s.exampleHidden != "" {
				controls = append(controls, map[string]any{"role": "button", "name": "مثال: النتيجة"})
				if s.opened {
					text += "\nمثال: النتيجة\n\n" + s.exampleHidden + "\n\nPython"
				}
			}
			sectionText := text
			if s.survey {
				controls = []any{map[string]any{"role": "radio", "name": "أوافق"}, map[string]any{"role": "radio", "name": "لا أوافق"},
					map[string]any{"role": "radio", "name": "محايد"}, map[string]any{"role": "button", "name": "تشغيل الكود"}}
			}
			exampleText := ""
			if s.opened && s.exampleHidden != "" {
				exampleText = "مثال: النتيجة\n\n" + s.exampleHidden
			}
			write(map[string]any{"found": true, "url": p.url(), "title": "Lesson",
				"text": sectionText + "\nوحدة النتائج\n" + strings.Join(s.echo, "\n"), "example_text": exampleText,
				"controls": controls,
				"editor":   map[string]any{"index": idx, "type": "monaco", "text": s.code, "locked": false, "value_source": "monaco.editor#getValue"}})
		case "/v1/editor":
			idx := editorIndex(in)
			if in["op"] == "read" {
				write(map[string]any{"editor": map[string]any{"type": "monaco", "index": idx}, "text": p.sections[p.lesson][idx].code, "method": "monaco.editor#getValue"})
				return
			}
			code := fmtString(in["code"])
			p.sections[p.lesson][idx].code = code
			write(map[string]any{"editor": map[string]any{"type": "monaco", "index": idx}, "verified": true, "strategy": "fill",
				"read_method": "monaco.editor#getValue", "code_hash": qureo.CodeHash(code)})
		case "/v1/act":
			if in["action"] == "scroll" {
				write(map[string]any{"ok": true})
				return
			}
			tgt, _ := in["target"].(map[string]any)
			if strings.Contains(fmt.Sprint(tgt["name"]), "مثال") {
				if idx := int(num(in["scope_editor"])); idx >= 0 && idx < len(p.sections[p.lesson]) {
					p.sections[p.lesson][idx].opened = true
				} else {
					for i := range p.sections[p.lesson] {
						if p.sections[p.lesson][i].exampleHidden != "" {
							p.sections[p.lesson][i].opened = true
						}
					}
				}
				write(map[string]any{"ok": true, "verified": true})
				return
			}
			idx := int(num(in["scope_editor"]))
			if idx < 0 || idx >= len(p.sections[p.lesson]) {
				w.WriteHeader(http.StatusConflict)
				write(map[string]any{"code": "ambiguous", "message": "cannot tell which exercise"})
				return
			}
			p.clicks++
			s := &p.sections[p.lesson][idx]
			// The platform echoes what the entered program prints; nothing else is added.
			s.echo = append(s.echo, printedBy(s.code))
			write(map[string]any{"ok": true, "verified": true, "locator": "button"})
		case "/v1/prepare":
			p.prepared = true
			write(map[string]any{"ready": true, "empty_sections": 0, "editors_visible": 1})
		case "/v1/links":
			write(map[string]any{"items": []any{}, "count": 0})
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

var (
	printLiteral  = regexp.MustCompile(`print\(["']([^"']*)["']\)`)
	assignLiteral = regexp.MustCompile(`^\s*([A-Za-z_]\w*)\s*=\s*(-?\d+)\s*$`)
	assignPlus    = regexp.MustCompile(`^\s*([A-Za-z_]\w*)\s*\+=\s*(-?\d+)\s*$`)
	printVariable = regexp.MustCompile(`^\s*print\(\s*([A-Za-z_]\w*)\s*\)\s*$`)
)

// printedBy echoes what the entered program prints: a quoted text, or a variable the program itself assigned.
func printedBy(code string) string {
	if m := printLiteral.FindStringSubmatch(code); m != nil {
		return m[1]
	}
	vars := map[string]int{}
	for _, line := range strings.Split(code, "\n") {
		if m := assignLiteral.FindStringSubmatch(line); m != nil {
			n, _ := strconv.Atoi(m[2])
			vars[m[1]] = n
			continue
		}
		if m := assignPlus.FindStringSubmatch(line); m != nil {
			n, _ := strconv.Atoi(m[2])
			if _, ok := vars[m[1]]; ok {
				vars[m[1]] += n
			}
			continue
		}
		if m := printVariable.FindStringSubmatch(line); m != nil {
			if v, ok := vars[m[1]]; ok {
				return strconv.Itoa(v)
			}
		}
	}
	return "unexpected"
}

func num(v any) float64 {
	f, _ := v.(float64)
	return f
}

func editorIndex(in map[string]any) int {
	ed, _ := in["editor"].(map[string]any)
	return int(num(ed["index"]))
}

func (p *multiPlatform) url() string {
	return fmt.Sprintf("https://me-tp.qureo.education/chapter/511004/lecture/51100401%d", p.lesson)
}

func (p *multiPlatform) page() map[string]any {
	var text []string
	var editors []any
	lazyPending := p.lazy && !p.prepared
	for i, s := range p.sections[p.lesson] {
		if lazyPending {
			// Only placeholders are rendered until the page has been walked, as on the real lesson page.
			text = append(text, "Mounting…")
			continue
		}
		text = append(text, s.statement, s.code)
		text = append(text, s.echo...)
		editors = append(editors, map[string]any{"type": "monaco", "index": i, "name": "code"})
	}
	controls := []any{map[string]any{"role": "button", "name": "تشغيل الكود"}}
	if p.lesson < len(p.sections)-1 {
		controls = append(controls, map[string]any{"role": "link", "name": "الانتقال إلى الدرس التالي"})
	}
	body := strings.Join(text, "\n")
	if p.gate {
		body += "\nتحقق من النقاط الأساسية\nتحقّق مما تعلمته في هذا الدرس. تحقق من البنود أدناه واضغط على زر فهمت"
		controls = append(controls, map[string]any{"role": "button", "name": "فهمت"})
	}
	return map[string]any{"url": p.url(), "title": "Lesson", "page_type": "exercise", "state": "ready",
		"text": body, "headings": []any{"Lesson"}, "controls": controls, "editors": editors,
		"success": []any{}, "errors": []any{}, "loading": []any{}, "dialogs": []any{}, "tables": []any{}, "regions": []any{}, "menus": []any{}, "code_blocks": 1}
}

// nextLessonLink advances the fake platform when the session clicks its own next-lesson link.
func (p *multiPlatform) advance() bool {
	if p.lesson+1 >= len(p.sections) {
		return false
	}
	p.lesson++
	return true
}

func TestQureoSessionKeepsSolvingUntilNothingIsLeft(t *testing.T) {
	t.Setenv("QUREO_ENGINE_URL", "")
	t.Setenv("QUREO_ENGINE_TOKEN", "")
	p := newMultiPlatform(t)
	// The next-lesson link is served as a page control; clicking it moves the fake platform on.
	p.srv.Config.Handler = withNextLesson(p.srv.Config.Handler, p)
	e := newEnv(t, envOpts{browserURL: p.srv.URL, providers: []providers.Provider{solveReply("print(1)")}})
	if e.app.Agent == nil {
		t.Fatal("no agent")
	}
	sess, err := e.app.Agent.StartQureoSession(qureo.Limits{MaxAttemptsPerExercise: 2, MaxDurationSec: 120, CyclePauseMS: 50})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if sess.State != qureo.SessionRunning {
		t.Fatalf("session did not start: %+v", sess)
	}
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		cur := e.app.Agent.QureoSessionView()
		if cur == nil {
			t.Fatal("session disappeared")
		}
		if cur.State != qureo.SessionRunning {
			if cur.Solved != 4 {
				t.Fatalf("session ended with %d solved (%s): %+v", cur.Solved, cur.StopReason, cur)
			}
			for _, c := range cur.Completed {
				if c.VerifiedBy == "" {
					t.Fatalf("a success without a verification basis: %+v", c)
				}
			}
			if cur.Attempted == 0 || len(cur.Completed) != 4 {
				t.Fatalf("counters do not match the record: %+v", cur)
			}
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	cur := e.app.Agent.QureoSessionView()
	t.Fatalf("session did not finish in time: %+v", cur)
}

func TestQureoSessionSkipsASurveyAndSolvesTheNextExercise(t *testing.T) {
	t.Setenv("QUREO_ENGINE_URL", "")
	t.Setenv("QUREO_ENGINE_TOKEN", "")
	p := newMultiPlatform(t)
	// One lesson, two sections: the survey comes first and the code exercise second, on the same page.
	p.sections = [][]section{{
		{statement: "ما مدى ثقتك في هذا الدرس؟ اختر إجابة.", survey: true},
		{statement: "جرّب كتابة الكود!\n(1) اطبع \"delta\""},
	}}
	e := newEnv(t, envOpts{browserURL: p.srv.URL, providers: []providers.Provider{solveReply("print(1)")}})
	if _, err := e.app.Agent.StartQureoSession(qureo.Limits{MaxAttemptsPerExercise: 2, MaxDurationSec: 60, CyclePauseMS: 50}); err != nil {
		t.Fatalf("start: %v", err)
	}
	deadline := time.Now().Add(40 * time.Second)
	for time.Now().Before(deadline) {
		cur := e.app.Agent.QureoSessionView()
		if cur == nil {
			t.Fatal("session disappeared")
		}
		if cur.State != qureo.SessionRunning {
			if cur.Skipped != 1 || cur.Solved != 1 {
				t.Fatalf("skipped=%d solved=%d (%s): %+v", cur.Skipped, cur.Solved, cur.StopReason, cur)
			}
			if len(cur.SkippedList) != 1 || !strings.Contains(cur.SkippedList[0].Reason, "survey") {
				t.Fatalf("the survey was not skipped for the doctrine's reason: %+v", cur.SkippedList)
			}
			return
		}
		time.Sleep(120 * time.Millisecond)
	}
	t.Fatalf("session did not finish: %+v", e.app.Agent.QureoSessionView())
}

func TestQureoSessionStopsWhenAsked(t *testing.T) {
	t.Setenv("QUREO_ENGINE_URL", "")
	t.Setenv("QUREO_ENGINE_TOKEN", "")
	p := newMultiPlatform(t)
	e := newEnv(t, envOpts{browserURL: p.srv.URL, providers: []providers.Provider{solveReply("print(1)")}})
	if _, err := e.app.Agent.StartQureoSession(qureo.Limits{MaxAttemptsPerExercise: 2, MaxDurationSec: 120, CyclePauseMS: 50}); err != nil {
		t.Fatalf("start: %v", err)
	}
	time.Sleep(400 * time.Millisecond)
	stopped := e.app.Agent.StopQureoSession("test stops it")
	if stopped == nil || stopped.State != qureo.SessionStopped {
		t.Fatalf("session was not stopped: %+v", stopped)
	}
	// A stopped session stays stopped: no work resumes behind the user's back.
	time.Sleep(500 * time.Millisecond)
	if cur := e.app.Agent.QureoSessionView(); cur.State != qureo.SessionStopped {
		t.Fatalf("session resumed after being stopped: %+v", cur)
	}
}

// withNextLesson wraps the fake platform so its next-lesson link actually advances the lesson.
func withNextLesson(next http.Handler, p *multiPlatform) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/act" {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			var in map[string]any
			_ = json.Unmarshal(body, &in)
			target, _ := in["target"].(map[string]any)
			if strings.Contains(fmt.Sprint(target["name"]), "الدرس التالي") {
				p.mu.Lock()
				ok := p.advance()
				p.mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				if !ok {
					w.WriteHeader(http.StatusConflict)
					_ = json.NewEncoder(w).Encode(map[string]any{"code": "ambiguous", "message": "no next lesson"})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "verified": true})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

var _ = context.Background

func TestQureoSessionRevealsTheHiddenExampleBeforeVerifying(t *testing.T) {
	t.Setenv("QUREO_ENGINE_URL", "")
	t.Setenv("QUREO_ENGINE_TOKEN", "")
	p := newMultiPlatform(t)
	// The exercise's expected result lives behind the "مثال: النتيجة" panel: the session must open it and use it.
	p.sections = [][]section{{{statement: "جرّب كتابة الكود!\n(1) اطبع النتيجة", exampleHidden: "1"}}}
	e := newEnv(t, envOpts{browserURL: p.srv.URL, providers: []providers.Provider{solveReply(`print("1")`)}})
	if _, err := e.app.Agent.StartQureoSession(qureo.Limits{MaxAttemptsPerExercise: 2, MaxDurationSec: 60, CyclePauseMS: 50}); err != nil {
		t.Fatalf("start: %v", err)
	}
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		cur := e.app.Agent.QureoSessionView()
		if cur == nil {
			t.Fatal("session disappeared")
		}
		if cur.State != qureo.SessionRunning {
			if cur.Solved != 1 {
				t.Fatalf("the exercise was not verified from the revealed result: %+v", cur)
			}
			got := cur.Completed[0]
			if got.VerifiedBy != "platform_output_matches_expected" || !strings.Contains(got.Reason, "example panel") {
				t.Fatalf("the outcome does not name the revealed evidence: %+v", got)
			}
			if !p.sections[0][0].opened {
				t.Fatal("the example panel was never opened on the page")
			}
			return
		}
		time.Sleep(120 * time.Millisecond)
	}
	t.Fatalf("session did not finish: %+v", e.app.Agent.QureoSessionView())
}

func TestQureoSessionContinuesPastAnInconclusiveExercise(t *testing.T) {
	t.Setenv("QUREO_ENGINE_URL", "")
	t.Setenv("QUREO_ENGINE_TOKEN", "")
	p := newMultiPlatform(t)
	p.sections = [][]section{{
		{statement: "جرّب كتابة الكود!\n(1) اطبع النتيجة"},
		{statement: "جرّب كتابة الكود!\n(1) اطبع \"beta\""},
	}}
	e := newEnv(t, envOpts{browserURL: p.srv.URL, providers: []providers.Provider{solveReply("print(1)")}})
	if _, err := e.app.Agent.StartQureoSession(qureo.Limits{MaxAttemptsPerExercise: 2, MaxDurationSec: 60, CyclePauseMS: 50}); err != nil {
		t.Fatalf("start: %v", err)
	}
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		cur := e.app.Agent.QureoSessionView()
		if cur == nil {
			t.Fatal("session disappeared")
		}
		if cur.State != qureo.SessionRunning {
			if cur.Failed != 1 || cur.Solved != 1 {
				t.Fatalf("an inconclusive exercise must not stop the session: failed=%d solved=%d (%s)", cur.Failed, cur.Solved, cur.StopReason)
			}
			if len(cur.Failures) != 1 || !strings.Contains(cur.Failures[0].Reason, "no expected result") {
				t.Fatalf("the inconclusive exercise is not recorded with its reason: %+v", cur.Failures)
			}
			return
		}
		time.Sleep(120 * time.Millisecond)
	}
	t.Fatalf("session did not finish: %+v", e.app.Agent.QureoSessionView())
}

func TestQureoSessionClosesAnExerciseWhoseSolverRepeatsItself(t *testing.T) {
	t.Setenv("QUREO_ENGINE_URL", "")
	t.Setenv("QUREO_ENGINE_TOKEN", "")
	p := newMultiPlatform(t)
	p.sections = [][]section{{
		{statement: "جرّب كتابة الكود!\n(1) اطبع النتيجة", exampleHidden: "1"},
		{statement: "جرّب كتابة الكود!\n(1) اطبع \"beta\""},
	}}
	// The model answers with the same wrong program every time; it must never be submitted twice.
	e := newEnv(t, envOpts{browserURL: p.srv.URL, providers: []providers.Provider{solveReply(`print("zzz")`)}})
	if _, err := e.app.Agent.StartQureoSession(qureo.Limits{MaxAttemptsPerExercise: 3, MaxDurationSec: 60, CyclePauseMS: 50}); err != nil {
		t.Fatalf("start: %v", err)
	}
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		cur := e.app.Agent.QureoSessionView()
		if cur == nil {
			t.Fatal("session disappeared")
		}
		if cur.State != qureo.SessionRunning {
			if cur.State == qureo.SessionBlocked {
				t.Fatalf("a repeating solver must not block the session: %s", cur.Blocked)
			}
			if cur.Failed != 1 || cur.Solved != 1 {
				t.Fatalf("failed=%d solved=%d (%s)", cur.Failed, cur.Solved, cur.StopReason)
			}
			if strings.Count(fmt.Sprint(p.sections[0][0].code), "zzz") > 1 {
				t.Fatalf("the identical candidate was entered again: %q", p.sections[0][0].code)
			}
			return
		}
		time.Sleep(120 * time.Millisecond)
	}
	t.Fatalf("session did not finish: %+v", e.app.Agent.QureoSessionView())
}

// The live "apples" exercise asks for a computed value, so its wording promises no output; the only visible expected
// result is the one its own "مثال: النتيجة" panel shows. A console that already shows it means the exercise was
// finished before this session touched it, so the session must record that instead of re-running the work.
func TestQureoSessionRecognizesAnExerciseItsPanelAlreadyCompletes(t *testing.T) {
	t.Setenv("QUREO_ENGINE_URL", "")
	t.Setenv("QUREO_ENGINE_TOKEN", "")
	p := newMultiPlatform(t)
	p.sections = [][]section{{
		{statement: "جرّب كتابة الكود!\n(1) أسند 2 إلى apples\n(2) أسند إلى apples قيمة apples مضافا إليها 8\n(3) اطبع قيمة apples في وحدة التحكم",
			exampleHidden: "10", opened: true, echo: []string{"10"}},
	}}
	e := newEnv(t, envOpts{browserURL: p.srv.URL, providers: []providers.Provider{solveReply("print(1)")}})
	if _, err := e.app.Agent.StartQureoSession(qureo.Limits{MaxAttemptsPerExercise: 2, MaxDurationSec: 60, CyclePauseMS: 50}); err != nil {
		t.Fatalf("start: %v", err)
	}
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		cur := e.app.Agent.QureoSessionView()
		if cur == nil {
			t.Fatal("session disappeared")
		}
		if cur.State != qureo.SessionRunning {
			if len(cur.Completed) != 1 || cur.Completed[0].Status != "ALREADY_COMPLETED" {
				t.Fatalf("the finished exercise was not recognized: %+v", cur)
			}
			if !strings.Contains(cur.Completed[0].Reason, "already shows 10") {
				t.Fatalf("the record does not name the visible result: %+v", cur.Completed[0])
			}
			if cur.Attempted != 0 || p.clicks != 0 {
				t.Fatalf("the session re-ran work the platform had already accepted: attempted=%d clicks=%d", cur.Attempted, p.clicks)
			}
			return
		}
		time.Sleep(120 * time.Millisecond)
	}
	t.Fatalf("session did not finish: %+v", e.app.Agent.QureoSessionView())
}

// The same shape, but the exercise is untouched: the session must solve the computed value and verify the echoed
// output against the value the exercise's own panel reveals.
func TestQureoSessionSolvesAComputedValueAgainstTheRevealedPanel(t *testing.T) {
	t.Setenv("QUREO_ENGINE_URL", "")
	t.Setenv("QUREO_ENGINE_TOKEN", "")
	p := newMultiPlatform(t)
	p.sections = [][]section{{
		{statement: "جرّب كتابة الكود!\n(1) أسند 2 إلى apples\n(2) أسند إلى apples قيمة apples مضافا إليها 8\n(3) اطبع قيمة apples في وحدة التحكم",
			exampleHidden: "10"},
	}}
	e := newEnv(t, envOpts{browserURL: p.srv.URL, providers: []providers.Provider{solveReply("print(1)")}})
	if _, err := e.app.Agent.StartQureoSession(qureo.Limits{MaxAttemptsPerExercise: 2, MaxDurationSec: 60, CyclePauseMS: 50}); err != nil {
		t.Fatalf("start: %v", err)
	}
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		cur := e.app.Agent.QureoSessionView()
		if cur == nil {
			t.Fatal("session disappeared")
		}
		if cur.State != qureo.SessionRunning {
			if cur.Solved != 1 {
				t.Fatalf("the computed value was not solved against the revealed result: %+v", cur)
			}
			got := cur.Completed[0]
			if got.VerifiedBy != "platform_output_matches_expected" || !strings.Contains(got.Code, "apples") {
				t.Fatalf("the outcome does not rest on the revealed result: %+v", got)
			}
			if !p.sections[0][0].opened {
				t.Fatal("the example panel was never opened on the page")
			}
			return
		}
		time.Sleep(120 * time.Millisecond)
	}
	t.Fatalf("session did not finish: %+v", e.app.Agent.QureoSessionView())
}

// A lesson that ends with the platform's own comprehension check cannot be walked past: the "فهمت" confirmation and
// the questions behind it belong to the learner. The session records that, and stops with a reason that says so,
// instead of calling the page finished or forcing the gate.
func TestQureoSessionStopsAtTheLearnersComprehensionCheck(t *testing.T) {
	t.Setenv("QUREO_ENGINE_URL", "")
	t.Setenv("QUREO_ENGINE_TOKEN", "")
	p := newMultiPlatform(t)
	p.sections = [][]section{{{statement: "جرّب كتابة الكود!\n(1) اطبع \"alpha\"", echo: []string{"alpha"}}}}
	p.gate = true
	// Every exercise is finished, so the session reaches the end of the lesson and its comprehension check.
	p.sections[0][0].code = `print("alpha")`
	e := newEnv(t, envOpts{browserURL: p.srv.URL, providers: []providers.Provider{solveReply(`print("alpha")`)}})
	if _, err := e.app.Agent.StartQureoSession(qureo.Limits{MaxAttemptsPerExercise: 2, MaxDurationSec: 60, CyclePauseMS: 50}); err != nil {
		t.Fatalf("start: %v", err)
	}
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		cur := e.app.Agent.QureoSessionView()
		if cur == nil {
			t.Fatal("session disappeared")
		}
		if cur.State != qureo.SessionRunning {
			if !strings.Contains(cur.StopReason, "comprehension check") {
				t.Fatalf("the session did not name the learner's own gate: %q (%+v)", cur.StopReason, cur)
			}
			if p.clicks != 0 {
				t.Fatalf("the gate must not be forced, but the session clicked %d times", p.clicks)
			}
			return
		}
		time.Sleep(120 * time.Millisecond)
	}
	t.Fatalf("session did not finish: %+v", e.app.Agent.QureoSessionView())
}

// A lesson whose exercises mount only as the page is walked must not be reported as finished: the session prepares
// the page and reads it again before concluding anything.
func TestQureoSessionMountsALazilyRenderedLesson(t *testing.T) {
	t.Setenv("QUREO_ENGINE_URL", "")
	t.Setenv("QUREO_ENGINE_TOKEN", "")
	p := newMultiPlatform(t)
	p.sections = [][]section{{{statement: "جرّب كتابة الكود!\n(1) اطبع \"alpha\""}}}
	p.lazy = true
	e := newEnv(t, envOpts{browserURL: p.srv.URL, providers: []providers.Provider{solveReply(`print("alpha")`)}})
	if _, err := e.app.Agent.StartQureoSession(qureo.Limits{MaxAttemptsPerExercise: 2, MaxDurationSec: 60, CyclePauseMS: 50}); err != nil {
		t.Fatalf("start: %v", err)
	}
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		cur := e.app.Agent.QureoSessionView()
		if cur == nil {
			t.Fatal("session disappeared")
		}
		if cur.State != qureo.SessionRunning {
			if !p.prepared {
				t.Fatalf("the session concluded without preparing the page: %+v", cur)
			}
			if cur.Solved != 1 {
				t.Fatalf("the lazy exercise was not solved after the page was mounted: %+v", cur)
			}
			return
		}
		time.Sleep(120 * time.Millisecond)
	}
	t.Fatalf("session did not finish: %+v", e.app.Agent.QureoSessionView())
}
