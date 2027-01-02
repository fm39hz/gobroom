package daemon

import (
	"strings"
	"testing"

	"github.com/fm39hz/gobroom/internal/store"
)

func TestDefinitionDecidesProviderProtocol(t *testing.T) {
	d := newNetworkControlDaemon(t)
	create := func(prefix, definition, protocol string) IPCResponse {
		return networkControlCall(t, d, "providers.create", map[string]any{"name": prefix, "prefix": prefix, "definitionId": definition, "protocol": protocol, "baseUrl": "https://provider.test/v1"})
	}
	var anthropic store.ProviderNode
	for _, test := range []struct{ prefix, definition, want string }{
		{"claude", "anthropic-messages", "anthropic"},
		{"gem", "gemini", "gemini"},
		{"resp", "openai-compatible-responses", "openai_responses"},
		{"plain", "", "openai_chat"},
	} {
		response := create(test.prefix, test.definition, "")
		if !response.OK {
			t.Fatalf("%s: %s", test.prefix, response.Error)
		}
		node := response.Result.(store.ProviderNode)
		if node.Protocol != test.want {
			t.Errorf("%s protocol = %q, want %q", test.prefix, node.Protocol, test.want)
		}
		if test.prefix == "claude" {
			anthropic = node
		}
	}
	if response := create("wrong", "anthropic-messages", "openai_chat"); response.OK || !strings.Contains(response.Error, "does not speak") {
		t.Errorf("mismatched protocol: ok=%v %s", response.OK, response.Error)
	}

	update := func(input map[string]any) IPCResponse {
		input["id"] = anthropic.ID
		return networkControlCall(t, d, "providers.update", input)
	}
	if response := update(map[string]any{"protocol": "gemini", "definitionId": "anthropic-messages"}); response.OK {
		t.Error("update paired a definition with a protocol it does not speak")
	}
	response := update(map[string]any{"definitionId": "openai-compatible-chat"})
	if !response.OK {
		t.Fatal(response.Error)
	}
	if node := response.Result.(store.ProviderNode); node.Protocol != "openai_chat" {
		t.Errorf("protocol after changing the definition = %q", node.Protocol)
	}
}
