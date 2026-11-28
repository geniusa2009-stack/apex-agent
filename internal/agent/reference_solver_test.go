package agent

import (
	"context"
	"github.com/apex-agent/apex/internal/tools"
	"testing"
)

func TestSolverPrioritizesVisibleRandomSourceWithoutAModel(t *testing.T) {
	a := navAgent(t, newNavFake(t, false))
	ex := map[string]any{"is_exercise": true, "language": "python", "exercise_type": "code", "statement": "أدخل برنامجك كما يلي:\nimport random\nprint(random.random())\nتلميحات\n0.5", "examples": []any{map[string]any{"output": "0.5"}}}
	out, e := a.qureoSolve(context.Background(), &tools.Call{TaskID: "reference-source", Args: map[string]any{"exercise": ex}})
	if e != nil || out["code"] != "import random\nprint(random.random())" || out["strategy"] != "deterministic:shown-program" {
		t.Fatal(out, e)
	}
}
