// Command apexd runs the APEX agent service (REST + WebSocket API, task workers, dashboard).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/apex-agent/apex/internal/app"
	"github.com/apex-agent/apex/internal/config"
)

func main() {
	check := flag.Bool("check", false, "load config, open the database, print a summary and exit")
	flag.Parse()

	root := app.RepoRoot()
	cfg := config.Load(root)
	a, err := app.New(cfg, app.Options{})
	if err != nil {
		fmt.Fprintln(os.Stderr, "startup failed:", err)
		os.Exit(1)
	}
	if *check {
		fmt.Printf("APEX root=%s addr=%s db=%s browser=%s\n", root, cfg.Addr, cfg.DBPath, cfg.BrowserURL)
		for _, s := range a.Router.Statuses() {
			fmt.Printf("  provider %-7s configured=%-5v model=%s\n", s.Name, s.Configured, s.Model)
		}
		a.Close()
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := a.Start(ctx); err != nil {
		a.Log.Error("agent start failed", "err", err)
		os.Exit(1)
	}
	srv := a.HTTPServer()
	go func() {
		a.Log.Info("APEX listening", "addr", cfg.Addr, "dashboard", "http://"+cfg.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			a.Log.Error("http server failed", "err", err)
			stop()
		}
	}()
	<-ctx.Done()
	a.Log.Info("shutting down: checkpointing running tasks")
	sctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = srv.Shutdown(sctx)
	a.Close()
}
