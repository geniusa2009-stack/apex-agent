package memory

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
)

func open(t *testing.T) (*Store, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "apex.db")
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, p
}

func TestTaskPersistsAcrossReopen(t *testing.T) {
	ctx := context.Background()
	s, p := open(t)
	task := &Task{ID: "t1", Goal: "اكتب دالة", Lang: "ar", Source: "test", Checkpoint: json.RawMessage(`{"cursor":2}`)}
	if err := s.CreateTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	task.State = StateRunning
	if err := s.UpdateTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertStep(ctx, &Step{ID: "t1-0", TaskID: "t1", Seq: 0, Tool: "code.run", Status: StepSucceeded, IdempotencyKey: "k"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s2, err := Open(p) // migrations are idempotent
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	got, err := s2.GetTask(ctx, "t1")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateRunning || got.Goal != "اكتب دالة" || string(got.Checkpoint) != `{"cursor":2}` {
		t.Fatalf("unexpected %+v", got)
	}
	steps, _ := s2.ListSteps(ctx, "t1")
	if len(steps) != 1 || steps[0].Tool != "code.run" {
		t.Fatalf("steps not persisted: %+v", steps)
	}
	if _, err := s2.GetTask(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatal("expected ErrNotFound")
	}
}

func TestVerifiedRequiresEvidence(t *testing.T) {
	s, _ := open(t)
	err := s.SaveSolution(context.Background(), &Solution{Category: "python", InputDescription: "x", Solution: "y", Outcome: "success", Verified: true})
	if !errors.Is(err, ErrUnverifiedEvidence) {
		t.Fatalf("expected ErrUnverifiedEvidence, got %v", err)
	}
	sol := &Solution{Category: "python", InputDescription: "x", Solution: "y", Outcome: "success", Verified: false, Reusable: true}
	if err := s.SaveSolution(context.Background(), sol); err != nil {
		t.Fatal(err)
	}
	if sol.Reusable {
		t.Fatal("unverified solutions must never be reusable")
	}
	if _, err := s.PatchSolution(context.Background(), sol.ID, SolutionPatch{Reusable: ptr(true)}); !errors.Is(err, ErrUnverifiedEvidence) {
		t.Fatal("must not allow marking unverified solution reusable")
	}
}

func ptr[T any](v T) *T { return &v }

func TestExactVersusSimilarAndCorrection(t *testing.T) {
	ctx := context.Background()
	s, _ := open(t)
	ev := json.RawMessage(`{"verified":true,"exit_code":0}`)
	a := &Solution{Category: "python", InputDescription: "write a function to reverse a linked list", Solution: "def rev(h): ...", Outcome: "success", Verified: true, Evidence: ev, Reusable: true}
	b := &Solution{Category: "python", InputDescription: "reverse a doubly linked list in place", Solution: "def rev2(h): ...", Outcome: "success", Verified: true, Evidence: ev, Reusable: true}
	for _, x := range []*Solution{a, b} {
		if err := s.SaveSolution(ctx, x); err != nil {
			t.Fatal(err)
		}
	}
	// Exact match is whitespace/case-insensitive on the same category.
	exact, _ := s.FindExact(ctx, Fingerprint("python", "  Write a function to REVERSE a linked list "))
	if len(exact) != 1 || exact[0].ID != a.ID || exact[0].MatchType != "exact" {
		t.Fatalf("exact lookup failed: %+v", exact)
	}
	if other, _ := s.FindExact(ctx, Fingerprint("go", "write a function to reverse a linked list")); len(other) != 0 {
		t.Fatal("fingerprint must include category")
	}
	sim, _ := s.FindSimilar(ctx, "python", "reverse linked list", a.Fingerprint, 5)
	if len(sim) == 0 || sim[0].ID != b.ID || sim[0].MatchType != "similar" {
		t.Fatalf("similar lookup failed: %+v", sim)
	}
	// User correction: invalidate → excluded from exact matches.
	if _, err := s.PatchSolution(ctx, a.ID, SolutionPatch{Invalidated: ptr(true), Notes: ptr("wrong for empty list")}); err != nil {
		t.Fatal(err)
	}
	if exact, _ := s.FindExact(ctx, a.Fingerprint); len(exact) != 0 {
		t.Fatal("invalidated solution must not be returned")
	}
	if err := s.DeleteSolution(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if hits, _ := s.Search(ctx, "doubly", 5); len(hits) != 0 {
		t.Fatal("deleted solution still searchable")
	}
}

func TestArabicSearchAndKnowledge(t *testing.T) {
	ctx := context.Background()
	s, _ := open(t)
	id, err := s.SaveKnowledge(ctx, "ما هي الخوارزمية الجشعة", "الخوارزمية الجشعة", "الخوارزمية الجشعة تختار الأفضل محلياً في كل خطوة", true, "",
		[]Source{{URL: "https://ar.wikipedia.org/wiki/x", Title: "ويكيبيديا", Official: false}})
	if err != nil {
		t.Fatal(err)
	}
	hits, err := s.Search(ctx, "الجشعة", 5)
	if err != nil || len(hits) != 1 || hits[0].Table != "knowledge_documents" || hits[0].ID != id {
		t.Fatalf("arabic search failed: %v %+v", err, hits)
	}
	doc, err := s.GetKnowledge(ctx, id)
	if err != nil || len(doc.Sources) != 1 || doc.Sources[0].RetrievedAt == "" {
		t.Fatalf("sources not stored with timestamp: %+v", doc)
	}
}

func TestToolExecutionIdempotency(t *testing.T) {
	ctx := context.Background()
	s, _ := open(t)
	s.RecordToolExecution(ctx, &ToolExecution{Tool: "browser.act", IdempotencyKey: "k1", OK: false, Input: json.RawMessage(`{}`)})
	if _, err := s.SuccessfulExecution(ctx, "k1"); !errors.Is(err, ErrNotFound) {
		t.Fatal("failed executions must not count")
	}
	s.RecordToolExecution(ctx, &ToolExecution{Tool: "browser.act", IdempotencyKey: "k1", OK: true, Output: json.RawMessage(`{"clicked":true}`)})
	e, err := s.SuccessfulExecution(ctx, "k1")
	if err != nil || string(e.Output) != `{"clicked":true}` {
		t.Fatalf("%v %+v", err, e)
	}
}

func TestFTSQuerySanitises(t *testing.T) {
	if q := FTSQuery(`foo" OR bar) NEAR(x`); q != `"foo" OR "or" OR "bar" OR "near"` {
		t.Fatalf("unexpected %q", q)
	}
}

func TestLearningSeparateFromSolutions(t *testing.T) {
	ctx := context.Background()
	s, _ := open(t)
	s.UpsertLearning(ctx, &Learning{Topic: "recursion", Level: "beginner"})
	s.UpsertLearning(ctx, &Learning{Topic: "recursion", Level: "intermediate"})
	l, _ := s.ListLearning(ctx)
	if len(l) != 1 || l[0].Level != "intermediate" {
		t.Fatalf("%+v", l)
	}
	if st := s.Stats(ctx); st["solutions"] != 0 {
		t.Fatal("learning progress must not create solutions")
	}
}
