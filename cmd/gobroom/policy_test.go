package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/daemon"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/store"
)

func TestModelPolicyCommandsSendExactStrategyBinding(t *testing.T) {
	for _, test := range []struct {
		name, method, field string
		args                []string
		version             uint64
	}{
		{"combo", "combo_models.upsert", "strategy", []string{"combo-models", "upsert", "--name", "role", "--strategy", "external-policy", "--strategy-options", `{"preferred":"last"}`}, 1},
		{"physical", "physical_models.upsert", "policy", []string{"physical-models", "upsert", "--name", "physical", "--policy", "external-policy", "--policy-options", `{"preferred":"last"}`}, 1},
		{"combo-version", "combo_models.upsert", "strategy", []string{"combo-models", "upsert", "--name", "role", "--strategy", "external-policy", "--strategy-version", "2", "--strategy-options", `{"preferred":"last"}`}, 2},
		{"physical-version", "physical_models.upsert", "policy", []string{"physical-models", "upsert", "--name", "physical", "--policy", "external-policy", "--policy-version", "3", "--policy-options", `{"preferred":"last"}`}, 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			socket := filepath.Join(t.TempDir(), "policy.sock")
			requests := make(chan daemon.IPCRequest, 1)
			server := daemon.NewIPCServer(socket, func(_ context.Context, request daemon.IPCRequest) daemon.IPCResponse {
				requests <- request
				return daemon.IPCResponse{ID: request.ID, OK: true}
			})
			if err := server.Start(ctx); err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			previousIPC, previousJSON := ipcPath, outputJSON
			defer func() { ipcPath, outputJSON = previousIPC, previousJSON }()
			root := newRootCommand(socket, func(string, string) error { return nil })
			root.SetContext(ctx)
			root.SetArgs(test.args)
			if err := root.Execute(); err != nil {
				t.Fatal(err)
			}
			select {
			case request := <-requests:
				if request.Method != test.method {
					t.Fatalf("method=%q want %q", request.Method, test.method)
				}
				raw, err := json.Marshal(request.Params[test.field])
				if err != nil {
					t.Fatal(err)
				}
				var binding store.StrategySpec
				if err := json.Unmarshal(raw, &binding); err != nil {
					t.Fatal(err)
				}
				if binding.Ref != kernel.StrategyRef("external-policy", test.version) || binding.Config["preferred"] != "last" {
					t.Fatalf("binding=%s", raw)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		})
	}
}
