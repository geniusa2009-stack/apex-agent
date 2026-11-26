package agent

import (
	"context"
	"errors"
	"strings"

	"github.com/apex-agent/apex/internal/browser"
	"github.com/apex-agent/apex/internal/providers"
	"github.com/apex-agent/apex/internal/tools"
)

// Failure classes and the recovery strategy each one gets. Retries are always bounded and an identical
// failed action is never repeated without a changed plan.
const (
	FailNetwork      = "network_temporary"
	FailRateLimit    = "provider_rate_limit"
	FailOutage       = "provider_outage"
	FailBrowserCrash = "browser_crash"
	FailNavTimeout   = "navigation_timeout"
	FailStale        = "stale_locator"
	FailSQLite       = "sqlite_write"
	FailDisk         = "disk_exhausted"
	FailModelOutput  = "invalid_model_response"
	FailCompile      = "compilation_error"
	FailTest         = "test_failure"
	FailApproval     = "approval_required"
	FailInvalidInput = "invalid_input"
	FailDeadline     = "deadline_exceeded"
	FailPrecondition = "precondition_not_met"
	FailStalled      = "step_stalled"
	FailProviderTO   = "provider_timeout"
	FailRepeat       = "repeated_action_refused"
	FailOther        = "other"
)

// RecoveryPolicy documents (and is used to report) what APEX does for each failure class.
var RecoveryPolicy = map[string]string{
	FailNetwork:      "retry the same step with backoff (bounded), then fail the step",
	FailRateLimit:    "router honours Retry-After, opens the provider circuit and falls back to the next provider",
	FailOutage:       "circuit breaker opens; fall back to other providers; deterministic tools continue; explain limitation",
	FailBrowserCrash: "browser service relaunches/re-attaches and restores tabs; step retried (bounded); completed steps preserved",
	FailNavTimeout:   "retry navigation once with backoff; then report the page as unreachable",
	FailStale:        "re-observe and re-resolve the element with a different locator strategy",
	FailSQLite:       "retry the write with backoff; task resumes from its last durable checkpoint",
	FailDisk:         "hold new work and pause at the next step boundary until disk space recovers",
	FailModelOutput:  "regenerate with a stricter output format (bounded)",
	FailCompile:      "repair from the real compiler output (bounded); never repeat identical code",
	FailTest:         "diagnose code vs test against the request using actual values, then repair (bounded)",
	FailApproval:     "pause the task and wait for the user's explicit approval or rejection",
	FailInvalidInput: "do not retry; replan or fail with the validation error",
	FailDeadline:     "stop the task, keep its checkpoint, report the deadline",
	FailStalled:      "watchdog cancels the step; bounded retry; tasks stuck across 3 restarts are failed, not resumed",
	FailProviderTO:   "per-attempt deadline cancels the call; bounded retry with capped jittered backoff, then fallback provider",
	FailPrecondition: "skip the optional step (e.g. no independent tests to run); the result reports it",
	FailRepeat:       "an identical failed action is never repeated: change strategy (repair) or fail honestly",
	FailOther:        "fail the step; optional steps are skipped; an honest explanation is composed",
}

// ClassifyFailure maps a tool error or verification failure to a failure class.
func ClassifyFailure(tool string, err error, ver VerifyOutput, out map[string]any) string {
	if err != nil {
		var ar *tools.ErrApprovalRequired
		if errors.As(err, &ar) {
			return FailApproval
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return FailDeadline
		}
		if errors.Is(err, tools.ErrInvalidInput) || errors.Is(err, tools.ErrUnknownTool) || errors.Is(err, providers.ErrInvalidRequest) {
			return FailInvalidInput
		}
		if errors.Is(err, ErrStalled) {
			return FailStalled
		}
		if errors.Is(err, providers.ErrAllUnavailable) {
			if strings.Contains(err.Error(), ":timeout") {
				return FailProviderTO
			}
			if strings.Contains(err.Error(), "rate_limit") {
				return FailRateLimit
			}
			return FailOutage
		}
		var be *browser.Error
		if errors.As(err, &be) {
			switch be.Code {
			case "browser_disconnected", "page_crashed", "service_unreachable", "browser_detached":
				return FailBrowserCrash
			case "timeout", "navigation_failed":
				if strings.HasPrefix(tool, "browser.navigate") {
					return FailNavTimeout
				}
				return FailNetwork
			case "stale_element", "not_found", "unknown_ref":
				return FailStale
			}
		}
		low := strings.ToLower(err.Error())
		switch {
		case strings.Contains(low, "identical action"):
			return FailRepeat
		case strings.Contains(low, "no independent tests") || strings.HasPrefix(low, "skipped:") || strings.Contains(low, "no top-level functions"):
			return FailPrecondition
		case strings.Contains(low, "disk is full") || strings.Contains(low, "no space left"):
			return FailDisk
		case strings.Contains(low, "database is locked") || strings.Contains(low, "sqlite"):
			return FailSQLite
		case strings.Contains(low, "timeout") || strings.Contains(low, "connection refused") || strings.Contains(low, "connection reset"):
			return FailNetwork
		}
		return FailOther
	}
	if run, ok := out["run"].(map[string]any); ok {
		switch run["stage"] {
		case "compile", "validation":
			return FailCompile
		}
		return FailTest
	}
	if ver.Kind == "non_empty" {
		return FailModelOutput
	}
	return FailOther
}
