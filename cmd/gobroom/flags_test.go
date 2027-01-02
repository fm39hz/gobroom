package main

import (
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Commands that share a variable overwrite each other's defaults: the last
// registration wins, and the others then send a value their help never shows.
func TestFlagsStartAtTheDefaultTheirHelpShows(t *testing.T) {
	var walk func(*cobra.Command)
	walk = func(command *cobra.Command) {
		command.LocalFlags().VisitAll(func(flag *pflag.Flag) {
			if flag.Value.String() != flag.DefValue {
				t.Errorf("%s --%s starts at %q, help says %q", command.CommandPath(), flag.Name, flag.Value, flag.DefValue)
			}
		})
		for _, child := range command.Commands() {
			walk(child)
		}
	}
	walk(newRootCommand("", nil))
}

func TestProviderDefinitionNeedsItsProtocol(t *testing.T) {
	// The default protocol would pair another definition with the wrong wire format.
	root := newRootCommand(t.TempDir()+"/none.sock", nil)
	root.SetArgs([]string{"providers", "create", "--definition-id", "anthropic"})
	root.SilenceErrors, root.SilenceUsage = true, true
	if err := root.Execute(); err == nil || err.Error() != "--protocol is required with --definition-id" {
		t.Errorf("error = %v", err)
	}
}
