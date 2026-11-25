//go:build live

// Package live contains LIVE smoke tests that call real providers. They run only with `-tags live`
// and skip any provider that is not configured (no key / Ollama unreachable). Nothing here is mocked.
package live

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apex-agent/apex/internal/config"
	"github.com/apex-agent/apex/internal/providers"
)

func cfg(t *testing.T) *config.Config {
	wd, _ := os.Getwd()
	return config.Load(filepath.Dir(filepath.Dir(wd)))
}

func TestLiveProviders(t *testing.T) {
	c := cfg(t)
	for _, p := range providers.FromConfig(c) {
		p := p
		t.Run(p.Name(), func(t *testing.T) {
			if !p.Configured() {
				t.Skipf("%s not configured", p.Name())
			}
			if pr, ok := p.(providers.Prober); ok {
				if err := pr.Probe(context.Background()); err != nil {
					t.Skipf("%s not reachable: %v", p.Name(), err)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			start := time.Now()
			resp, err := p.Chat(ctx, providers.Request{
				Messages: []providers.Message{{Role: "user", Content: `Return JSON {"sum": <2+3>} only.`}},
				JSON:     true, Temperature: 0, MaxTokens: 50, TaskType: providers.TaskClassify,
			})
			if err != nil {
				t.Fatalf("live call failed: %v", err)
			}
			raw, ok := providers.ExtractJSON(resp.Text)
			if !ok || !strings.Contains(raw, "5") {
				t.Fatalf("unexpected reply %q", resp.Text)
			}
			t.Logf("live_test %s/%s ok in %s (in=%d out=%d tokens)", resp.Provider, resp.Model, time.Since(start).Round(time.Millisecond), resp.InputTokens, resp.OutputTokens)
		})
	}
}
