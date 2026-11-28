package agent

import (
	"github.com/apex-agent/apex/internal/qureo"
	"testing"
)

func TestConfirmationRequiresExplicitTestAccountAndNarrowPageContext(t *testing.T) {
	s := qureo.NewSession(qureo.DefaultLimits())
	p := map[string]any{"url": "https://me-tp.qureo.education/chapter/1/lecture/2", "controls": []any{map[string]any{"role": "checkbox", "name": "Lesson acknowledgement", "checked": false}, map[string]any{"role": "button", "name": "فهمت", "disabled": true}}}
	if _, _, ok := testConfirmationTargets(s, p); ok {
		t.Fatal("default session confirmed human understanding")
	}
	s.Limits.TestAccount = true
	if _, _, ok := testConfirmationTargets(s, p); !ok {
		t.Fatal("explicit simulation unavailable")
	}
	for _, u := range []string{"https://example.org/lecture/2", "https://me-tp.qureo.education/account", "https://me-tp.qureo.education/chapter/1/test"} {
		p["url"] = u
		if _, _, ok := testConfirmationTargets(s, p); ok {
			t.Fatal("unsafe confirmation", u)
		}
	}
}

func TestTestAccountToolApprovalIsExplicitAndLimited(t *testing.T) {
	s := qureo.NewSession(qureo.DefaultLimits())
	if testAccountToolApproval(s, "qureo.run") || testAccountToolApproval(s, "browser.quiz") {
		t.Fatal("ordinary session bypassed approval")
	}
	s.Limits.TestAccount = true
	if !testAccountToolApproval(s, "qureo.run") || !testAccountToolApproval(s, "browser.quiz") {
		t.Fatal("authorized test simulation unavailable")
	}
	for _, name := range []string{"file.delete", "browser.act", "workspace.apply"} {
		if testAccountToolApproval(s, name) {
			t.Fatal("unrelated action authorized", name)
		}
	}
}

func TestNumberedCodeQuestionIsInsideAssessmentWithoutOptions(t *testing.T) {
	if !assessmentStateInside(map[string]any{"has_editor": true, "question": "سؤال8\nSynthetic code requirement"}) {
		t.Fatal("numbered code question treated as outside assessment")
	}
	if assessmentStateInside(map[string]any{"has_editor": true, "question": "ordinary lesson"}) {
		t.Fatal("lesson classified as assessment")
	}
}

func TestMultiItemChecklistPreservesCheckedAndRequiresAllItems(t *testing.T) {
	s := qureo.NewSession(qureo.DefaultLimits())
	s.Limits.TestAccount = true
	boxes := []any{map[string]any{"role": "checkbox", "name": "Item A", "checked": true}, map[string]any{"role": "checkbox", "name": "Item B", "checked": false}, map[string]any{"role": "checkbox", "name": "Item C", "checked": false}, map[string]any{"role": "button", "name": "فهمت", "disabled": true}}
	pg := map[string]any{"url": "https://me-tp.qureo.education/chapter/12/lecture/1", "controls": boxes}
	pending, _, ok := testConfirmationTargets(s, pg)
	if !ok || len(pending) != 2 || pending[0] != "Item B" || pending[1] != "Item C" {
		t.Fatalf("%v %v", pending, ok)
	}
	boxes[1].(map[string]any)["checked"] = true
	boxes[2].(map[string]any)["checked"] = true
	if pending, _, ok = testConfirmationTargets(s, pg); !ok || len(pending) != 0 {
		t.Fatal("checked items must not be toggled", pending)
	}
	boxes[2].(map[string]any)["checked"] = false
	boxes[2].(map[string]any)["disabled"] = true
	if _, _, ok = testConfirmationTargets(s, pg); ok {
		t.Fatal("disabled unchecked control accepted")
	}
	boxes[2].(map[string]any)["disabled"] = false
	boxes[2].(map[string]any)["name"] = "Item A"
	if _, _, ok = testConfirmationTargets(s, pg); ok {
		t.Fatal("ambiguous checkbox accepted")
	}
}

func TestHiddenCheckboxLabelGrounding(t *testing.T) {
	m := map[string]any{"tag": "input", "display": "none", "attrs": map[string]any{"label": "Item B"}, "chain": []any{"input#b", "span", "label.Check"}}
	desc := map[string]any{"matches": []any{m}}
	if !checkboxHasVisibleLabel(desc, "Item B") {
		t.Fatal("observed label association missed")
	}
	if checkboxHasVisibleLabel(desc, "Other") {
		t.Fatal("unrelated label accepted")
	}
	desc["matches"] = []any{m, m}
	if checkboxHasVisibleLabel(desc, "Item B") {
		t.Fatal("ambiguous input accepted")
	}
}

func TestInPlaceChecklistCompletionRequiresAllChecksAndDoneMarker(t *testing.T) {
	u := "https://me-tp.qureo.education/chapter/12/lecture/2"
	check := map[string]any{"role": "checkbox", "checked": true}
	done := map[string]any{"role": "button", "name": "تم", "disabled": true}
	pg := map[string]any{"url": u, "controls": []any{check, done}}
	if !testConfirmationCompleted(u, pg) {
		t.Fatal("in-place completion missed")
	}
	check["checked"] = false
	if testConfirmationCompleted(u, pg) {
		t.Fatal("unchecked item accepted")
	}
	check["checked"] = true
	done["name"] = "فهمت"
	if testConfirmationCompleted(u, pg) {
		t.Fatal("pending button treated as completed")
	}
	done["name"] = "تم"
	pg["url"] = "https://example.org/login"
	if testConfirmationCompleted(u, pg) {
		t.Fatal("unexpected page accepted")
	}
}
