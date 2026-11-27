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
