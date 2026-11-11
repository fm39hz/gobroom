package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/daemon"
)

func TestPhysicalSplitPreviewSendsTypedRequest(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	socket := filepath.Join(t.TempDir(), "daemon.sock")
	requests := make(chan daemon.IPCRequest, 1)
	server := daemon.NewIPCServer(socket, func(_ context.Context, request daemon.IPCRequest) daemon.IPCResponse {
		requests <- request
		return daemon.IPCResponse{ID: request.ID, OK: true, Result: map[string]any{"source": "base", "expectedSourceRevision": "rev", "target": map[string]any{}}}
	})
	if err := server.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	previousIPC, previousJSON := ipcPath, outputJSON
	ipcPath, outputJSON = socket, true
	defer func() { ipcPath, outputJSON = previousIPC, previousJSON }()
	root := newRootCommand(socket, func(string, string) error { return nil })
	root.SetContext(ctx)
	root.SetArgs([]string{"physical-models", "split-preview", "--source", "base", "--target", "subset", "--canonical-name", "canonical", "--route-id", "route-a", "--route-id", "route-b"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	request := <-requests
	if request.Method != "physical_models.split_preview" {
		t.Fatalf("method=%q", request.Method)
	}
	got, err := json.Marshal(request.Params)
	if err != nil {
		t.Fatal(err)
	}
	var observed map[string]any
	if err := json.Unmarshal(got, &observed); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"source": "base", "targetName": "subset", "canonicalName": "canonical", "routeIds": []any{"route-a", "route-b"}}
	if !reflect.DeepEqual(observed, want) {
		t.Fatalf("params=%s", got)
	}
}

func TestPhysicalSplitDraftStdinPreservesPolicyNumberTokens(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	socket := filepath.Join(t.TempDir(), "daemon.sock")
	requests := make(chan daemon.IPCRequest, 1)
	server := daemon.NewIPCServer(socket, func(_ context.Context, request daemon.IPCRequest) daemon.IPCResponse {
		requests <- request
		return daemon.IPCResponse{ID: request.ID, OK: true, Result: map[string]any{"source": "base", "target": map[string]any{}}}
	})
	if err := server.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	previousIPC, previousJSON := ipcPath, outputJSON
	ipcPath, outputJSON = socket, true
	defer func() { ipcPath, outputJSON = previousIPC, previousJSON }()
	root := newRootCommand(socket, func(string, string) error { return nil })
	root.SetContext(ctx)
	root.SetArgs([]string{"physical-models", "split", "--file", "-"})
	root.SetIn(strings.NewReader(`{"source":"base","expectedSourceRevision":"rev","target":{"name":"subset","sources":[{"routeId":"r1"}],"policy":{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1},"config":{"large":900719925474099312345}}}}`))
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	request := <-requests
	if request.Method != "physical_models.split" {
		t.Fatalf("method=%q", request.Method)
	}
	target, ok := request.Params["target"].(map[string]any)
	if !ok {
		t.Fatalf("target params type=%T", request.Params["target"])
	}
	policy, ok := target["policy"].(map[string]any)
	if !ok {
		t.Fatalf("policy type=%T", target["policy"])
	}
	config, ok := policy["config"].(map[string]any)
	if !ok || config["large"] != json.Number("900719925474099312345") {
		t.Fatalf("policy config lost number token: %#v", policy["config"])
	}
}

func TestPhysicalSplitPreviewRejectsMissingOrDuplicateRouteBeforeIPC(t *testing.T) {
	for _, args := range [][]string{
		{"physical-models", "split-preview", "--target", "subset", "--route-id", "route-a"},
		{"physical-models", "split-preview", "--source", "base", "--target", "subset"},
		{"physical-models", "split-preview", "--source", "base", "--target", "subset", "--route-id", "route-a", "--route-id", "route-a"},
	} {
		t.Run(args[len(args)-1], func(t *testing.T) {
			root := newRootCommand("unused.sock", func(string, string) error { return nil })
			root.SetArgs(args)
			if err := root.Execute(); err == nil {
				t.Fatal("invalid split preview accepted")
			}
		})
	}
}
