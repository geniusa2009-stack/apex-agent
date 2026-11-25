// Package qureoadapter is an EXAMPLE integration adapter showing how a host application
// (such as QUREO) can embed APEX through its public API only. It contains no QUREO-specific
// logic and does not touch the QUREO repository: the host supplies its own HostRequest values
// and maps HostResult back into its UI/data model.
package qureoadapter

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/apex-agent/apex/pkg/apexclient"
)

// HostRequest is what a host app sends (its own user/session ids stay on the host side).
type HostRequest struct {
	HostRequestID string // host-side correlation id (never sent to APEX)
	Text          string // natural language, Arabic or English
	Lang          string // "ar" | "en" | "" (auto)
}

// HostResult is what the host renders.
type HostResult struct {
	HostRequestID  string
	TaskID         string
	State          string // completed | failed | cancelled | paused
	Answer         string // markdown
	Tested         bool   // true only when code was actually executed and verified
	NeedsApproval  bool
	ApprovalReason string
	Sources        []Source
}

// Source is a research citation.
type Source struct {
	URL         string `json:"url"`
	Title       string `json:"title"`
	Official    bool   `json:"official"`
	RetrievedAt string `json:"retrieved_at"`
}

// Approver lets the host ask its own user before APEX performs an irreversible action.
type Approver func(ctx context.Context, taskID, reason string) (bool, error)

// Adapter bridges a host app to APEX.
type Adapter struct {
	Client  *apexclient.Client
	Approve Approver
	Timeout time.Duration
}

// Ask submits a request and returns the final result, routing approval requests to the host.
func (a *Adapter) Ask(ctx context.Context, req HostRequest) (*HostResult, error) {
	if a.Client == nil {
		return nil, errors.New("apex client not configured")
	}
	timeout := a.Timeout
	if timeout == 0 {
		timeout = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	t, err := a.Client.Submit(ctx, req.Text, req.Lang)
	if err != nil {
		return nil, err
	}
	for {
		t, err = a.Client.WaitFor(ctx, t.ID, 500*time.Millisecond)
		if err != nil {
			return nil, err
		}
		if t.State == "paused" && a.Approve != nil && len(t.StateReason) > 0 && hasPrefix(t.StateReason, "awaiting approval") {
			ok, err := a.Approve(ctx, t.ID, t.StateReason)
			if err != nil {
				return nil, err
			}
			if ok {
				err = a.Client.Approve(ctx, t.ID)
			} else {
				err = a.Client.Reject(ctx, t.ID)
			}
			if err != nil {
				return nil, err
			}
			continue
		}
		return toHost(req.HostRequestID, t), nil
	}
}

func hasPrefix(s, p string) bool { return len(s) >= len(p) && s[:len(p)] == p }

func toHost(hostID string, t *apexclient.Task) *HostResult {
	r := &HostResult{HostRequestID: hostID, TaskID: t.ID, State: t.State, Answer: t.Result}
	var meta struct {
		Tested  bool     `json:"tested"`
		Sources []Source `json:"sources"`
	}
	_ = json.Unmarshal(t.ResultMeta, &meta)
	r.Tested, r.Sources = meta.Tested, meta.Sources
	if t.State == "paused" && hasPrefix(t.StateReason, "awaiting approval") {
		r.NeedsApproval, r.ApprovalReason = true, t.StateReason
	}
	return r
}
