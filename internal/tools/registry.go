// Package tools provides the typed, validated tool registry the agent acts through.
// Model output can only *name* a registered tool and supply arguments; arguments are
// validated against the tool's schema and permission policy before anything runs.
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/apex-agent/apex/internal/events"
	"github.com/apex-agent/apex/internal/memory"
	"github.com/apex-agent/apex/internal/metrics"
	"github.com/apex-agent/apex/internal/security"
)

// Schema is a JSON-Schema subset sufficient for tool contracts.
type Schema struct {
	Type        string             `json:"type"`
	Description string             `json:"description,omitempty"`
	Properties  map[string]*Schema `json:"properties,omitempty"`
	Required    []string           `json:"required,omitempty"`
	Enum        []string           `json:"enum,omitempty"`
	Items       *Schema            `json:"items,omitempty"`
	MaxLength   int                `json:"maxLength,omitempty"`
	Minimum     *float64           `json:"minimum,omitempty"`
	Maximum     *float64           `json:"maximum,omitempty"`
	Additional  bool               `json:"additionalProperties"`
}

// Validate checks v (decoded JSON) against the schema.
func (s *Schema) Validate(v any, path string) error {
	if s == nil {
		return nil
	}
	if path == "" {
		path = "$"
	}
	switch s.Type {
	case "object":
		m, ok := v.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: expected object", path)
		}
		for _, r := range s.Required {
			if _, ok := m[r]; !ok {
				return fmt.Errorf("%s.%s: required", path, r)
			}
		}
		for k, val := range m {
			ps, ok := s.Properties[k]
			if !ok {
				if !s.Additional {
					return fmt.Errorf("%s.%s: unknown property", path, k)
				}
				continue
			}
			if err := ps.Validate(val, path+"."+k); err != nil {
				return err
			}
		}
	case "string":
		str, ok := v.(string)
		if !ok {
			return fmt.Errorf("%s: expected string", path)
		}
		if s.MaxLength > 0 && utf8.RuneCountInString(str) > s.MaxLength {
			return fmt.Errorf("%s: longer than %d characters", path, s.MaxLength)
		}
		if len(s.Enum) > 0 {
			found := false
			for _, e := range s.Enum {
				if e == str {
					found = true
				}
			}
			if !found {
				return fmt.Errorf("%s: must be one of %s", path, strings.Join(s.Enum, ","))
			}
		}
	case "number", "integer":
		f, ok := v.(float64)
		if !ok {
			return fmt.Errorf("%s: expected number", path)
		}
		if s.Type == "integer" && f != float64(int64(f)) {
			return fmt.Errorf("%s: expected integer", path)
		}
		if s.Minimum != nil && f < *s.Minimum {
			return fmt.Errorf("%s: below minimum %v", path, *s.Minimum)
		}
		if s.Maximum != nil && f > *s.Maximum {
			return fmt.Errorf("%s: above maximum %v", path, *s.Maximum)
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("%s: expected boolean", path)
		}
	case "array":
		arr, ok := v.([]any)
		if !ok {
			return fmt.Errorf("%s: expected array", path)
		}
		for i, it := range arr {
			if err := s.Items.Validate(it, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	case "any", "":
	default:
		return fmt.Errorf("%s: unsupported schema type %s", path, s.Type)
	}
	return nil
}

// Helpers to build schemas tersely.
func Obj(required []string, props map[string]*Schema) *Schema {
	return &Schema{Type: "object", Required: required, Properties: props}
}
func Str(desc string, maxLen int) *Schema {
	return &Schema{Type: "string", Description: desc, MaxLength: maxLen}
}
func Enum(desc string, vals ...string) *Schema {
	return &Schema{Type: "string", Description: desc, Enum: vals}
}
func Num(desc string, min, max float64) *Schema {
	return &Schema{Type: "number", Description: desc, Minimum: &min, Maximum: &max}
}
func Bool(desc string) *Schema { return &Schema{Type: "boolean", Description: desc} }
func Any(desc string) *Schema  { return &Schema{Type: "any", Description: desc} }
func Arr(desc string, it *Schema) *Schema {
	return &Schema{Type: "array", Description: desc, Items: it}
}

// Call is the execution context handed to a tool handler.
type Call struct {
	TaskID         string
	StepID         string
	IdempotencyKey string
	Approved       bool
	Args           map[string]any
}

// Handler executes a tool.
type Handler func(ctx context.Context, c *Call) (map[string]any, error)

// Tool is a registered capability.
type Tool struct {
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Input       *Schema       `json:"input_schema"`
	Output      *Schema       `json:"output_schema"`
	Timeout     time.Duration `json:"timeout"`
	Permission  string        `json:"permission"`
	// Idempotent tools may be re-run safely after a crash; others need outcome verification.
	Idempotent bool    `json:"idempotent"`
	Handler    Handler `json:"-"`
	// NeedsApproval optionally decides per-call whether user approval is required.
	NeedsApproval func(args map[string]any) (bool, string) `json:"-"`
}

// ErrApprovalRequired is returned when a call needs explicit user approval.
type ErrApprovalRequired struct{ Reason string }

func (e *ErrApprovalRequired) Error() string { return "approval required: " + e.Reason }

// ErrInvalidInput wraps schema validation failures.
var ErrInvalidInput = errors.New("invalid tool input")

// ErrUnknownTool is returned for unregistered tools.
var ErrUnknownTool = errors.New("unknown tool")

// ErrPermissionDenied is returned when the tool's permission level is disabled.
var ErrPermissionDenied = errors.New("tool permission level is disabled by policy")

// Registry stores tools and executes them with validation, timeouts, auditing and metrics.
type Registry struct {
	mu      sync.RWMutex
	tools   map[string]*Tool
	allowed map[string]bool
	store   *memory.Store
	metrics *metrics.Registry
	bus     *events.Bus
	log     *slog.Logger
}

// NewRegistry creates a registry. All permission levels are enabled by default.
func NewRegistry(store *memory.Store, m *metrics.Registry, bus *events.Bus, log *slog.Logger) *Registry {
	return &Registry{tools: map[string]*Tool{}, store: store, metrics: m, bus: bus, log: log,
		allowed: map[string]bool{security.PermRead: true, security.PermCompute: true, security.PermNetwork: true,
			security.PermWrite: true, security.PermBrowser: true, security.PermDestructive: true}}
}

// SetPermission enables/disables a permission level.
func (r *Registry) SetPermission(level string, enabled bool) {
	r.mu.Lock()
	r.allowed[level] = enabled
	r.mu.Unlock()
}

// Register adds a tool.
func (r *Registry) Register(t *Tool) {
	if t.Timeout == 0 {
		t.Timeout = 30 * time.Second
	}
	r.mu.Lock()
	r.tools[t.Name] = t
	r.mu.Unlock()
}

// Get returns a tool by name.
func (r *Registry) Get(name string) (*Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[name]
	return t, ok
}

// List returns all tools sorted by name.
func (r *Registry) List() []*Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*Tool, 0, len(r.tools))
	for _, t := range r.tools {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Names returns all tool names.
func (r *Registry) Names() []string {
	var out []string
	for _, t := range r.List() {
		out = append(out, t.Name)
	}
	return out
}

// CheckArgs validates args for a tool without executing it.
func (r *Registry) CheckArgs(name string, args map[string]any) error {
	t, ok := r.Get(name)
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownTool, name)
	}
	if args == nil {
		args = map[string]any{}
	}
	if err := t.Input.Validate(args, ""); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	return nil
}

// Execute validates and runs a tool, recording the execution.
func (r *Registry) Execute(ctx context.Context, name string, c *Call) (map[string]any, error) {
	t, ok := r.Get(name)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownTool, name)
	}
	if c.Args == nil {
		c.Args = map[string]any{}
	}
	if err := t.Input.Validate(c.Args, ""); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	r.mu.RLock()
	allowed := r.allowed[t.Permission]
	r.mu.RUnlock()
	if !allowed {
		return nil, ErrPermissionDenied
	}
	if t.Permission == security.PermDestructive && !c.Approved {
		return nil, &ErrApprovalRequired{Reason: t.Name + " is irreversible"}
	}
	if t.NeedsApproval != nil && !c.Approved {
		if need, why := t.NeedsApproval(c.Args); need {
			return nil, &ErrApprovalRequired{Reason: why}
		}
	}
	// Duplicate-action prevention for non-idempotent tools.
	if !t.Idempotent && c.IdempotencyKey != "" && r.store != nil {
		if prev, err := r.store.SuccessfulExecution(ctx, c.IdempotencyKey); err == nil {
			var out map[string]any
			_ = json.Unmarshal(prev.Output, &out)
			if out == nil {
				out = map[string]any{}
			}
			out["deduplicated"] = true
			return out, nil
		}
	}
	tctx, cancel := context.WithTimeout(ctx, t.Timeout)
	defer cancel()
	if r.bus != nil {
		r.bus.Publish(events.Event{Type: "tool.started", TaskID: c.TaskID, Data: map[string]any{"tool": name, "step_id": c.StepID}})
	}
	start := time.Now()
	out, err := t.Handler(tctx, c)
	if err == nil && tctx.Err() == context.DeadlineExceeded {
		err = fmt.Errorf("tool %s timed out after %s", name, t.Timeout)
	}
	dur := float64(time.Since(start).Microseconds()) / 1000
	if r.metrics != nil {
		r.metrics.Observe("tool."+name, dur, err == nil, nil)
	}
	if r.store != nil {
		in, _ := json.Marshal(redactArgs(c.Args))
		ob, _ := json.Marshal(out)
		if len(ob) > 200_000 {
			ob, _ = json.Marshal(map[string]any{"truncated": true, "size": len(ob)})
		}
		rec := &memory.ToolExecution{TaskID: c.TaskID, StepID: c.StepID, Tool: name, Input: in, Output: ob, OK: err == nil, DurationMS: dur, IdempotencyKey: c.IdempotencyKey}
		if err != nil {
			rec.Error = err.Error()
		}
		if e := r.store.RecordToolExecution(context.WithoutCancel(ctx), rec); e != nil && r.log != nil {
			r.log.Warn("record tool execution", "err", e)
		}
	}
	if r.bus != nil {
		data := map[string]any{"tool": name, "step_id": c.StepID, "ok": err == nil, "duration_ms": dur}
		if err != nil {
			data["error"] = err.Error()
		}
		r.bus.Publish(events.Event{Type: "tool.finished", TaskID: c.TaskID, Data: data})
	}
	return out, err
}

// redactArgs drops values of credential-looking keys before they are persisted.
func redactArgs(args map[string]any) map[string]any {
	out := make(map[string]any, len(args))
	for k, v := range args {
		if security.IsCredentialField(k) {
			out[k] = "[REDACTED]"
			continue
		}
		if s, ok := v.(string); ok && len(s) > 20000 {
			v = s[:20000] + "…[truncated]"
		}
		out[k] = v
	}
	return out
}
