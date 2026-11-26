// Package providers implements AI provider adapters (Groq, Gemini, Cohere, Ollama) and a fallback router.
package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Task types used for routing.
const (
	TaskCode      = "code"
	TaskReasoning = "reasoning"
	TaskChat      = "chat"
	TaskSummarize = "summarize"
	TaskClassify  = "classify"
)

// Message is a chat message.
type Message struct {
	Role    string `json:"role"` // system|user|assistant
	Content string `json:"content"`
}

// Request is a normalised chat request.
type Request struct {
	System      string    `json:"system,omitempty"`
	Messages    []Message `json:"messages"`
	JSON        bool      `json:"json,omitempty"`
	Temperature float64   `json:"temperature"`
	MaxTokens   int       `json:"max_tokens,omitempty"`
	TaskType    string    `json:"task_type,omitempty"`
	// Prefer optionally forces a provider name first (still falls back).
	Prefer string `json:"prefer,omitempty"`
	// Difficulty: simple|normal|hard. Simple favours fast/cheap models; hard favours capability.
	Difficulty string `json:"difficulty,omitempty"`
	// Observer (optional) is told what the request is waiting on: phase is calling|streaming|retry_wait|fallback.
	Observer func(provider, model, phase string, attempt int) `json:"-"`
}

// Response is a normalised chat response.
type Response struct {
	Text         string   `json:"text"`
	Provider     string   `json:"provider"`
	Model        string   `json:"model"`
	InputTokens  int      `json:"input_tokens"`
	OutputTokens int      `json:"output_tokens"`
	LatencyMS    float64  `json:"latency_ms"`
	Attempts     int      `json:"attempts"`
	Fallbacks    []string `json:"fallbacks,omitempty"`
}

// Capabilities describe what a provider/model is good at (0..1 scores) plus operational limits.
type Capabilities struct {
	JSONMode      bool    `json:"json_mode"`
	Code          float64 `json:"code"`
	Reasoning     float64 `json:"reasoning"`
	Arabic        float64 `json:"arabic"`
	Local         bool    `json:"local"`
	ContextTokens int     `json:"context_tokens,omitempty"`
	SpeedClass    string  `json:"speed_class,omitempty"` // fast|medium|slow
	CostClass     string  `json:"cost_class,omitempty"`  // free|low|medium|high
}

// ModelCaps returns capability metadata for known models (scores are coarse priors; measured success rates refine routing).
func ModelCaps(provider, model string) Capabilities {
	m := strings.ToLower(model)
	switch {
	case provider == "groq" && strings.Contains(m, "70b"):
		return Capabilities{JSONMode: true, Code: 0.82, Reasoning: 0.82, Arabic: 0.6, ContextTokens: 128000, SpeedClass: "fast", CostClass: "low"}
	case provider == "groq":
		return Capabilities{JSONMode: true, Code: 0.65, Reasoning: 0.6, Arabic: 0.45, ContextTokens: 128000, SpeedClass: "fast", CostClass: "low"}
	case provider == "gemini" && strings.Contains(m, "pro"):
		return Capabilities{JSONMode: true, Code: 0.9, Reasoning: 0.92, Arabic: 0.88, ContextTokens: 1000000, SpeedClass: "slow", CostClass: "medium"}
	case provider == "gemini":
		return Capabilities{JSONMode: true, Code: 0.85, Reasoning: 0.85, Arabic: 0.85, ContextTokens: 1000000, SpeedClass: "medium", CostClass: "low"}
	case provider == "cohere":
		return Capabilities{JSONMode: true, Code: 0.72, Reasoning: 0.76, Arabic: 0.8, ContextTokens: 256000, SpeedClass: "medium", CostClass: "medium"}
	case provider == "qwen":
		return Capabilities{JSONMode: true, Code: 0.82, Reasoning: 0.8, Arabic: 0.72, ContextTokens: 128000, SpeedClass: "medium", CostClass: "low"}
	case provider == "sambanova":
		return Capabilities{JSONMode: true, Code: 0.78, Reasoning: 0.78, Arabic: 0.6, ContextTokens: 128000, SpeedClass: "fast", CostClass: "low"}
	case strings.Contains(m, "coder"):
		return Capabilities{JSONMode: true, Code: 0.6, Reasoning: 0.4, Arabic: 0.3, Local: true, ContextTokens: 32768, SpeedClass: "medium", CostClass: "free"}
	case strings.Contains(m, "llama3") || strings.Contains(m, "llama-3"):
		return Capabilities{JSONMode: true, Code: 0.45, Reasoning: 0.5, Arabic: 0.35, Local: true, ContextTokens: 8192, SpeedClass: "slow", CostClass: "free"}
	case strings.Contains(m, "mistral"):
		return Capabilities{JSONMode: true, Code: 0.4, Reasoning: 0.45, Arabic: 0.3, Local: true, ContextTokens: 32768, SpeedClass: "slow", CostClass: "free"}
	case provider == "ollama":
		return Capabilities{JSONMode: true, Code: 0.5, Reasoning: 0.45, Arabic: 0.3, Local: true, ContextTokens: 8192, SpeedClass: "medium", CostClass: "free"}
	}
	return Capabilities{JSONMode: true, Code: 0.6, Reasoning: 0.6, Arabic: 0.5, ContextTokens: 32000, SpeedClass: "medium", CostClass: "medium"}
}

// EstimateTokens is a conservative token estimate for a request (≈3.5 chars/token; Arabic is denser in tokens).
func EstimateTokens(req Request) int {
	n := len(req.System)
	for _, m := range req.Messages {
		n += len(m.Content)
	}
	return n*10/35 + maxTokens(req)
}

// ErrInvalidRequest marks a request rejected for intrinsic reasons (not worth retrying on other providers).
var ErrInvalidRequest = errors.New("request rejected as invalid")

// Provider is the adapter interface every backend implements.
type Provider interface {
	Name() string
	Model(taskType string) string
	Configured() bool
	Capabilities() Capabilities
	Chat(ctx context.Context, req Request) (*Response, error)
}

// Timeouter is implemented by adapters with a configured per-call timeout.
type Timeouter interface {
	CallTimeout() time.Duration
}

// Prober is optionally implemented by providers that can check reachability cheaply.
type Prober interface {
	Probe(ctx context.Context) error
}

// Error classes.
const (
	ClassRateLimit  = "rate_limit"
	ClassAuth       = "auth"
	ClassTimeout    = "timeout"
	ClassServer     = "server"
	ClassBadRequest = "bad_request"
	// ClassQuota is a provider-side refusal (payment required, credits exhausted): the request is fine, so the
	// router moves on to the next configured provider instead of aborting the whole chain.
	ClassQuota     = "quota"
	ClassNetwork   = "network"
	ClassEmpty     = "empty_response"
	ClassCancelled = "cancelled"
)

// Error is a classified provider error.
type Error struct {
	Provider   string
	Status     int
	Class      string
	RetryAfter time.Duration
	Msg        string
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s: %s (status %d): %s", e.Provider, e.Class, e.Status, e.Msg)
}

// Retryable reports whether retrying the same provider can help.
func (e *Error) Retryable() bool {
	return e.Class == ClassTimeout || e.Class == ClassServer || e.Class == ClassNetwork || e.Class == ClassEmpty
}

// AsError converts any error into a classified *Error.
func AsError(provider string, err error) *Error {
	var pe *Error
	if errors.As(err, &pe) {
		return pe
	}
	if errors.Is(err, context.Canceled) {
		return &Error{Provider: provider, Class: ClassCancelled, Msg: "cancelled"}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{Provider: provider, Class: ClassTimeout, Msg: "request timed out"}
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return &Error{Provider: provider, Class: ClassTimeout, Msg: "network timeout"}
	}
	return &Error{Provider: provider, Class: ClassNetwork, Msg: err.Error()}
}

func classifyStatus(status int) string {
	switch {
	case status == 429:
		return ClassRateLimit
	case status == 401 || status == 403:
		return ClassAuth
	case status == 402:
		return ClassQuota
	case status == 408 || status == 504:
		return ClassTimeout
	case status >= 500:
		return ClassServer
	case status >= 400:
		return ClassBadRequest
	}
	return ""
}

func parseRetryAfter(h http.Header) time.Duration {
	v := h.Get("Retry-After")
	if v == "" {
		return 0
	}
	if secs, err := strconv.ParseFloat(v, 64); err == nil {
		return time.Duration(secs * float64(time.Second))
	}
	if t, err := http.ParseTime(v); err == nil {
		return time.Until(t)
	}
	return 0
}

// postJSON sends a JSON POST and decodes the response into out, classifying failures.
// Header values (which may contain keys) are never included in returned errors.
func postJSON(ctx context.Context, client *http.Client, provider, url string, headers map[string]string, body, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return &Error{Provider: provider, Class: ClassBadRequest, Msg: err.Error()}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return &Error{Provider: provider, Class: ClassBadRequest, Msg: "invalid request"}
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return AsError(provider, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return AsError(provider, err)
	}
	if resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(data))
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return &Error{Provider: provider, Status: resp.StatusCode, Class: classifyStatus(resp.StatusCode), RetryAfter: parseRetryAfter(resp.Header), Msg: msg}
	}
	if err := json.Unmarshal(data, out); err != nil {
		return &Error{Provider: provider, Status: resp.StatusCode, Class: ClassServer, Msg: "invalid JSON response"}
	}
	return nil
}

func allMessages(req Request) []Message {
	var msgs []Message
	if req.System != "" {
		msgs = append(msgs, Message{Role: "system", Content: req.System})
	}
	return append(msgs, req.Messages...)
}

func maxTokens(req Request) int {
	if req.MaxTokens > 0 {
		return req.MaxTokens
	}
	return 2048
}

// ExtractJSON finds the first JSON object/array in text (models sometimes wrap JSON in prose or fences).
func ExtractJSON(text string) (string, bool) {
	t := strings.TrimSpace(text)
	if strings.HasPrefix(t, "```") {
		t = strings.TrimPrefix(t, "```json")
		t = strings.TrimPrefix(t, "```")
		if i := strings.LastIndex(t, "```"); i >= 0 {
			t = t[:i]
		}
		t = strings.TrimSpace(t)
	}
	if json.Valid([]byte(t)) {
		return t, true
	}
	start := strings.IndexAny(t, "{[")
	if start < 0 {
		return "", false
	}
	open, close := byte('{'), byte('}')
	if t[start] == '[' {
		open, close = '[', ']'
	}
	depth, inStr, esc := 0, false, false
	for i := start; i < len(t); i++ {
		c := t[i]
		if inStr {
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case open:
			depth++
		case close:
			depth--
			if depth == 0 {
				cand := t[start : i+1]
				if json.Valid([]byte(cand)) {
					return cand, true
				}
				return "", false
			}
		}
	}
	return "", false
}
