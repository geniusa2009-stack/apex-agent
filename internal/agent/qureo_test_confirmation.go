package agent

import (
	"context"
	"fmt"
	"github.com/apex-agent/apex/internal/qureo"
	"net/url"
	"strings"
)

// Explicit test-account acknowledgement only; never human mastery or account forms.
// Return only unchecked controls, preserving every checkbox already checked.
func testConfirmationTargets(s *qureo.Session, pg map[string]any) ([]string, string, bool) {
	if !s.Limits.TestAccount {
		return nil, "", false
	}
	u, err := url.Parse(fmt.Sprint(pg["url"]))
	if err != nil || u.Hostname() != "me-tp.qureo.education" || !strings.Contains(u.Path, "/lecture/") {
		return nil, "", false
	}
	var pending []string
	boxes, buttons := 0, 0
	button := ""
	seen := map[string]bool{}
	for _, raw := range asAnySlice(pg["controls"]) {
		c := asAnyMap(raw)
		name := strings.TrimSpace(fmt.Sprint(c["name"]))
		if c["role"] == "checkbox" {
			boxes++
			if name == "" || name == "<nil>" || seen[name] {
				return nil, "", false
			}
			seen[name] = true
			if c["checked"] != true {
				if c["disabled"] == true {
					return nil, "", false
				}
				pending = append(pending, name)
			}
		}
		if c["role"] == "button" && name == "فهمت" {
			buttons++
			button = name
		}
	}
	return pending, button, boxes > 0 && boxes <= 12 && buttons == 1
}
func (a *Agent) qureoTestConfirmation(ctx context.Context, s *qureo.Session) bool {
	if !s.Limits.TestAccount {
		return false
	}
	observe := func() (map[string]any, error) {
		r, e := a.qureoCall(ctx, s, "browser.observe", map[string]any{"mode": "full"})
		return asAnyMap(r["page"]), e
	}
	pg, err := observe()
	if err != nil {
		return false
	}
	pending, button, ok := testConfirmationTargets(s, pg)
	if !ok {
		return false
	}
	before := fmt.Sprint(pg["url"])
	a.qureoSetStep(s, "Test-account checklist: verify all items, preserve checked controls; not human mastery")
	for _, name := range pending {
		pg, err = observe()
		if err != nil || fmt.Sprint(pg["url"]) != before {
			return false
		}
		current, _, valid := testConfirmationTargets(s, pg)
		if !valid {
			return false
		}
		needed := false
		for _, n := range current {
			if n == name {
				needed = true
			}
		}
		if !needed {
			continue
		}
		action, target := "check", map[string]any{"role": "checkbox", "name": name, "exact": true}
		if desc, e := a.qureoCall(ctx, s, "browser.nav", map[string]any{"op": "describe", "target": target}); e == nil && checkboxHasVisibleLabel(desc, name) {
			action, target = "click", map[string]any{"text": name, "exact": true}
		}
		_, err = a.qureoCall(ctx, s, "browser.nav", map[string]any{"op": "interact", "action": action, "target": target, "policy": "operator"})
		if err != nil {
			return false
		}
		pg, err = observe()
		if err != nil || fmt.Sprint(pg["url"]) != before {
			return false
		}
		remaining, _, valid := testConfirmationTargets(s, pg)
		if !valid {
			return false
		}
		for _, n := range remaining {
			if n == name {
				return false
			}
		}
	}
	pg, err = observe()
	if err != nil || fmt.Sprint(pg["url"]) != before {
		return false
	}
	remaining, _, valid := testConfirmationTargets(s, pg)
	if !valid || len(remaining) > 0 {
		return false
	}
	enabled := false
	for _, raw := range asAnySlice(pg["controls"]) {
		c := asAnyMap(raw)
		if c["role"] == "button" && c["name"] == button && c["disabled"] != true {
			enabled = true
		}
	}
	if !enabled {
		return false
	}
	_, err = a.qureoCall(ctx, s, "browser.nav", map[string]any{"op": "interact", "action": "click", "target": map[string]any{"role": "button", "name": button, "exact": true}, "policy": "operator"})
	if err != nil {
		return false
	}
	if after, e := observe(); e == nil && testConfirmationCompleted(before, after) {
		return true
	}
	if a.qureoWaitForNavigation(ctx, s, before) {
		return true
	}
	after, e := observe()
	return e == nil && testConfirmationCompleted(before, after)
}

// Ground label clicks in one observed hidden input and its associated label.
func checkboxHasVisibleLabel(desc map[string]any, name string) bool {
	matches := asAnySlice(desc["matches"])
	if len(matches) != 1 {
		return false
	}
	el := asAnyMap(matches[0])
	attrs := asAnyMap(el["attrs"])
	if el["tag"] != "input" || el["display"] != "none" || attrs["label"] != name {
		return false
	}
	for _, raw := range asAnySlice(el["chain"]) {
		if strings.HasPrefix(fmt.Sprint(raw), "label") {
			return true
		}
	}
	return false
}

// Acknowledgement can complete in-place and reveal a next-lesson dialog.
func testConfirmationCompleted(before string, pg map[string]any) bool {
	if fmt.Sprint(pg["url"]) != before {
		return false
	}
	boxes := 0
	done := false
	for _, raw := range asAnySlice(pg["controls"]) {
		c := asAnyMap(raw)
		if c["role"] == "checkbox" {
			boxes++
			if c["checked"] != true {
				return false
			}
		}
		if c["role"] == "button" && c["name"] == "فهمت" {
			return false
		}
		if c["role"] == "button" && c["name"] == "تم" && c["disabled"] == true {
			done = true
		}
	}
	return boxes > 0 && done
}
