// Package agent implements the APEX execution loop:
// OBSERVE → UNDERSTAND → PLAN → SELECT TOOLS → ACT → VERIFY → REFLECT → STORE MEMORY → CONTINUE.
// Each stage is a separate function with typed inputs and outputs (see stages.go).
package agent

import (
	"encoding/json"

	"github.com/apex-agent/apex/internal/planner"
)

// StepState is the persisted state of one plan step.
type StepState struct {
	StepID       string         `json:"step_id"`
	Key          string         `json:"idempotency_key"`
	Status       string         `json:"status"`
	Attempts     int            `json:"attempts"`
	Output       map[string]any `json:"output,omitempty"`
	Verification *VerifyOutput  `json:"verification,omitempty"`
	Error        string         `json:"error,omitempty"`
	Approved     bool           `json:"approved,omitempty"`
	Decision     string         `json:"decision,omitempty"`
}

// LLMUse records which provider/model served a step.
type LLMUse struct {
	Step         string   `json:"step"`
	Provider     string   `json:"provider"`
	Model        string   `json:"model"`
	LatencyMS    float64  `json:"latency_ms"`
	Fallbacks    []string `json:"fallbacks,omitempty"`
	InputTokens  int      `json:"input_tokens,omitempty"`
	OutputTokens int      `json:"output_tokens,omitempty"`
}

// Checkpoint is everything needed to resume a task after a restart.
type Checkpoint struct {
	Version       int                       `json:"version"`
	Understanding *planner.Understanding    `json:"understanding,omitempty"`
	Plan          *planner.Plan             `json:"plan,omitempty"`
	States        []StepState               `json:"states"`
	Cursor        int                       `json:"cursor"`
	Outputs       map[string]map[string]any `json:"outputs"`
	Failed        map[string]int            `json:"failed_fingerprints"`
	Repairs       int                       `json:"repairs"`
	LLM           []LLMUse                  `json:"llm,omitempty"`
	Failures      []string                  `json:"failures,omitempty"`
	Recovered     int                       `json:"recovered,omitempty"`
}

func newCheckpoint() *Checkpoint {
	return &Checkpoint{Version: 1, Outputs: map[string]map[string]any{}, Failed: map[string]int{}}
}

func loadCheckpoint(raw json.RawMessage) *Checkpoint {
	cp := newCheckpoint()
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, cp)
	}
	if cp.Outputs == nil {
		cp.Outputs = map[string]map[string]any{}
	}
	if cp.Failed == nil {
		cp.Failed = map[string]int{}
	}
	return cp
}

// ---- Typed stage inputs/outputs ----

// ObserveOutput summarises current task state before choosing the next action.
type ObserveOutput struct {
	Completed int            `json:"completed"`
	Remaining int            `json:"remaining"`
	Summary   string         `json:"summary"`
	Browser   map[string]any `json:"browser,omitempty"`
}

// SelectOutput is the resolved, validated tool call.
type SelectOutput struct {
	Tool        string         `json:"tool"`
	Args        map[string]any `json:"args"`
	Fingerprint string         `json:"fingerprint"`
	Blocked     string         `json:"blocked,omitempty"` // reason the call must not run
	BlockErr    error          `json:"-"`
}

// ActOutput is the raw tool result.
type ActOutput struct {
	Output     map[string]any `json:"output,omitempty"`
	Err        error          `json:"-"`
	Error      string         `json:"error,omitempty"`
	DurationMS float64        `json:"duration_ms"`
	Approval   string         `json:"approval_required,omitempty"`
}

// VerifyOutput is evidence-backed verification of a step.
type VerifyOutput struct {
	Passed   bool           `json:"passed"`
	Kind     string         `json:"kind"`
	Reason   string         `json:"reason"`
	Evidence map[string]any `json:"evidence,omitempty"`
}

// Reflect decisions.
const (
	DecideContinue = "continue"
	DecideRetry    = "retry"
	DecideRepair   = "repair"
	DecideSkip     = "skip"
	DecideFail     = "fail"
	DecideApproval = "await_approval"
	DecideExtend   = "extend" // insert steps that continue the plan (not a failure repair)
)

// ReflectOutput decides what happens next.
type ReflectOutput struct {
	Decision string             `json:"decision"`
	Summary  string             `json:"summary"`
	NewSteps []planner.PlanStep `json:"new_steps,omitempty"`
}
