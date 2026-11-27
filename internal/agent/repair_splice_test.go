package agent

import (
	"testing"

	"github.com/apex-agent/apex/internal/memory"
	"github.com/apex-agent/apex/internal/planner"
)

// Live case: the first candidate did not fit the exercise (fill failed), the repair replayed solve → validate → fill →
// run → verify and solved it, then the failed attempt's own pending run/verify pressed Run again on the solved
// exercise. Those stale steps are superseded; recording and composing still follow.
func TestRepairSupersedesTheFailedAttemptsPendingSteps(t *testing.T) {
	tail := []planner.PlanStep{{Tool: "qureo.solve"}, {Tool: "qureo.validate"}, {Tool: "qureo.fill_editor"}, {Tool: "qureo.run"}, {Tool: "qureo.verify"}}
	rest := []planner.PlanStep{{Tool: "qureo.run"}, {Tool: "qureo.verify"}, {Tool: "qureo.record_attempt"}, {Tool: "answer.compose"}}
	states := []StepState{{Status: memory.StepPending}, {Status: memory.StepPending}, {Status: memory.StepPending}, {Status: memory.StepPending}}
	if n := supersededPending(tail, rest, states); n != 2 {
		t.Fatalf("superseded %d steps, want the stale run+verify (2)", n)
	}
	// a code-project repair (no attempt tools) supersedes nothing
	if n := supersededPending([]planner.PlanStep{{Tool: "llm.project_edit"}, {Tool: "workspace.preview"}}, []planner.PlanStep{{Tool: "workspace.apply"}}, states[:1]); n != 0 {
		t.Fatalf("superseded %d", n)
	}
	// steps that already ran are never dropped
	states[0].Status = memory.StepSucceeded
	if n := supersededPending(tail, rest, states); n != 0 {
		t.Fatalf("superseded %d", n)
	}
}
