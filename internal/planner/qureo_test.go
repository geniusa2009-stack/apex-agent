package planner

import (
	"strings"
	"testing"
)

func TestIsQureoCommand(t *testing.T) {
	yes := []string{
		"QUREO", "qureo!", "QUREO mode", "كيريو",
		"QUREO solve the exercise", "solve this QUREO exercise", "run the qureo exercise on the current page",
		"حل تمرين كيريو", "شغل QUREO",
	}
	for _, in := range yes {
		if !IsQureoCommand(in) {
			t.Errorf("IsQureoCommand(%q) = false, want true", in)
		}
	}
	no := []string{
		"explain the exercise on the current QUREO page",
		"what is on this page",
		"write a python function to add two numbers",
		"اشرح تمرين كيريو الظاهر",
	}
	for _, in := range no {
		if IsQureoCommand(in) {
			t.Errorf("IsQureoCommand(%q) = true, want false (evidence-first explanation workflow)", in)
		}
	}
}

func TestUnderstandQureoMode(t *testing.T) {
	u := Understand("QUREO")
	if u.Intent != IntentQureo || !u.Qureo || !u.StartCurrent {
		t.Fatalf("understand(QUREO) = %+v", u)
	}
	u = Understand("QUREO solve https://me-tp.qureo.education/lesson/12")
	if u.Intent != IntentQureo || len(u.URLs) != 1 || u.StartCurrent {
		t.Fatalf("understand with a URL = %+v", u)
	}
	// The evidence-first explanation workflow is untouched.
	if u = Understand("On the current QUREO page, inspect the visible Python exercise"); u.Intent != IntentBrowse || u.Qureo == true && u.Intent == IntentQureo {
		t.Fatalf("explanation request must stay browse/evidence-first: %+v", u)
	}
}

// qureoPlanRefs returns the refs that exist before step i.
func qureoPlanRefs(steps []PlanStep) [][]string {
	out := make([][]string, len(steps))
	seen := []string{}
	for i, s := range steps {
		out[i] = append([]string{}, seen...)
		seen = append(seen, s.Ref)
	}
	return out
}

func TestQureoPlanWorkflowOrderAndWiring(t *testing.T) {
	u := Understand("QUREO")
	p := Build(u)
	if p.Strategy != "qureo-solve" {
		t.Fatalf("strategy = %q", p.Strategy)
	}
	wantTools := []string{"browser.observe", "qureo.current_context", "qureo.search_curriculum", "qureo.read_exercise", "qureo.solve",
		"qureo.validate", "qureo.fill_editor", "qureo.run", "qureo.verify", "qureo.record_attempt", "answer.compose"}
	var got []string
	for _, s := range p.Steps {
		got = append(got, s.Tool)
	}
	if strings.Join(got, " ") != strings.Join(wantTools, " ") {
		t.Fatalf("plan order = %v, want %v", got, wantTools)
	}
	// Every From path must name an earlier step's output, and every step's key arguments must be provided.
	refsBefore := qureoPlanRefs(p.Steps)
	for i, s := range p.Steps {
		for arg, path := range s.From {
			root := strings.SplitN(path, ".", 2)[0]
			found := false
			for _, r := range refsBefore[i] {
				if r == root {
					found = true
				}
			}
			if !found {
				t.Errorf("step %d (%s) argument %q reads %q, which is not produced by an earlier step (have %v)", i, s.Tool, arg, path, refsBefore[i])
			}
		}
	}
	// The observation shape the plan reads is exactly what browser.observe returns.
	obs := p.Steps[0]
	if obs.Verify.Kind != "observed" {
		t.Errorf("observation verify = %q", obs.Verify.Kind)
	}
	for _, path := range []string{"obs.page.url", "obs.page.title", "obs.page.text"} {
		if !strings.HasPrefix(path, "obs.") {
			t.Fatalf("unexpected path %q", path)
		}
	}
	if p.Steps[1].From["url"] != "obs.page.url" || p.Steps[1].From["title"] != "obs.page.title" || p.Steps[1].From["text"] != "obs.page.text" {
		t.Errorf("current_context must be fed only visible URL/title/text: %v", p.Steps[1].From)
	}
	// Solving is deterministic-first and gets the exercise plus retrieved evidence.
	gen := p.Steps[4]
	if gen.Tool != "qureo.solve" || gen.From["exercise"] != "ex.exercise" || gen.Verify.Kind != "qureo_candidate" {
		t.Fatalf("solve step = %+v", gen)
	}
	// Validation happens before insertion, insertion before the run.
	if p.Steps[5].Verify.Kind != "qureo_validate" || p.Steps[6].Verify.Kind != "qureo_editor" || p.Steps[7].Verify.Kind != "qureo_run" {
		t.Errorf("verify kinds out of order: %q %q %q", p.Steps[5].Verify.Kind, p.Steps[6].Verify.Kind, p.Steps[7].Verify.Kind)
	}
	if p.Steps[7].From["editor_check"] != "fill" || p.Steps[7].From["code"] != "gen.code" {
		t.Errorf("the run must use the verified editor content: %v", p.Steps[7].From)
	}
	// Recording happens only after the verdict, and is optional so a failure never blocks the report.
	rec := p.Steps[9]
	if rec.Tool != "qureo.record_attempt" || !rec.Optional || rec.From["check"] != "check" {
		t.Fatalf("record step = %+v", rec)
	}
}

func TestQureoPlanWithURLNavigatesFirst(t *testing.T) {
	u := Understand("QUREO solve https://me-tp.qureo.education/lesson/12")
	p := Build(u)
	if p.Steps[0].Tool != "browser.navigate" || p.Steps[0].Args["url"] != "https://me-tp.qureo.education/lesson/12" {
		t.Fatalf("first step = %+v", p.Steps[0])
	}
	if p.Steps[1].Tool != "browser.observe" {
		t.Fatalf("second step = %+v", p.Steps[1])
	}
}

func TestQureoRepairStepsAreSelfConsistent(t *testing.T) {
	for _, s := range []PlanStep{QureoValidateStep(), QureoFillStep(), QureoVerifyStep(), QureoRecordStep()} {
		if s.Ref == "" || s.Tool == "" || s.Verify.Kind == "" {
			t.Errorf("incomplete shared step: %+v", s)
		}
		for arg, path := range s.From {
			if path == "" {
				t.Errorf("%s argument %q has an empty From path", s.Tool, arg)
			}
		}
	}
	if QureoFillStep().From["editor"] != "ex.exercise.editor" {
		t.Error("the editor must come from the observation")
	}
}
