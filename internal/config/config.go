// Package config loads APEX configuration from the environment and an optional .env file.
package config

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ProviderConfig is the per-provider configuration. APIKey is never serialised.
type ProviderConfig struct {
	Name              string        `json:"name"`
	BaseURL           string        `json:"base_url"`
	Model             string        `json:"model"`
	CodeModel         string        `json:"code_model,omitempty"`
	APIKey            string        `json:"-"`
	Timeout           time.Duration `json:"timeout"`
	Enabled           bool          `json:"enabled"`
	FirstTokenTimeout time.Duration `json:"first_token_timeout,omitempty"`
	StallTimeout      time.Duration `json:"stall_timeout,omitempty"`
	Seed              int           `json:"seed,omitempty"`
}

// Config is the full service configuration.
type Config struct {
	Addr              string
	DataDir           string
	DBPath            string
	WorkspacePaths    []string
	APIToken          string `json:"-"`
	AllowedOrigins    []string
	BrowserURL        string
	PythonBin         string
	PythonDir         string
	DashboardDir      string
	Workers           int
	ExecTimeout       time.Duration
	ExecMemoryMB      int
	LogLevel          string
	SearchProvider    string
	SearXNGURL        string
	ProviderOrder     []string
	MaxRetries        int
	Providers         map[string]ProviderConfig
	ChatWait          time.Duration
	OllamaExtraModels []string
	EmbedModel        string
	MaxCostClass      string
	TaskDeadline      time.Duration
	MinFreeDiskMB     int64
	LLMCallTimeout    time.Duration
	StepStallTimeout  time.Duration
	StepMaxRetries    int
	BackoffMax        time.Duration
	QureoEngineURL    string
	QureoEngineToken  string `json:"-"`
}

// Secrets returns every configured secret value so the logger can redact them.
func (c *Config) Secrets() []string {
	var out []string
	for _, p := range c.Providers {
		if p.APIKey != "" {
			out = append(out, p.APIKey)
		}
	}
	if c.APIToken != "" {
		out = append(out, c.APIToken)
	}
	if c.QureoEngineToken != "" {
		out = append(out, c.QureoEngineToken)
	}
	return out
}

// LoadDotEnv reads KEY=VALUE lines from path without overriding variables already set.
func LoadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if _, exists := os.LookupEnv(k); !exists {
			os.Setenv(k, v)
		}
	}
}

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil {
		return v
	}
	return def
}

func envDur(k string, def time.Duration) time.Duration {
	if v, err := time.ParseDuration(os.Getenv(k)); err == nil {
		return v
	}
	return def
}

func splitList(s string, sep string) []string {
	var out []string
	for _, p := range strings.Split(s, sep) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Load builds a Config. root is the repository root used for default relative paths.
func Load(root string) *Config {
	LoadDotEnv(filepath.Join(root, ".env"))
	dataDir := env("APEX_DATA_DIR", filepath.Join(root, "data"))
	ws := splitList(env("APEX_WORKSPACE_PATHS", filepath.Join(dataDir, "workspace")), ":")
	timeout := envDur("APEX_PROVIDER_TIMEOUT", 45*time.Second)
	c := &Config{
		Addr:              env("APEX_ADDR", "127.0.0.1:7070"),
		DataDir:           dataDir,
		DBPath:            env("APEX_DB_PATH", filepath.Join(dataDir, "apex.db")),
		WorkspacePaths:    ws,
		APIToken:          os.Getenv("APEX_API_TOKEN"),
		AllowedOrigins:    splitList(env("APEX_ALLOWED_ORIGINS", "http://127.0.0.1:7070,http://localhost:7070,http://127.0.0.1:5173,http://localhost:5173"), ","),
		BrowserURL:        env("APEX_BROWSER_URL", "http://127.0.0.1:7071"),
		PythonBin:         env("APEX_PYTHON", "python3"),
		PythonDir:         env("APEX_PYTHON_DIR", filepath.Join(root, "python")),
		DashboardDir:      env("APEX_DASHBOARD_DIR", filepath.Join(root, "dashboard", "dist")),
		Workers:           envInt("APEX_WORKERS", 2),
		ExecTimeout:       envDur("APEX_EXEC_TIMEOUT", 10*time.Second),
		ExecMemoryMB:      envInt("APEX_EXEC_MEMORY_MB", 512),
		LogLevel:          env("APEX_LOG_LEVEL", "info"),
		SearchProvider:    env("APEX_SEARCH_PROVIDER", "duckduckgo"),
		SearXNGURL:        os.Getenv("APEX_SEARXNG_URL"),
		ProviderOrder:     splitList(env("APEX_PROVIDER_ORDER", "gemini,groq,qwen,sambanova,cohere,ollama"), ","),
		MaxRetries:        envInt("APEX_PROVIDER_MAX_RETRIES", 2),
		ChatWait:          envDur("APEX_CHAT_WAIT", 120*time.Second),
		OllamaExtraModels: splitList(os.Getenv("OLLAMA_EXTRA_MODELS"), ","),
		EmbedModel:        env("OLLAMA_EMBED_MODEL", "embeddinggemma-2:270m"),
		MaxCostClass:      env("APEX_MAX_COST_CLASS", "high"),
		TaskDeadline:      envDur("APEX_TASK_DEADLINE", 30*time.Minute),
		MinFreeDiskMB:     int64(envInt("APEX_MIN_FREE_DISK_MB", 300)),
		LLMCallTimeout:    envDur("APEX_LLM_CALL_TIMEOUT", 150*time.Second),
		StepStallTimeout:  envDur("APEX_STEP_STALL_TIMEOUT", 10*time.Minute),
		StepMaxRetries:    envInt("APEX_STEP_MAX_RETRIES", 2),
		BackoffMax:        envDur("APEX_BACKOFF_MAX", 8*time.Second),
		QureoEngineURL:    env("QUREO_ENGINE_URL", "http://127.0.0.1:8080"),
		QureoEngineToken:  os.Getenv("QUREO_ENGINE_TOKEN"),
		Providers:         map[string]ProviderConfig{},
	}
	c.Providers["groq"] = ProviderConfig{Name: "groq", BaseURL: env("GROQ_BASE_URL", "https://api.groq.com/openai/v1"),
		Model: env("GROQ_MODEL", "llama-3.3-70b-versatile"), APIKey: os.Getenv("GROQ_API_KEY"), Timeout: timeout}
	c.Providers["gemini"] = ProviderConfig{Name: "gemini", BaseURL: env("GEMINI_BASE_URL", "https://generativelanguage.googleapis.com/v1beta"),
		Model: env("GEMINI_MODEL", "gemini-2.5-flash"), APIKey: os.Getenv("GEMINI_API_KEY"), Timeout: timeout}
	c.Providers["cohere"] = ProviderConfig{Name: "cohere", BaseURL: env("COHERE_BASE_URL", "https://api.cohere.com/v2"),
		Model: env("COHERE_MODEL", "command-a-03-2025"), APIKey: os.Getenv("COHERE_API_KEY"), Timeout: timeout}
	// Qwen Cloud and SambaNova expose OpenAI-compatible chat-completions APIs.
	// Model and endpoint remain explicit configuration because availability varies by account and region.
	c.Providers["qwen"] = ProviderConfig{Name: "qwen", BaseURL: env("QWEN_BASE_URL", "https://dashscope.aliyuncs.com/compatible-mode/v1"),
		Model: env("QWEN_MODEL", "qwen-plus"), APIKey: os.Getenv("QWEN_API_KEY"), Timeout: timeout}
	c.Providers["sambanova"] = ProviderConfig{Name: "sambanova", BaseURL: env("SAMBANOVA_BASE_URL", "https://api.sambanova.ai/v1"),
		Model: env("SAMBANOVA_MODEL", "Meta-Llama-3.3-70B-Instruct"), APIKey: os.Getenv("SAMBANOVA_API_KEY"), Timeout: timeout}
	c.Providers["ollama"] = ProviderConfig{Name: "ollama", BaseURL: env("OLLAMA_BASE_URL", "http://localhost:11434"),
		Model: env("OLLAMA_MODEL", "qwen2.5-coder:3b"), CodeModel: env("OLLAMA_CODE_MODEL", ""), Timeout: envDur("OLLAMA_TIMEOUT", 180*time.Second),
		FirstTokenTimeout: envDur("OLLAMA_FIRST_TOKEN_TIMEOUT", 120*time.Second), StallTimeout: envDur("OLLAMA_STALL_TIMEOUT", 30*time.Second), Seed: envInt("OLLAMA_SEED", 0)}
	for k, p := range c.Providers {
		p.Enabled = p.APIKey != "" || k == "ollama"
		if k == "ollama" && env("OLLAMA_ENABLED", "true") == "false" {
			p.Enabled = false
		}
		c.Providers[k] = p
	}
	return c
}
