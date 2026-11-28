package agent

import (
	"context"
	"github.com/apex-agent/apex/internal/qureo"
	"github.com/apex-agent/apex/internal/tools"
	"testing"
)

func forwardSkillFixture() (map[string]any, map[string]any, map[string]any) {
	pg := map[string]any{"url": "https://lab.test/chapter/5/lesson/1", "controls": []any{map[string]any{"region": "dialog", "name": "Next lesson", "role": "button"}}}
	sk := map[string]any{"id": "learned-forward", "name": "next dialog", "site": "https://lab.test", "status": "active", "verified_runs": float64(1), "effective_confidence": 0.8, "steps": []any{map[string]any{"op": "interact", "action": "click", "target": map[string]any{"name": "Next lesson"}, "pre": map[string]any{"region": "dialog", "paths": []any{`^/chapter/\d+/lesson/\d+$`}}, "post": map[string]any{"kind": "navigate", "paths": []any{`^/chapter/\d+/lesson/\d+$`}}}}}
	return pg, map[string]any{"skills": []any{sk}}, sk
}
func TestSelectOnlyApprovedGroundedDialogSkills(t *testing.T) {
	pg, mem, sk := forwardSkillFixture()
	if selectDialogForwardSkill(pg, mem) == nil {
		t.Fatal("matching approved skill missed")
	}
	for _, status := range []string{"proposed", "suspended", "rejected"} {
		sk["status"] = status
		if selectDialogForwardSkill(pg, mem) != nil {
			t.Fatal("untrusted skill selected", status)
		}
	}
	sk["status"] = "active"
	sk["site"] = "https://other.test"
	if selectDialogForwardSkill(pg, mem) != nil {
		t.Fatal("wrong site")
	}
	sk["site"] = "https://lab.test"
	pg["controls"] = []any{}
	if selectDialogForwardSkill(pg, mem) != nil {
		t.Fatal("ungrounded skill")
	}
}
func TestAutonomousAdvanceUsesSkillAndChecksDestination(t *testing.T) {
	f := newNavFake(t, false)
	a := navAgent(t, f)
	pg, mem, _ := forwardSkillFixture()
	calls := 0
	a.tools.Register(&tools.Tool{Name: "browser.learn", Permission: "browser", Input: tools.Obj(nil, map[string]*tools.Schema{"op": tools.Str("", 20), "skill": tools.Str("", 100)}), Handler: func(ctx context.Context, c *tools.Call) (map[string]any, error) {
		if c.Args["op"] == "memory" {
			return mem, nil
		}
		calls++
		f.mu.Lock()
		f.advanced = true
		f.mu.Unlock()
		return map[string]any{"verdict": "verified"}, nil
	}})
	if !a.qureoTryLearnedForward(context.Background(), qureo.NewSession(qureo.DefaultLimits()), pg) {
		t.Fatal("skill not used")
	}
	if calls != 1 {
		t.Fatal("duplicate execution", calls)
	}
}

func TestUnknownSkillOutcomeStopsWithoutRepeating(t *testing.T) {
	f := newNavFake(t, false)
	a := navAgent(t, f)
	pg, mem, _ := forwardSkillFixture()
	s := qureo.NewSession(qureo.DefaultLimits())
	a.qureoLoop.sess = s
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.qureoLoop.cancel = cancel
	calls := 0
	a.tools.Register(&tools.Tool{Name: "browser.learn", Permission: "browser", Input: tools.Obj(nil, map[string]*tools.Schema{"op": tools.Str("", 20), "skill": tools.Str("", 100)}), Handler: func(ctx context.Context, c *tools.Call) (map[string]any, error) {
		if c.Args["op"] == "memory" {
			return mem, nil
		}
		calls++
		return map[string]any{"verdict": "unknown"}, nil
	}})
	if !a.qureoTryLearnedForward(ctx, s, pg) || calls != 1 || ctx.Err() == nil {
		t.Fatal("unknown outcome was not safely suspended", calls)
	}
}
