package tests

import (
	"context"
	"testing"
	"time"

	"github.com/apex-agent/apex/internal/agent"
	"github.com/apex-agent/apex/internal/providers"
	"github.com/apex-agent/apex/pkg/apexclient"
)

// A host using the Go SDK can tell "waiting on provider X" apart from plain "running".
func TestGoClientSeesWaitingActivity(t *testing.T) {
	slow := coder(providers.MockStep{Text: "never", Delay: time.Hour})
	e := newEnv(t, envOpts{providers: []providers.Provider{slow},
		routerOpt: &providers.RouterOptions{MaxRetries: 0, CallTimeout: 2 * time.Second, BaseBackoff: time.Millisecond},
		agentOpt:  &agent.Options{Workers: 1, MaxRetries: 0}})
	c := apexclient.New(e.http.URL, "")
	ctx := context.Background()
	task, err := c.Submit(ctx, "Write a Python function that checks if a number is prime", "")
	if err != nil {
		t.Fatal(err)
	}
	var got *apexclient.Task
	for i := 0; i < 60; i++ {
		got, err = c.Get(ctx, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.DisplayState == "waiting" && got.Activity != nil && got.Activity.Provider == "mockllm" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if got.DisplayState != "waiting" || got.Activity == nil || got.Activity.Provider != "mockllm" || got.Activity.Since == "" || got.DeadlineAt == "" {
		t.Fatalf("SDK did not expose waiting activity: state=%s display=%s activity=%+v deadline=%q", got.State, got.DisplayState, got.Activity, got.DeadlineAt)
	}
	_ = c.Cancel(ctx, task.ID)
}
