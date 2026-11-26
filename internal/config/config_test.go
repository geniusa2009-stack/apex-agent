package config

import (
	"testing"
	"time"
)

// Every documented liveness knob must actually be read from the environment.
func TestLivenessSettingsLoadFromEnv(t *testing.T) {
	t.Setenv("APEX_LLM_CALL_TIMEOUT", "77s")
	t.Setenv("APEX_STEP_STALL_TIMEOUT", "3m")
	t.Setenv("APEX_STEP_MAX_RETRIES", "5")
	t.Setenv("APEX_BACKOFF_MAX", "2s")
	t.Setenv("APEX_TASK_DEADLINE", "11m")
	t.Setenv("APEX_MIN_FREE_DISK_MB", "123")
	t.Setenv("OLLAMA_FIRST_TOKEN_TIMEOUT", "9s")
	t.Setenv("OLLAMA_STALL_TIMEOUT", "4s")
	t.Setenv("OLLAMA_SEED", "42")
	c := Load(t.TempDir())
	if c.LLMCallTimeout != 77*time.Second || c.StepStallTimeout != 3*time.Minute || c.StepMaxRetries != 5 || c.BackoffMax != 2*time.Second ||
		c.TaskDeadline != 11*time.Minute || c.MinFreeDiskMB != 123 {
		t.Fatalf("agent settings not loaded: %+v", c)
	}
	o := c.Providers["ollama"]
	if o.FirstTokenTimeout != 9*time.Second || o.StallTimeout != 4*time.Second || o.Seed != 42 {
		t.Fatalf("ollama settings not loaded: %+v", o)
	}
}

func TestLivenessDefaults(t *testing.T) {
	c := Load(t.TempDir())
	if c.LLMCallTimeout != 150*time.Second || c.StepStallTimeout != 10*time.Minute || c.StepMaxRetries != 2 || c.BackoffMax != 8*time.Second {
		t.Fatalf("defaults: %v %v %v %v", c.LLMCallTimeout, c.StepStallTimeout, c.StepMaxRetries, c.BackoffMax)
	}
}

func TestCloudProviderSettingsLoadFromEnv(t *testing.T) {
	t.Setenv("QWEN_API_KEY", "qwen-test")
	t.Setenv("QWEN_BASE_URL", "http://qwen.test/v1")
	t.Setenv("QWEN_MODEL", "qwen-test-model")
	t.Setenv("SAMBANOVA_API_KEY", "samba-test")
	t.Setenv("SAMBANOVA_BASE_URL", "http://samba.test/v1")
	t.Setenv("SAMBANOVA_MODEL", "samba-test-model")
	c := Load(t.TempDir())
	for _, name := range []string{"qwen", "sambanova"} {
		p := c.Providers[name]
		if !p.Enabled || p.APIKey == "" || p.BaseURL == "" || p.Model == "" {
			t.Fatalf("%s not loaded safely: %+v", name, p)
		}
	}
}

func TestQureoEngineSettingsLoadFromEnv(t *testing.T) {
	t.Setenv("QUREO_ENGINE_URL", "http://127.0.0.1:18080")
	t.Setenv("QUREO_ENGINE_TOKEN", "local-test-token")
	c := Load(t.TempDir())
	if c.QureoEngineURL != "http://127.0.0.1:18080" || c.QureoEngineToken != "local-test-token" {
		t.Fatalf("QUREO settings not loaded: %+v", c)
	}
	for _, secret := range c.Secrets() {
		if secret == "local-test-token" {
			return
		}
	}
	t.Fatal("QUREO token must be redacted as a secret")
}
