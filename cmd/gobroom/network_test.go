package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fm39hz/gobroom/internal/daemon"
)

func TestNetworkCommandsInvokeTypedRPCs(t *testing.T) {
	const profileJSON = `{"id":"home","name":"Home proxy","transport":{"kind":"network_transport","id":"http-proxy","contractVersion":1},"options":{"url":"http://127.0.0.1:8080","large":900719925474099312345},"enabled":true}`
	tests := []struct {
		name   string
		args   []string
		input  string
		method string
		params map[string]any
	}{
		{name: "profiles list", args: []string{"profiles", "list"}, method: "network_profiles.list"},
		{name: "profile get defaults private false", args: []string{"profiles", "get", "--id", "home"}, method: "network_profiles.get", params: map[string]any{"id": "home", "includePrivate": false}},
		{name: "profile get explicit private", args: []string{"profiles", "get", "--id", "home", "--include-private"}, method: "network_profiles.get", params: map[string]any{"id": "home", "includePrivate": true}},
		{name: "profile upsert stdin", args: []string{"profiles", "upsert", "--file", "-"}, input: profileJSON, method: "network_profiles.upsert", params: map[string]any{
			"id": "home", "name": "Home proxy", "transport": map[string]any{"kind": "network_transport", "id": "http-proxy", "contractVersion": json.Number("1")},
			"options": map[string]any{"url": "http://127.0.0.1:8080", "large": json.Number("900719925474099312345")}, "enabled": true,
		}},
		{name: "profile upsert file", args: func() []string { return nil }(), method: "network_profiles.upsert"},
		{name: "profile delete", args: []string{"profiles", "delete", "--id", "home"}, method: "network_profiles.delete", params: map[string]any{"id": "home"}},
		{name: "assignments list", args: []string{"assignments", "list"}, method: "network_assignments.list"},
		{name: "assignment set", args: []string{"assignments", "set", "--connection-id", "conn-1", "--profile-id", "home"}, method: "network_assignments.set", params: map[string]any{"connectionID": "conn-1", "profileID": "home"}},
		{name: "assignment clear", args: []string{"assignments", "clear", "--connection-id", "conn-1"}, method: "network_assignments.clear", params: map[string]any{"connectionID": "conn-1"}},
		{name: "quota groups list", args: []string{"quota-groups", "list"}, method: "network_quota_groups.list"},
		{name: "quota group get", args: []string{"quota-groups", "get", "--id", "office"}, method: "network_quota_groups.get", params: map[string]any{"id": "office"}},
		{name: "quota group upsert create", args: []string{"quota-groups", "upsert", "--file", "-"}, input: `{"id":"office","generation":"v1","budget":"daily","connections":["conn-1","conn-2"],"expectedRevision":0}`, method: "network_quota_groups.upsert", params: map[string]any{"id": "office", "generation": "v1", "budget": "daily", "connections": []any{"conn-1", "conn-2"}, "expectedRevision": json.Number("0")}},
		{name: "quota group upsert update", args: []string{"quota-groups", "upsert", "--file", "-"}, input: `{"id":"office","generation":"v2","budget":"daily","connections":["conn-1"],"expectedRevision":7,"expectedGeneration":"v1"}`, method: "network_quota_groups.upsert", params: map[string]any{"id": "office", "generation": "v2", "budget": "daily", "connections": []any{"conn-1"}, "expectedRevision": json.Number("7"), "expectedGeneration": "v1"}},
		{name: "quota group delete", args: []string{"quota-groups", "delete", "--id", "office", "--expected-revision", "0", "--expected-generation", "v1"}, method: "network_quota_groups.delete", params: map[string]any{"id": "office", "expectedRevision": json.Number("0"), "expectedGeneration": "v1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := tt.args
			input := tt.input
			if tt.name == "profile upsert file" {
				input = profileJSON
				path := filepath.Join(t.TempDir(), "profile.json")
				if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
					t.Fatal(err)
				}
				args = []string{"profiles", "upsert", "--file", path}
				tt.params = map[string]any{
					"id": "home", "name": "Home proxy", "transport": map[string]any{"kind": "network_transport", "id": "http-proxy", "contractVersion": json.Number("1")},
					"options": map[string]any{"url": "http://127.0.0.1:8080", "large": json.Number("900719925474099312345")}, "enabled": true,
				}
			}
			request := executeNetworkCommand(t, args, input)
			if request.Method != tt.method || !reflect.DeepEqual(request.Params, tt.params) {
				t.Fatalf("IPC request method=%q params=%#v, want method=%q params=%#v", request.Method, request.Params, tt.method, tt.params)
			}
		})
	}
}

func TestNetworkCommandsRejectMalformedOrUnknownProfileJSONBeforeIPC(t *testing.T) {
	for _, input := range []string{
		`{`, `null`, `[]`, `{} {}`, `{"id":"x","name":"X","transport":{"kind":"network_transport","id":"http-proxy","contractVersion":1},"options":{},"enabled":true,"unknown":true}`,
		`{"id":"x","name":"X","transport":{"kind":"network_transport","id":"http-proxy","contractVersion":1},"options":{},"enabled":true} trailing`,
	} {
		t.Run(input, func(t *testing.T) {
			assertNetworkCommandRejectedBeforeIPC(t, []string{"profiles", "upsert", "--file", "-"}, input)
		})
	}
}

func TestQuotaGroupCommandsRejectMalformedTypedJSONBeforeIPC(t *testing.T) {
	for _, input := range []string{
		`{`, `{"id":"office","generation":"v1","budget":"daily","connections":["conn"]}`,
		`{"id":"office","generation":"v1","budget":"daily","connections":["conn"],"expectedRevision":1,"private":"no"}`,
		`{"id":"office","generation":"v1","budget":"daily","connections":"conn","expectedRevision":1}`,
		`{"id":"office","generation":"v1","budget":"daily","connections":[""],"expectedRevision":1}`,
		`{"id":"office","generation":"v2","budget":"daily","connections":["conn"],"expectedRevision":1,"expectedGeneration":null}`,
	} {
		t.Run(input, func(t *testing.T) {
			assertNetworkCommandRejectedBeforeIPC(t, []string{"quota-groups", "upsert", "--file", "-"}, input)
		})
	}
}

func TestQuotaGroupDeleteRequiresRevisionAndGenerationBeforeIPC(t *testing.T) {
	for _, args := range [][]string{
		{"quota-groups", "delete", "--id", "office", "--expected-generation", "v1"},
		{"quota-groups", "delete", "--id", "office", "--expected-revision", "1"},
		{"quota-groups", "delete", "--id", "office", "--expected-revision", "bad", "--expected-generation", "v1"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) { assertNetworkCommandRejectedBeforeIPC(t, args, "") })
	}
}

func TestNetworkCommandsRequireExplicitPrivateFlagOnlyOnGet(t *testing.T) {
	command := newNetworkCommand()
	get, _, err := command.Find([]string{"profiles", "get"})
	if err != nil || get.Flags().Lookup("include-private") == nil {
		t.Fatalf("profile get lacks --include-private: command=%v err=%v", get, err)
	}
	if got := get.Flags().Lookup("include-private").NoOptDefVal; got != "true" {
		t.Fatalf("--include-private is not an explicit boolean flag: NoOptDefVal=%q", got)
	}
	assertNetworkCommandRejectedBeforeIPC(t, []string{"profiles", "list", "--include-private"}, "")
}

func TestRootRegistersNetworkCommand(t *testing.T) {
	root := newRootCommand(filepath.Join(t.TempDir(), "missing.sock"), func(string, string) error { return nil })
	command, _, err := root.Find([]string{"network"})
	if err != nil || command == root {
		t.Fatalf("root network command missing: command=%v err=%v", command, err)
	}
}

func TestNetworkCommandsRequireTheirTypedArgumentsAndNoUnexpectedPositionals(t *testing.T) {
	for _, args := range [][]string{
		{"profiles", "get"}, {"profiles", "delete"}, {"assignments", "set", "--connection-id", "c"},
		{"assignments", "clear"}, {"assignments", "list", "extra"}, {"profiles", "list", "extra"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			assertNetworkCommandRejectedBeforeIPC(t, args, "")
		})
	}
}

func executeNetworkCommand(t *testing.T, args []string, input string) daemon.IPCRequest {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "daemon.sock")
	requests := make(chan daemon.IPCRequest, 1)
	server := daemon.NewIPCServer(socket, func(_ context.Context, request daemon.IPCRequest) daemon.IPCResponse {
		requests <- request
		return daemon.IPCResponse{ID: request.ID, OK: true, Result: map[string]any{"status": "ok"}}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := server.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	previousIPC, previousJSON, previousStdout := ipcPath, outputJSON, os.Stdout
	defer func() { ipcPath, outputJSON, os.Stdout = previousIPC, previousJSON, previousStdout }()
	ipcPath, outputJSON = socket, true
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	output := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, reader); close(output) }()
	os.Stdout = writer
	command := newNetworkCommand()
	command.SetArgs(args)
	command.SetIn(strings.NewReader(input))
	err = command.Execute()
	os.Stdout = previousStdout
	_ = writer.Close()
	<-output
	_ = reader.Close()
	if err != nil {
		t.Fatal(err)
	}
	select {
	case request := <-requests:
		return request
	default:
		t.Fatal("successful network command made no IPC request")
		return daemon.IPCRequest{}
	}
}

func assertNetworkCommandRejectedBeforeIPC(t *testing.T, args []string, input string) {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "daemon.sock")
	requests := make(chan daemon.IPCRequest, 1)
	server := daemon.NewIPCServer(socket, func(_ context.Context, request daemon.IPCRequest) daemon.IPCResponse {
		requests <- request
		return daemon.IPCResponse{ID: request.ID, OK: true}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := server.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	previousIPC, previousJSON := ipcPath, outputJSON
	ipcPath, outputJSON = socket, true
	defer func() { ipcPath, outputJSON = previousIPC, previousJSON }()
	command := newNetworkCommand()
	command.SetArgs(args)
	command.SetIn(strings.NewReader(input))
	if err := command.Execute(); err == nil {
		t.Fatal("invalid network command accepted")
	}
	select {
	case request := <-requests:
		t.Fatalf("invalid command reached IPC: method=%q params=%#v", request.Method, request.Params)
	default:
	}
}
