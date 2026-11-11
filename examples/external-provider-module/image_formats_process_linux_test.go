//go:build linux

package externalprovider

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/pkg/provider"
)

func TestInstalledDaemonImageFormatAdmission(t *testing.T) {
	binary, cli := os.Getenv("GOBROOM_TEST_DAEMON"), os.Getenv("GOBROOM_TEST_CLI")
	if binary == "" || cli == "" {
		t.Skip("requires installed daemon and CLI paths")
	}
	runImageFormatAdmission(t, cli, func(t *testing.T) imageFormatHost {
		t.Helper()
		root := t.TempDir()
		registry, err := provider.NewRuntimeRegistry()
		if err != nil {
			t.Fatal(err)
		}
		definition, ok := registry.Primitives.Definition(provider.ProviderDefinitionRef("openai-compatible-chat", 1))
		if !ok {
			t.Fatal("missing built-in chat definition")
		}
		definition.ID = imageFormatsDefinitionID
		manifest, err := provider.EncodeManifest(definition)
		if err != nil {
			t.Fatal(err)
		}
		directory := filepath.Join(root, "manifests")
		if err := os.MkdirAll(directory, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, "image-formats.json"), manifest, 0600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		t.Cleanup(cancel)
		process, err := startProcessPerformanceDaemon(ctx, binary, root)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := process.stop(); err != nil {
				t.Error(err)
			}
		})
		return imageFormatHost{IPCPath: process.ipc, ChatURL: process.url, Token: "process-perf-key"}
	})
}
