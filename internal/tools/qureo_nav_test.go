package tools

import (
	"errors"
	"testing"

	"github.com/apex-agent/apex/internal/browser"
)

// Only failures caused by where the run control is (covered, off-screen, not found yet, slow) are handed to the
// navigation engine; refusals and approval requirements are never retried around.
func TestRunControlUnreachableClassification(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{&browser.Error{Code: "not_found"}, true},
		{&browser.Error{Code: "timeout"}, true},
		{errors.New("element <div class=overlay> intercepts pointer events"), true},
		{errors.New("element is outside of the viewport"), true},
		{&browser.Error{Code: "approval_required"}, false},
		{&browser.Error{Code: "controller_locked"}, false},
		{&browser.Error{Code: "credentials_refused"}, false},
	}
	for _, c := range cases {
		if got := runControlUnreachable(c.err); got != c.want {
			t.Errorf("%v → %v, want %v", c.err, got, c.want)
		}
	}
}
