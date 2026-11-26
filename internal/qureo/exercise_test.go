package qureo

import "testing"

// The live "apples" exercise asks for a computed value, so nothing in the statement says what to print; the exercise's
// own example panel is what shows 10. A console that already shows that value means the exercise was finished before
// this session touched it.
func TestConsoleShowsExpectedUsesRevealedExampleOutput(t *testing.T) {
	ex := PageExercise{IsExercise: true, Statement: "(1) أسند 2 إلى apples\n(2) أسند إلى apples قيمة apples مضافا إليها 8\n(3) اطبع قيمة apples في وحدة التحكم"}
	if got := ExpectedOutputs(ex); len(got) != 0 {
		t.Fatalf("the statement alone promises no output, got %v", got)
	}
	ex.Examples = []Example{{Output: "10"}}
	if got := ConsoleShowsExpected("التلميحات\nمثال: النتيجة\n10\nوحدة النتائج\n10\nلنراجع الكود", ExpectedOutputs(ex)); got != "10" {
		t.Fatalf("the console showing the revealed value must count as finished, got %q", got)
	}
	// Without that value in the console, the same exercise is not finished.
	if got := ConsoleShowsExpected("التلميحات\nمثال: النتيجة\n10\nوحدة النتائج", ExpectedOutputs(ex)); got != "" {
		t.Fatalf("an empty console must not count as finished, got %q", got)
	}
}
