package agent

import (
	"context"
	"fmt"
	"github.com/apex-agent/apex/internal/qureo"
	"net/url"
	"regexp"
	"time"
)

var learnedForwardLabel = regexp.MustCompile(`(?i)(الدرس التالي|الفصل التالي|next lesson|next chapter)`)

func matchesSkillPath(patterns any, path string) bool {
	for _, raw := range asAnySlice(patterns) {
		if re, e := regexp.Compile(fmt.Sprint(raw)); e == nil && re.MatchString(path) {
			return true
		}
	}
	return false
}

// Select only a verified, approved single-action forward skill grounded in this
// page's dialog. No answers, arbitrary scripts, or backward/account controls.
func selectDialogForwardSkill(pg, mem map[string]any) map[string]any {
	u, e := url.Parse(fmt.Sprint(pg["url"]))
	if e != nil {
		return nil
	}
	var best map[string]any
	bestConfidence := 0.0
	for _, raw := range asAnySlice(mem["skills"]) {
		sk := asAnyMap(raw)
		confidence, _ := sk["effective_confidence"].(float64)
		runs, _ := sk["verified_runs"].(float64)
		if sk["status"] != "active" || runs < 1 || confidence < 0.5 || sk["site"] != u.Scheme+"://"+u.Host {
			continue
		}
		steps := asAnySlice(sk["steps"])
		if len(steps) != 1 {
			continue
		}
		st := asAnyMap(steps[0])
		pre := asAnyMap(st["pre"])
		post := asAnyMap(st["post"])
		target := asAnyMap(st["target"])
		if st["op"] != "interact" || st["action"] != "click" || pre["region"] != "dialog" || post["kind"] != "navigate" || !matchesSkillPath(pre["paths"], u.Path) {
			continue
		}
		label, _ := target["text"].(string)
		if label == "" {
			label, _ = target["name"].(string)
		}
		if !learnedForwardLabel.MatchString(label) {
			continue
		}
		grounded := false
		for _, c := range asAnySlice(pg["controls"]) {
			ctrl := asAnyMap(c)
			if ctrl["region"] == "dialog" && ctrl["name"] == label && ctrl["disabled"] != true {
				grounded = true
			}
		}
		if grounded && confidence > bestConfidence {
			best, bestConfidence = sk, confidence
		}
	}
	return best
}
func (a *Agent) qureoTryLearnedForward(ctx context.Context, s *qureo.Session, pg map[string]any) bool {
	if _, ok := a.tools.Get("browser.learn"); !ok {
		return false
	}
	hasForwardDialog := false
	for _, raw := range asAnySlice(pg["controls"]) {
		c := asAnyMap(raw)
		if c["region"] == "dialog" && c["disabled"] != true && learnedForwardLabel.MatchString(fmt.Sprint(c["name"])) {
			hasForwardDialog = true
		}
	}
	if !hasForwardDialog {
		return false
	}
	opctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	mem, err := a.qureoCall(opctx, s, "browser.learn", map[string]any{"op": "memory"})
	if err != nil {
		return false
	}
	sk := selectDialogForwardSkill(pg, mem)
	if sk == nil {
		return false
	}
	st := asAnyMap(asAnySlice(sk["steps"])[0])
	target := asAnyMap(st["target"])
	label, _ := target["text"].(string)
	if label == "" {
		label, _ = target["name"].(string)
	}
	expected := ""
	for _, raw := range asAnySlice(pg["controls"]) {
		c := asAnyMap(raw)
		if c["role"] == "link" && c["name"] == label {
			href, _ := c["href"].(string)
			if href != "" {
				if expected != "" && expected != href {
					return false
				}
				expected = href
			}
		}
	}
	id := fmt.Sprint(sk["id"])
	a.qureoSetStep(s, "Reusing verified navigation skill: "+fmt.Sprint(sk["name"]))
	out, err := a.qureoCall(opctx, s, "browser.learn", map[string]any{"op": "run", "skill": id})
	if err == nil && out["verdict"] == "verified" {
		obs, e := a.qureoCall(opctx, s, "browser.observe", map[string]any{"mode": "compact"})
		after := fmt.Sprint(asAnyMap(obs["page"])["url"])
		u, e2 := url.Parse(after)
		before, _ := url.Parse(fmt.Sprint(pg["url"]))
		steps := asAnySlice(sk["steps"])
		post := asAnyMap(asAnyMap(steps[0])["post"])
		if e == nil && e2 == nil && before != nil && u.Host == before.Host && u.Scheme == before.Scheme && after != before.String() && (expected == "" || after == expected) && matchesSkillPath(post["paths"], u.Path) {
			a.publish("qureo.session", "", map[string]any{"event": "learned_skill_reused", "skill": id, "url_after": after, "verified": true})
			return true
		}
	}
	// A response may be delayed after clicking. Preserve unknown outcomes rather
	// than immediately clicking a background control and duplicating navigation.
	a.StopQureoSession("learned navigation outcome not independently verified; inspect before any repeated click")
	return true
}
