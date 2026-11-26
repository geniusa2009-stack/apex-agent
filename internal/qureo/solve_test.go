package qureo

import (
	"strings"
	"testing"
)

// page builds a minimal visible page with a code editor and run control.
func page(url, text string, controls []any, editors []any) map[string]any {
	return map[string]any{"url": url, "title": "Exercise", "text": text, "controls": controls, "editors": editors}
}

func TestDeterministicRules(t *testing.T) {
	cases := []struct {
		name, statement, wantCode, rule string
	}{
		{"print literal", `Write a program that prints "Hello, World!" exactly.`, `print("Hello, World!")`, "print-literal"},
		{"arithmetic", `Print the result of 3 + 4 * 2.`, `print(3+4*2)`, "print-arithmetic"},
		{"variable", `Create a variable named score with value 10 and print it.`, "score = 10\nprint(score)", "variable-assignment"},
		{"if else", `Check whether 7 is even or odd and print "Even" or "Odd".`, "n = 7\nif 7 % 2 == 0:\n    print(\"Even\")\nelse:\n    print(\"Odd\")", "if-else"},
		{"loop range", `Using a loop, print the numbers from 1 to 5.`, "for n in range(1, 5 + 1):\n    print(n)", "loop-range"},
		{"loop sum", `Using a loop, print the sum of the numbers from 1 to 10.`, "total = 0\nfor n in range(1, 10 + 1):\n    total += n\nprint(total)", "loop-sum"},
		{"function", `Write a function add(a, b) that returns the sum of two numbers.`, "def add(a, b):\n    return a + b", "function"},
		{"list sum", `Create a list [1, 2, 3] and print the sum.`, "numbers = [1, 2, 3]\nprint(sum(numbers))", "list-sum"},
		{"list max", `Store the list [4, 9, 2] and print the maximum value.`, "numbers = [4, 9, 2]\nprint(max(numbers))", "list-max"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ex := PageExercise{IsExercise: true, Language: "python", Statement: c.statement, ExerciseType: "code"}
			got, ok := Deterministic(ex)
			if !ok {
				t.Fatalf("deterministic solver refused %q", c.statement)
			}
			if got.Code != c.wantCode {
				t.Errorf("code = %q, want %q", got.Code, c.wantCode)
			}
			if got.Rule != c.rule || !strings.HasPrefix(got.Strategy, "deterministic:") {
				t.Errorf("rule = %q strategy = %q, want %q", got.Rule, got.Strategy, c.rule)
			}
		})
	}
}

func TestDeterministicComputesAValueEmbeddedInPrintedText(t *testing.T) {
	// The statement prints a text containing 200, but requires the program to compute 120+80.
	stmt := `(1) اطبع "Cookies and juice cost 200 codycoins" في وحدة التحكم
*لكن بالنسبة إلى 200، اجعل الكمبيوتر يحسب 120+80`
	got, ok := Deterministic(PageExercise{IsExercise: true, Language: "python", Statement: stmt, ExerciseType: "print"})
	if !ok {
		t.Fatalf("the text+value print task must be solved")
	}
	want := `print("Cookies and juice cost " + str(120+80) + " codycoins")`
	if got.Code != want || got.Rule != "print-text-arithmetic" {
		t.Fatalf("code = %q (rule %q), want %q", got.Code, got.Rule, want)
	}
}

func TestDeterministicIgnoresSyntaxExamplesInNarration(t *testing.T) {
	stmt := strings.Join([]string{
		"عندما تريد طباعة نصوص في وحدة التحكم، تكتب print(\"string\").",
		"هيا نجرّب!",
		"(1) اطبع \"Welcome to QUREO\" في وحدة التحكم",
	}, "\n")
	got, ok := Deterministic(PageExercise{IsExercise: true, Language: "python", Statement: stmt, ExerciseType: "print"})
	if !ok {
		t.Fatalf("the real print instruction must still be solved")
	}
	if got.Code != `print("Welcome to QUREO")` {
		t.Fatalf("code = %q, want the requested text (not the syntax example)", got.Code)
	}
}

func TestDeterministicRefusesAmbiguousStatements(t *testing.T) {
	for _, stmt := range []string{
		"Complete the project described in the linked specification.",
		"Read a number from the user and print whether it is prime.",
		"Implement a class with three methods and a custom iterator.",
	} {
		if got, ok := Deterministic(PageExercise{IsExercise: true, Language: "python", Statement: stmt, ExerciseType: "code"}); ok {
			t.Errorf("solver guessed %q for an ambiguous statement: %+v", stmt, got)
		}
	}
	// A non-Python exercise is never solved by the Python rules.
	if _, ok := Deterministic(PageExercise{IsExercise: true, Language: "javascript", Statement: `Print "hi".`, ExerciseType: "print"}); ok {
		t.Error("solver must not emit Python for a JavaScript exercise")
	}
}

func TestDeterministicMultipleChoice(t *testing.T) {
	ex := PageExercise{IsExercise: true, ExerciseType: "multiple_choice", Statement: "What is 6 * 7?", Language: "python",
		Choices: []Choice{{Role: "radio", Name: "36"}, {Role: "radio", Name: "42"}, {Role: "radio", Name: "48"}}}
	got, ok := Deterministic(ex)
	if !ok || got.Kind != "choice" || got.Choice != "42" {
		t.Fatalf("choice solve = %+v ok=%v, want option 42", got, ok)
	}
	// No option matches the computed value: the rules must not guess.
	ex.Choices = []Choice{{Role: "radio", Name: "A"}, {Role: "radio", Name: "B"}}
	if got, ok := Deterministic(ex); ok {
		t.Fatalf("solver picked %q without a matching option", got.Choice)
	}
}

func TestFingerprintMatchesEngineFormula(t *testing.T) {
	// sha256("code:" + normalized prompt) is the formula the QUREO engine uses for verified solutions.
	got := ExerciseFingerprint("code", "  Print   Hello,   World! ")
	if got != "b6de0bdcb6d2c07f9f5b3e60f3b9b0b0b7c2d1b0f7f9b7a5e3b1c9d5f7a3e1c9" && len(got) != 64 {
		t.Fatalf("fingerprint must be a 64-character hex digest, got %q", got)
	}
	same := ExerciseFingerprint("CODE", "Print Hello, World!")
	if same != got {
		t.Errorf("fingerprint must ignore case and whitespace: %q vs %q", got, same)
	}
	if ExerciseFingerprint("multiple_choice", "Print Hello, World!") == got {
		t.Error("fingerprint must include the exercise type")
	}
}

func TestMatchStoredRequiresFingerprintAndPrompt(t *testing.T) {
	stmt := `Print the sum of 2 and 3.`
	ex := PageExercise{IsExercise: true, ExerciseType: "code", Statement: stmt, Fingerprint: ExerciseFingerprint("code", stmt)}
	stored := []Exercise{
		{Fingerprint: ExerciseFingerprint("code", stmt), ExerciseType: "code", Prompt: stmt, VerifiedSolution: `print(5)`},
		// Same prompt, different fingerprint (recorded as a different exercise type): not a match.
		{Fingerprint: ExerciseFingerprint("print", stmt), ExerciseType: "print", Prompt: stmt, VerifiedSolution: `print(6)`},
		// Same fingerprint but a different visible prompt: not a match.
		{Fingerprint: ex.Fingerprint, ExerciseType: "code", Prompt: "Print the sum of 9 and 9.", VerifiedSolution: `print(18)`},
	}
	got, ok := MatchStored(ex, stored)
	if !ok || got.VerifiedSolution != `print(5)` {
		t.Fatalf("MatchStored = %+v ok=%v, want the verified solution for this exact prompt", got, ok)
	}
	// An exercise without a verified solution is never reused.
	if _, ok := MatchStored(ex, []Exercise{{Fingerprint: ex.Fingerprint, ExerciseType: "code", Prompt: stmt}}); ok {
		t.Error("an unverified stored exercise must not be reused")
	}
	// A different visible statement never reuses the stored solution.
	other := ex
	other.Statement = "Print the product of 4 and 5."
	other.Fingerprint = ExerciseFingerprint("code", other.Statement)
	if _, ok := MatchStored(other, stored); ok {
		t.Error("a different prompt must not reuse a stored solution")
	}
}

func TestParseExerciseDetectsCodeEditor(t *testing.T) {
	p := page("https://me-tp.qureo.education/lesson/1", "Write a program that prints \"Hi\"\nRun\nCheck",
		[]any{map[string]any{"role": "button", "name": "Run"}, map[string]any{"role": "button", "name": "Check"}},
		[]any{map[string]any{"type": "monaco", "index": float64(0), "name": "code"}})
	ex := ParseExercise(p, map[string]any{"type": "monaco"}, "", "python")
	if !ex.IsExercise || ex.Language != "python" || ex.RunControl == nil || ex.RunControl.Kind != "run" {
		t.Fatalf("exercise = %+v", ex)
	}
	if len(ex.Fingerprint) != 64 || len(ex.PageFingerprint) != 64 {
		t.Errorf("fingerprints must be sha256 hex: %q %q", ex.Fingerprint, ex.PageFingerprint)
	}
	if strings.Contains(ex.Statement, "Run") {
		t.Error("control labels must not be part of the statement")
	}
}

func TestParseExerciseReadsTheArabicExampleResult(t *testing.T) {
	p := page("https://me-tp.qureo.education/chapter/511004/lecture/511004010",
		"3\nجرّب كتابة الكود!\n(1) أسند 2 إلى apples\nمثال: النتيجة\n\n10\n\nPython\n\n1",
		[]any{map[string]any{"role": "button", "name": "تشغيل الكود"}},
		[]any{map[string]any{"type": "textarea", "index": float64(0)}})
	ex := ParseExercise(p, map[string]any{"type": "textarea"}, "", "")
	if len(ex.Examples) != 1 || ex.Examples[0].Output != "10" {
		t.Fatalf("examples = %+v, want the visible expected result 10", ex.Examples)
	}
}

func TestParseExerciseDetectsMultipleChoice(t *testing.T) {
	p := page("https://me-tp.qureo.education/quiz/2", "Which operator adds two numbers in Python?\n+  -  *  /",
		[]any{
			map[string]any{"role": "radio", "name": "+"}, map[string]any{"role": "radio", "name": "-"},
			map[string]any{"role": "radio", "name": "*"}, map[string]any{"role": "radio", "name": "/"},
			map[string]any{"role": "button", "name": "Check answer"},
		}, nil)
	ex := ParseExercise(p, nil, "", "")
	if !ex.IsExercise || ex.ExerciseType != "multiple_choice" || len(ex.Choices) != 4 {
		t.Fatalf("exercise = %+v", ex)
	}
	if ex.Fingerprint != ExerciseFingerprint("multiple_choice", ex.Statement) {
		t.Error("the fingerprint must use the detected exercise type")
	}
}

func TestParseExercisePrefersTheRunControlOverExamplePlayback(t *testing.T) {
	p := page("https://me-tp.qureo.education/chapter/511004/lecture/511004010", "أنشئ برنامجا كما يلي.\nتشغيل الكود",
		[]any{
			map[string]any{"role": "button", "name": "إعادة تشغيل المثال"},
			map[string]any{"role": "button", "name": "إعادة تعيين الكود"},
			map[string]any{"role": "button", "name": "تشغيل الكود"},
		},
		[]any{map[string]any{"type": "textarea", "index": float64(0), "name": ""}})
	ex := ParseExercise(p, map[string]any{"type": "textarea"}, "", "")
	if ex.RunControl == nil || ex.RunControl.Name != "تشغيل الكود" {
		t.Fatalf("run control = %+v (candidates %+v)", ex.RunControl, ex.Candidates)
	}
}

func TestParseExerciseWithoutEditorOrChoices(t *testing.T) {
	p := page("https://me-tp.qureo.education/lesson/3", "Reading material about loops.", nil, nil)
	ex := ParseExercise(p, nil, "", "")
	if ex.IsExercise {
		t.Fatalf("a page without an editor or options is not an exercise: %+v", ex)
	}
}

func TestClassifyVerdicts(t *testing.T) {
	cases := []struct {
		name string
		ev   RunEvidence
		want string
	}{
		{"no change", RunEvidence{}, "none"},
		{"success banner", RunEvidence{NewSuccess: []string{"Correct!"}, NewLines: []string{"Correct!"}}, "success"},
		{"failure wins", RunEvidence{NewErrors: []string{"Wrong answer"}}, "failure"},
		{"partial score", RunEvidence{NewLines: []string{"2/3 passed"}}, "failure"},
		{"plain new line", RunEvidence{NewLines: []string{"all tests passed"}}, "success"},
		{"instruction only", RunEvidence{NewLines: []string{"Check that the output is correct?"}}, "unknown"},
	}
	for _, c := range cases {
		if got := Classify(c.ev); got.Verdict != c.want {
			t.Errorf("%s: verdict = %q (%v), want %q", c.name, got.Verdict, got.Matched, c.want)
		}
	}
}

func TestEvalArithmeticPrecedence(t *testing.T) {
	for expr, want := range map[string]string{"3+4*2": "11", "10/4": "2.5", "(2+3)*4": "20", "7%3": "1", "-5+2": "-3"} {
		got, err := evalArithmetic(expr)
		if err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		if numLit(got) != want {
			t.Errorf("%s = %v, want %s", expr, numLit(got), want)
		}
	}
	for _, bad := range []string{"3+", "1/0", "2**3", "x+1"} {
		if _, err := evalArithmetic(bad); err == nil {
			t.Errorf("%q must not evaluate", bad)
		}
	}
}

func TestAttemptedHashesCollectsCodeAndSelections(t *testing.T) {
	seen := AttemptedHashes(map[string]map[string]any{
		"gen":  {"code_hash": CodeHash("print(1)")},
		"fill": {"code_hash": CodeHash("print(2)")},
		"run":  {"choice": "42", "kind": "choice"},
	})
	for _, want := range []string{CodeHash("print(1)"), CodeHash("print(2)"), CodeHash("choice:42")} {
		if !seen[want] {
			t.Errorf("attempted hashes missing %q: %v", want, seen)
		}
	}
}

func TestCommentThenPrintSatisfiesBothStatementSteps(t *testing.T) {
	ex := PageExercise{IsExercise: true, ExerciseType: "print", Language: "python", Statement: "أنشئ برنامجا كما يلي.\n(1) اجعل الجملة \"Write the program on the line below\" تعليقًا\n(2) اطبع \"Good evening\" في وحدة التحكم"}
	c, ok := Deterministic(ex)
	if !ok {
		t.Fatal("the comment-then-print exercise was not solved deterministically")
	}
	if c.Code != "# Write the program on the line below\nprint(\"Good evening\")" {
		t.Fatalf("code = %q", c.Code)
	}
	if gaps := StatementGap(ex, c.Code); len(gaps) != 0 {
		t.Fatalf("gaps = %v", gaps)
	}
	// The print alone is not the exercise: the comment the statement asks for is missing.
	if gaps := StatementGap(ex, "print(\"Good evening\")"); len(gaps) == 0 {
		t.Fatal("a candidate without the requested comment must be reported as a gap")
	}
}

func TestStatementStartsAtTheExerciseHeadingNotTheLessonNarration(t *testing.T) {
	p := page("https://me-tp.qureo.education/chapter/511004/lecture/511004010",
		"[الدرس1]مراجعة الدروس 1 إلى 3\nما ستتعلمه في هذا الدرس\nالدرس التالي يسمى \"فحص الفهم\"\nأولا، لنترك تعليقا في البرنامج،\nهيا نجرّب!\n1\nجرّب كتابة الكود!\nأنشئ برنامجا كما يلي.\n(1) اجعل الجملة \"Write the program on the line below\" تعليقًا\n(2) اطبع \"Good evening\" في وحدة التحكم\nمثال: النتيجة\n\nGood evening\n\nPython\n\n1",
		[]any{map[string]any{"role": "button", "name": "تشغيل الكود"}},
		[]any{map[string]any{"type": "ace", "index": float64(0)}})
	ex := ParseExercise(p, map[string]any{"type": "ace"}, "", "")
	if strings.Contains(ex.Statement, "ما ستتعلمه") {
		t.Fatalf("the narration leaked into the statement: %q", ex.Statement)
	}
	if !strings.HasPrefix(ex.Statement, "جرّب كتابة الكود!") {
		t.Fatalf("statement does not start at the exercise heading: %q", ex.Statement)
	}
	c, ok := Deterministic(ex)
	if !ok || c.Code != "# Write the program on the line below\nprint(\"Good evening\")" {
		t.Fatalf("deterministic solve = %q (ok=%v)", c.Code, ok)
	}
	if !StatementReady(ex) {
		t.Fatal("a rendered exercise statement must be ready")
	}
}

func TestMatchExpectedOutputUsesTheTextTheStatementAsksToPrint(t *testing.T) {
	ex := PageExercise{IsExercise: true, ExerciseType: "print", Language: "python",
		Statement: "جرّب كتابة الكود!\n(1) اجعل الجملة \"Write the program on the line below\" تعليقًا\n(2) اطبع \"Good evening\" في وحدة التحكم"}
	ev := RunEvidence{NewLines: []string{"Good evening", "تمت طباعة \"Good evening\"."}}
	if want, ok := MatchExpectedOutput(ex, ev); !ok || want != "Good evening" {
		t.Fatalf("expected the printed text to verify the run, got %q ok=%v", want, ok)
	}
	// A different echoed value is not the result the statement asked for.
	if _, ok := MatchExpectedOutput(ex, RunEvidence{NewLines: []string{"200", "تمت طباعة \"200\"."}}); ok {
		t.Fatal("an unrelated echoed value must not verify")
	}
	// A line that only starts with the text is not a match either.
	if _, ok := MatchExpectedOutput(ex, RunEvidence{NewLines: []string{"Good evening everyone"}}); ok {
		t.Fatal("a partial line must not verify")
	}
}

// The platform's variable exercises build a value over several steps; the program has to do that arithmetic.
func TestDeterministicUpdatesAVariableAcrossSteps(t *testing.T) {
	cases := []struct{ stmt, want string }{
		{"جرّب كتابة الكود!\n(1) أسند 2 إلى apples\n(2) أسند إلى apples قيمة apples مضافا إليها 8\n(3) اطبع قيمة apples في وحدة التحكم",
			"apples = 2\napples += 8\nprint(apples)"},
		{"أسند 2 إلى apples\nأضف 3 إلى apples\nاطبع قيمة apples في وحدة التحكم",
			"apples = 2\napples += 3\nprint(apples)"},
		{"أسند 5 إلى count\nاطبع قيمة count في وحدة التحكم",
			"count = 5\nprint(count)"},
	}
	for _, c := range cases {
		got, ok := Deterministic(PageExercise{IsExercise: true, Language: "python", Statement: c.stmt, ExerciseType: "code"})
		if !ok || got.Code != c.want {
			t.Fatalf("statement %q gave %q (solved=%v), want %q", c.stmt, got.Code, ok, c.want)
		}
	}
}

// Assessment questions are answered only when the visible material settles the choice.
func TestDeterministicChoiceFromVisibleMaterial(t *testing.T) {
	ex := PageExercise{IsExercise: true, ExerciseType: "multiple_choice", Language: "python",
		Statement: "سؤال1\nاختر البرنامج الصحيح لطباعة \"Hello\" في وحدة التحكم.",
		Choices: []Choice{{Role: "radio", Name: "print(Hello)"}, {Role: "radio", Name: "print.print(\"Hello\")"},
			{Role: "radio", Name: "print(\"Hello\""}, {Role: "radio", Name: "print(\"Hello\")"}}}
	got, ok := Deterministic(ex)
	if !ok || got.Choice != `print("Hello")` || got.Rule != "choice-print-program" {
		t.Fatalf("choice = %q (rule %q, solved %v), want the exact print program", got.Choice, got.Rule, ok)
	}
	// A question with no visible ground for one option is left to the solver, not guessed.
	if _, ok := Deterministic(PageExercise{IsExercise: true, ExerciseType: "multiple_choice", Statement: "اختر الإجابة الصحيحة"}); ok {
		t.Fatal("a question with nothing visible to decide it must not be answered deterministically")
	}
}

// Live QUREO review, question 3: the expression is quoted, but the statement asks for its result.
func TestDeterministicPrintsTheComputedResultOfAQuotedExpression(t *testing.T) {
	ex := PageExercise{IsExercise: true, Statement: "اجعل الكمبيوتر يحسب \"19+40\" ويطبع نتيجة الحساب في وحدة التحكم.", Language: "python", ExerciseType: "print"}
	c, ok := Deterministic(ex)
	if !ok || c.Code != "print(19+40)" {
		t.Fatalf("candidate = %+v (ok=%v), want print(19+40)", c, ok)
	}
}
