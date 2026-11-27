package agent

import "testing"

func TestStagehandDecisionRequiresObservedUniqueSafeDestination(t *testing.T) {
	v := pageView{URL: "https://lab.example/chapter", Controls: []pageControl{{Ref: "e1", Role: "link", Name: "Open guide", Href: "https://lab.example/guide"}}}
	valid := func() map[string]any {
		return map[string]any{"outcome": "proposed", "token": "opaque-once", "element": map[string]any{"name": "Open guide", "role": "link", "href": "https://lab.example/guide"}}
	}
	d, err := advisorDecision(v, valid())
	if err != nil || d.Action != "advisor_click" || d.Proposal != "opaque-once" || d.URL != "https://lab.example/guide" {
		t.Fatalf("%+v %v", d, err)
	}
	for _, change := range []func(map[string]any){
		func(m map[string]any) { m["outcome"] = "verified" },
		func(m map[string]any) { m["token"] = "" },
		func(m map[string]any) { m["element"].(map[string]any)["href"] = "https://other.example/guide" },
		func(m map[string]any) { m["element"].(map[string]any)["name"] = "Unobserved" },
		func(m map[string]any) { m["element"].(map[string]any)["role"] = "button" },
	} {
		m := valid()
		change(m)
		if _, err := advisorDecision(v, m); err == nil {
			t.Fatal("accepted ungrounded proposal")
		}
	}
	v.Controls = append(v.Controls, v.Controls[0])
	if _, err := advisorDecision(v, valid()); err == nil {
		t.Fatal("ambiguous links accepted")
	}
}
