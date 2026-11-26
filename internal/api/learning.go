package api

// Learning Studio API: the supervisor's view of, and control over, what APEX learns from demonstrations. Reads are
// served directly; every change goes through the tool registry (audited) as the "supervisor".

import (
	"net/http"
)

func (s *Server) learningState(w http.ResponseWriter, r *http.Request) {
	out, err := s.Tools.Execute(r.Context(), "browser.learn", toolsCall("learning", map[string]any{"op": "state"}))
	if err != nil {
		writeErr(w, 503, "browser_unavailable", err.Error())
		return
	}
	if r.URL.Query().Get("memory") == "1" {
		if mem, err := s.Tools.Execute(r.Context(), "browser.learn", toolsCall("learning", map[string]any{"op": "memory"})); err == nil {
			out["memory"] = mem
		}
	}
	writeJSON(w, 200, out)
}

func (s *Server) learningOp(w http.ResponseWriter, r *http.Request) {
	var args map[string]any
	if err := decode(r, &args); err != nil {
		writeErr(w, 400, "invalid_request", err.Error())
		return
	}
	if args["by"] == nil {
		args["by"] = "operator"
	}
	// same path as the operator browser route: audited, schema-checked, approvals never auto-approved
	r2 := r.Clone(r.Context())
	s.browserToolExec(w, r2, "browser.learn", args, "")
}
