// Package execution bridges the Go core to the Python sandbox (python/apex_exec).
// Untrusted code is never executed inside the agent process: every call spawns
// `python3 -I python/apex_exec/cli.py`, which in turn runs code in a sandboxed child.
package execution

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"time"
)

// Sandbox is the Go client for the Python execution tools.
type Sandbox struct {
	Python   string
	Dir      string // path to the repo's python/ directory
	Timeout  time.Duration
	MemoryMB int
}

// RunRequest is a code execution request.
type RunRequest struct {
	Language string  `json:"language"`
	Code     string  `json:"code"`
	Stdin    string  `json:"stdin,omitempty"`
	TimeoutS float64 `json:"timeout_s,omitempty"`
	MemoryMB int     `json:"memory_mb,omitempty"`
}

// RunResult mirrors python/apex_exec/runner.py output.
type RunResult struct {
	OK              bool            `json:"ok"`
	Language        string          `json:"language"`
	Stage           string          `json:"stage"`
	ExitCode        *int            `json:"exit_code"`
	Stdout          string          `json:"stdout"`
	Stderr          string          `json:"stderr"`
	TimedOut        bool            `json:"timed_out"`
	MemoryExceeded  bool            `json:"memory_exceeded"`
	OutputTruncated bool            `json:"output_truncated"`
	DurationMS      float64         `json:"duration_ms"`
	PeakRSSKB       int             `json:"peak_rss_kb"`
	Sandbox         string          `json:"sandbox"`
	Signal          *string         `json:"signal"`
	Error           string          `json:"error,omitempty"`
	Validation      json.RawMessage `json:"validation,omitempty"`
	Compile         json.RawMessage `json:"compile,omitempty"`
	Context         map[string]any  `json:"context,omitempty"`
}

// ValidationError is one syntax error location.
type ValidationError struct {
	Line    *int   `json:"line"`
	Col     *int   `json:"col"`
	Message string `json:"message"`
	Text    string `json:"text,omitempty"`
}

// ValidationResult mirrors validate.py output. OK is nil when no validator was available.
type ValidationResult struct {
	OK           *bool             `json:"ok"`
	Language     string            `json:"language"`
	Method       string            `json:"method"`
	Errors       []ValidationError `json:"errors"`
	Imports      []string          `json:"imports,omitempty"`
	RiskyCalls   []string          `json:"risky_calls,omitempty"`
	RiskyModules []string          `json:"risky_modules,omitempty"`
	Functions    []string          `json:"functions,omitempty"`
	Note         string            `json:"note,omitempty"`
}

func (s *Sandbox) call(ctx context.Context, req map[string]any, out any, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	body, _ := json.Marshal(req)
	cmd := exec.CommandContext(ctx, s.Python, "-I", filepath.Join(s.Dir, "apex_exec", "cli.py"))
	cmd.Stdin = bytes.NewReader(body)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("python sandbox failed: %v: %s", err, truncate(stderr.String(), 500))
	}
	if err := json.Unmarshal(stdout.Bytes(), out); err != nil {
		return fmt.Errorf("python sandbox returned invalid JSON: %s", truncate(stdout.String(), 300))
	}
	return nil
}

// Validate statically validates code without executing it.
func (s *Sandbox) Validate(ctx context.Context, language, code string) (*ValidationResult, error) {
	var out ValidationResult
	err := s.call(ctx, map[string]any{"op": "validate", "language": language, "code": code}, &out, 60*time.Second)
	return &out, err
}

// Run executes code in the sandbox.
func (s *Sandbox) Run(ctx context.Context, req RunRequest) (*RunResult, error) {
	if req.TimeoutS <= 0 {
		req.TimeoutS = s.Timeout.Seconds()
	}
	if req.MemoryMB <= 0 {
		req.MemoryMB = s.MemoryMB
	}
	var out RunResult
	// Outer guard: sandbox timeout + compile/startup allowance.
	err := s.call(ctx, map[string]any{"op": "run", "language": req.Language, "code": req.Code, "stdin": req.Stdin,
		"timeout_s": req.TimeoutS, "memory_mb": req.MemoryMB}, &out, time.Duration(req.TimeoutS*float64(time.Second))+90*time.Second)
	return &out, err
}

// Runtimes reports installed runtimes and the sandbox mode.
func (s *Sandbox) Runtimes(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	err := s.call(ctx, map[string]any{"op": "runtimes"}, &out, 20*time.Second)
	return out, err
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// ProjectResult is the outcome of a build/test command run on a sandboxed copy of a workspace.
type ProjectResult struct {
	OK             bool     `json:"ok"`
	ExitCode       *int     `json:"exit_code"`
	Stdout         string   `json:"stdout"`
	Stderr         string   `json:"stderr"`
	TimedOut       bool     `json:"timed_out"`
	MemoryExceeded bool     `json:"memory_exceeded"`
	DurationMS     float64  `json:"duration_ms"`
	Sandbox        string   `json:"sandbox"`
	Argv           []string `json:"argv"`
	Error          string   `json:"error,omitempty"`
}

// ProjectRun runs a whitelisted build/test command on a temporary copy of path (the workspace itself is not written).
func (s *Sandbox) ProjectRun(ctx context.Context, path string, argv []string, timeout time.Duration) (*ProjectResult, error) {
	var out ProjectResult
	err := s.call(ctx, map[string]any{"op": "project_run", "path": path, "argv": argv, "timeout_s": timeout.Seconds()}, &out, timeout+60*time.Second)
	if err == nil && out.Error != "" {
		return &out, fmt.Errorf("%s", out.Error)
	}
	return &out, err
}
