package kernel

import (
	"strings"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/normalize"
)

func TestRefusedSizesBelongToOneRouteAndExpire(t *testing.T) {
	now := time.Now()
	route := Route{ID: "r", CredentialID: "a", HealthGeneration: RouteHealthGeneration{Connection: "1", Credential: "1"}}
	need := func(input, output int64) RequestRequirements {
		return RequestRequirements{Operation: normalize.OperationChatGenerate, EstimatedInputTokens: input, ReservedOutputTokens: output}
	}
	var sizes refusedSizes
	sizes.remember(route, need(1000, 100), now)
	refreshed, edited, otherAccount, otherProvider := route, route, route, route
	refreshed.HealthGeneration.Credential = "2"
	edited.HealthGeneration.Connection = "2"
	otherAccount.CredentialID = "b"
	otherProvider.ID = "other"
	for name, tc := range map[string]struct {
		route  Route
		need   RequestRequirements
		at     time.Time
		refuse bool
	}{
		"same size":             {route, need(1000, 100), now, true},
		"larger":                {route, need(5000, 200), now, true},
		"smaller input":         {route, need(999, 100), now, false},
		"smaller output":        {route, need(5000, 99), now, false},
		"expired":               {route, need(5000, 200), now.Add(refusedSizeTTL), false},
		"refreshed token":       {refreshed, need(1000, 100), now, true},
		"edited connection":     {edited, need(1000, 100), now, false},
		"another account":       {otherAccount, need(1000, 100), now, false},
		"same model, elsewhere": {otherProvider, need(1000, 100), now, false},
	} {
		if refuse, reason := sizes.refuses(tc.route, tc.need, tc.at); refuse != tc.refuse || refuse != (reason != "") {
			t.Errorf("%s: refuse=%v reason=%q", name, refuse, reason)
		}
	}
}

func TestInputEstimateDoesNotCountInlineMediaAsText(t *testing.T) {
	blob := strings.Repeat("A", 1<<20)
	text := map[string]any{"type": "text", "text": strings.Repeat("word ", 800)}
	for name, part := range map[string]any{
		"openai":    map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64," + blob}},
		"anthropic": map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/png", "data": blob}},
		"gemini":    map[string]any{"inlineData": map[string]any{"mimeType": "image/png", "data": blob}},
		"audio":     map[string]any{"type": "input_audio", "input_audio": map[string]any{"format": "wav", "data": blob}},
	} {
		got := estimateInputTokens(NormalizedRequest{Raw: map[string]any{"messages": []any{map[string]any{"content": []any{text, part}}}}})
		if got < 1000+mediaTokens || got > 1200+mediaTokens {
			t.Errorf("%s: estimate=%d", name, got)
		}
	}
	// Large plain text still counts in full.
	if got := estimateInputTokens(NormalizedRequest{Raw: map[string]any{"data": blob}}); got < 1<<18 {
		t.Errorf("plain text estimate=%d", got)
	}
}
