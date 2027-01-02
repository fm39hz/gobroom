package modelgraph

import "testing"

func TestCatalogNamesReadAddressesWithTheWholeCatalog(t *testing.T) {
	var ids []CatalogID
	for _, id := range []UpstreamModelID{
		"z-ai/glm-5.3", "deepseek/deepseek-v4.1-flash", "deepseek/deepseek-v4.1-flash-1017", "openai/gpt-oss-120b",
		"openai/gpt-6", "openai/gpt-6.1-sol", "google/gemma-4-31b", "anthropic/claude-haiku-5.5", "openrouter/free",
	} {
		ids = append(ids, CatalogID{ProviderID: "direct", UpstreamID: id})
	}
	// One declared name shows that this provider's IDs are addresses.
	ids = append(ids, CatalogID{ProviderID: "hub", UpstreamID: "srv_1:glm-5.3", Declared: "glm-5.3"},
		CatalogID{ProviderID: "hub", UpstreamID: "srv_2:freeloader/gpt-6", Declared: "freeloader/gpt-6"})
	names := NewCatalogNames(ids)

	for _, test := range []struct {
		provider, id, declared   string
		host, canonical, display string
	}{
		{"hub", "srv_1:glm-5.3", "glm-5.3", "srv_1", "z-ai/glm-5.3", "glm-5.3"},
		{"hub", "srv_1:gpt-oss:120b", "gpt-oss:120b", "srv_1", "openai/gpt-oss-120b", "gpt-oss-120b"},
		{"hub", "srv_1:gemma4:31b", "gemma4:31b", "srv_1", "google/gemma-4-31b", "gemma-4-31b"},
		{"hub", "srv_1:deepseek-v4.1-flash:1017", "deepseek-v4.1-flash:1017", "srv_1", "deepseek/deepseek-v4.1-flash-1017", "deepseek-v4.1-flash-1017"},
		{"hub", "srv_1:gpt-6-1-sol", "gpt-6-1-sol", "srv_1", "openai/gpt-6.1-sol", "gpt-6.1-sol"},
		{"hub", "srv_1:claude-haiku-5-5", "claude-haiku-5-5", "srv_1", "anthropic/claude-haiku-5.5", "claude-haiku-5.5"},
		{"hub", "srv_1:openrouter/z-ai/glm-5.3:free", "openrouter/z-ai/glm-5.3:free", "srv_1", "z-ai/glm-5.3:free", "glm-5.3:free"},
		{"hub", "srv_1:@cf/zai-org/glm-5.3", "@cf/zai-org/glm-5.3", "srv_1", "z-ai/glm-5.3", "glm-5.3"},
		{"hub", "srv_1:poe/Gemma-4-31B", "poe/Gemma-4-31B", "srv_1", "", "gemma-4-31b"},
		{"hub", "srv_1:community/someone/gpt-6", "", "srv_1", "", "gpt-6"},
		{"hub", "srv_1:models/gemma-4-31b", "", "srv_1", "google/gemma-4-31b", "gemma-4-31b"},
		// Undeclared, in the same catalog: the same grammar applies.
		{"hub", "GLM:GLM-5.3", "GLM:GLM-5.3", "GLM", "z-ai/glm-5.3", "glm-5.3"},
		{"hub", "srv_1:community/someone/own-model:free", "", "srv_1", "", "own-model:free"},
		{"hub", "srv_1:models/gemini-new", "", "srv_1", "", "gemini-new"},
		{"hub", "default:", "", "default", "", ""},
		{"hub", "srv_1:auto", "", "srv_1", "", "auto"},
		// A provider whose IDs are names keeps its tags, and a relabelled copy
		// behind a server does not make the vendor of a bare name ambiguous.
		{"direct", "gpt-6", "gpt-6", "", "openai/gpt-6", "gpt-6"},
		{"direct", "unknown:120b", "", "", "", "unknown:120b"},
		{"other", "Host:deepseek-ai/DeepSeek-V4.1-Flash", "", "Host", "deepseek/deepseek-v4.1-flash", "deepseek-v4.1-flash"},
		{"other", "cf/zai-org/glm-5.3", "", "", "z-ai/glm-5.3", "glm-5.3"},
	} {
		name := names.Name(CatalogID{ProviderID: test.provider, UpstreamID: UpstreamModelID(test.id), Declared: test.declared})
		if name.Host != test.host || name.Canonical() != test.canonical || name.Display() != test.display {
			t.Errorf("%s %q: host=%q canonical=%q display=%q, want %q %q %q", test.provider, test.id, name.Host, name.Canonical(), name.Display(), test.host, test.canonical, test.display)
		}
	}
}

func TestSpellingKeepsVersionsApart(t *testing.T) {
	for _, pair := range [][2]string{{"glm-5.3", "glm-53"}, {"gpt-oss-120b", "gpt-oss-20b"}, {"qwen3.8", "qwen38"}, {"glm-5.3", "glm-5.3-flash"}} {
		if spelling(pair[0]) == spelling(pair[1]) {
			t.Errorf("%q and %q are different models", pair[0], pair[1])
		}
	}
}
