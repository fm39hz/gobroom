package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/daemon"
)

func TestDaemonConfigPreservesIPCAndSpoolPaths(t *testing.T) {
	config := daemonConfig(daemon.Config{HTTPEnabled: true, RuntimeSpoolMaxBytes: 1024}, "/tmp/gobroom.db", "/tmp/gobroom.spool", "/run/user/1/gobroom.sock", "https://auth.example.com", "127.0.0.1:8123")
	if config.DBPath != "/tmp/gobroom.db" || config.RuntimeSpoolPath != "/tmp/gobroom.spool" || config.IPCPath != "/run/user/1/gobroom.sock" || config.RuntimeSpoolMaxBytes != 1024 || config.CallbackIngress.PublicOrigin != "https://auth.example.com" || config.CallbackIngress.ListenAddress != "127.0.0.1:8123" {
		t.Fatalf("daemon configuration lost command-line paths/defaults: %#v", config)
	}
}

func TestStockDaemonRegistersProviderModulesWithoutTUI(t *testing.T) {
	root := t.TempDir()
	config := daemon.Config{DBPath: filepath.Join(root, "state.db"), IPCPath: filepath.Join(root, "run.sock"), HTTPEnabled: false}
	d := newDaemon(config)
	if err := d.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := d.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	response, err := daemon.CallIPC(t.Context(), config.IPCPath, daemon.IPCRequest{Method: "providers.catalog"})
	if err != nil || !response.OK {
		t.Fatalf("schema query failed: %v", err)
	}
	data, err := json.Marshal(response.Result)
	if err != nil {
		t.Fatal(err)
	}
	var definitions []struct {
		ID string `json:"id"`
	}
	if err = json.Unmarshal(data, &definitions); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"opencode": false, "codex": false}
	for _, definition := range definitions {
		if _, ok := want[definition.ID]; ok {
			want[definition.ID] = true
		}
	}
	for id, found := range want {
		if !found {
			t.Errorf("stock daemon omitted provider module %s", id)
		}
	}
}
