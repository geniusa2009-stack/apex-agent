package agent

// The unified QUREO doctrine must reach the model: this test proves the solver prompt carries the original Codex
// bot's rules, so the instruction system is loaded by the running agent rather than only archived on disk.

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/apex-agent/apex/internal/providers"
	"github.com/apex-agent/apex/internal/tools"
)

func TestSolverPromptCarriesTheIntegratedDoctrine(t *testing.T) {
	mock := providers.NewMock("capture", providers.Capabilities{Code: 0.9, Reasoning: 0.8}, providers.MockStep{Text: "print(\"hello\")"})
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	router := providers.NewRouter([]providers.Provider{mock}, providers.RouterOptions{MaxRetries: 1, BaseBackoff: time.Millisecond}, nil, nil, log)
	a := &Agent{llm: router, log: log}
	reg := tools.NewRegistry(nil, nil, nil, nil)
	a.registerQureoTools(reg)
	ex := map[string]any{"statement": "جرّب كتابة الكود!\n(1) اطبع \"hello\"", "language": "python", "exercise_type": "print"}
	if _, err := reg.Execute(context.Background(), "llm.qureo_solve", &tools.Call{Args: map[string]any{"exercise": ex}}); err != nil {
		t.Fatalf("llm.qureo_solve: %v", err)
	}
	if len(mock.Calls) == 0 {
		t.Fatal("the model was never called")
	}
	last := mock.Calls[len(mock.Calls)-1]
	prompt := last.System + "\n" + last.Messages[0].Content
	if !strings.Contains(prompt, "QUREO doctrine") && !strings.Contains(prompt, "عقيدة QUREO") {
		t.Fatalf("the solver prompt does not carry the doctrine:\n%s", prompt[:min(500, len(prompt))])
	}
	for _, want := range []string{"hidden answer", "mastery", "locked"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the doctrine rule %q is missing from the prompt", want)
		}
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
