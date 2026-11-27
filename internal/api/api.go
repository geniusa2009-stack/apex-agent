// Package api exposes the versioned REST + WebSocket interface (see docs/API.md).
package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/apex-agent/apex/internal/agent"
	"github.com/apex-agent/apex/internal/browser"
	"github.com/apex-agent/apex/internal/events"
	"github.com/apex-agent/apex/internal/memory"
	"github.com/apex-agent/apex/internal/metrics"
	"github.com/apex-agent/apex/internal/providers"
	"github.com/apex-agent/apex/internal/qureo"
	"github.com/apex-agent/apex/internal/semantic"
	"github.com/apex-agent/apex/internal/tools"
	"github.com/apex-agent/apex/internal/workspace"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Version is the API/service version.
const Version = "0.1.0"

// Server holds API dependencies.
type Server struct {
	Agent          *agent.Agent
	Store          *memory.Store
	Router         *providers.Router
	Tools          *tools.Registry
	Browser        *browser.Client
	Metrics        *metrics.Registry
	Bus            *events.Bus
	Log            *slog.Logger
	Token          string
	AllowedOrigins []string
	DashboardDir   string
	ChatWait       time.Duration
	Started        time.Time
	Runtimes       func(ctx context.Context) (map[string]any, error)
	Retriever      *semantic.Retriever
	MinFreeDiskMB  int64
}

// ErrorBody is the consistent error envelope.
type ErrorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	var b ErrorBody
	b.Error.Code, b.Error.Message = code, msg
	writeJSON(w, status, b)
}

// Handler builds the HTTP handler with middleware.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/chat", s.chat)
	mux.HandleFunc("POST /api/v1/tasks", s.createTask)
	mux.HandleFunc("GET /api/v1/tasks", s.listTasks)
	mux.HandleFunc("GET /api/v1/tasks/{id}", s.getTask)
	mux.HandleFunc("POST /api/v1/tasks/{id}/pause", s.taskAction("pause"))
	mux.HandleFunc("POST /api/v1/tasks/{id}/resume", s.taskAction("resume"))
	mux.HandleFunc("POST /api/v1/tasks/{id}/cancel", s.taskAction("cancel"))
	mux.HandleFunc("POST /api/v1/tasks/{id}/approve", s.taskAction("approve"))
	mux.HandleFunc("POST /api/v1/tasks/{id}/reject", s.taskAction("reject"))
	mux.HandleFunc("POST /api/v1/stop", s.globalStop)
	mux.HandleFunc("POST /api/v1/start", s.globalStart)
	mux.HandleFunc("GET /api/v1/providers", s.providers)
	mux.HandleFunc("POST /api/v1/providers/{name}/enable", s.providerToggle(true))
	mux.HandleFunc("POST /api/v1/providers/{name}/disable", s.providerToggle(false))
	mux.HandleFunc("POST /api/v1/pause", s.globalPause)
	mux.HandleFunc("POST /api/v1/resume", s.globalResume)
	mux.HandleFunc("POST /api/v1/browser/disconnect", s.browserControl("disconnect"))
	mux.HandleFunc("POST /api/v1/browser/reconnect", s.browserControl("reconnect"))
	mux.HandleFunc("GET /api/v1/insights", s.insights)
	mux.HandleFunc("POST /api/v1/workspace/rollback/{id}", s.workspaceRollback)
	mux.HandleFunc("GET /api/v1/resources", s.resources)
	mux.HandleFunc("GET /api/v1/health", s.health)
	mux.HandleFunc("GET /api/v1/metrics", s.metrics)
	mux.HandleFunc("GET /api/v1/tools", s.listTools)
	mux.HandleFunc("POST /api/v1/qureo/session/start", s.qureoStart)
	mux.HandleFunc("POST /api/v1/qureo/session/stop", s.qureoStop)
	mux.HandleFunc("GET /api/v1/qureo/session", s.qureoSession)
	mux.HandleFunc("GET /api/v1/browser/activity", s.browserActivity)
	mux.HandleFunc("GET /api/v1/browser/navigation", s.browserNavigation)
	mux.HandleFunc("POST /api/v1/browser/tool", s.browserTool)
	mux.HandleFunc("GET /api/v1/learning", s.learningState)
	mux.HandleFunc("POST /api/v1/learning", s.learningOp)
	mux.HandleFunc("GET /api/v1/qureo/doctrine", s.qureoDoctrine)
	mux.HandleFunc("GET /api/v1/memory/search", s.memorySearch)
	mux.HandleFunc("GET /api/v1/memory/solutions", s.listSolutions)
	mux.HandleFunc("GET /api/v1/memory/solutions/{id}", s.getSolution)
	mux.HandleFunc("PATCH /api/v1/memory/solutions/{id}", s.patchSolution)
	mux.HandleFunc("DELETE /api/v1/memory/solutions/{id}", s.deleteSolution)
	mux.HandleFunc("GET /api/v1/memory/knowledge/{id}", s.getKnowledge)
	mux.HandleFunc("DELETE /api/v1/memory/knowledge/{id}", s.deleteKnowledge)
	mux.HandleFunc("GET /api/v1/memory/learning", s.listLearning)
	mux.HandleFunc("PUT /api/v1/memory/learning", s.putLearning)
	mux.HandleFunc("GET /api/v1/browser", s.browserStatus)
	mux.HandleFunc("GET /api/v1/audit", s.audit)
	mux.HandleFunc("GET /api/v1/tool-executions", s.toolExecutions)
	mux.HandleFunc("GET /api/v1/events", s.ws)
	mux.HandleFunc("GET /api/v1/openapi.json", s.openapi)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { writeErr(w, 404, "not_found", "unknown endpoint") })
	mux.Handle("/", s.dashboard())
	return s.middleware(mux)
}

func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		defer func() {
			if rec := recover(); rec != nil {
				s.Log.Error("handler panic", "path", r.URL.Path, "panic", rec)
				writeErr(w, 500, "internal", "internal error")
			}
		}()
		if !hostAllowed(r.Host) {
			// DNS-rebinding protection: only loopback host names may address this local service.
			writeErr(w, 421, "forbidden_host", "requests must address the service by a loopback host name")
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			origin := r.Header.Get("Origin")
			if origin != "" {
				if !s.originAllowed(origin) {
					writeErr(w, 403, "forbidden_origin", "origin not allowed")
					return
				}
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, PUT, DELETE, OPTIONS")
			}
			if r.Method == http.MethodOptions {
				w.WriteHeader(204)
				return
			}
			if !s.authorized(r) {
				writeErr(w, 401, "unauthorized", "missing or invalid bearer token")
				return
			}
			// State-changing requests must be JSON: browsers cannot send cross-origin JSON without a CORS preflight.
			if r.Method != http.MethodGet && r.ContentLength != 0 && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
				writeErr(w, 415, "unsupported_media_type", "Content-Type must be application/json")
				return
			}
		}
		rw := &statusWriter{ResponseWriter: w, status: 200}
		next.ServeHTTP(rw, r)
		if strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/v1/events" {
			s.Metrics.Observe("api."+r.Method, float64(time.Since(start).Microseconds())/1000, rw.status < 500, nil)
			s.Log.Debug("request", "method", r.Method, "path", r.URL.Path, "status", rw.status, "ms", time.Since(start).Milliseconds())
		}
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) { w.status = code; w.ResponseWriter.WriteHeader(code) }

// Unwrap lets http.ResponseController reach the underlying writer (needed for WebSocket hijacking).
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// hostAllowed accepts loopback host names (with any port) and any extra hosts listed in APEX_ALLOWED_HOSTS.
func hostAllowed(host string) bool {
	h := host
	if i := strings.LastIndex(h, ":"); i >= 0 && !strings.HasSuffix(h, "]") {
		h = h[:i]
	}
	h = strings.Trim(strings.ToLower(h), "[]")
	switch h {
	case "127.0.0.1", "localhost", "::1", "":
		return true
	}
	for _, extra := range strings.Split(os.Getenv("APEX_ALLOWED_HOSTS"), ",") {
		if extra = strings.TrimSpace(strings.ToLower(extra)); extra != "" && extra == h {
			return true
		}
	}
	return false
}

func (s *Server) originAllowed(origin string) bool {
	for _, o := range s.AllowedOrigins {
		if o == "*" || strings.EqualFold(o, origin) {
			return true
		}
	}
	return false
}

func (s *Server) authorized(r *http.Request) bool {
	if s.Token == "" {
		return true
	}
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if got == "" {
		got = r.URL.Query().Get("token") // WebSocket clients cannot set headers in browsers
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.Token)) == 1
}

func decode(r *http.Request, v any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		return err
	}
	if len(body) == 0 {
		return errors.New("request body is required")
	}
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// ---------------- Tasks & chat ----------------

type taskRequest struct {
	Message  string `json:"message"`
	Goal     string `json:"goal"`
	Lang     string `json:"lang"`
	Wait     *bool  `json:"wait"`
	TimeoutS int    `json:"timeout_s"`
}

func (req *taskRequest) validate() error {
	text := req.Message
	if text == "" {
		text = req.Goal
	}
	if strings.TrimSpace(text) == "" {
		return errors.New("message (or goal) is required")
	}
	if utf8.RuneCountInString(text) > 100_000 {
		return errors.New("message exceeds 100000 characters")
	}
	if req.Lang != "" && req.Lang != "ar" && req.Lang != "en" && req.Lang != "auto" {
		return errors.New("lang must be one of: ar, en, auto")
	}
	if req.TimeoutS < 0 || req.TimeoutS > 900 {
		return errors.New("timeout_s must be between 0 and 900")
	}
	return nil
}

// TaskView is the API representation of a task.
type TaskView struct {
	*memory.Task
	// DisplayState refines "running" into waiting/retrying while a model call or retry is in progress.
	DisplayState string                `json:"display_state"`
	Activity     *agent.Activity       `json:"activity,omitempty"`
	Steps        []*memory.Step        `json:"steps,omitempty"`
	Observations []*memory.Observation `json:"observations,omitempty"`
	// Mode is "qureo" for QUREO-mode tasks; Qureo carries their live stages, status and evidence.
	Mode  string           `json:"mode,omitempty"`
	Qureo *agent.QureoView `json:"qureo,omitempty"`
}

func (s *Server) view(ctx context.Context, t *memory.Task, detail bool) *TaskView {
	v := &TaskView{Task: t, DisplayState: t.State}
	if act := s.Agent.Activity(t.ID); act != nil {
		v.Activity = act
		if act.Phase == "waiting" || act.Phase == "retrying" {
			v.DisplayState = act.Phase
		}
	}
	if t.State == memory.StateResuming || t.State == memory.StateQueued {
		v.DisplayState = "waiting"
	}
	if q := agent.QureoProgress(t, v.Activity); q != nil {
		v.Mode, v.Qureo = "qureo", q
	}
	if detail {
		v.Steps, _ = s.Store.ListSteps(ctx, t.ID)
		v.Observations, _ = s.Store.ListObservations(ctx, t.ID, 300)
	}
	return v
}

func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	var req taskRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, "invalid_request", err.Error())
		return
	}
	if err := req.validate(); err != nil {
		writeErr(w, 422, "validation_failed", err.Error())
		return
	}
	text := req.Message
	if text == "" {
		text = req.Goal
	}
	t, err := s.Agent.Submit(r.Context(), text, req.Lang, "chat")
	if errors.Is(err, agent.ErrQueueFull) {
		writeErr(w, 503, "queue_full", err.Error())
		return
	}
	if err != nil {
		writeErr(w, 500, "submit_failed", err.Error())
		return
	}
	if req.Wait != nil && !*req.Wait {
		writeJSON(w, 202, s.view(r.Context(), t, false))
		return
	}
	wait := s.ChatWait
	if req.TimeoutS > 0 {
		wait = time.Duration(req.TimeoutS) * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), wait)
	defer cancel()
	final, err := s.Agent.Wait(ctx, t.ID)
	if final == nil {
		writeErr(w, 500, "wait_failed", "task lookup failed")
		return
	}
	status := 200
	if err != nil || !memory.Terminal(final.State) && final.State != memory.StatePaused {
		status = 202 // still running; poll GET /api/v1/tasks/{id}
	}
	writeJSON(w, status, s.view(r.Context(), final, true))
}

func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	var req taskRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, "invalid_request", err.Error())
		return
	}
	if err := req.validate(); err != nil {
		writeErr(w, 422, "validation_failed", err.Error())
		return
	}
	text := req.Goal
	if text == "" {
		text = req.Message
	}
	t, err := s.Agent.Submit(r.Context(), text, req.Lang, "api")
	if errors.Is(err, agent.ErrQueueFull) {
		writeErr(w, 503, "queue_full", err.Error())
		return
	}
	if err != nil {
		writeErr(w, 500, "submit_failed", err.Error())
		return
	}
	writeJSON(w, 201, s.view(r.Context(), t, false))
}

func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	state := r.URL.Query().Get("state")
	for _, st := range strings.Split(state, ",") {
		if st != "" && !validState(st) {
			writeErr(w, 422, "validation_failed", "unknown state "+st)
			return
		}
	}
	ts, err := s.Store.ListTasks(r.Context(), state, limit)
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	views := make([]*TaskView, 0, len(ts))
	for _, t := range ts {
		views = append(views, s.view(r.Context(), t, false))
	}
	writeJSON(w, 200, map[string]any{"tasks": views})
}

func validState(s string) bool {
	switch s {
	case memory.StateQueued, memory.StateRunning, memory.StatePaused, memory.StateResuming, memory.StateCompleted, memory.StateFailed, memory.StateCancelled:
		return true
	}
	return false
}

func (s *Server) getTask(w http.ResponseWriter, r *http.Request) {
	t, err := s.Store.GetTask(r.Context(), r.PathValue("id"))
	if errors.Is(err, memory.ErrNotFound) {
		writeErr(w, 404, "not_found", "task not found")
		return
	} else if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	writeJSON(w, 200, s.view(r.Context(), t, true))
}

func (s *Server) taskAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		var t *memory.Task
		var err error
		switch action {
		case "pause":
			t, err = s.Agent.Pause(r.Context(), id, "")
		case "resume":
			t, err = s.Agent.Resume(r.Context(), id)
		case "cancel":
			t, err = s.Agent.Cancel(r.Context(), id)
		case "approve":
			t, err = s.Agent.Approve(r.Context(), id, true)
		case "reject":
			t, err = s.Agent.Approve(r.Context(), id, false)
		}
		switch {
		case errors.Is(err, memory.ErrNotFound):
			writeErr(w, 404, "not_found", "task not found")
		case errors.Is(err, agent.ErrInvalidTransition):
			writeErr(w, 409, "invalid_transition", err.Error()+" (current state: "+t.State+")")
		case err != nil:
			writeErr(w, 500, "action_failed", err.Error())
		default:
			if fresh, e := s.Store.GetTask(r.Context(), id); e == nil {
				t = fresh
			}
			writeJSON(w, 200, s.view(r.Context(), t, false))
		}
	}
}

func (s *Server) globalStop(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.Agent.EmergencyStop(r.Context()))
}

func (s *Server) globalStart(w http.ResponseWriter, r *http.Request) {
	if err := s.Agent.Release(r.Context()); err != nil {
		writeErr(w, 500, "start_failed", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"stopped": false})
}

// ---------------- Status ----------------

func (s *Server) providers(w http.ResponseWriter, r *http.Request) {
	hist, _ := s.Store.ProviderHealthHistory(r.Context(), 50)
	writeJSON(w, 200, map[string]any{"providers": s.Router.Statuses(), "history": hist, "any_available": s.Router.AnyAvailable()})
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	dbOK := s.Store.DB().PingContext(ctx) == nil
	bh, berr := s.Browser.Health(ctx)
	status := "ok"
	free := s.Store.DiskFreeMB()
	reasons := []string{}
	if !dbOK {
		reasons = append(reasons, "database_unreachable")
	}
	if free >= 0 && free < 512 {
		reasons = append(reasons, "low_disk")
	}
	if len(reasons) > 0 {
		status = "degraded"
	}
	out := map[string]any{
		"status": status, "degraded_reasons": reasons, "version": Version, "uptime_s": int(time.Since(s.Started).Seconds()), "go": runtime.Version(),
		"database": map[string]any{"ok": dbOK, "disk_free_mb": free, "last_write_error": s.Store.LastError()}, "browser": bh, "browser_ok": berr == nil && bh["connected"] == true,
		"providers_available": s.Router.AnyAvailable(), "global_stop": s.Agent.Stopped(), "running_tasks": s.Agent.RunningTasks(), "hold": s.Agent.HoldReason(),
		"memory": s.Store.Stats(ctx),
	}
	if s.Runtimes != nil {
		if rt, err := s.Runtimes(ctx); err == nil {
			out["sandbox"] = rt
		}
	}
	writeJSON(w, 200, out)
}

func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"core": s.Metrics.Snapshot()}
	if bm, err := s.Browser.Metrics(r.Context()); err == nil {
		out["browser"] = bm
	}
	writeJSON(w, 200, out)
}

func (s *Server) listTools(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"tools": s.Tools.List()})
}

func (s *Server) browserStatus(w http.ResponseWriter, r *http.Request) {
	h, err := s.Browser.Health(r.Context())
	if err != nil {
		writeJSON(w, 200, map[string]any{"connected": false, "error": err.Error()})
		return
	}
	writeJSON(w, 200, h)
}

func (s *Server) audit(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	a, err := s.Store.ListAudit(r.Context(), limit)
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"audit": a})
}

func (s *Server) toolExecutions(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	ex, err := s.Store.ListToolExecutions(r.Context(), r.URL.Query().Get("task_id"), limit)
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	if ex == nil {
		ex = []*memory.ToolExecution{}
	}
	writeJSON(w, 200, map[string]any{"executions": ex})
}

func (s *Server) providerToggle(enabled bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if !s.Router.SetEnabled(name, enabled) {
			writeErr(w, 404, "not_found", "unknown provider "+name)
			return
		}
		_ = s.Store.SetProviderEnabled(r.Context(), name, enabled)
		s.Store.Audit("user", map[bool]string{true: "provider.enable", false: "provider.disable"}[enabled], name, nil)
		writeJSON(w, 200, map[string]any{"providers": s.Router.Statuses()})
	}
}

func (s *Server) globalPause(w http.ResponseWriter, r *http.Request) {
	s.Agent.Hold("global pause by user")
	writeJSON(w, 200, map[string]any{"hold": s.Agent.HoldReason()})
}

func (s *Server) globalResume(w http.ResponseWriter, r *http.Request) {
	released := s.Agent.ReleaseHold(r.Context(), "global pause")
	writeJSON(w, 200, map[string]any{"released": released, "hold": s.Agent.HoldReason()})
}

func (s *Server) browserControl(op string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		out, err := s.Browser.Control(r.Context(), op)
		if err != nil {
			writeErr(w, 502, "browser_error", err.Error())
			return
		}
		s.Store.Audit("user", "browser."+op, "", nil)
		writeJSON(w, 200, out)
	}
}

func (s *Server) workspaceRollback(w http.ResponseWriter, r *http.Request) {
	out, err := s.Tools.Execute(r.Context(), "workspace.rollback", &tools.Call{Args: map[string]any{"changeset_id": r.PathValue("id")}, Approved: true})
	if errors.Is(err, workspace.ErrConflict) {
		writeErr(w, 409, "conflict", err.Error()) // files edited after the apply are never overwritten
		return
	}
	if err != nil {
		writeErr(w, 422, "rollback_failed", err.Error())
		return
	}
	s.Store.Audit("user", "workspace.rollback", r.PathValue("id"), nil)
	writeJSON(w, 200, out)
}

func (s *Server) insights(w http.ResponseWriter, r *http.Request) {
	out := s.Store.Insights(r.Context())
	out["recovery_policy"] = agent.RecoveryPolicy
	out["note"] = "Statistics guide strategy selection (routing, retrieval, repairs). Storing outcomes does not retrain any model."
	writeJSON(w, 200, out)
}

func (s *Server) resources(w http.ResponseWriter, r *http.Request) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	ql, qc := s.Agent.QueueLen()
	browserProcs := 0
	if out, err := exec.CommandContext(r.Context(), "pgrep", "-f", "Chrome for Testing|chrome-headless-shell").Output(); err == nil {
		browserProcs = len(strings.Fields(string(out)))
	}
	free := s.Store.DiskFreeMB()
	writeJSON(w, 200, map[string]any{
		"disk_free_mb": free, "disk_min_free_mb": s.MinFreeDiskMB, "disk_ok": free < 0 || free >= s.MinFreeDiskMB,
		"db_size_mb": math.Round(s.Store.DBSizeMB()*10) / 10, "db_last_write_error": s.Store.LastError(),
		"heap_mb": ms.HeapAlloc >> 20, "sys_mb": ms.Sys >> 20, "goroutines": runtime.NumGoroutine(),
		"cpu_user_s": float64(ru.Utime.Sec) + float64(ru.Utime.Usec)/1e6, "cpu_sys_s": float64(ru.Stime.Sec) + float64(ru.Stime.Usec)/1e6,
		"queue":         map[string]any{"in_memory": ql, "capacity": qc, "persisted_waiting": s.Store.QueueDepth(r.Context())},
		"running_tasks": s.Agent.RunningTasks(), "hold": s.Agent.HoldReason(), "global_stop": s.Agent.Stopped(),
		"browser_processes": browserProcs, "providers_available": s.Router.AnyAvailable(),
	})
}

// ---------------- Memory ----------------

func (s *Server) memorySearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeErr(w, 422, "validation_failed", "query parameter q is required")
		return
	}
	if utf8.RuneCountInString(q) > 2000 {
		writeErr(w, 422, "validation_failed", "q is too long")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if r.URL.Query().Get("semantic") == "1" && s.Retriever != nil {
		matches, err := s.Retriever.Search(r.Context(), r.URL.Query().Get("category"), q, limit, semantic.DefaultOptions)
		if err != nil {
			writeErr(w, 500, "db_error", err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"query": q, "matches": matches, "embeddings": s.Retriever.Embedder != nil})
		return
	}
	hits, err := s.Store.Search(r.Context(), q, limit)
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	if hits == nil {
		hits = []*memory.SearchHit{}
	}
	writeJSON(w, 200, map[string]any{"query": q, "hits": hits})
}

func (s *Server) listSolutions(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	sols, err := s.Store.ListSolutions(r.Context(), limit)
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	if sols == nil {
		sols = []*memory.Solution{}
	}
	writeJSON(w, 200, map[string]any{"solutions": sols})
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 422, "validation_failed", "id must be a positive integer")
		return 0, false
	}
	return id, true
}

func (s *Server) getSolution(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	sol, err := s.Store.GetSolution(r.Context(), id)
	if errors.Is(err, memory.ErrNotFound) {
		writeErr(w, 404, "not_found", "solution not found")
		return
	} else if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	writeJSON(w, 200, sol)
}

func (s *Server) patchSolution(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var p memory.SolutionPatch
	if err := decode(r, &p); err != nil {
		writeErr(w, 400, "invalid_request", err.Error())
		return
	}
	sol, err := s.Store.PatchSolution(r.Context(), id, p)
	switch {
	case errors.Is(err, memory.ErrNotFound):
		writeErr(w, 404, "not_found", "solution not found")
	case errors.Is(err, memory.ErrUnverifiedEvidence):
		writeErr(w, 422, "unverified", "only verified solutions can be marked reusable")
	case err != nil:
		writeErr(w, 500, "db_error", err.Error())
	default:
		s.Store.Audit("user", "memory.patch", strconv.FormatInt(id, 10), p)
		writeJSON(w, 200, sol)
	}
}

func (s *Server) deleteSolution(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteSolution(r.Context(), id); errors.Is(err, memory.ErrNotFound) {
		writeErr(w, 404, "not_found", "solution not found")
		return
	} else if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	s.Store.Audit("user", "memory.delete", strconv.FormatInt(id, 10), nil)
	writeJSON(w, 200, map[string]any{"deleted": id})
}

func (s *Server) getKnowledge(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	d, err := s.Store.GetKnowledge(r.Context(), id)
	if errors.Is(err, memory.ErrNotFound) {
		writeErr(w, 404, "not_found", "knowledge document not found")
		return
	} else if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	writeJSON(w, 200, d)
}

func (s *Server) deleteKnowledge(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteKnowledge(r.Context(), id); errors.Is(err, memory.ErrNotFound) {
		writeErr(w, 404, "not_found", "knowledge document not found")
		return
	} else if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"deleted": id})
}

func (s *Server) listLearning(w http.ResponseWriter, r *http.Request) {
	l, err := s.Store.ListLearning(r.Context())
	if err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"learning": l, "note": "Self-reported learning progress. Automated task success is tracked separately and is never counted as human mastery."})
}

func (s *Server) putLearning(w http.ResponseWriter, r *http.Request) {
	var l memory.Learning
	if err := decode(r, &l); err != nil {
		writeErr(w, 400, "invalid_request", err.Error())
		return
	}
	if strings.TrimSpace(l.Topic) == "" || len(l.Topic) > 200 {
		writeErr(w, 422, "validation_failed", "topic is required (max 200 chars)")
		return
	}
	switch l.Level {
	case "unknown", "beginner", "intermediate", "advanced", "":
	default:
		writeErr(w, 422, "validation_failed", "level must be unknown|beginner|intermediate|advanced")
		return
	}
	if err := s.Store.UpsertLearning(r.Context(), &l); err != nil {
		writeErr(w, 500, "db_error", err.Error())
		return
	}
	writeJSON(w, 200, l)
}

// ---------------- WebSocket events ----------------

func (s *Server) ws(w http.ResponseWriter, r *http.Request) {
	var patterns []string
	for _, o := range s.AllowedOrigins {
		patterns = append(patterns, strings.TrimPrefix(strings.TrimPrefix(o, "http://"), "https://"))
	}
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: patterns})
	if err != nil {
		return
	}
	defer c.CloseNow()
	ctx := c.CloseRead(r.Context())
	sub, cancel := s.Bus.Subscribe()
	defer cancel()
	for _, ev := range s.Bus.Recent() {
		if wsjson.Write(ctx, c, ev) != nil {
			return
		}
	}
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-sub:
			if !ok {
				return
			}
			wctx, wc := context.WithTimeout(ctx, 5*time.Second)
			err := wsjson.Write(wctx, c, ev)
			wc()
			if err != nil {
				return
			}
		case <-ping.C:
			if c.Ping(ctx) != nil {
				return
			}
		}
	}
}

// ---------------- Dashboard ----------------

func (s *Server) dashboard() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.DashboardDir == "" {
			http.NotFound(w, r)
			return
		}
		p := filepath.Join(s.DashboardDir, filepath.Clean("/"+r.URL.Path))
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			p = filepath.Join(s.DashboardDir, "index.html") // SPA fallback
		}
		if _, err := os.Stat(p); err != nil {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(404)
			_, _ = w.Write([]byte("Dashboard not built. Run `make dashboard` (API is available under /api/v1)."))
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; connect-src 'self' ws: wss:; img-src 'self' data:; style-src 'self' 'unsafe-inline'")
		// The page must always be revalidated, or an upgraded APEX keeps showing the previous dashboard (heuristic
		// caching of index.html). Built assets carry a content hash in their names and can be cached for good.
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		http.ServeFile(w, r, p)
	})
}

// ---- continuous QUREO mode ----

type qureoStartRequest struct {
	TestAccount            bool `json:"test_account"`
	MaxAttemptsPerExercise int  `json:"max_attempts_per_exercise"`
	MaxDurationSec         int  `json:"max_duration_s"`
	CyclePauseMS           int  `json:"cycle_pause_ms"`
}

// qureoStart begins a supervised continuous session that keeps solving until it is stopped or blocked.
func (s *Server) qureoStart(w http.ResponseWriter, r *http.Request) {
	var req qureoStartRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, "invalid_request", err.Error())
		return
	}
	sess, err := s.Agent.StartQureoSession(qureo.Limits{TestAccount: req.TestAccount, MaxAttemptsPerExercise: req.MaxAttemptsPerExercise,
		MaxDurationSec: req.MaxDurationSec, CyclePauseMS: req.CyclePauseMS})
	if err != nil {
		writeErr(w, 503, "qureo_unavailable", err.Error())
		return
	}
	writeJSON(w, 200, sess)
}

// qureoStop ends the session at the next safe point.
func (s *Server) qureoStop(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Reason string `json:"reason"`
	}
	_ = decode(r, &req)
	sess := s.Agent.StopQureoSession(req.Reason)
	if sess == nil {
		writeErr(w, 404, "no_session", "no QUREO session has been started")
		return
	}
	writeJSON(w, 200, sess)
}

// qureoSession reports the live session state the dashboard shows.
func (s *Server) qureoSession(w http.ResponseWriter, r *http.Request) {
	sess := s.Agent.QureoSessionView()
	if sess == nil {
		writeJSON(w, 200, map[string]any{"state": "idle", "solved": 0, "attempted": 0, "failed": 0, "skipped": 0})
		return
	}
	writeJSON(w, 200, sess)
}

// browserActivity serves the interactions the browser actually performed, newest first, so the dashboard shows real
// clicks and real navigations rather than a simulation of them.
func (s *Server) browserActivity(w http.ResponseWriter, r *http.Request) {
	if s.Agent == nil {
		writeErr(w, 503, "browser_unavailable", "no agent is running")
		return
	}
	out, err := s.Agent.BrowserActivity(r.Context())
	if err != nil {
		writeErr(w, 503, "browser_unavailable", err.Error())
		return
	}
	writeJSON(w, 200, out)
}

// browserNavigation serves the adaptive navigation engine's live state for the dashboard.
func (s *Server) browserNavigation(w http.ResponseWriter, r *http.Request) {
	if s.Agent == nil {
		writeErr(w, 503, "browser_unavailable", "no agent is running")
		return
	}
	out, err := s.Agent.BrowserNavigation(r.Context())
	if err != nil {
		writeErr(w, 503, "browser_unavailable", err.Error())
		return
	}
	writeJSON(w, 200, out)
}

// qureoDoctrine serves the instruction system the running agent follows, so it can be audited without reading code.
func (s *Server) qureoDoctrine(w http.ResponseWriter, r *http.Request) {
	lang := r.URL.Query().Get("lang")
	writeJSON(w, 200, map[string]any{"rules": qureo.Doctrine(), "count": len(qureo.Doctrine()), "text": qureo.DoctrineText(lang)})
}
