package modelgraph

import "testing"

func TestParseUpstreamName(t *testing.T) {
	for id, want := range map[UpstreamModelID]struct{ canonical, display string }{
		"z-ai/glm-5.3":                     {"z-ai/glm-5.3", "glm-5.3"},
		"Z-AI/GLM-5.3":                     {"z-ai/glm-5.3", "glm-5.3"},
		"z-ai/glm-5.3:free":                {"z-ai/glm-5.3:free", "glm-5.3:free"},
		"z-ai/glm-5.3-free":                {"z-ai/glm-5.3:free", "glm-5.3:free"},
		"z-ai/glm-5.3:batch":               {"z-ai/glm-5.3:batch", "glm-5.3:batch"},
		"qwen/qwen3.8-max-0902":            {"qwen/qwen3.8-max-0902", "qwen3.8-max-0902"},
		"kimi/kimi-k3":                     {"moonshotai/kimi-k3", "kimi-k3"},
		"anthropic/claude-opus-4-8":        {"anthropic/claude-opus-4.8", "claude-opus-4.8"},
		"anthropic/claude-opus-4-20250514": {"anthropic/claude-opus-4-20250514", "claude-opus-4-20250514"},
		"vendor/llama-3-8":                 {"vendor/llama-3-8", "llama-3-8"},
		"glm-5.3":                          {"", "glm-5.3"},
		"claude-opus-4-8":                  {"", "claude-opus-4.8"},
		"openrouter/auto":                  {"", "openrouter/auto"},
		"openrouter/free":                  {"", "openrouter/free"},
		"~z-ai/glm-latest:free":            {"", "glm-latest:free"},
		"cf/zai-org/glm-5.3":               {"z-ai/glm-5.3", "glm-5.3"},
		"openai/gpt-chat-latest":           {"", "gpt-chat-latest"},
	} {
		name, ok := ParseUpstreamName(id)
		if !ok || name.Canonical() != want.canonical || name.Display() != want.display {
			t.Errorf("%q: canonical=%q display=%q ok=%v, want %+v", id, name.Canonical(), name.Display(), ok, want)
		}
	}
	for _, id := range []UpstreamModelID{"", "/glm", "z-ai/", "a//c", "vendor/model with space"} {
		if name, ok := ParseUpstreamName(id); ok {
			t.Errorf("%q parsed as %+v", id, name)
		}
	}
	for id, want := range map[UpstreamModelID]bool{"a/m": true, "a/m:free": true, "a/m:batch": false, "a/m:tee": false} {
		if name, _ := ParseUpstreamName(id); name.Interactive() != want {
			t.Errorf("%q interactive=%v", id, !want)
		}
	}
}
