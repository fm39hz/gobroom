package control

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// Frontends reach the daemon only through this package. Packages listed next to
// control hold pure rules or text handling, never daemon state.
func TestFrontendsDependOnTheContractOnly(t *testing.T) {
	const module = "github.com/fm39hz/gobroom/"
	allowed := map[string][]string{
		"internal/tui": {"internal/control", "internal/extensions", "internal/modelgraph", "internal/termtext"},
		"cmd/gobroom":  {"internal/control", "internal/jsonvalue", "internal/termtext", "internal/tui"},
	}
	for name, dependencies := range allowed {
		for _, imported := range imports(t, module+name) {
			if path, own := strings.CutPrefix(imported, module); own && !slices.Contains(dependencies, path) {
				t.Errorf("%s imports %s; add what it needs to internal/control", name, path)
			}
		}
	}
	// The other direction: nothing below the contract may know about transports
	// or frontends.
	for _, name := range []string{"control", "kernel", "store", "runtime", "provider", "controlplane", "discovery", "netpolicy", "ranking", "access"} {
		for _, imported := range imports(t, module+"internal/"+name) {
			path := strings.TrimPrefix(imported, module)
			if slices.Contains([]string{"internal/daemon", "internal/api", "internal/tui"}, path) || name != "control" && path == "internal/control" {
				t.Errorf("internal/%s imports %s", name, path)
			}
		}
	}
}

func imports(t *testing.T, name string) []string {
	t.Helper()
	output, err := exec.Command("go", "list", "-f", `{{join .Imports "\n"}}`, name).Output()
	if err != nil {
		t.Fatalf("go list %s: %v", name, err)
	}
	return strings.Fields(string(output))
}
