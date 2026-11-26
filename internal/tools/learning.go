package tools

import (
	"context"
	"errors"
	"time"

	"github.com/apex-agent/apex/internal/browser"
	"github.com/apex-agent/apex/internal/security"
)

// RegisterLearning adds browser.learn: supervised learning by demonstration in the browser service (record, correct,
// propose, verify, approve/reject, edit, rollback, reuse, explain, inspect memory). Execution of learned skills goes
// through the navigation engine, so approval requirements stay enforced.
func RegisterLearning(r *Registry, d Deps) {
	r.Register(&Tool{Name: "browser.learn", Description: "Supervised learning by demonstration: record a demonstration, correct steps, propose a skill, verify it autonomously, approve/reject, edit, roll back, reuse an approved skill, explain the last failure, inspect skill memory. Credentials, tests/exams and answers are never learned.",
		Input: Obj([]string{"op"}, map[string]*Schema{
			"op":    Enum("operation", "state", "memory", "explain", "demo_start", "demo_stop", "note", "correct", "propose", "verify", "approve", "reject", "delete", "edit", "rollback", "run"),
			"title": Str("demonstration title", 200), "intent": Str("what the demonstration achieves", 500), "name": Str("skill name", 120),
			"demo_id": Str("", 64), "skill": Str("skill id or name", 120), "index": Num("step index (negative counts from the end)", -1000, 1000),
			"note": Str("explanation", 1000), "reason": Str("", 1000), "by": Str("supervisor name", 60), "version": Num("", 1, 100000),
			"step":  {Type: "object", Additional: true, Description: "corrected step {op, target, action, value}"},
			"steps": Arr("edited steps", &Schema{Type: "object", Additional: true}), "session": Str("", 64)}),
		Timeout: 5 * time.Minute, Permission: security.PermBrowser, Idempotent: false, Handler: learnCall(d, "/v1/learn")})
}

// learnCall forwards a call to the browser service with the step's idempotency key and approval state; an
// approval_required answer becomes the registry's approval pause (never auto-approved).
func learnCall(d Deps, path string) Handler {
	return func(ctx context.Context, c *Call) (map[string]any, error) {
		if d.Browser == nil {
			return nil, errors.New("browser service not configured")
		}
		body := map[string]any{}
		for k, v := range c.Args {
			body[k] = v
		}
		if c.IdempotencyKey != "" {
			body["idempotency_key"] = c.IdempotencyKey
		}
		if c.Approved {
			body["approved"] = true
		}
		out, err := d.Browser.Do(ctx, path, body)
		var be *browser.Error
		if errors.As(err, &be) && be.Code == "approval_required" {
			return nil, &ErrApprovalRequired{Reason: be.Message}
		}
		return out, err
	}
}
