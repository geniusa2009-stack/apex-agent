package tools

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/apex-agent/apex/internal/qureo"
)

func TestBlankValuesFromSolutionAlignsTheSolvedProgram(t *testing.T) {
	tmpl := "people = 3\npoints = 3500\nif ⟦____⟧:\n    print(\"Save 20%\")"
	code := "people = 3\npoints = 3500\nif people >= 2 and points >= 3000:\n    print(\"Save 20%\")\n"
	got := blankValuesFromSolution(tmpl, code)
	if len(got) != 1 || got[0] != "people >= 2 and points >= 3000" {
		t.Fatalf("got %q", got)
	}
	two := blankValuesFromSolution("x = ⟦____⟧\nprint(⟦____⟧)", "x = 5\nprint(x * 2)")
	if len(two) != 2 || two[0] != "5" || two[1] != "x * 2" {
		t.Fatalf("got %q", two)
	}
	// a program that changes code outside the blanks does not fit: nothing is entered
	if v := blankValuesFromSolution(tmpl, "people = 9\npoints = 3500\nif people >= 2:\n    print(\"Save 20%\")"); v != nil {
		t.Fatalf("expected no fit, got %q", v)
	}
	if v := blankValuesFromSolution("no blanks here", "no blanks here"); v != nil {
		t.Fatalf("expected nil without blanks, got %q", v)
	}
}

func TestChooseEditorPrefersTheEditableExerciseOverALockedExample(t *testing.T) {
	page := map[string]any{"editors": []any{
		map[string]any{"type": "ace", "index": 0.0, "locked": true, "name": "1 2 3 people = 3"},
		map[string]any{"type": "blanks", "index": 0.0, "locked": false, "name": "people = 3 if :"},
	}}
	ed, pos := chooseEditorAt(page)
	if pos != 1 || ed["type"] != "blanks" {
		t.Fatalf("chose %v at %d", ed, pos)
	}
	// with only locked editors the first is still reported (and filling it is refused by the editor itself)
	page["editors"] = []any{map[string]any{"type": "ace", "locked": true}}
	if _, pos := chooseEditorAt(page); pos != 0 {
		t.Fatalf("pos %d", pos)
	}
}

// A lesson page shows its example program in a locked editor above a fill-in-the-blank exercise: the exercise is read
// as its own section (template, blank, example result), and the solved program fills exactly that blank.
func TestQureoBlankExerciseBelowALockedExample(t *testing.T) {
	page := map[string]any{"url": "https://me-tp.qureo.education/chapter/511009/lecture/511009010", "title": "QUREO",
		"text":     "جرّب كتابة الكود!\nأنشئ برنامجا يطبع \"Save 20%\" إذا كان people >= 2 و points >= 3000",
		"controls": []any{map[string]any{"role": "button", "name": "تشغيل الكود"}},
		"editors": []any{map[string]any{"type": "ace", "index": 0.0, "locked": true, "name": "1 2 3 4 people = 3"},
			map[string]any{"type": "blanks", "index": 0.0, "locked": false, "name": "people = 3 if :"}}}
	tmpl := "people = 3\npoints = 3500\nif ⟦____⟧:\n    print(\"Save 20%\")"
	section := func(value string) map[string]any {
		return map[string]any{"found": true, "url": page["url"], "title": "QUREO",
			"text":         "جرّب كتابة الكود!\nأنشئ برنامجا يطبع \"Save 20%\" إذا كان people >= 2 و points >= 3000\nمثال: النتيجة\nSave 20%\nتشغيل الكود",
			"controls":     []any{map[string]any{"role": "button", "name": "تشغيل الكود"}},
			"blanks":       []any{map[string]any{"index": 0.0, "value": value, "selector": `[data-apex-blank="1-0"]`}},
			"editor":       map[string]any{"index": 1.0, "type": "blanks", "text": tmpl, "locked": false},
			"example_text": "مثال: النتيجة\n\nSave 20%"}
	}
	fb := newFakeBrowser(t, page)
	fb.sections = []map[string]any{section(""), section(""), section("people >= 2 and points >= 3000")}
	r := qureoRegistry(t, fb, nil)
	read, err := r.Execute(context.Background(), "qureo.read_exercise", &Call{Args: map[string]any{}})
	if err != nil {
		t.Fatalf("read_exercise: %v", err)
	}
	if read["blanks"] != 1 || read["editor_locked"] != false {
		t.Fatalf("the editable blank exercise was not chosen: %+v", read)
	}
	ex, _ := read["exercise"].(map[string]any)
	if fmt.Sprint(ex["examples"]) == "[]" || ex["examples"] == nil {
		t.Fatalf("the example panel's expected result was not read: %+v", ex["examples"])
	}
	code := "people = 3\npoints = 3500\nif people >= 2 and points >= 3000:\n    print(\"Save 20%\")"
	out, err := r.Execute(context.Background(), "qureo.fill_editor", &Call{Args: map[string]any{"code": code, "editor": ex["editor"]}})
	if err != nil {
		t.Fatalf("fill_editor: %v", err)
	}
	if out["verified"] != true || out["code_hash"] != qureo.CodeHash(code) {
		t.Fatalf("blank not filled and verified: %+v", out)
	}
	nav := fb.lastRequest("/v1/nav")
	if tgt, _ := nav["target"].(map[string]any); tgt["css"] != `[data-apex-blank="1-0"]` || nav["value"] != "people >= 2 and points >= 3000" {
		t.Fatalf("the exact blank input was not targeted: %+v", nav)
	}
	if fb.count("/v1/act") != 0 {
		t.Fatal("no page-wide action may be used to fill a blank")
	}
}

func TestLastQuestionKeepsOnlyTheOpenQuestion(t *testing.T) {
	st := "intro\nسؤال\nأي مما يلي يدل على تحقق الشرطين 1 و2 معا؟\nالإجابة الصحيحة هي... \"and\"!\nسؤال\nأي مما يلي يدل على تحقق الشرط 1 أو الشرط 2؟"
	if got := lastQuestion(st); got != "أي مما يلي يدل على تحقق الشرط 1 أو الشرط 2؟" {
		t.Fatalf("got %q", got)
	}
	if got := lastQuestion("سؤال\nonly one"); got != "سؤال\nonly one" {
		t.Fatalf("a single question is kept whole: %q", got)
	}
}

func TestReviewTheCodeIsAPlatformFailure(t *testing.T) {
	v := classifyRun(qureo.RunEvidence{NewLines: []string{"Get an eco bag", "لنراجع الكود", "عرض التلميحات"}})
	if v.Verdict != "failure" {
		t.Fatalf("verdict = %+v", v)
	}
	ok := classifyRun(qureo.RunEvidence{NewLines: []string{"أعد المحاولة", "Get an eco bag", "تمت طباعة \"Get an eco bag\"."}})
	if ok.Verdict == "failure" {
		t.Fatalf("an accepted run (retry offered afterwards) is not a failure: %+v", ok)
	}
}

// Live case ("Save 30%"): the platform printed only an explanation and locked the exercise; APEX said ATTEMPTED.
func TestVerifyAcceptsTheExerciseLockAfterThisRun(t *testing.T) {
	code := "age = 15\nif age <= 12 or age >= 65:\n    print(\"Save 30%\")"
	hash := qureo.CodeHash(code)
	fb := newFakeBrowser(t)
	fb.sections = []map[string]any{{"found": true, "url": "u", "title": "t", "text": "", "controls": []any{},
		"editor": map[string]any{"index": 0.0, "type": "ace", "text": code, "locked": true}}}
	r := qureoRegistry(t, fb, nil)
	out, err := r.Execute(context.Background(), "qureo.verify", &Call{Args: map[string]any{"code": code, "kind": "code",
		"fill":     map[string]any{"verified": true, "code_hash": hash, "editor": map[string]any{"index": 0.0, "type": "ace"}},
		"run":      map[string]any{"clicked": true, "code_hash": hash, "evidence": map[string]any{"new_lines": []any{"بما أن المتغير age يساوي 15، فلن تتم طباعة \"Save 30%\"."}}},
		"exercise": map[string]any{"statement": "x"}}})
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if out["status"] != "SOLVED" || out["verified_by"] != "platform_locked_after_run" {
		t.Fatalf("verify = %+v", out)
	}
	// an editable exercise after the run stays unverified
	fb.sections = []map[string]any{{"found": true, "editor": map[string]any{"index": 0.0, "type": "ace", "locked": false}}}
	out, _ = r.Execute(context.Background(), "qureo.verify", &Call{Args: map[string]any{"code": code, "kind": "code",
		"fill": map[string]any{"verified": true, "code_hash": hash, "editor": map[string]any{"index": 0.0, "type": "ace"}},
		"run":  map[string]any{"clicked": true, "code_hash": hash, "evidence": map[string]any{"new_lines": []any{"..."}}}, "exercise": map[string]any{"statement": "x"}}})
	if out["status"] == "SOLVED" {
		t.Fatalf("an exercise still open after the run is not accepted: %+v", out)
	}
}

// Live case (chapter 10 lecture 2): every editor on the page is locked and the lesson waits for its newest example to
// be run; the first editor is an earlier example.
func TestChooseEditorTakesTheNewestWhenAllAreLocked(t *testing.T) {
	page := map[string]any{"editors": []any{
		map[string]any{"type": "ace", "index": 0.0, "locked": true}, map[string]any{"type": "ace", "index": 1.0, "locked": true},
		map[string]any{"type": "ace", "index": 2.0, "locked": true}}}
	if _, pos := chooseEditorAt(page); pos != 2 {
		t.Fatalf("pos %d", pos)
	}
	if !sameProgram("print(\"warm\")  \r\nprint(\"warm\")", "print(\"warm\")\nprint(\"warm\")\n") || sameProgram("", "") {
		t.Fatal("sameProgram")
	}
}

func TestAnExampleThatContradictsTheRepeatCountIsDropped(t *testing.T) {
	twenty := strings.TrimSuffix(strings.Repeat("She sells seashells\n", 20), "\n")
	got := dropConflictingRepeats("(1) اطبع \"She sells seashells\" على الشاشة 100 مرة.", []qureo.Example{{Output: twenty}})
	if len(got) != 0 {
		t.Fatalf("kept %d", len(got))
	}
	if len(dropConflictingRepeats("اطبع 20 مرة", []qureo.Example{{Output: twenty}})) != 1 {
		t.Fatal("a matching count is kept")
	}
	if len(dropConflictingRepeats("print it", []qureo.Example{{Output: twenty}})) != 1 {
		t.Fatal("no count in the statement: kept")
	}
}
