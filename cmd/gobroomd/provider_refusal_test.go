package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/ingress"
	"github.com/fm39hz/gobroom/internal/kernel"
	runtimehealth "github.com/fm39hz/gobroom/internal/runtime"
)

func TestProviderRefusalProjection(t *testing.T) {
	reset := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	refusal := &kernel.ClientFailureRefusal{
		Cause: kernel.CauseQuotaExhausted, EffectiveScope: "shared_group", ScopeKnown: true,
		ResetAuthority: "response_header", UpstreamResetAt: &reset, NextAction: "wait",
	}
	publicError := runtimehealth.WrapRouteRefusal(kernel.ErrNoRoute, refusal)
	if !errors.Is(publicError, kernel.ErrNoRoute) {
		t.Fatal("typed refusal changed ErrNoRoute identity")
	}
	diagnostics := kernel.ClientFailureDiagnosticsForError(publicError)
	if diagnostics.Refusal == nil || diagnostics.Refusal.Cause != kernel.CauseQuotaExhausted || diagnostics.Refusal.UpstreamResetAt == nil {
		t.Fatalf("typed refusal did not cross error boundary: %#v", diagnostics)
	}
	if strings.Contains(string(mustJSON(t, diagnostics)), "provider-body-secret") {
		t.Fatal("provider text crossed typed refusal boundary")
	}

	encoded, err := (ingress.JSONFailureEncoder{}).RenderFailure(context.Background(), ingress.ClientFailureContext{
		Failure:      kernel.ClientFailure{Code: kernel.ClientFailureNoRoute, Type: "upstream_error", Message: kernel.ErrNoRoute.Error()},
		Diagnostics:  diagnostics,
		OperationRef: operationRefForTest(), Status: 503, Effect: kernel.EffectNotDispatched, Retry: kernel.RetryNever,
	})
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Error struct{ Refusal kernel.ClientFailureRefusal }
	}
	if err := json.Unmarshal([]byte(encoded.Body), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Refusal.Cause != kernel.CauseQuotaExhausted || body.Error.Refusal.UpstreamResetAt == nil {
		t.Fatalf("public JSON omitted typed refusal: %s", encoded.Body)
	}
}

func operationRefForTest() extensions.Ref {
	return extensions.Ref{Kind: "operation", ID: "chat.generate", ContractVersion: 1}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}
