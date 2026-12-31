package provider

import (
	"testing"

	"github.com/fm39hz/gobroom/internal/kernel"
)

func TestDecodeModelCatalogReadsPublishedEvidence(t *testing.T) {
	models, err := DecodeModelCatalog([]byte(`{"data":[
		{"id":"full","context_length":262144,"supported_parameters":["tools","reasoning"],"architecture":{"input_modalities":["text","image"]}},
		{"id":"no-tools","supported_parameters":["temperature"]},
		{"id":"silent"},
		{"id":"malformed","context_length":-1,"supported_parameters":["tools",7],"architecture":{"input_modalities":"image"}},
		{"id":"empty","context_length":1.5,"supported_parameters":[]}
	]}`))
	if err != nil || len(models) != 5 {
		t.Fatalf("models=%+v err=%v", models, err)
	}
	full := models[0]
	for capability, want := range map[string]kernel.SupportState{
		kernel.CapabilityTools: kernel.SupportNative, kernel.CapabilityReasoning: kernel.SupportNative,
		kernel.CapabilityVision: kernel.SupportNative, kernel.CapabilityAudio: kernel.SupportUnsupported,
	} {
		if full.Profile[capability].State != want {
			t.Errorf("%s=%q want %q", capability, full.Profile[capability].State, want)
		}
	}
	if full.Limits.MaxTotalTokens != 262144 {
		t.Errorf("limits=%+v", full.Limits)
	}
	if got := models[1].Profile; got[kernel.CapabilityTools].State != kernel.SupportUnsupported || len(got) != 2 {
		t.Errorf("no-tools profile=%+v", got)
	}
	for _, model := range models[2:] {
		if model.Profile != nil || model.Limits != (kernel.TokenLimits{}) {
			t.Errorf("%s invented evidence: %+v %+v", model.ID, model.Profile, model.Limits)
		}
	}
}
