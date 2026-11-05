package codex_test

import (
	"context"
	"testing"

	"github.com/fm39hz/gobroom/pkg/provider"
	"github.com/fm39hz/gobroom/providers/codex"
)

func TestCodexModuleRegistersResponsesAndCandidateCatalog(t *testing.T) {
	runtime, err := provider.NewRuntimeRegistryWithModules(codex.Module{})
	if err != nil {
		t.Fatalf("register Codex module through public API: %v", err)
	}
	definitionRef := provider.ProviderDefinitionRef("codex", 1)
	definition, ok := runtime.Primitives.Definition(definitionRef)
	if !ok {
		t.Fatal("Codex provider definition was not registered")
	}
	chat, ok := definition.Operations[provider.OperationChat]
	if !ok || chat.Protocol != provider.Protocol("openai_responses") || chat.TaskRef == nil || chat.TaskRef.ID != "chat.generate" ||
		chat.ProviderFormat != "openai-responses" || chat.Endpoint.ID != "http-json" || chat.Transport.ID != "http" ||
		chat.RequestCodec.ID != "codex-responses-json" || chat.ResponseDecoder.ID != "codex-responses-sse" ||
		chat.UsageSource.ID != "http-header-usage" || chat.ErrorClassifier.ID != "http-json" {
		t.Fatalf("Codex Responses operation is incomplete: %#v", chat)
	}
	if definition.Defaults["baseUrl"] != "https://chatgpt.com/backend-api/codex" || definition.Defaults["format"] != "openai-responses" {
		t.Fatalf("Codex defaults do not describe the Responses endpoint and format: %#v", definition.Defaults)
	}
	if !definition.Capabilities.Chat || !definition.Capabilities.Responses || !definition.Capabilities.Tools ||
		!definition.Capabilities.Thinking || !definition.Capabilities.Streaming {
		t.Fatalf("Codex declared capability upper bound is incomplete: %#v", definition.Capabilities)
	}

	bindings, err := runtime.BuildBindings()
	if err != nil {
		t.Fatalf("bind Codex module primitives: %v", err)
	}
	chatBinding, ok := bindings[provider.RuntimeBindingKey(definitionRef, provider.OperationChat)]
	if !ok || chatBinding.RequestCodecID != "codex-responses-json" || chatBinding.ResponseDecoderID != "codex-responses-sse" {
		t.Fatal("Codex inference codecs did not bind through the runtime")
	}
	modelBinding, ok := bindings[provider.RuntimeBindingKey(definitionRef, provider.OperationModels)]
	if !ok || modelBinding.ModelSource == nil {
		t.Fatal("Codex candidate model source did not bind")
	}
	models, err := modelBinding.ModelSource.List(context.Background(), provider.ModelSourceInput{})
	if err != nil || len(models) != 3 {
		t.Fatalf("load static Codex candidates: count=%d err=%v", len(models), err)
	}
	for _, model := range models {
		if model.Profile["tools.function"].State != provider.SupportNative || model.Profile["reasoning"].State != provider.SupportNative {
			t.Fatalf("Codex candidate lacks declared tool/reasoning profile: %s", model.ID)
		}
		if model.Metadata["inferenceVerified"] != false {
			t.Fatalf("static candidate %s was presented as inference-verified", model.ID)
		}
		if model.Limits.MaxTotalTokens != 0 || model.Limits.MaxOutputTokens != 0 {
			t.Fatalf("Codex candidate has invented token limits: %s", model.ID)
		}
	}
}
