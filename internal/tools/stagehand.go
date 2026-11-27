package tools

import (
	"github.com/apex-agent/apex/internal/security"
	"time"
)

// RegisterStagehand adds opt-in, grounded navigation advice. Suggestion never performs a live action.
func RegisterStagehand(r *Registry, d Deps) {
	r.Register(&Tool{Name: "browser.advisor", Description: "Experimental Stagehand observer: status, suggest a permitted visible control, or execute a single-use proposal with an explicit intended outcome. Disabled by default. Does not handle credentials or assessments.",
		Input: Obj([]string{"op"}, map[string]*Schema{
			"op":        Enum("operation", "status", "suggest", "execute"),
			"objective": Str("navigation objective, no secrets", 1000), "session": Str("", 64),
			"token": Str("single-use proposal", 64), "expected_url": Str("exact destination", 2000), "expected_text": Str("new visible success indicator", 300),
			"timeout_ms": Num("operation deadline", 100, 90000),
		}), Timeout: 100 * time.Second, Permission: security.PermBrowser, Idempotent: false, Handler: learnCall(d, "/v1/advisor")})
}
