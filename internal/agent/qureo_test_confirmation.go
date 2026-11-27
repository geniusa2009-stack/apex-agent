package agent

import (
	"context"
	"fmt"
	"github.com/apex-agent/apex/internal/qureo"
	"net/url"
	"strings"
)

// Only an explicitly authorized test-account session may simulate this acknowledgement.
// It is never stored as human mastery and cannot confirm account/settings forms.
func testConfirmationTargets(s *qureo.Session, pg map[string]any) (string, string, bool) {
	if !s.Limits.TestAccount {
		return "", "", false
	}
	u, err := url.Parse(fmt.Sprint(pg["url"]))
	if err != nil || u.Hostname() != "me-tp.qureo.education" || !strings.Contains(u.Path, "/lecture/") {
		return "", "", false
	}
	box, button := "", ""
	boxes, buttons := 0, 0
	for _, raw := range asAnySlice(pg["controls"]) {
		c := asAnyMap(raw)
		name := strings.TrimSpace(fmt.Sprint(c["name"]))
		if c["role"] == "checkbox" {
			boxes++
			if c["checked"] == true || c["disabled"] == true {
				return "", "", false
			}
			box = name
		}
		if c["role"] == "button" && name == "فهمت" && c["disabled"] == true {
			buttons++
			button = name
		}
	}
	return box, button, boxes == 1 && buttons == 1 && box != "" && box != "<nil>"
}
func (a *Agent) qureoTestConfirmation(ctx context.Context, s *qureo.Session) bool {
	if !s.Limits.TestAccount {
		return false
	}
	read, err := a.qureoCall(ctx, s, "browser.observe", map[string]any{"mode": "full"})
	if err != nil {
		return false
	}
	pg := asAnyMap(read["page"])
	box, button, ok := testConfirmationTargets(s, pg)
	if !ok {
		return false
	}
	before := fmt.Sprint(pg["url"])
	a.qureoSetStep(s, "Test-account acknowledgement: automation, not human mastery")
	_, err = a.qureoCall(ctx, s, "browser.nav", map[string]any{"op": "interact", "action": "check", "target": map[string]any{"role": "checkbox", "name": box, "exact": true}, "policy": "operator"})
	if err != nil {
		return false
	}
	read, err = a.qureoCall(ctx, s, "browser.observe", map[string]any{"mode": "full"})
	if err != nil {
		return false
	}
	pg = asAnyMap(read["page"])
	if fmt.Sprint(pg["url"]) != before {
		return false
	}
	checked, enabled := false, false
	for _, raw := range asAnySlice(pg["controls"]) {
		c := asAnyMap(raw)
		if c["role"] == "checkbox" && c["name"] == box && c["checked"] == true {
			checked = true
		}
		if c["role"] == "button" && c["name"] == button && c["disabled"] != true {
			enabled = true
		}
	}
	if !checked || !enabled {
		return false
	}
	_, err = a.qureoCall(ctx, s, "browser.nav", map[string]any{"op": "interact", "action": "click", "target": map[string]any{"role": "button", "name": button, "exact": true}, "policy": "operator"})
	if err != nil {
		return false
	}
	return a.qureoWaitForNavigation(ctx, s, before)
}
