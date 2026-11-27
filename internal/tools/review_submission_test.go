package tools

import (
	"context"
	"github.com/apex-agent/apex/internal/qureo"
	"testing"
)

func TestAssessmentAnswersAreNotRecordedAsReusableSolutions(t *testing.T) {
	r := qureoRegistry(t, newFakeBrowser(t), nil)
	out, err := r.Execute(context.Background(), "qureo.record_attempt", &Call{Args: map[string]any{"check": map[string]any{"status": "SOLVED"}, "code": "test-answer", "exercise": map[string]any{"url": "https://example.org/chapter/10/review", "statement": "سؤال1\nSynthetic case", "exercise_type": "multiple_choice"}}})
	if err != nil || out["memory_saved"] != false || out["recorded"] != false || out["human_mastery"] != false {
		t.Fatalf("%v %v", out, err)
	}
	if !assessmentAnswerContext("https://example.org/test/2", "") || assessmentAnswerContext("https://example.org/lesson/2", "Print a greeting") {
		t.Fatal("memory boundary")
	}
}
func TestSelectingIsNotSubmittingWhenAnExplicitAnswerButtonExists(t *testing.T) {
	before := map[string]any{"url": "https://example.org/review", "text": "سؤال1\nChoose alpha", "controls": []any{map[string]any{"role": "button", "name": "إجابة"}}}
	after := map[string]any{"url": "https://example.org/review", "text": "Correct!", "success": []any{"Correct!"}, "controls": []any{map[string]any{"role": "button", "name": "إجابة"}}}
	fb := newFakeBrowser(t, before, after)
	r := qureoRegistry(t, fb, nil)
	args := map[string]any{"kind": "choice", "code": "alpha", "control": map[string]any{"kind": "submit", "role": "button", "name": "إجابة"}, "editor_check": map[string]any{"verified": true, "selection_hash": qureo.CodeHash("choice:alpha")}, "timeout_s": 1.0}
	out, err := r.Execute(context.Background(), "qureo.run", &Call{Args: args, Approved: true})
	if err != nil {
		t.Fatal(err)
	}
	if out["selected"] != true || out["clicked"] != true {
		t.Fatalf("submission evidence lost: %v", out)
	}
	if fb.acts != 1 {
		t.Fatalf("expected one submit, got %d", fb.acts)
	}
}

func TestChoiceValidationCarriesTheSelectionIdentity(t *testing.T) {
	r := qureoRegistry(t, newFakeBrowser(t), nil)
	out, err := r.Execute(context.Background(), "qureo.validate", &Call{Args: map[string]any{"code": "alpha", "kind": "choice", "exercise": map[string]any{"choices": []any{map[string]any{"name": "alpha"}, map[string]any{"name": "beta"}}}}})
	if err != nil || out["ok"] != true || out["code_hash"] != qureo.CodeHash("choice:alpha") {
		t.Fatalf("%v %v", out, err)
	}
}
