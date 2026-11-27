package qureo

import "testing"

func TestNumberedArabicChoicesNeedNoSpecificQuestionVerb(t *testing.T) {
	page := map[string]any{"url": "https://example.org/review", "text": "سؤال1\nحدد العنصر المناسب من الاختيارات المعروضة", "controls": []any{map[string]any{"role": "radio", "name": "1 alpha"}, map[string]any{"role": "radio", "name": "2 beta"}, map[string]any{"role": "button", "name": "إجابة"}}}
	ex := ParseExercise(page, nil, "", "")
	if !ex.IsExercise || ex.ExerciseType != "multiple_choice" || ex.RunControl == nil || ex.RunControl.Kind != "submit" {
		t.Fatalf("%+v", ex)
	}
	if ClassifyControl("عرض الإجابة") != "" || ClassifyControl("عرض التلميحات") != "" {
		t.Fatal("revealing controls must not submit")
	}
}

func TestBareArabicCorrectIsAFreshVerdictNotAnInstruction(t *testing.T) {
	for _, line := range []string{"صحيح", "صحيح！", "✅ صحيح"} {
		if v := Classify(RunEvidence{NewLines: []string{line}}); v.Verdict != "success" {
			t.Fatalf("%q: %+v", line, v)
		}
	}
	for _, line := range []string{"غير صحيح", "تأكد أن الكود صحيح", "هل الكود صحيح؟"} {
		if v := Classify(RunEvidence{NewLines: []string{line}}); v.Verdict == "success" {
			t.Fatalf("false success %q", line)
		}
	}
}

func TestReviewExplanationDoesNotGradeOtherOptionsAsThisAttempt(t *testing.T) {
	lines := []string{"السؤال3شرح", "صحيح", "شرح الخيارات", "ترتيب الكلمات خاطئ.", "صحيح！"}
	if v := Classify(RunEvidence{NewLines: lines}); v.Verdict != "success" {
		t.Fatal(v)
	}
	if v := Classify(RunEvidence{NewLines: lines, NewErrors: []string{"execution failed"}}); v.Verdict != "failure" {
		t.Fatal(v)
	}
	if v := Classify(RunEvidence{NewLines: []string{"السؤال3شرح", "غير صحيح", "صحيح！"}}); v.Verdict == "success" {
		t.Fatal(v)
	}
}
