package providers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/apex-agent/apex/internal/config"
)

func newClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 45 * time.Second
	}
	return &http.Client{Timeout: timeout + 5*time.Second}
}

// ---------------- Groq (OpenAI-compatible Chat Completions) ----------------

// Groq adapter. Docs: https://console.groq.com/docs/api-reference#chat
type Groq struct {
	cfg    config.ProviderConfig
	client *http.Client
}

// NewGroq creates the Groq adapter.
func NewGroq(cfg config.ProviderConfig) *Groq { return &Groq{cfg: cfg, client: newClient(cfg.Timeout)} }

func (g *Groq) Name() string               { return "groq" }
func (g *Groq) Model(string) string        { return g.cfg.Model }
func (g *Groq) Configured() bool           { return g.cfg.APIKey != "" }
func (g *Groq) CallTimeout() time.Duration { return g.cfg.Timeout }
func (g *Groq) Capabilities() Capabilities { return ModelCaps("groq", g.cfg.Model) }

// Probe checks the key and reachability via the model list (no generation cost).
func (g *Groq) Probe(ctx context.Context) error {
	return getProbe(ctx, g.client, "groq", strings.TrimRight(g.cfg.BaseURL, "/")+"/models", map[string]string{"Authorization": "Bearer " + g.cfg.APIKey})
}

type oaiResp struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
	Model string `json:"model"`
}

// OpenAICompatible implements the common chat-completions contract used by Qwen
// Cloud and SambaNova. It deliberately contains no vendor credentials or account
// assumptions: each provider is fully configured through ProviderConfig.
type OpenAICompatible struct {
	cfg    config.ProviderConfig
	client *http.Client
}

func NewQwen(cfg config.ProviderConfig) *OpenAICompatible {
	if cfg.Name == "" {
		cfg.Name = "qwen"
	}
	return &OpenAICompatible{cfg: cfg, client: newClient(cfg.Timeout)}
}

func NewSambaNova(cfg config.ProviderConfig) *OpenAICompatible {
	if cfg.Name == "" {
		cfg.Name = "sambanova"
	}
	return &OpenAICompatible{cfg: cfg, client: newClient(cfg.Timeout)}
}

func (p *OpenAICompatible) Name() string               { return p.cfg.Name }
func (p *OpenAICompatible) Model(string) string        { return p.cfg.Model }
func (p *OpenAICompatible) Configured() bool           { return p.cfg.APIKey != "" && p.cfg.BaseURL != "" }
func (p *OpenAICompatible) CallTimeout() time.Duration { return p.cfg.Timeout }
func (p *OpenAICompatible) Capabilities() Capabilities { return ModelCaps(p.Name(), p.cfg.Model) }

func (p *OpenAICompatible) Probe(ctx context.Context) error {
	return getProbe(ctx, p.client, p.Name(), strings.TrimRight(p.cfg.BaseURL, "/")+"/models", map[string]string{"Authorization": "Bearer " + p.cfg.APIKey})
}

func (p *OpenAICompatible) Chat(ctx context.Context, req Request) (*Response, error) {
	body := map[string]any{
		"model": p.cfg.Model, "messages": allMessages(req),
		"temperature": req.Temperature, "max_tokens": maxTokens(req),
	}
	if req.JSON {
		body["response_format"] = map[string]string{"type": "json_object"}
	}
	var out oaiResp
	start := time.Now()
	if err := postJSON(ctx, p.client, p.Name(), strings.TrimRight(p.cfg.BaseURL, "/")+"/chat/completions",
		map[string]string{"Authorization": "Bearer " + p.cfg.APIKey}, body, &out); err != nil {
		return nil, err
	}
	if len(out.Choices) == 0 || strings.TrimSpace(out.Choices[0].Message.Content) == "" {
		return nil, &Error{Provider: p.Name(), Class: ClassEmpty, Msg: "no content"}
	}
	model := p.cfg.Model
	if out.Model != "" {
		model = out.Model
	}
	return &Response{Text: out.Choices[0].Message.Content, Provider: p.Name(), Model: model,
		InputTokens: out.Usage.PromptTokens, OutputTokens: out.Usage.CompletionTokens, LatencyMS: ms(start)}, nil
}

func (g *Groq) Chat(ctx context.Context, req Request) (*Response, error) {
	body := map[string]any{
		"model":       g.cfg.Model,
		"messages":    allMessages(req),
		"temperature": req.Temperature,
		"max_tokens":  maxTokens(req),
	}
	if req.JSON {
		body["response_format"] = map[string]string{"type": "json_object"}
	}
	var out oaiResp
	start := time.Now()
	if err := postJSON(ctx, g.client, "groq", strings.TrimRight(g.cfg.BaseURL, "/")+"/chat/completions",
		map[string]string{"Authorization": "Bearer " + g.cfg.APIKey}, body, &out); err != nil {
		return nil, err
	}
	if len(out.Choices) == 0 || strings.TrimSpace(out.Choices[0].Message.Content) == "" {
		return nil, &Error{Provider: "groq", Class: ClassEmpty, Msg: "no content"}
	}
	return &Response{Text: out.Choices[0].Message.Content, Provider: "groq", Model: g.cfg.Model,
		InputTokens: out.Usage.PromptTokens, OutputTokens: out.Usage.CompletionTokens, LatencyMS: ms(start)}, nil
}

// ---------------- Google Gemini (generateContent) ----------------

// Gemini adapter. Docs: https://ai.google.dev/api/generate-content
type Gemini struct {
	cfg    config.ProviderConfig
	client *http.Client
}

// NewGemini creates the Gemini adapter.
func NewGemini(cfg config.ProviderConfig) *Gemini {
	return &Gemini{cfg: cfg, client: newClient(cfg.Timeout)}
}

func (g *Gemini) Name() string               { return "gemini" }
func (g *Gemini) Model(string) string        { return g.cfg.Model }
func (g *Gemini) Configured() bool           { return g.cfg.APIKey != "" }
func (g *Gemini) CallTimeout() time.Duration { return g.cfg.Timeout }
func (g *Gemini) Capabilities() Capabilities { return ModelCaps("gemini", g.cfg.Model) }

// Probe checks the key and reachability via the model list (no generation cost).
func (g *Gemini) Probe(ctx context.Context) error {
	return getProbe(ctx, g.client, "gemini", strings.TrimRight(g.cfg.BaseURL, "/")+"/models?pageSize=1", map[string]string{"x-goog-api-key": g.cfg.APIKey})
}

type geminiResp struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	UsageMetadata struct {
		PromptTokenCount     int `json:"promptTokenCount"`
		CandidatesTokenCount int `json:"candidatesTokenCount"`
	} `json:"usageMetadata"`
}

func (g *Gemini) Chat(ctx context.Context, req Request) (*Response, error) {
	var contents []map[string]any
	for _, m := range req.Messages {
		role := "user"
		if m.Role == "assistant" {
			role = "model"
		}
		contents = append(contents, map[string]any{"role": role, "parts": []map[string]string{{"text": m.Content}}})
	}
	gen := map[string]any{"temperature": req.Temperature, "maxOutputTokens": maxTokens(req)}
	if req.JSON {
		gen["responseMimeType"] = "application/json"
	}
	body := map[string]any{"contents": contents, "generationConfig": gen}
	if req.System != "" {
		body["systemInstruction"] = map[string]any{"parts": []map[string]string{{"text": req.System}}}
	}
	var out geminiResp
	start := time.Now()
	u := fmt.Sprintf("%s/models/%s:generateContent", strings.TrimRight(g.cfg.BaseURL, "/"), url.PathEscape(g.cfg.Model))
	// The key travels in a header, never in the URL, so it cannot leak through URL logging.
	if err := postJSON(ctx, g.client, "gemini", u, map[string]string{"x-goog-api-key": g.cfg.APIKey}, body, &out); err != nil {
		return nil, err
	}
	var sb strings.Builder
	if len(out.Candidates) > 0 {
		for _, p := range out.Candidates[0].Content.Parts {
			sb.WriteString(p.Text)
		}
	}
	if strings.TrimSpace(sb.String()) == "" {
		return nil, &Error{Provider: "gemini", Class: ClassEmpty, Msg: "no content"}
	}
	return &Response{Text: sb.String(), Provider: "gemini", Model: g.cfg.Model,
		InputTokens: out.UsageMetadata.PromptTokenCount, OutputTokens: out.UsageMetadata.CandidatesTokenCount, LatencyMS: ms(start)}, nil
}

// ---------------- Cohere (v2 chat) ----------------

// Cohere adapter. Docs: https://docs.cohere.com/reference/chat
type Cohere struct {
	cfg    config.ProviderConfig
	client *http.Client
}

// NewCohere creates the Cohere adapter.
func NewCohere(cfg config.ProviderConfig) *Cohere {
	return &Cohere{cfg: cfg, client: newClient(cfg.Timeout)}
}

func (c *Cohere) Name() string               { return "cohere" }
func (c *Cohere) Model(string) string        { return c.cfg.Model }
func (c *Cohere) Configured() bool           { return c.cfg.APIKey != "" }
func (c *Cohere) CallTimeout() time.Duration { return c.cfg.Timeout }
func (c *Cohere) Capabilities() Capabilities { return ModelCaps("cohere", c.cfg.Model) }

// Probe checks the key and reachability via the model list (no generation cost).
func (c *Cohere) Probe(ctx context.Context) error {
	base := strings.Replace(strings.TrimRight(c.cfg.BaseURL, "/"), "/v2", "/v1", 1)
	return getProbe(ctx, c.client, "cohere", base+"/models?page_size=1", map[string]string{"Authorization": "Bearer " + c.cfg.APIKey})
}

type cohereResp struct {
	Message struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"message"`
	Usage struct {
		Tokens struct {
			InputTokens  float64 `json:"input_tokens"`
			OutputTokens float64 `json:"output_tokens"`
		} `json:"tokens"`
	} `json:"usage"`
}

func (c *Cohere) Chat(ctx context.Context, req Request) (*Response, error) {
	body := map[string]any{
		"model":       c.cfg.Model,
		"messages":    allMessages(req),
		"temperature": req.Temperature,
		"max_tokens":  maxTokens(req),
	}
	if req.JSON {
		body["response_format"] = map[string]string{"type": "json_object"}
	}
	var out cohereResp
	start := time.Now()
	if err := postJSON(ctx, c.client, "cohere", strings.TrimRight(c.cfg.BaseURL, "/")+"/chat",
		map[string]string{"Authorization": "Bearer " + c.cfg.APIKey}, body, &out); err != nil {
		return nil, err
	}
	var sb strings.Builder
	for _, p := range out.Message.Content {
		if p.Type == "" || p.Type == "text" {
			sb.WriteString(p.Text)
		}
	}
	if strings.TrimSpace(sb.String()) == "" {
		return nil, &Error{Provider: "cohere", Class: ClassEmpty, Msg: "no content"}
	}
	return &Response{Text: sb.String(), Provider: "cohere", Model: c.cfg.Model,
		InputTokens: int(out.Usage.Tokens.InputTokens), OutputTokens: int(out.Usage.Tokens.OutputTokens), LatencyMS: ms(start)}, nil
}

// ---------------- Ollama (local) ----------------

// Ollama adapter. Docs: https://github.com/ollama/ollama/blob/main/docs/api.md
type Ollama struct {
	cfg    config.ProviderConfig
	client *http.Client
}

// NewOllama creates the Ollama adapter.
func NewOllama(cfg config.ProviderConfig) *Ollama {
	return &Ollama{cfg: cfg, client: newClient(cfg.Timeout)}
}

func (o *Ollama) Name() string {
	if o.cfg.Name != "" && o.cfg.Name != "ollama" {
		return o.cfg.Name
	}
	return "ollama"
}
func (o *Ollama) Model(taskType string) string {
	if taskType == TaskCode && o.cfg.CodeModel != "" {
		return o.cfg.CodeModel
	}
	return o.cfg.Model
}
func (o *Ollama) Configured() bool           { return o.cfg.Enabled && o.cfg.BaseURL != "" }
func (o *Ollama) CallTimeout() time.Duration { return o.cfg.Timeout }
func (o *Ollama) Capabilities() Capabilities { return ModelCaps("ollama", o.cfg.Model) }

type ollamaResp struct {
	Message struct {
		Content string `json:"content"`
	} `json:"message"`
	PromptEvalCount int `json:"prompt_eval_count"`
	EvalCount       int `json:"eval_count"`
}

func (o *Ollama) Chat(ctx context.Context, req Request) (*Response, error) {
	model := o.Model(req.TaskType)
	body := map[string]any{
		"model":    model,
		"messages": allMessages(req),
		"stream":   true, // streamed so a stalled generation is detected instead of waiting forever
		"options":  map[string]any{"temperature": req.Temperature, "num_predict": maxTokens(req)},
	}
	if o.cfg.Seed != 0 {
		body["options"].(map[string]any)["seed"] = o.cfg.Seed // reproducible sampling for evaluations
	}
	if req.JSON {
		body["format"] = "json"
	}
	b, _ := json.Marshal(body)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(o.cfg.BaseURL, "/")+"/api/chat", bytes.NewReader(b))
	if err != nil {
		return nil, &Error{Provider: o.Name(), Class: ClassBadRequest, Msg: "invalid request"}
	}
	hreq.Header.Set("Content-Type", "application/json")
	start := time.Now()
	resp, err := o.client.Do(hreq)
	if err != nil {
		return nil, AsError(o.Name(), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, &Error{Provider: o.Name(), Status: resp.StatusCode, Class: classifyStatus(resp.StatusCode), Msg: strings.TrimSpace(string(data))}
	}
	type chunk struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		Done            bool   `json:"done"`
		Error           string `json:"error"`
		PromptEvalCount int    `json:"prompt_eval_count"`
		EvalCount       int    `json:"eval_count"`
	}
	lines := make(chan []byte, 64)
	readErr := make(chan error, 1)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 64*1024), 4<<20)
		for sc.Scan() {
			line := append([]byte(nil), sc.Bytes()...)
			select {
			case lines <- line:
			case <-ctx.Done():
				return
			}
		}
		readErr <- sc.Err()
	}()
	first, idle := o.cfg.FirstTokenTimeout, o.cfg.StallTimeout
	if first <= 0 {
		first = 120 * time.Second
	}
	if idle <= 0 {
		idle = 30 * time.Second
	}
	timer := time.NewTimer(first)
	defer timer.Stop()
	var sb strings.Builder
	var final chunk
	got := false
	for {
		select {
		case <-ctx.Done():
			return nil, AsError(o.Name(), ctx.Err())
		case <-timer.C:
			cancel()
			phase := "first output"
			wait := first
			if got {
				phase, wait = "further output", idle
			}
			return nil, &Error{Provider: o.Name(), Class: ClassTimeout, Msg: fmt.Sprintf("stalled: no %s for %s", phase, wait)}
		case line, ok := <-lines:
			if !ok {
				if err := <-readErr; err != nil && ctx.Err() == nil {
					return nil, &Error{Provider: o.Name(), Class: ClassNetwork, Msg: "stream read failed: " + err.Error()}
				}
				return nil, &Error{Provider: o.Name(), Class: ClassServer, Msg: "incomplete response: stream ended before completion"}
			}
			var c chunk
			if len(bytes.TrimSpace(line)) == 0 {
				continue
			}
			if err := json.Unmarshal(line, &c); err != nil {
				return nil, &Error{Provider: o.Name(), Class: ClassServer, Msg: "invalid stream chunk"}
			}
			if c.Error != "" {
				return nil, &Error{Provider: o.Name(), Class: ClassServer, Msg: c.Error}
			}
			if !got && req.Observer != nil {
				req.Observer(o.Name(), model, "streaming", 0)
			}
			got = true
			sb.WriteString(c.Message.Content)
			if c.Done {
				final = c
				if strings.TrimSpace(sb.String()) == "" {
					return nil, &Error{Provider: o.Name(), Class: ClassEmpty, Msg: "no content"}
				}
				return &Response{Text: sb.String(), Provider: o.Name(), Model: model, InputTokens: final.PromptEvalCount, OutputTokens: final.EvalCount, LatencyMS: ms(start)}, nil
			}
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(idle)
		}
	}
}

// Probe checks Ollama is reachable and the configured model is installed.
func (o *Ollama) Probe(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(o.cfg.BaseURL, "/")+"/api/tags", nil)
	resp, err := o.client.Do(req)
	if err != nil {
		return AsError("ollama", err)
	}
	defer resp.Body.Close()
	var tags struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tags); err != nil {
		return &Error{Provider: "ollama", Class: ClassServer, Msg: "bad /api/tags response"}
	}
	for _, m := range tags.Models {
		if m.Name == o.cfg.Model || m.Name == o.cfg.Model+":latest" {
			return nil
		}
	}
	return &Error{Provider: "ollama", Class: ClassBadRequest, Msg: "model " + o.cfg.Model + " is not installed (run: ollama pull " + o.cfg.Model + ")"}
}

func getProbe(ctx context.Context, c *http.Client, provider, u string, hdr map[string]string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := c.Do(req)
	if err != nil {
		return AsError(provider, err)
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		return &Error{Provider: provider, Status: resp.StatusCode, Class: classifyStatus(resp.StatusCode), RetryAfter: parseRetryAfter(resp.Header), Msg: "health probe failed"}
	}
	return nil
}

func ms(start time.Time) float64 { return float64(time.Since(start).Microseconds()) / 1000 }

// FromConfig builds the standard adapters. Extra local models (OLLAMA_EXTRA_MODELS) become separate providers
// named "ollama/<model>" so routing and benchmarks can compare them.
func FromConfig(cfg *config.Config) []Provider {
	ps := []Provider{
		NewGroq(cfg.Providers["groq"]),
		NewGemini(cfg.Providers["gemini"]),
		NewCohere(cfg.Providers["cohere"]),
		NewQwen(cfg.Providers["qwen"]),
		NewSambaNova(cfg.Providers["sambanova"]),
		NewOllama(cfg.Providers["ollama"]),
	}
	for _, m := range cfg.OllamaExtraModels {
		oc := cfg.Providers["ollama"]
		oc.Name, oc.Model, oc.CodeModel = "ollama/"+m, m, ""
		ps = append(ps, NewOllama(oc))
	}
	return ps
}
