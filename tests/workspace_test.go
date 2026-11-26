package tests

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apex-agent/apex/internal/memory"
	"github.com/apex-agent/apex/internal/providers"
	"github.com/apex-agent/apex/internal/security"
	"github.com/apex-agent/apex/internal/workspace"
)

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, c := range files {
		full := filepath.Join(root, p)
		os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func read(t *testing.T, p string) string {
	b, _ := os.ReadFile(p)
	return string(b)
}

const goCalc = "package calc\n\n// Add returns a+b.\nfunc Add(a, b int) int {\n\treturn a - b\n}\n\n// Mul returns a*b.\nfunc Mul(a, b int) int { return a * b }\n"

func TestProjectGoFixWithEditRepairAndRollback(t *testing.T) {
	llm := coder(
		// 1st: SEARCH text that does not exist in the file → preview fails → repair from the real error
		providers.MockStep{Text: "Plan:\n- fix Add\nFILE: calc/calc.go\n<<<<<<< SEARCH\n\treturn a-b\n=======\n\treturn a+b\n>>>>>>> REPLACE\n"},
		providers.MockStep{Text: "Plan:\n- fix Add (exact text)\nFILE: calc/calc.go\n<<<<<<< SEARCH\n\treturn a - b\n=======\n\treturn a + b\n>>>>>>> REPLACE\n"},
	)
	e := newEnv(t, envOpts{providers: []providers.Provider{llm}})
	proj := filepath.Join(e.cfg.WorkspacePaths[0], "gocalc")
	writeFiles(t, proj, map[string]string{"go.mod": "module example.com/gocalc\n\ngo 1.22\n", "calc/calc.go": goCalc,
		"calc/calc_test.go": "package calc\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(2, 3) != 5 {\n\t\tt.Fatalf(\"Add(2,3)=%d\", Add(2, 3))\n\t}\n}\n"})
	task := e.wait(e.submit("In the project "+proj+" the Add function is wrong; fix it so the tests pass").ID, 3*time.Minute)
	if task.State != memory.StateCompleted {
		t.Fatalf("state=%s %s\n%s", task.State, task.StateReason, task.Result)
	}
	src := read(t, filepath.Join(proj, "calc/calc.go"))
	if !strings.Contains(src, "return a + b") || !strings.Contains(src, "// Mul returns a*b.") {
		t.Fatalf("fix not applied minimally:\n%s", src)
	}
	for _, want := range []string{"Tests after the change passed", "calc/calc.go", "-\treturn a - b", "+\treturn a + b", "Baseline tests before the change: fail"} {
		if !strings.Contains(task.Result, want) {
			t.Fatalf("report missing %q:\n%s", want, task.Result)
		}
	}
	if !strings.Contains(llm.Calls[1].Messages[0].Content, "SEARCH block not found") {
		t.Fatal("repair must be driven by the real edit error")
	}
	// Rollback restores the original file.
	var meta struct{ Changesets []string }
	_, out := e.do("GET", "/api/v1/tasks/"+task.ID, nil, nil)
	_ = out
	ids := changesetIDs(t, e, task.ID)
	code, _ := e.do("POST", "/api/v1/workspace/rollback/"+ids[len(ids)-1], nil, nil)
	if code != 200 || read(t, filepath.Join(proj, "calc/calc.go")) != goCalc {
		t.Fatalf("rollback failed (%d)", code)
	}
	_ = meta
}

func changesetIDs(t *testing.T, e *env, id string) []string {
	execs, _ := e.app.Store.ListToolExecutions(e.ctx, id, 100)
	var ids []string
	for i := len(execs) - 1; i >= 0; i-- {
		if execs[i].Tool == "workspace.apply" && execs[i].OK {
			s := string(execs[i].Output)
			k := strings.Index(s, "cs_")
			ids = append(ids, s[k:k+15])
		}
	}
	if len(ids) == 0 {
		t.Fatal("no applied change sets")
	}
	return ids
}

func TestProjectJSRepairFromFailingTests(t *testing.T) {
	llm := coder(
		providers.MockStep{Text: "Plan:\n- implement slugify\nFILE: src/slug.js\n<<<<<<< SEARCH\nfunction slugify(s) {\n  return s;\n}\n=======\nfunction slugify(s) {\n  return s.toLowerCase();\n}\n>>>>>>> REPLACE\n"},
		providers.MockStep{Text: "Plan:\n- also replace spaces\nFILE: src/slug.js\n<<<<<<< SEARCH\n  return s.toLowerCase();\n=======\n  return s.trim().toLowerCase().replace(/\\s+/g, '-');\n>>>>>>> REPLACE\n"},
	)
	e := newEnv(t, envOpts{providers: []providers.Provider{llm}})
	proj := filepath.Join(e.cfg.WorkspacePaths[0], "jsproj")
	writeFiles(t, proj, map[string]string{
		"package.json":      "{\"name\":\"jsproj\",\"version\":\"1.0.0\",\"scripts\":{\"test\":\"node --test\"}}\n",
		"src/slug.js":       "function slugify(s) {\n  return s;\n}\nmodule.exports = { slugify };\n",
		"test/slug.test.js": "const test = require('node:test');\nconst assert = require('node:assert');\nconst { slugify } = require('../src/slug.js');\ntest('slug', () => { assert.strictEqual(slugify(' Hello World '), 'hello-world'); });\n",
	})
	task := e.wait(e.submit("في المشروع "+proj+" خلي slugify تحول النص لـ slug (lowercase والمسافات تبقى -)").ID, 3*time.Minute)
	if task.State != memory.StateCompleted || !strings.Contains(task.Result, "نجحت الاختبارات") {
		t.Fatalf("state=%s %s\n%s", task.State, task.StateReason, task.Result)
	}
	if !strings.Contains(llm.Calls[1].Messages[0].Content, "tests FAILED") {
		t.Fatal("second edit must be driven by the real failing test output")
	}
}

func TestProjectPythonNewFileAndTraversalRejected(t *testing.T) {
	llm := coder(
		providers.MockStep{Text: "Plan:\n- add helper\nNEW FILE: ../escape.py\n```python\nx = 1\n```\n"},
		providers.MockStep{Text: "Plan:\n- add multiply to calc.py\nFILE: calc.py\n<<<<<<< SEARCH\ndef add(a, b):\n    return a + b\n=======\ndef add(a, b):\n    return a + b\n\n\ndef multiply(a, b):\n    return a * b\n>>>>>>> REPLACE\n"},
	)
	e := newEnv(t, envOpts{providers: []providers.Provider{llm}})
	proj := filepath.Join(e.cfg.WorkspacePaths[0], "pyproj")
	writeFiles(t, proj, map[string]string{"calc.py": "def add(a, b):\n    return a + b\n",
		"test_calc.py": "import unittest\nfrom calc import add, multiply\n\nclass T(unittest.TestCase):\n    def test(self):\n        self.assertEqual(add(2, 3), 5)\n        self.assertEqual(multiply(2, 3), 6)\n"})
	task := e.wait(e.submit("Add a multiply function to the project "+proj+" so its tests pass").ID, 3*time.Minute)
	if task.State != memory.StateCompleted {
		t.Fatalf("state=%s %s\n%s", task.State, task.StateReason, task.Result)
	}
	if _, err := os.Stat(filepath.Join(e.cfg.WorkspacePaths[0], "escape.py")); err == nil {
		t.Fatal("path traversal escaped the project")
	}
	if !strings.Contains(llm.Calls[1].Messages[0].Content, "inside the workspace") {
		t.Fatal("traversal must be rejected with an explanatory error")
	}
}

func TestProjectDeleteNeedsApproval(t *testing.T) {
	llm := coder(providers.MockStep{Text: "Plan:\n- remove obsolete file\nDELETE FILE: old.py\n"})
	e := newEnv(t, envOpts{providers: []providers.Provider{llm}})
	proj := filepath.Join(e.cfg.WorkspacePaths[0], "delproj")
	writeFiles(t, proj, map[string]string{"old.py": "x = 1\n", "main.py": "print('ok')\n", "test_main.py": "import unittest\nclass T(unittest.TestCase):\n    def test(self): pass\n"})
	task := e.submit("In the project " + proj + " delete the obsolete old.py file")
	paused := e.waitState(task.ID, map[string]bool{memory.StatePaused: true, memory.StateFailed: true, memory.StateCompleted: true}, time.Minute)
	if paused.State != memory.StatePaused || !strings.Contains(paused.StateReason, "deletes 1 file") {
		t.Fatalf("delete must wait for approval: %s %s", paused.State, paused.StateReason)
	}
	if _, err := os.Stat(filepath.Join(proj, "old.py")); err != nil {
		t.Fatal("file deleted before approval")
	}
	e.app.Agent.Approve(e.ctx, task.ID, true)
	done := e.wait(task.ID, time.Minute)
	if _, err := os.Stat(filepath.Join(proj, "old.py")); err == nil || done.State != memory.StateCompleted {
		t.Fatalf("approved delete not applied: %s", done.State)
	}
}

func TestWorkspaceConflictAndConfinement(t *testing.T) {
	root := t.TempDir()
	m := workspace.NewManager(security.NewPathGuard([]string{root}), filepath.Join(t.TempDir(), "bk"))
	writeFiles(t, root, map[string]string{"p/a.txt": "one\ntwo\n"})
	cs, err := m.Preview(filepath.Join(root, "p"), []workspace.Edit{{Op: "replace", Path: "a.txt", Search: "two", Replace: "TWO"}})
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "p/a.txt"), []byte("one\ntwo\nuser edit\n"), 0o644) // user changes the file meanwhile
	if _, err := m.Apply(cs.ID); err == nil || !strings.Contains(err.Error(), "changed since the preview") {
		t.Fatalf("must refuse to overwrite user modifications: %v", err)
	}
	if !strings.Contains(read(t, filepath.Join(root, "p/a.txt")), "user edit") {
		t.Fatal("user modification lost")
	}
	if _, err := m.Inspect(nil, "/etc"); err == nil {
		t.Fatal("workspace outside the authorized roots must be denied")
	}
	if _, err := m.Preview(filepath.Join(root, "p"), []workspace.Edit{{Op: "create", Path: "/tmp/x", Content: "x"}}); err == nil {
		t.Fatal("absolute edit paths must be denied")
	}
	link := filepath.Join(root, "p", "out")
	os.Symlink(t.TempDir(), link)
	if _, err := m.Preview(filepath.Join(root, "p"), []workspace.Edit{{Op: "create", Path: "out/x.txt", Content: "x"}}); err == nil {
		t.Fatal("symlink escape must be denied")
	}
}

// Rollback must not overwrite edits the user made after the change was applied (found in the Phase 2.1 docs review).
func TestRollbackRefusesToOverwriteLaterUserEdits(t *testing.T) {
	root := t.TempDir()
	m := workspace.NewManager(security.NewPathGuard([]string{root}), filepath.Join(t.TempDir(), "bk"))
	writeFiles(t, root, map[string]string{"p/a.txt": "one\ntwo\n", "p/b.txt": "keep\n"})
	edits := []workspace.Edit{{Op: "replace", Path: "a.txt", Search: "two", Replace: "TWO"}, {Op: "create", Path: "c.txt", Content: "new\n"}}
	cs, err := m.Preview(filepath.Join(root, "p"), edits)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Apply(cs.ID); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "p/a.txt"), []byte("one\nTWO\nuser edit after apply\n"), 0o644)
	err = m.Rollback(cs.ID)
	if !errors.Is(err, workspace.ErrConflict) {
		t.Fatalf("expected a conflict, got %v", err)
	}
	if !strings.Contains(read(t, filepath.Join(root, "p/a.txt")), "user edit after apply") || read(t, filepath.Join(root, "p/c.txt")) != "new\n" {
		t.Fatal("a refused rollback must not change any file")
	}
	// Once the user's edit is gone again, rollback restores everything (and removes the created file).
	os.WriteFile(filepath.Join(root, "p/a.txt"), []byte("one\nTWO\n"), 0o644)
	if err := m.Rollback(cs.ID); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(root, "p/a.txt")) != "one\ntwo\n" {
		t.Fatalf("not restored: %q", read(t, filepath.Join(root, "p/a.txt")))
	}
	if _, err := os.Stat(filepath.Join(root, "p/c.txt")); !os.IsNotExist(err) {
		t.Fatal("created file not removed")
	}
}
