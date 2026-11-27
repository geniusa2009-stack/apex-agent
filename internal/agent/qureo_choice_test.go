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
