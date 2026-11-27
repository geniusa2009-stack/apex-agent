package agent

import (
	"context"
	"errors"
	"net/url"
	"os"
	"time"
)

// Stagehand is an opt-in fallback for ambiguous navigation. It proposes, APEX executes with a destination
// postcondition, and the regular autopilot still verifies the overall objective. No provider may mark a task done.
func (ap *autopilot) decideStagehand(ctx context.Context, v pageView) *decision {
	if os.Getenv("APEX_NAV_ADVISOR") != "stagehand" {
		return nil
	}
	goal := ap.objective
	if g := ap.currentGoal(); g != nil {
		goal += "\nCurrent sub-goal: " + g.Text
	}
	if len(goal) > 1000 {
		goal = goal[:1000]
	}
	reserved, release := reserveBeforeDeadline(ctx, 20*time.Second)
	defer release()
	callCtx, cancel := context.WithTimeout(reserved, 70*time.Second)
	defer cancel()
	out, err := ap.exec(callCtx, "browser.advisor", map[string]any{"op": "suggest", "objective": goal, "timeout_ms": 60000.0}, "")
	if err != nil {
		return nil
	} // existing bounded model fallback remains available
	if m, ok := out["metrics"].(map[string]any); ok {
		if n, ok := m["calls"].(float64); ok {
			ap.llmCalls += int(n)
		}
	}
	d, err := advisorDecision(v, out)
	if err != nil || ap.tried[v.URL+"|click|"+d.Control.Name+"|"+d.Control.Row] > 0 {
		return nil
	}
	return d
}

func advisorDecision(v pageView, out map[string]any) (*decision, error) {
	if out["outcome"] != "proposed" {
		return nil, errors.New("no unique grounded proposal")
	}
	token, _ := out["token"].(string)
	el, _ := out["element"].(map[string]any)
	name, _ := el["name"].(string)
	href, _ := el["href"].(string)
	destination, err := url.Parse(href)
	here, e := url.Parse(v.URL)
	if err != nil || e != nil || destination.Host != here.Host || (destination.Scheme != "http" && destination.Scheme != "https") || href == v.URL || el["role"] != "link" || token == "" {
		return nil, errors.New("advisor fallback requires an observed same-host navigation link")
	}
	var match *pageControl
	for i := range v.Controls {
		c := &v.Controls[i]
		if c.Role == "link" && c.Name == name && c.Href == href && !c.Disabled {
			if match != nil {
				return nil, errors.New("ambiguous observed proposal")
			}
			match = c
		}
	}
	if match == nil {
		return nil, errors.New("proposal not in latest autopilot observation")
	}
	return &decision{Action: "advisor_click", Control: match, Ref: match.Ref, URL: href, Proposal: token, Reason: "Stagehand selected an observed link; exact destination must verify", Level: "stagehand"}, nil
}
