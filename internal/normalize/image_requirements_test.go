package normalize

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/fm39hz/gobroom/internal/extensions"
)

func TestCompileImageInputRequirementsFromSourceFormats(t *testing.T) {
	tests := []struct {
		name string
		path string
		body map[string]any
		want string
	}{
		{
			name: "OpenAI Chat",
			path: "/v1/chat/completions",
			body: map[string]any{"model": "m", "messages": []any{map[string]any{"role": "user", "content": []any{map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/jpeg;base64,AAAA"}}}}}},
			want: "image/jpeg",
		},
		{
			name: "OpenAI Responses",
			path: "/v1/responses",
			body: map[string]any{"model": "m", "input": []any{map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_image", "image_url": "data:image/png;base64,AAAA"}}}}},
			want: "image/png",
		},
		{
			name: "Anthropic Messages",
			path: "/v1/messages",
			body: map[string]any{"model": "m", "messages": []any{map[string]any{"role": "user", "content": []any{map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/webp", "data": "AAAA"}}}}}},
			want: "image/webp",
		},
		{
			name: "Gemini contents",
			path: "/v1/generateContent",
			body: map[string]any{"model": "m", "contents": []any{map[string]any{"role": "user", "parts": []any{map[string]any{"inlineData": map[string]any{"mimeType": "image/avif", "data": "AAAA"}}}}}},
			want: "image/avif",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result, err := Map(test.path, http.Header{}, test.body)
			if err != nil {
				t.Fatal(err)
			}
			requirements, err := CompileImageInputRequirements(result.Request)
			if err != nil {
				t.Fatal(err)
			}
			got := decodeImageConstraints(t, requirements)
			if !reflect.DeepEqual(got, ImageInputConstraints{MediaTypes: []string{test.want}}) {
				t.Fatalf("constraints=%#v want media type %q", got, test.want)
			}
		})
	}
}

func TestImageRequirementsDoNotInferMediaFromQuotedText(t *testing.T) {
	result, err := Map("/v1/chat/completions", http.Header{}, map[string]any{"model": "m", "messages": []any{map[string]any{"role": "user", "content": "Explain the literal data:image/png;base64,AAAA syntax."}}, "tools": []any{map[string]any{"type": "function", "function": map[string]any{"name": "example", "description": "Returns the text data:image/jpeg;base64,AAAA", "parameters": map[string]any{"type": "object"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	requirements, err := CompileImageInputRequirements(result.Request)
	if err != nil {
		t.Fatal(err)
	}
	if result.Request.Modalities.Vision || len(requirements) != 0 {
		t.Fatal("plain text/tool documentation became an image capability requirement")
	}
}

func TestCompileImageInputRequirementsAcrossNormalizedFormats(t *testing.T) {
	tests := []struct {
		name string
		req  Request
		want ImageInputConstraints
	}{
		{
			name: "OpenAI Chat data URL",
			req:  Request{Messages: []Message{{Role: "user", Content: []any{map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/JPEG;base64,AAAA"}}}}}},
			want: ImageInputConstraints{MediaTypes: []string{"image/jpeg"}},
		},
		{
			name: "OpenAI Responses normalized image",
			req:  Request{Messages: []Message{{Role: "user", Content: []ContentPart{{Type: "image", URL: "data:image/png;base64,AAAA"}}}}},
			want: ImageInputConstraints{MediaTypes: []string{"image/png"}},
		},
		{
			name: "Anthropic explicit media type",
			req:  Request{Messages: []Message{{Role: "user", Content: []ContentPart{{Type: "image", MediaType: "IMAGE/WEBP; quality=1", Data: "AAAA"}}}}},
			want: ImageInputConstraints{MediaTypes: []string{"image/webp"}},
		},
		{
			name: "Gemini inlineData",
			req:  Request{Messages: []Message{{Role: "user", Content: []any{map[string]any{"inlineData": map[string]any{"mimeType": "IMAGE/PNG", "data": "AAAA"}}}}}},
			want: ImageInputConstraints{MediaTypes: []string{"image/png"}},
		},
		{
			name: "Gemini inline_data",
			req:  Request{Messages: []Message{{Role: "user", Content: []any{map[string]any{"inline_data": map[string]any{"mime_type": "image/jpeg", "data": "AAAA"}}}}}},
			want: ImageInputConstraints{MediaTypes: []string{"image/jpeg"}},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			requirements, err := CompileImageInputRequirements(test.req)
			if err != nil {
				t.Fatal(err)
			}
			got := decodeImageConstraints(t, requirements)
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("constraints=%#v want=%#v", got, test.want)
			}
		})
	}
}

func TestCompileImageInputRequirementsMixedAndRemoteImages(t *testing.T) {
	req := Request{Messages: []Message{{Role: "user", Content: []ContentPart{
		{Type: "image", URL: "data:image/jpeg;base64,AAAA"},
		{Type: "image", URL: "https://images.example/image.png"},
		{Type: "image", MediaType: "image/jpeg", Data: "BBBB"},
	}}}}
	requirements, err := CompileImageInputRequirements(req)
	if err != nil {
		t.Fatal(err)
	}
	want := ImageInputConstraints{MediaTypes: []string{"image/jpeg"}, Unknown: true}
	if got := decodeImageConstraints(t, requirements); !reflect.DeepEqual(got, want) {
		t.Fatalf("constraints=%#v want=%#v", got, want)
	}
}

func TestCompileImageInputRequirementsUnknownAndNoImage(t *testing.T) {
	for _, req := range []Request{
		{Modalities: Modalities{Vision: true}},
		{Messages: []Message{{Role: "user", Content: []ContentPart{{Type: "image", URL: "https://images.example/image"}}}}},
	} {
		requirements, err := CompileImageInputRequirements(req)
		if err != nil {
			t.Fatal(err)
		}
		if got := decodeImageConstraints(t, requirements); !reflect.DeepEqual(got, ImageInputConstraints{Unknown: true}) {
			t.Fatalf("constraints=%#v", got)
		}
	}
	if requirements, err := CompileImageInputRequirements(Request{}); err != nil || requirements != nil {
		t.Fatalf("no-image requirements=%#v err=%v", requirements, err)
	}
}

func TestCompileImageInputRequirementsRejectsMalformedAndNonImageTypes(t *testing.T) {
	for _, part := range []ContentPart{
		{Type: "image", MediaType: "image/"},
		{Type: "image", MediaType: "image/*"},
		{Type: "image", MediaType: "text/plain"},
		{Type: "image", URL: "data:image/jpeg"},
		{Type: "image", URL: "data:text/plain;base64,AAAA"},
	} {
		if _, err := CompileImageInputRequirements(Request{Messages: []Message{{Role: "user", Content: []ContentPart{part}}}}); err == nil {
			t.Errorf("invalid image declaration accepted: %#v", part)
		}
	}
}

func TestCompileImageInputRequirementsEnforcesBounds(t *testing.T) {
	parts := make([]ContentPart, 0, maxImageMediaTypes+1)
	for index := 0; index <= maxImageMediaTypes; index++ {
		parts = append(parts, ContentPart{Type: "image", MediaType: "image/x-" + strings.Repeat("a", index+1)})
	}
	if _, err := CompileImageInputRequirements(Request{Messages: []Message{{Role: "user", Content: parts}}}); err == nil {
		t.Fatal("more than the maximum distinct media types were accepted")
	}
	if _, err := CompileImageInputRequirements(Request{Messages: []Message{{Role: "user", Content: []ContentPart{{Type: "image", MediaType: strings.Repeat("a", maxImageMediaTypeLength+1)}}}}}); err == nil {
		t.Fatal("overlong media type was accepted")
	}
	longHeader := "data:image/png;" + strings.Repeat("a", maxImageDataHeaderLength) + ",body"
	if _, err := CompileImageInputRequirements(Request{Messages: []Message{{Role: "user", Content: []ContentPart{{Type: "image", URL: longHeader}}}}}); err == nil {
		t.Fatal("overlong data URL header was accepted")
	}
}

func TestCompileImageInputRequirementsDoesNotMutateRequest(t *testing.T) {
	req := Request{
		Messages: []Message{{Role: "user", Content: []ContentPart{{Type: "image", MediaType: "image/png"}}}},
		Raw:      map[string]any{"messages": "opaque"}, Tools: []Tool{{Name: "lookup"}},
		Prompt: PromptPlan{Layers: []PromptLayer{{Text: "keep"}}},
	}
	before, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	requirements, err := CompileImageInputRequirements(req)
	if err != nil {
		t.Fatal(err)
	}
	after, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("request changed during requirement compilation")
	}
	if len(requirements) != 1 || requirements[0].Ref != (extensions.Ref{Kind: "feature-evaluator", ID: "input.image", ContractVersion: 1}) {
		t.Fatalf("unexpected requirement: %#v", requirements)
	}
}

func decodeImageConstraints(t *testing.T, requirements []FeatureRequirement) ImageInputConstraints {
	t.Helper()
	if len(requirements) != 1 || requirements[0].Ref != ImageInputFeatureRef() {
		t.Fatalf("unexpected requirements: %#v", requirements)
	}
	var result ImageInputConstraints
	if err := json.Unmarshal(requirements[0].Constraints, &result); err != nil {
		t.Fatal(err)
	}
	return result
}
