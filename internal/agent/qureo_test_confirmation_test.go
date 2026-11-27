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
