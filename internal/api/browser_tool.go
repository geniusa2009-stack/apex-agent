package api

// Operator access to the browser THROUGH APEX. APEX holds the browser's controller lease, so a person (or the
// dashboard) steering the browser by hand goes through this route rather than around APEX. Every call runs through
// the tool registry: audited, schema-checked, and approval-gated. An action that needs approval is refused with 409;
// it is never approved here.

import (
	"errors"
	"net/http"

	"github.com/apex-agent/apex/internal/browser"
	"github.com/apex-agent/apex/internal/tools"
)

// operatorTools are the browser tools an operator may call directly. Assessment (quiz) and gate tools are excluded.
var operatorTools = map[string]func(args map[string]any) bool{
	"browser.advisor":    func(map[string]any) bool { return true },
	"browser.nav":        func(map[string]any) bool { return true },
	"browser.navigate":   func(map[string]any) bool { return true },
	"browser.observe":    func(map[string]any) bool { return true },
	"browser.history":    func(map[string]any) bool { return true },
	"browser.tabs":       func(map[string]any) bool { return true },
	"browser.links":      func(map[string]any) bool { return true },
	"browser.extract":    func(map[string]any) bool { return true },
	"browser.screenshot": func(map[string]any) bool { return true },
	"browser.visual":     func(map[string]any) bool { return true },
	"browser.learn":      func(map[string]any) bool { return true },
	// detect, read and set (verified by read-back); "submit" (enter + press a control) stays out
	"browser.editor": func(a map[string]any) bool { return a["op"] == "detect" || a["op"] == "read" || a["op"] == "set" },
}

type browserToolRequest struct {
	Tool string         `json:"tool"`
	Args map[string]any `json:"args"`
	// IdempotencyKey makes a retried operator action safe: the browser service returns the recorded result.
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

func (s *Server) browserTool(w http.ResponseWriter, r *http.Request) {
	var req browserToolRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, "invalid_request", err.Error())
		return
	}
	allow, ok := operatorTools[req.Tool]
	if req.Args == nil {
		req.Args = map[string]any{}
	}
	if !ok || !allow(req.Args) {
		writeErr(w, 403, "tool_not_allowed", "this browser tool/operation is not available to operators")
		return
	}
	key := ""
	if req.IdempotencyKey != "" {
		key = "operator:" + req.IdempotencyKey
	}
	s.browserToolExec(w, r, req.Tool, req.Args, key)
}

func toolsCall(task string, args map[string]any) *tools.Call {
	return &tools.Call{TaskID: task, Args: args}
}

// browserToolExec runs one browser tool for an operator and maps its errors onto HTTP statuses.
func (s *Server) browserToolExec(w http.ResponseWriter, r *http.Request, tool string, args map[string]any, key string) {
	out, err := s.Tools.Execute(r.Context(), tool, &tools.Call{TaskID: "operator", IdempotencyKey: key, Args: args})
	var ar *tools.ErrApprovalRequired
	var be *browser.Error
	switch {
	case errors.As(err, &ar):
		writeErr(w, 409, "approval_required", ar.Reason)
	case errors.As(err, &be):
		status := be.Status
		if status < 400 {
			status = 502
		}
		writeErr(w, status, be.Code, be.Message)
	case err != nil:
		writeErr(w, 422, "tool_failed", err.Error())
	default:
		writeJSON(w, 200, out)
	}
}
