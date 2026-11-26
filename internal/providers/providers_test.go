package providers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apex-agent/apex/internal/config"
)

func noSleep(r *Router) { r.SetSleep(func(ctx context.Context, d time.Duration) error { return nil }) }

func req() Request {
	return Request{Messages: []Message{{Role: "user", Content: "hi"}}, TaskType: TaskCode}
}

func TestRouterFallbackOnServerError(t *testing.T) {
	a := NewMock("a", Capabilities{Code: 0.9}, MockStep{Err: &Error{Class: ClassServer, Status: 500}})
	b := NewMock("b", Capabilities{Code: 0.5}, MockStep{Text: "from b"})
	r := NewRouter([]Provider{a, b}, RouterOptions{MaxRetries: 2}, nil, nil, nil)
	noSleep(r)
	resp, err := r.Chat(context.Background(), req())
	if err != nil {
		t.Fatal(err)
	}
	if resp.Provider != "b" || resp.Text != "from b" {
		t.Fatalf("expected fallback to b, got %+v", resp)
	}
	if a.CallCount() != 3 { // 1 + 2 bounded retries for a retryable error
		t.Fatalf("expected 3 bounded attempts on a, got %d", a.CallCount())
	}
	if len(resp.Fallbacks) != 1 || resp.Fallbacks[0] != "a" {
		t.Fatalf("fallbacks not reported: %v", resp.Fallbacks)
	}
}

func TestRouterTimeoutThenFallback(t *testing.T) {
	slow := NewMock("slow", Capabilities{Code: 0.9}, MockStep{Text: "late", Delay: 2 * time.Second})
	fast := NewMock("fast", Capabilities{Code: 0.1}, MockStep{Text: "fast"})
	r := NewRouter([]Provider{slow, fast}, RouterOptions{MaxRetries: 1, CallTimeout: 80 * time.Millisecond}, nil, nil, nil)
	noSleep(r)
	start := time.Now()
	resp, err := r.Chat(context.Background(), req())
	if err != nil {
		t.Fatal(err)
	}
	if resp.Provider != "fast" {
		t.Fatalf("expected fast, got %s", resp.Provider)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("timeouts not enforced: took %s", time.Since(start))
	}
	st := statusOf(r, "slow")
	if st.LastError != ClassTimeout {
		t.Fatalf("expected timeout classification, got %q", st.LastError)
	}
}

func statusOf(r *Router, name string) Status {
	for _, s := range r.Statuses() {
		if s.Name == name {
			return s
		}
	}
	return Status{}
}

func TestRateLimitOpensCircuitAndIsNotRetried(t *testing.T) {
	a := NewMock("a", Capabilities{Code: 0.9}, MockStep{Err: &Error{Class: ClassRateLimit, Status: 429, RetryAfter: time.Minute}})
	b := NewMock("b", Capabilities{Code: 0.1}, MockStep{Text: "ok"})
	r := NewRouter([]Provider{a, b}, RouterOptions{MaxRetries: 3}, nil, nil, nil)
	noSleep(r)
	for i := 0; i < 3; i++ {
		if _, err := r.Chat(context.Background(), req()); err != nil {
			t.Fatal(err)
		}
	}
	if a.CallCount() != 1 {
		t.Fatalf("rate-limited provider must not be hammered: %d calls", a.CallCount())
	}
	if st := statusOf(r, "a"); st.Available || st.CircuitOpenUntil == nil {
		t.Fatalf("circuit should be open: %+v", st)
	}
}

func TestAuthFailureDisablesProvider(t *testing.T) {
	a := NewMock("a", Capabilities{Code: 0.9}, MockStep{Err: &Error{Class: ClassAuth, Status: 401}})
	b := NewMock("b", Capabilities{Code: 0.1}, MockStep{Text: "ok"})
	r := NewRouter([]Provider{a, b}, RouterOptions{MaxRetries: 3}, nil, nil, nil)
	noSleep(r)
	r.Chat(context.Background(), req())
	r.Chat(context.Background(), req())
	if a.CallCount() != 1 {
		t.Fatalf("auth failures must not be retried or repeated: %d", a.CallCount())
	}
}

func TestCircuitOpensAfterRepeatedFailuresAndRecovers(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	a := NewMock("a", Capabilities{Code: 0.9}, MockStep{Err: &Error{Class: ClassServer, Status: 503}})
	b := NewMock("b", Capabilities{Code: 0.1}, MockStep{Text: "ok"})
	r := NewRouter([]Provider{a, b}, RouterOptions{MaxRetries: 0, FailureThreshold: 3, Cooldown: 30 * time.Second}, nil, nil, nil)
	noSleep(r)
	r.SetClock(func() time.Time { return now })
	for i := 0; i < 5; i++ {
		r.Chat(context.Background(), req())
	}
	if a.CallCount() != 3 {
		t.Fatalf("expected circuit to open after 3 failures, calls=%d", a.CallCount())
	}
	now = now.Add(31 * time.Second) // cooldown elapsed: half-open, provider tried again
	r.Chat(context.Background(), req())
	if a.CallCount() != 4 {
		t.Fatalf("provider should be retried after cooldown, calls=%d", a.CallCount())
	}
}

func TestAllUnavailable(t *testing.T) {
	a := NewMock("a", Capabilities{}, MockStep{Err: &Error{Class: ClassAuth, Status: 403}})
	r := NewRouter([]Provider{a}, RouterOptions{}, nil, nil, nil)
	noSleep(r)
	_, err := r.Chat(context.Background(), req())
	if !errors.Is(err, ErrAllUnavailable) {
		t.Fatalf("expected ErrAllUnavailable, got %v", err)
	}
	_, err = r.Chat(context.Background(), req())
	if !errors.Is(err, ErrAllUnavailable) || !strings.Contains(err.Error(), "no provider") {
		t.Fatalf("expected no-provider error, got %v", err)
	}
	if r.AnyAvailable() {
		t.Fatal("AnyAvailable should be false")
	}
}

func TestRankingPrefersCapabilityAndLatency(t *testing.T) {
	coder := NewMock("coder", Capabilities{Code: 0.9, Reasoning: 0.3})
	thinker := NewMock("thinker", Capabilities{Code: 0.3, Reasoning: 0.9})
	r := NewRouter([]Provider{thinker, coder}, RouterOptions{}, nil, nil, nil)
	if r.Rank(TaskCode, "")[0].Name() != "coder" {
		t.Fatal("code tasks should rank coder first")
	}
	if r.Rank(TaskReasoning, "")[0].Name() != "thinker" {
		t.Fatal("reasoning tasks should rank thinker first")
	}
	if r.Rank(TaskCode, "thinker")[0].Name() != "thinker" {
		t.Fatal("prefer should override")
	}
}

func TestBackoffBounds(t *testing.T) {
	for i := 0; i < 50; i++ {
		d := Backoff(100*time.Millisecond, time.Second, 10)
		if d < 250*time.Millisecond || d > time.Second {
			t.Fatalf("backoff out of bounds: %s", d)
		}
	}
}

func TestExtractJSON(t *testing.T) {
	cases := map[string]string{
		`{"a":1}`:                              `{"a":1}`,
		"```json\n{\"a\": [1,2]}\n```":         `{"a": [1,2]}`,
		`Sure! Here it is: {"x": "y}"} thanks`: `{"x": "y}"}`,
	}
	for in, want := range cases {
		got, ok := ExtractJSON(in)
		if !ok || got != want {
			t.Fatalf("ExtractJSON(%q) = %q %v", in, got, ok)
		}
	}
	if _, ok := ExtractJSON("no json here"); ok {
		t.Fatal("expected no JSON")
	}
}

// ---- Adapter wire-format tests against local HTTP servers (mocked APIs, not live) ----

func capture(t *testing.T, status int, body string, hdr map[string]string) (*httptest.Server, *map[string]any, *http.Header) {
	var got map[string]any
	var h http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &got)
		h = r.Header.Clone()
		got["_path"] = r.URL.Path
		for k, v := range hdr {
			w.Header().Set(k, v)
		}
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, &got, &h
}

func TestGroqAdapter(t *testing.T) {
	srv, got, hdr := capture(t, 200, `{"choices":[{"message":{"content":"hello"}}],"usage":{"prompt_tokens":5,"completion_tokens":2}}`, nil)
	g := NewGroq(config.ProviderConfig{BaseURL: srv.URL, Model: "m1", APIKey: "gsk_testkey123456789012345", Timeout: time.Second})
	resp, err := g.Chat(context.Background(), Request{System: "sys", Messages: []Message{{Role: "user", Content: "q"}}, JSON: true})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != "hello" || resp.InputTokens != 5 || resp.OutputTokens != 2 {
		t.Fatalf("bad normalisation: %+v", resp)
	}
	if (*got)["_path"] != "/chat/completions" || (*got)["model"] != "m1" {
		t.Fatalf("bad request: %v", *got)
	}
	if rf, _ := (*got)["response_format"].(map[string]any); rf["type"] != "json_object" {
		t.Fatal("JSON mode not requested")
	}
	if hdr.Get("Authorization") != "Bearer gsk_testkey123456789012345" {
		t.Fatal("auth header missing")
	}
}

func TestGeminiAdapter(t *testing.T) {
	srv, got, hdr := capture(t, 200, `{"candidates":[{"content":{"parts":[{"text":"مرحبا"}]}}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":1}}`, nil)
	g := NewGemini(config.ProviderConfig{BaseURL: srv.URL, Model: "gemini-x", APIKey: "AIzaTESTKEY", Timeout: time.Second})
	resp, err := g.Chat(context.Background(), Request{System: "sys", Messages: []Message{{Role: "user", Content: "q"}, {Role: "assistant", Content: "a"}}, JSON: true})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != "مرحبا" {
		t.Fatalf("got %q", resp.Text)
	}
	if (*got)["_path"] != "/models/gemini-x:generateContent" {
		t.Fatalf("path %v", (*got)["_path"])
	}
	if hdr.Get("x-goog-api-key") != "AIzaTESTKEY" {
		t.Fatal("key must be sent in header")
	}
	contents := (*got)["contents"].([]any)
	if contents[1].(map[string]any)["role"] != "model" {
		t.Fatal("assistant role must map to model")
	}
	if gc := (*got)["generationConfig"].(map[string]any); gc["responseMimeType"] != "application/json" {
		t.Fatal("JSON mode not requested")
	}
}

func TestCohereAdapter(t *testing.T) {
	srv, got, _ := capture(t, 200, `{"message":{"content":[{"type":"text","text":"ok"}]},"usage":{"tokens":{"input_tokens":4,"output_tokens":1}}}`, nil)
	c := NewCohere(config.ProviderConfig{BaseURL: srv.URL, Model: "command", APIKey: "k", Timeout: time.Second})
	resp, err := c.Chat(context.Background(), req())
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != "ok" || resp.InputTokens != 4 || (*got)["_path"] != "/chat" {
		t.Fatalf("bad: %+v %v", resp, *got)
	}
}

func TestOpenAICompatibleCloudAdapters(t *testing.T) {
	for _, tc := range []struct {
		name string
		new  func(config.ProviderConfig) *OpenAICompatible
	}{
		{"qwen", NewQwen}, {"sambanova", NewSambaNova},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, got, hdr := capture(t, 200, `{"model":"returned-model","choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":4,"completion_tokens":2}}`, nil)
			p := tc.new(config.ProviderConfig{Name: tc.name, BaseURL: srv.URL, Model: "configured-model", APIKey: "test-secret", Timeout: time.Second})
			resp, err := p.Chat(context.Background(), Request{Messages: []Message{{Role: "user", Content: "hello"}}, JSON: true})
			if err != nil || resp.Text != "ok" || resp.Model != "returned-model" || resp.InputTokens != 4 || resp.OutputTokens != 2 {
				t.Fatalf("bad response: %v %+v", err, resp)
			}
			if (*got)["_path"] != "/chat/completions" || hdr.Get("Authorization") != "Bearer test-secret" {
				t.Fatalf("wrong OpenAI-compatible request: %v %v", *got, hdr)
			}
			if rf, _ := (*got)["response_format"].(map[string]any); rf["type"] != "json_object" {
				t.Fatal("JSON mode not requested")
			}
		})
	}
}

func TestOllamaAdapterAndProbe(t *testing.T) {
	var chats int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			io.WriteString(w, `{"models":[{"name":"qwen:1b"}]}`)
		case "/api/chat":
			atomic.AddInt32(&chats, 1)
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			if body["stream"] != true || body["format"] != "json" {
				w.WriteHeader(400)
				return
			}
			io.WriteString(w, `{"message":{"content":"{\"a\":"},"done":false}`+"\n")
			io.WriteString(w, `{"message":{"content":"1}"},"done":false}`+"\n")
			io.WriteString(w, `{"message":{"content":""},"done":true,"prompt_eval_count":7,"eval_count":3}`+"\n")
		}
	}))
	defer srv.Close()
	o := NewOllama(config.ProviderConfig{BaseURL: srv.URL, Model: "qwen:1b", Enabled: true, Timeout: time.Second})
	if err := o.Probe(context.Background()); err != nil {
		t.Fatal(err)
	}
	resp, err := o.Chat(context.Background(), Request{Messages: []Message{{Role: "user", Content: "x"}}, JSON: true})
	if err != nil || resp.OutputTokens != 3 || resp.Text != `{"a":1}` {
		t.Fatalf("%v %+v", err, resp)
	}
	missing := NewOllama(config.ProviderConfig{BaseURL: srv.URL, Model: "nope", Enabled: true, Timeout: time.Second})
	if err := missing.Probe(context.Background()); err == nil {
		t.Fatal("probe must fail for a missing model")
	}
}

func TestErrorClassificationAndNoKeyLeak(t *testing.T) {
	srv, _, _ := capture(t, 429, `{"error":"slow down"}`, map[string]string{"Retry-After": "7"})
	g := NewGroq(config.ProviderConfig{BaseURL: srv.URL, Model: "m", APIKey: "gsk_SECRETSECRETSECRET123", Timeout: time.Second})
	_, err := g.Chat(context.Background(), req())
	var pe *Error
	if !errors.As(err, &pe) || pe.Class != ClassRateLimit || pe.RetryAfter != 7*time.Second {
		t.Fatalf("bad classification: %+v", err)
	}
	if strings.Contains(err.Error(), "SECRET") {
		t.Fatal("API key leaked into error")
	}
	srv2, _, _ := capture(t, 401, `{"error":"bad key"}`, nil)
	g2 := NewGroq(config.ProviderConfig{BaseURL: srv2.URL, Model: "m", APIKey: "k", Timeout: time.Second})
	_, err = g2.Chat(context.Background(), req())
	if !errors.As(err, &pe) || pe.Class != ClassAuth || pe.Retryable() {
		t.Fatalf("401 should be non-retryable auth: %+v", err)
	}
}

func TestUnconfiguredProvidersSkipped(t *testing.T) {
	g := NewGroq(config.ProviderConfig{BaseURL: "http://127.0.0.1:1", Model: "m"}) // no key
	b := NewMock("b", Capabilities{}, MockStep{Text: "ok"})
	r := NewRouter([]Provider{g, b}, RouterOptions{}, nil, nil, nil)
	resp, err := r.Chat(context.Background(), req())
	if err != nil || resp.Provider != "b" {
		t.Fatalf("%v %+v", err, resp)
	}
}
