package tools

import (
	"context"
	"encoding/json"
	"github.com/apex-agent/apex/internal/browser"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestStagehandToolSchemaAndUnavailableBrowser(t *testing.T) {
	r := NewRegistry(nil, nil, nil, nil)
	RegisterStagehand(r, Deps{})
	tool, ok := r.Get("browser.advisor")
	if !ok || tool.Timeout != 100*time.Second || tool.Idempotent {
		t.Fatal("missing bounded stateful advisor")
	}
	for _, args := range []map[string]any{
		{"op": "suggest", "objective": "open the guide"},
		{"op": "execute", "token": "proposal", "expected_text": "Saved", "timeout_ms": 5000.0},
		{"op": "status"},
	} {
		if err := tool.Input.Validate(args, ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range []map[string]any{
		{"op": "act"}, {"op": "suggest", "timeout_ms": 90001.0}, {"op": "execute", "approved": true},
	} {
		if tool.Input.Validate(args, "") == nil {
			t.Fatalf("accepted invalid input: %v", args)
		}
	}
	if _, err := tool.Handler(context.Background(), &Call{Args: map[string]any{"op": "status"}}); err == nil {
		t.Fatal("missing browser must not fabricate availability")
	}
}

// This is an HTTP contract test with a mock browser service, not evidence of model quality.
func TestStagehandToolForwardsGroundedProposalAndPostcondition(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/lease" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path != "/v1/advisor" {
			t.Errorf("wrong path %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"outcome":"verified","verified":true}`))
	}))
	defer server.Close()
	r := NewRegistry(nil, nil, nil, nil)
	RegisterStagehand(r, Deps{Browser: browser.New(server.URL)})
	tool, _ := r.Get("browser.advisor")
	result, err := tool.Handler(context.Background(), &Call{IdempotencyKey: "test-once", Args: map[string]any{"op": "execute", "token": "proposal-once", "expected_url": "https://lab.example/guide"}})
	if err != nil || result["verified"] != true || got["token"] != "proposal-once" || got["expected_url"] != "https://lab.example/guide" || got["idempotency_key"] != "test-once" {
		t.Fatalf("result=%v request=%v error=%v", result, got, err)
	}
}
