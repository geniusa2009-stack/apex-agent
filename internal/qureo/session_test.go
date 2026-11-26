package qureo

import (
	"path/filepath"
	"testing"
	"time"
)

func TestSessionTracksProgressAndLimits(t *testing.T) {
	s := NewSession(Limits{MaxAttemptsPerExercise: 2, MaxDurationSec: 60, CyclePauseMS: 10})
	if s.State != SessionRunning || s.Retries == nil {
		t.Fatalf("new session = %+v", s)
	}
	key := Key("https://me-tp.qureo.education/lesson/1", 0)
	if s.IsCompleted(key) || s.Exhausted(key) {
		t.Fatal("a fresh session must have nothing done")
	}
	if n := s.Attempt(key); n != 1 {
		t.Fatalf("attempt counter = %d", n)
	}
	s.Attempt(key)
	if !s.Exhausted(key) {
		t.Fatal("two attempts must exhaust a limit of two")
	}
	s.RecordSolved(Outcome{URL: "https://me-tp.qureo.education/lesson/1", EditorIndex: 0, Code: "print(1)", VerifiedBy: "platform_output_matches_expected"})
	if s.Solved != 1 || s.Attempted != 1 || !s.IsCompleted(key) || s.LastSuccess == nil {
		t.Fatalf("after a success = %+v", s)
	}
	s.RecordFailure(Outcome{URL: "https://me-tp.qureo.education/lesson/1", EditorIndex: 1, Reason: "no verified solution"})
	s.RecordSkipped(Outcome{URL: "x", EditorIndex: 2, Reason: "not an exercise"})
	// Attempted counts exercises actually tried (solved + failed); a skip is tracked on its own.
	if s.Failed != 1 || s.Skipped != 1 || s.Attempted != 2 || len(s.SkippedList) != 1 {
		t.Fatalf("counters = %+v", s)
	}
	s.Finish(SessionBlocked, "the browser is gone")
	if s.State != SessionBlocked || s.Blocked != "the browser is gone" || s.Step != "" {
		t.Fatalf("finished = %+v", s)
	}
}

func TestSessionStoreSurvivesARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "qureo-session.json")
	st := NewSessionStore(path)
	s := NewSession(DefaultLimits())
	s.RecordSolved(Outcome{URL: "u", EditorIndex: 1, Code: "print(1)", VerifiedBy: "platform_verdict"})
	s.Retries[Key("u", 3)] = 2
	if err := st.Save(s); err != nil {
		t.Fatalf("save: %v", err)
	}
	back, err := st.Load()
	if err != nil || back == nil {
		t.Fatalf("load: %v %v", back, err)
	}
	if back.ID != s.ID || back.Solved != 1 || !back.IsCompleted(Key("u", 1)) || back.Retries[Key("u", 3)] != 2 {
		t.Fatalf("reloaded session lost state: %+v", back)
	}
	if back.StartedAt.Sub(s.StartedAt) > time.Second || back.StartedAt.After(time.Now()) {
		t.Fatalf("timestamps did not round-trip: %v", back.StartedAt)
	}
}

func TestConsoleShowsExpectedDetectsAnAlreadyFinishedExercise(t *testing.T) {
	text := "جرّب كتابة الكود!\n(1) اطبع \"Good evening\"\nprint(\"Good evening\")\nتشغيل الكود\nوحدة النتائج\nGood evening\nتمت طباعة \"Good evening\"."
	if got := ConsoleShowsExpected(text, []string{"Good evening"}); got != "Good evening" {
		t.Fatalf("already-finished exercise not detected: %q", got)
	}
	// The example block alone is not the result area: nothing ran yet.
	pending := "جرّب كتابة الكود!\n(1) اطبع \"Good evening\"\nمثال: النتيجة\n\nGood evening\n\nPython\nتشغيل الكود"
	if got := ConsoleShowsExpected(pending, []string{"Good evening"}); got != "" {
		t.Fatalf("an example result must not count as completion: %q", got)
	}
	if got := ConsoleShowsExpected(text, nil); got != "" {
		t.Fatalf("no expectation must never match: %q", got)
	}
}
