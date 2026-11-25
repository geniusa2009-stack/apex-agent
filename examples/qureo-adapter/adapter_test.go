package qureoadapter

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apex-agent/apex/internal/agent"
	"github.com/apex-agent/apex/internal/app"
	"github.com/apex-agent/apex/internal/config"
	"github.com/apex-agent/apex/internal/providers"
	"github.com/apex-agent/apex/internal/research"
	"github.com/apex-agent/apex/pkg/apexclient"
)

// Runs a real APEX instance in-process (mocked providers, real sandbox) and drives it only via the public client.
func TestAdapterAgainstRealAPI(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Load(dir)
	cfg.DataDir, cfg.DBPath = dir, filepath.Join(dir, "apex.db")
	wd, _ := os.Getwd()
	cfg.PythonDir = filepath.Join(wd, "..", "..", "python")
	cfg.BrowserURL = "http://127.0.0.1:1"
	devnull, _ := os.Open(os.DevNull)
	a, err := app.New(cfg, app.Options{Providers: []providers.Provider{}, Searcher: &research.Multi{}, LogOutput: devnull, AgentOpt: &agent.Options{Workers: 1}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer a.Close()
	a.Start(ctx)
	srv := httptest.NewServer(a.Server.Handler())
	defer srv.Close()

	ad := &Adapter{Client: apexclient.New(srv.URL, ""), Timeout: time.Minute}
	res, err := ad.Ask(ctx, HostRequest{HostRequestID: "host-42", Text: "run this:\n```python\nprint(6*7)\n```"})
	if err != nil {
		t.Fatal(err)
	}
	if res.HostRequestID != "host-42" || res.State != "completed" || !res.Tested || !strings.Contains(res.Answer, "42") {
		t.Fatalf("%+v", res)
	}
	ar, err := ad.Ask(ctx, HostRequest{Text: "مرحبا", Lang: "ar"})
	if err != nil || !strings.Contains(ar.Answer, "APEX") {
		t.Fatalf("%v %+v", err, ar)
	}
	got := make(chan apexclient.Event, 16)
	ectx, ecancel := context.WithTimeout(ctx, 5*time.Second)
	defer ecancel()
	go ad.Client.Events(ectx, func(e apexclient.Event) { got <- e })
	select {
	case e := <-got:
		if e.Type == "" {
			t.Fatal("empty event")
		}
	case <-ectx.Done():
		t.Fatal("no events received")
	}
}
