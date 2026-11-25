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
		err = runMemoryEval(ctx, envOr("OLLAMA_BASE_URL", "http://localhost:11434"), filepath.Join("docs", "eval", "MEMORY.md"))
	default:
		err = fmt.Errorf("unknown suite %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "eval failed:", err)
		os.Exit(1)
	}
}
