package qureo

import (
	"strings"
	"testing"
)

func TestDoctrineCoversTheOriginalsRulesWithProvenance(t *testing.T) {
	rules := Doctrine()
	if len(rules) < 12 {
		t.Fatalf("doctrine lost rules: %d", len(rules))
	}
	seen := map[string]bool{}
	origin := 0
	for _, r := range rules {
		if r.ID == "" || r.Text == "" || r.Origin == "" {
			t.Fatalf("incomplete rule: %+v", r)
		}
		if seen[r.ID] {
			t.Fatalf("duplicate rule id %q", r.ID)
		}
		seen[r.ID] = true
		if strings.HasPrefix(r.Origin, "codex:") {
			origin++
		}
	}
	for _, want := range []string{"evidence-first", "no-hidden-answers", "no-bypass", "bounded-retries", "automated-not-mastery",
		"output-match-is-not-a-verdict", "single-controller", "continuous-until-blocked", "readonly-example", "expected-error"} {
		if !seen[want] {
			t.Fatalf("rule %q missing from the doctrine", want)
		}
	}
	if origin < 10 {
		t.Fatalf("only %d rules carry their Codex origin", origin)
	}
	if ar := DoctrineText("ar"); !strings.Contains(ar, "عقيدة QUREO") {
		t.Fatalf("the Arabic doctrine heading is missing: %q", ar[:40])
	}
}

func TestClassifySectionAppliesTheDoctrine(t *testing.T) {
	cases := []struct {
		name   string
		text   string
		locked bool
		run    bool
		blanks bool
		choice int
		isEx   bool
		kind   ExerciseKind
		action SectionAction
	}{
		{"plain code", "جرّب كتابة الكود!\n(1) اطبع \"Good evening\"", false, true, false, 0, true, KindCode, ActSolve},
		{"locked", "جرّب كتابة الكود!\n(1) اطبع \"x\"", true, false, false, 0, true, KindLocked, ActSkip},
		{"readonly example", "دون تعديل البرنامج\nجرّب كتابة الكود!\n(1) اطبع \"x\"", true, true, false, 0, true, KindReadonlyRun, ActRunAsIs},
		{"error demo pending", "ابحث عن الأخطاء في البرنامج دون تعديل البرنامج", false, true, false, 0, true, KindErrorDemo, ActRunAsIs},
		{"error demo shown", "ابحث عن الأخطاء في البرنامج\nSyntaxError: invalid syntax", false, true, false, 0, true, KindErrorDemo, ActShowError},
		{"survey", "ما مدى ثقتك في هذا الدرس؟ خيارات", false, false, false, 3, true, KindSurvey, ActSkip},
		{"blanks", "أدخل البرنامج نفسه\n[ ] + [ ]", false, true, true, 0, true, KindFillBlanks, ActFillBlanks},
		{"quiz", "أي جملة تطبع النص؟", false, true, false, 3, true, KindChoice, ActSolve},
		{"empty section", "", false, false, false, 0, false, KindNotExercise, ActSkip},
	}
	for _, c := range cases {
		got := ClassifySection(c.text, c.locked, c.run, c.blanks, c.choice, c.isEx)
		if got.Kind != c.kind || got.Action != c.action {
			t.Fatalf("%s: got %s/%s, want %s/%s (%s)", c.name, got.Kind, got.Action, c.kind, c.action, got.Reason)
		}
		if got.Reason == "" {
			t.Fatalf("%s: a policy decision must carry its visible reason", c.name)
		}
	}
}

func TestIsErrorLineRecognisesPlatformErrors(t *testing.T) {
	for _, line := range []string{"SyntaxError: invalid syntax", "Traceback (most recent call last):", "NameError: name 'x' is not defined", "حدث خطأ."} {
		if !IsErrorLine(line) {
			t.Fatalf("%q must count as a visible platform error", line)
		}
	}
	if IsErrorLine("تمت طباعة \"10\".") {
		t.Fatal("a normal output line must not look like an error")
	}
}

// The lesson's own comprehension check is the learner's to answer; the agent only reports it.
func TestLearnerGateReasonNamesTheComprehensionCheck(t *testing.T) {
	text := "تحقق من النقاط الأساسية\nتحقّق مما تعلمته في هذا الدرس. تحقق من البنود أدناه واضغط على زر \"فهمت\""
	if got := LearnerGateReason(text, []string{"تشغيل الكود", "فهمت"}); !strings.Contains(got, "comprehension check") {
		t.Fatalf("the gate was not recognized: %q", got)
	}
	if got := LearnerGateReason(text, []string{"تشغيل الكود", "أعد المحاولة"}); got != "" {
		t.Fatalf("a page without the confirmation control must not be called a gate: %q", got)
	}
	if got := LearnerGateReason("جرّب كتابة الكود!\n(1) اطبع \"alpha\"", []string{"فهمت"}); got != "" {
		t.Fatalf("the word alone, without the key-points step, is not a gate: %q", got)
	}
}

// A locked chapter is reported as locked, not as a page with nothing left to do.
func TestLockedContentReasonNamesThePlatformsGate(t *testing.T) {
	got := LockedContentReason("[الفصل5]جملة if\nيتم فتح الدروس عند التقدم في الفصول\nعبارة if")
	if !strings.Contains(got, "locked by the platform") {
		t.Fatalf("the lock was not named: %q", got)
	}
	if got := LockedContentReason("جرّب كتابة الكود!\n(1) اطبع \"alpha\""); got != "" {
		t.Fatalf("an ordinary lesson page is not locked: %q", got)
	}
}

// A graded test as the next step is named, and never taken for the learner.
func TestAssessmentNextReasonNamesTheTest(t *testing.T) {
	got := AssessmentNextReason([]string{"تم", "العودة إلى قائمة الفصول", "الانتقال إلى اختبار منتصف الطريق"})
	if !strings.Contains(got, "graded test") {
		t.Fatalf("the test was not named: %q", got)
	}
	if got := AssessmentNextReason([]string{"تشغيل الكود", "فهمت"}); got != "" {
		t.Fatalf("an exercise control is not a graded test: %q", got)
	}
}

// A graded test is left alone; an ordinary lesson card is not.
func TestIsAssessmentLabelLeavesTestsAlone(t *testing.T) {
	for _, label := range []string{"الانتقال إلى اختبار منتصف الطريق", "اختبار الفصل", "Final exam", "Chapter quiz"} {
		if !IsAssessmentLabel(label) {
			t.Fatalf("%q must be treated as a graded test", label)
		}
	}
	for _, label := range []string{"4 مراجعة الفهم", "5 جملة if", "مقدمة", "Practice"} {
		if IsAssessmentLabel(label) {
			t.Fatalf("%q is not a graded test", label)
		}
	}
}
