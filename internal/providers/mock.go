package providers

import (
	"context"
	"sync"
	"time"
)

// MockStep scripts one Mock response.
type MockStep struct {
	Text  string
	Err   *Error
	Delay time.Duration
}

// Mock is a deterministic, scriptable provider for tests and offline development.
// Responses are consumed in order; when exhausted, Fallback is called (or the last step repeats).
type Mock struct {
	mu         sync.Mutex
	name       string
	caps       Capabilities
	steps      []MockStep
	Fallback   func(req Request) (string, error)
	Calls      []Request
	configured bool
}

// NewMock creates a mock provider.
func NewMock(name string, caps Capabilities, steps ...MockStep) *Mock {
	return &Mock{name: name, caps: caps, steps: steps, configured: true}
}

func (m *Mock) Name() string               { return m.name }
func (m *Mock) Model(string) string        { return "mock-" + m.name }
func (m *Mock) Configured() bool           { return m.configured }
func (m *Mock) Capabilities() Capabilities { return m.caps }

// SetFallback replaces the fallback function safely while the mock is in use.
func (m *Mock) SetFallback(f func(req Request) (string, error)) {
	m.mu.Lock()
	m.Fallback = f
	m.mu.Unlock()
}

// SetConfigured toggles whether the router considers this provider.
func (m *Mock) SetConfigured(v bool) { m.mu.Lock(); m.configured = v; m.mu.Unlock() }

// CallCount returns how many times Chat was invoked.
func (m *Mock) CallCount() int { m.mu.Lock(); defer m.mu.Unlock(); return len(m.Calls) }

// Chat returns the next scripted response, honouring Delay and ctx cancellation.
func (m *Mock) Chat(ctx context.Context, req Request) (*Response, error) {
	m.mu.Lock()
	m.Calls = append(m.Calls, req)
	var st MockStep
	have := false
	if len(m.steps) > 0 {
		st = m.steps[0]
		have = true
		if len(m.steps) > 1 || m.Fallback != nil {
			m.steps = m.steps[1:]
		}
	}
	fb := m.Fallback
	m.mu.Unlock()
	if !have && fb != nil {
		text, err := fb(req)
		if err != nil {
			return nil, AsError(m.name, err)
		}
		return &Response{Text: text, Provider: m.name, Model: m.Model("")}, nil
	}
	if st.Delay > 0 {
		t := time.NewTimer(st.Delay)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return nil, AsError(m.name, ctx.Err())
		case <-t.C:
		}
	}
	if st.Err != nil {
		e := *st.Err
		e.Provider = m.name
		return nil, &e
	}
	return &Response{Text: st.Text, Provider: m.name, Model: m.Model(""), InputTokens: len(req.Messages), OutputTokens: len(st.Text) / 4}, nil
}
