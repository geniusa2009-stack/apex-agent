package providers

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/apex-agent/apex/internal/config"
)

func ollamaAt(url string, first, idle, total time.Duration) *Ollama {
	return NewOllama(config.ProviderConfig{Name: "ollama", BaseURL: url, Model: "m", Enabled: true, Timeout: total, FirstTokenTimeout: first, StallTimeout: idle})
}

func TestOllamaStallAfterFirstTokenIsDetected(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"message":{"content":"partial"},"done":false}`+"\n")
		w.(http.Flusher).Flush()
		select { // never finishes the stream
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	o := ollamaAt(srv.URL, time.Second, 150*time.Millisecond, 10*time.Second)
	start := time.Now()
	_, err := o.Chat(context.Background(), req())
	var pe *Error
	if !errors.As(err, &pe) || pe.Class != ClassTimeout || !strings.Contains(pe.Msg, "stalled") {
		t.Fatalf("expected stall timeout, got %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("stall not detected promptly: %s", time.Since(start))
	}
}

func TestOllamaIncompleteStreamIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"message":{"content":"half an ans"},"done":false}`+"\n") // closes without done:true
	}))
	defer srv.Close()
	_, err := ollamaAt(srv.URL, time.Second, time.Second, 5*time.Second).Chat(context.Background(), req())
	var pe *Error
	if !errors.As(err, &pe) || !strings.Contains(pe.Msg, "incomplete") {
		t.Fatalf("expected incomplete-response error, got %v", err)
	}
}

func TestOllamaDownIsClassifiedQuickly(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close() // nothing listens here
	start := time.Now()
	_, err := ollamaAt("http://"+addr, time.Second, time.Second, 5*time.Second).Chat(context.Background(), req())
	var pe *Error
	if !errors.As(err, &pe) || pe.Class != ClassNetwork || time.Since(start) > time.Second {
		t.Fatalf("expected fast network error, got %v after %s", err, time.Since(start))
	}
}

// A provider whose server never responds must be cut off by the router's per-attempt deadline, and the
// router must fall back; no goroutines may be left behind.
func TestNeverRespondingProviderIsCancelledWithoutLeaks(t *testing.T) {
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.ReadAll(r.Body); <-r.Context().Done() }))
	defer hang.Close()
	before := runtime.NumGoroutine()
	stuck := ollamaAt(hang.URL, time.Hour, time.Hour, time.Hour) // adapter limits are huge on purpose
	ok := NewMock("backup", Capabilities{}, MockStep{Text: "fine"})
	r := NewRouter([]Provider{stuck, ok}, RouterOptions{MaxRetries: 1, CallTimeout: 200 * time.Millisecond, BaseBackoff: time.Millisecond}, nil, nil, nil)
	var phases []string
	rq := req()
	rq.Observer = func(p, m, phase string, n int) { phases = append(phases, p+":"+phase) }
	start := time.Now()
	resp, err := r.Chat(context.Background(), rq)
	if err != nil || resp.Provider != "backup" {
		t.Fatalf("expected fallback after timeouts: %v %+v", err, resp)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("attempts not bounded: %s", d)
	}
	if !strings.Contains(strings.Join(phases, ","), "ollama:retry_wait") {
		t.Fatalf("observer did not report retry wait: %v", phases)
	}
	// Cancellation must propagate: the hung HTTP requests are gone.
	hang.CloseClientConnections()
	deadline := time.Now().Add(3 * time.Second)
	for runtime.NumGoroutine() > before+3 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before+3 {
		t.Fatalf("goroutine leak: before=%d after=%d", before, n)
	}
}

func TestCallerCancellationPropagates(t *testing.T) {
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.ReadAll(r.Body); <-r.Context().Done() }))
	defer hang.Close()
	r := NewRouter([]Provider{ollamaAt(hang.URL, time.Hour, time.Hour, time.Hour)}, RouterOptions{}, nil, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := r.Chat(ctx, req())
	if err == nil || time.Since(start) > time.Second {
		t.Fatalf("caller cancellation not propagated: %v after %s", err, time.Since(start))
	}
}
