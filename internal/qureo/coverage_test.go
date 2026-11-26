package qureo

// Solver coverage per QUREO exercise category. Each case is a realistic statement in the platform's own Arabic
// wording; the expectation is the rule that must answer it and the exact program it must produce. These are
// deterministic-solver tests (fixture evidence), not live platform results.

import (
	"strings"
	"testing"
)

func TestDeterministicCoveragePerExerciseCategory(t *testing.T) {
	cases := []struct {
		name      string
		statement string
		rule      string
		code      string
	}{
		{"print-and-comments", "جرّب كتابة الكود!\n(1) اجعل الجملة \"hello there\" تعليقًا\n(2) اطبع \"Good morning\" في وحدة التحكم",
			"comment-then-print", "# hello there\nprint(\"Good morning\")"},
		{"variables", "جرّب كتابة الكود!\n(1) أسند 5 إلى score\n(2) اطبع score في وحدة التحكم",
			"variable-assignment", "score = 5\nprint(score)"},
		{"arithmetic", "جرّب كتابة الكود!\n(1) اطبع نتيجة 3 + 4 * 2 في وحدة التحكم",
			"print-arithmetic", "print(3+4*2)"},
		{"conditions", "جرّب كتابة الكود!\n(1) إذا كان age أكبر من 18 اطبع \"adult\"",
			"condition-threshold-ar", "if age > 18:\n    print(\"adult\")"},
		{"loops", "جرّب كتابة الكود!\n(1) اطبع الأرقام من 1 إلى 5",
			"loop-range", "for n in range(1, 5 + 1):\n    print(n)"},
		{"functions", "جرّب كتابة الكود!\n(1) اكتب دالة greet(name) تطبع \"hi\"",
			"function", "def greet(name):\n    print(\"hi\")"},
		{"lists", "جرّب كتابة الكود!\n(1) اطبع مجموع [1, 2, 3]",
			"list-sum", "numbers = [1, 2, 3]\nprint(sum(numbers))"},
	}
	for _, c := range cases {
		ex := PageExercise{IsExercise: true, Language: "python", ExerciseType: "code", Statement: c.statement}
		got, ok := Deterministic(ex)
		if !ok {
			t.Fatalf("%s: not solved deterministically", c.name)
		}
		if got.Rule != c.rule {
			t.Fatalf("%s: rule = %q, want %q", c.name, got.Rule, c.rule)
		}
		if got.Code != c.code {
			t.Fatalf("%s: code = %q, want %q", c.name, got.Code, c.code)
		}
	}
}

func TestDeterministicRefusesToAnswerWhatItCannotSee(t *testing.T) {
	// A statement whose values are not visible must be escalated, never guessed at.
	for _, stmt := range []string{
		"جرّب كتابة الكود!\n(1) اطبع النتيجة",
		"جرّب كتابة الكود!\n(1) اقرأ العدد من المستخدم ثم اطبعه",
	} {
		ex := PageExercise{IsExercise: true, Language: "python", ExerciseType: "code", Statement: stmt}
		if c, ok := Deterministic(ex); ok {
			t.Fatalf("a statement without visible values must not be answered: %q produced %q", stmt, c.Code)
		}
	}
	// A decision is never answered by a flat print.
	cond := PageExercise{IsExercise: true, Language: "python", Statement: "جرّب كتابة الكود!\n(1) إذا كان age أكبر من 18 اطبع \"adult\"\n(2) اطبع \"done\" واعرض الحالة"}
	if c, ok := Deterministic(cond); ok && !strings.Contains(c.Code, "if ") {
		t.Fatalf("a conditional statement was answered without a condition: %q", c.Code)
	}
}
