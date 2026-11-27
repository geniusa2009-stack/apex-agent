package agent

import (
	"testing"

	"github.com/apex-agent/apex/internal/qureo"
)

// Live case: a lesson check question; the solver chose an option but left "code" empty, so validation compared an
// empty string with the visible options and reported the option as "not visible".
func TestChoiceCandidateCarriesTheOptionAsCode(t *testing.T) {
	out := candidateOut(qureo.Candidate{Kind: "choice", Choice: "condition 1 and condition 2"}, qureo.PageExercise{}, "model")
	if out["code"] != "condition 1 and condition 2" || out["choice"] != "condition 1 and condition 2" {
		t.Fatalf("out = %+v", out)
	}
	code := candidateOut(qureo.Candidate{Kind: "code", Code: "print(1)"}, qureo.PageExercise{}, "model")
	if code["code"] != "print(1)" {
		t.Fatalf("code candidate changed: %+v", code)
	}
}

// Live case: QUREO answered "let's review the code" to a correct program that had an extra blank line.
func TestSolutionsFollowTheExercisesCompactLayout(t *testing.T) {
	out := candidateOut(qureo.Candidate{Kind: "code", Code: "people = 2\npoints = 3500\n\nif people >= 2 and points >= 3000:\n    print(\"Get an eco bag\")\n"}, qureo.PageExercise{}, "model")
	want := "people = 2\npoints = 3500\nif people >= 2 and points >= 3000:\n    print(\"Get an eco bag\")"
	if out["code"] != want || out["code_hash"] != qureo.CodeHash(want) {
		t.Fatalf("code = %q hash = %v", out["code"], out["code_hash"])
	}
	// an exercise whose own program has blank lines keeps the solution's
	kept := candidateOut(qureo.Candidate{Kind: "code", Code: "a = 1\n\nprint(a)"}, qureo.PageExercise{StarterCode: "a = 0\n\nprint(a)"}, "model")
	if kept["code"] != "a = 1\n\nprint(a)" {
		t.Fatalf("kept = %q", kept["code"])
	}
}

// Live case (chapter 10 lecture 1): "from line 3, enter the program shown". A fixed rule replaced the given lines
// with nonsense and every model then rewrote `points = 3500` as `points = 3000`; the platform answered "let's
// review the code" each time.
func TestContinueFromLineKeepsTheGivenLines(t *testing.T) {
	stmt := "جرّب كتابة الكود!\nابتداءً من السطر الثالث، أدخل نفس البرنامج الموضح أدناه.\n\nif people >= 2 and points >= 3000:\n    print(\"Save 20%\")\n\nنسخ النص: Save 20%\nتلميحات"
	ex := qureo.PageExercise{Statement: stmt, StarterCode: "people = 2\npoints = 3500"}
	cand, ok := continueFromLine(ex)
	want := "people = 2\npoints = 3500\nif people >= 2 and points >= 3000:\n    print(\"Save 20%\")"
	if !ok || cand.Code != want {
		t.Fatalf("ok=%v code=%q", ok, cand.Code)
	}
	// a model answer that rewrote a given line gets it back
	out := candidateOut(qureo.Candidate{Kind: "code", Code: "people = 2\npoints = 3000\nif people >= 2 and points >= 3000:\n    print(\"Save 20%\")"}, ex, "model")
	if out["code"] != want {
		t.Fatalf("given line not restored: %q", out["code"])
	}
	if givenLines("اكتب برنامجا") != 0 {
		t.Fatal("no given lines without the instruction")
	}
}

func TestShownProgramRestoresLostIndentation(t *testing.T) {
	stmt := "ابتداءً من السطر الثالث، أدخل نفس البرنامج الموضح أدناه.\n\nif people >= 2 and points >= 3000:\nprint(\"Save 20%\")\nelse:\nprint(\"No\")\n\nنسخ النص"
	want := "if people >= 2 and points >= 3000:\n    print(\"Save 20%\")\nelse:\n    print(\"No\")"
	if got := shownProgram(stmt); got != want {
		t.Fatalf("got %q", got)
	}
}
