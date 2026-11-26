// Command apexeval runs APEX evaluation suites and writes reports under docs/eval/.
//
//	go run ./cmd/apexeval memory        # semantic retrieval precision/recall (needs Ollama embeddings)
//	go run ./cmd/apexeval programming   # live programming benchmark with hidden tests (needs a provider)
//	go run ./cmd/apexeval providers     # identical tasks across every configured provider/model
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: apexeval memory|programming|providers")
		os.Exit(2)
	}
	ctx := context.Background()
	_ = os.MkdirAll("docs/eval", 0o755)
	var err error
	switch os.Args[1] {
	case "memory":
		err = runMemoryEval(ctx, envOr("OLLAMA_BASE_URL", "http://localhost:11434"), filepath.Join("docs", "eval", "MEMORY-dev.md"))
	case "memory-test":
		err = runMemoryTest(ctx, envOr("OLLAMA_BASE_URL", "http://localhost:11434"), filepath.Join("docs", "eval", "MEMORY.md"))
	case "programming-validate":
		err = validateHarness(ctx)
	case "programming":
		label := envOr("APEX_EVAL_LABEL", "B-independent-tests")
		dctx, cancel := context.WithTimeout(ctx, envDurOr("APEX_EVAL_DEADLINE", 150*time.Minute)) // every evaluation has a deadline
		defer cancel()
		err = runProgrammingEval(dctx, label, filepath.Join("docs", "eval", "programming-"+label+".json"))
	case "browser":
		dctx, cancel := context.WithTimeout(ctx, envDurOr("APEX_EVAL_DEADLINE", 120*time.Minute))
		defer cancel()
		err = runBrowserEval(dctx, filepath.Join("docs", "eval", envOr("APEX_EVAL_OUT", "BROWSER")+".json"))
	case "browser-report":
		err = summarizeBrowser(filepath.Join("docs", "eval", "BROWSER.json"), filepath.Join("docs", "eval", "BROWSER.md"))
	case "providers":
		dctx, cancel := context.WithTimeout(ctx, envDurOr("APEX_EVAL_DEADLINE", 60*time.Minute))
		defer cancel()
		err = runProviderEval(dctx, filepath.Join("docs", "eval", "PROVIDERS.md"))
	case "programming-report":
		files, _ := filepath.Glob(filepath.Join("docs", "eval", "programming-*.json"))
		err = summarizeProgramming(files, filepath.Join("docs", "eval", "PROGRAMMING.md"))
	default:
		err = fmt.Errorf("unknown suite %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "eval failed:", err)
		os.Exit(1)
	}
}

func envDurOr(k string, d time.Duration) time.Duration {
	if v, err := time.ParseDuration(os.Getenv(k)); err == nil {
		return v
	}
	return d
}
