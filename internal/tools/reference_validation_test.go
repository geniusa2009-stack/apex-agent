package tools

import (
	"context"
	"github.com/apex-agent/apex/internal/execution"
	"github.com/apex-agent/apex/internal/memory"
	"path/filepath"
	"testing"
)

func TestRandomReferenceValidationUsesPropertiesNotSampleEquality(t *testing.T) {
	r := NewRegistry(nil, nil, nil, nil)
	RegisterBuiltins(r, Deps{Sandbox: &execution.Sandbox{Python: "python3", Dir: "../../python"}})
	for _, call := range []string{"random.random()", "random.randint(5, 9)", "random.uniform(-10, -2)"} {
		code := "import random\nprint(" + call + ")"
		ex := map[string]any{"language": "python", "statement": "Enter the following program:\n" + code + "\nExpected output\n99999", "examples": []any{map[string]any{"output": "99999"}}}
		out, err := r.Execute(context.Background(), "qureo.validate", &Call{Args: map[string]any{"code": code, "language": "python", "exercise": ex}})
		if err != nil || out["ok"] != true || out["tested"] != true {
			t.Fatalf("%s: %v %v", call, out, err)
		}
		out, err = r.Execute(context.Background(), "qureo.validate", &Call{Args: map[string]any{"code": "print(99999)", "language": "python", "exercise": ex}})
		if err != nil || out["ok"] != false {
			t.Fatal("hardcoded sample accepted", out, err)
		}
	}
}

func TestReferencePrincipleIsStoredOnlyAfterVerifiedPractice(t *testing.T) {
	store, e := memory.Open(filepath.Join(t.TempDir(), "memory.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	r := NewRegistry(store, nil, nil, nil)
	RegisterBuiltins(r, Deps{Store: store})
	code := "import random\nprint(random.random())"
	ex := map[string]any{"url": "https://lab.test/lesson/1", "statement": "Enter the following program:\n" + code, "language": "python"}
	for _, status := range []string{"ATTEMPTED", "FAILED", "SOLVED"} {
		out, e := r.Execute(context.Background(), "qureo.record_attempt", &Call{TaskID: "verified-practice", Args: map[string]any{"check": map[string]any{"status": status}, "exercise": ex, "code": code, "kind": "code"}})
		if e != nil {
			t.Fatal(e)
		}
		id, ok := out["learned_principle_id"].(int64)
		if status != "SOLVED" {
			if ok {
				t.Fatal("unverified principle promoted")
			}
			continue
		}
		if !ok {
			t.Fatal("verified principle missing", out)
		}
		doc, e := store.GetKnowledge(context.Background(), id)
		if e != nil || doc == nil {
			t.Fatal(doc, e)
		}
	}
}

func TestRandomBranchUsesExplicitAlternativesNotOneSample(t *testing.T) {
	r := NewRegistry(nil, nil, nil, nil)
	RegisterBuiltins(r, Deps{Sandbox: &execution.Sandbox{Python: "python3", Dir: "../../python"}})
	code := "import random\nif random.random() >= 0.2:\n    print(\"Left\")\nelse:\n    print(\"Right\")"
	ex := map[string]any{"language": "python", "statement": "أدخل برنامجك كما يلي:\n" + code + "\nتلميحات", "examples": []any{map[string]any{"output": "Right"}}}
	out, e := r.Execute(context.Background(), "qureo.validate", &Call{Args: map[string]any{"code": code, "language": "python", "exercise": ex}})
	if e != nil || out["ok"] != true {
		t.Fatal(out, e)
	}
	out, e = r.Execute(context.Background(), "qureo.validate", &Call{Args: map[string]any{"code": "print(\"Right\")", "language": "python", "exercise": ex}})
	if e != nil || out["ok"] != false {
		t.Fatal("hardcoded branch accepted", out, e)
	}
}
