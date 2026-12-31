package modelgraph

import "testing"

func TestQualifiedIdentity(t *testing.T) {
	for id, want := range map[UpstreamModelID]string{
		"z-ai/glm-5.3":            "z-ai/glm-5.3",
		"Z-AI/GLM-5.3":            "z-ai/glm-5.3",
		"z-ai/glm-5.3:free":       "z-ai/glm-5.3:free",
		"z-ai/glm-5.3-free":       "z-ai/glm-5.3-free",
		"qwen/qwen3.8-max-0902":   "qwen/qwen3.8-max-0902",
		"glm-5.3":                 "",
		"/glm":                    "",
		"z-ai/":                   "",
		"a/b/c":                   "",
		"openrouter/auto":         "",
		"openai/chatgpt-latest":   "",
		"vendor/model with space": "",
	} {
		got, ok := QualifiedIdentity(id)
		if got != want || ok != (want != "") {
			t.Errorf("QualifiedIdentity(%q)=%q,%v want %q", id, got, ok, want)
		}
	}
}
