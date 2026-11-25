package providers

import (
	"context"
	"encoding/json"
	"fmt"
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

func (g *Groq) Name() string                 { return "groq" }
func (g *Groq) Model(string) string          { return g.cfg.Model }
func (g *Groq) Configured() bool             { return g.cfg.APIKey != "" }
func (g *Groq) Capabilities() Capabilities {
	return Capabilities{JSONMode: true, Code: 0.8, Reasoning: 0.8, Arabic: 0.6}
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

func (g *Gemini) Name() string        { return "gemini" }
func (g *Gemini) Model(string) string { return g.cfg.Model }
func (g *Gemini) Configured() bool    { return g.cfg.APIKey != "" }
func (g *Gemini) Capabilities() Capabilities {
	return Capabilities{JSONMode: true, Code: 0.85, Reasoning: 0.85, Arabic: 0.85}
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

func (c *Cohere) Name() string        { return "cohere" }
func (c *Cohere) Model(string) string { return c.cfg.Model }
func (c *Cohere) Configured() bool    { return c.cfg.APIKey != "" }
func (c *Cohere) Capabilities() Capabilities {
	return Capabilities{JSONMode: true, Code: 0.7, Reasoning: 0.75, Arabic: 0.8}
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

func (o *Ollama) Name() string { return "ollama" }
func (o *Ollama) Model(taskType string) string {
	if taskType == TaskCode && o.cfg.CodeModel != "" {
		return o.cfg.CodeModel
	}
	return o.cfg.Model
}
func (o *Ollama) Configured() bool { return o.cfg.Enabled && o.cfg.BaseURL != "" }
func (o *Ollama) Capabilities() Capabilities {
	return Capabilities{JSONMode: true, Code: 0.55, Reasoning: 0.4, Arabic: 0.3, Local: true}
}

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
		"stream":   false,
		"options":  map[string]any{"temperature": req.Temperature, "num_predict": maxTokens(req)},
	}
	if req.JSON {
		body["format"] = "json"
	}
	var out ollamaResp
	start := time.Now()
	if err := postJSON(ctx, o.client, "ollama", strings.TrimRight(o.cfg.BaseURL, "/")+"/api/chat", nil, body, &out); err != nil {
		return nil, err
	}
	if strings.TrimSpace(out.Message.Content) == "" {
		return nil, &Error{Provider: "ollama", Class: ClassEmpty, Msg: "no content"}
	}
	return &Response{Text: out.Message.Content, Provider: "ollama", Model: model,
		InputTokens: out.PromptEvalCount, OutputTokens: out.EvalCount, LatencyMS: ms(start)}, nil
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

func ms(start time.Time) float64 { return float64(time.Since(start).Microseconds()) / 1000 }

// FromConfig builds the standard adapters.
func FromConfig(cfg *config.Config) []Provider {
	return []Provider{
		NewGroq(cfg.Providers["groq"]),
		NewGemini(cfg.Providers["gemini"]),
		NewCohere(cfg.Providers["cohere"]),
		NewOllama(cfg.Providers["ollama"]),
	}
}
