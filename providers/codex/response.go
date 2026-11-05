package codex

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/fm39hz/gobroom/pkg/provider"
)

type codexDecoder struct{ base provider.ResponseDecoder }

func (codexDecoder) ID() string                                     { return "codex-responses-sse" }
func (d codexDecoder) PossibleEvents() []provider.ResponseEventKind { return d.base.PossibleEvents() }
func (d codexDecoder) ClassifyError(status int, body []byte) provider.ErrorClass {
	return d.base.ClassifyError(status, body)
}

// Keep a bounded prelude private until business output exists. Once released,
// ordinary host commit/replay rules own every subsequent failure.
func (d codexDecoder) Decode(ctx context.Context, response provider.UpstreamResponse, emit func(provider.ResponseEvent) error, hooks provider.StreamHooks) error {
	var pending []provider.ResponseEvent
	size := 0
	released := false
	flush := func() error {
		for _, event := range pending {
			if err := emit(event); err != nil {
				return err
			}
		}
		pending = nil
		released = true
		return nil
	}
	return d.base.Decode(ctx, response, func(event provider.ResponseEvent) error {
		if released {
			return emit(event)
		}
		if event.Kind == provider.EventResponseError {
			return errors.New("Codex rejected the request before response output")
		}
		if event.Kind == provider.EventResponseComplete {
			return errors.New("Codex completed without usable response output")
		}
		pending = append(pending, event)
		size += len(event.Raw) + len(event.Opaque) + len(event.Text) + len(event.ToolArguments)
		if event.Kind == provider.EventTextDelta || event.Kind == provider.EventThinkingDelta || event.Kind == provider.EventToolCallDelta || event.Kind == provider.EventContentBlockStart {
			return flush()
		}
		// Unknown native wire events may carry effects. Bound buffering and
		// release rather than claiming it is still safe to replay them.
		if size >= 256<<10 || len(pending) >= 128 {
			return flush()
		}
		return nil
	}, hooks)
}

func registerInference(runtime *provider.RuntimeRegistry) error {
	schemaRef := provider.Ref{Kind: provider.SchemaKind, ID: "codex.wire-options", ContractVersion: 1}
	schema := json.RawMessage(`{"type":"object","properties":{"version":{"type":"string","minLength":1,"maxLength":32},"userAgent":{"type":"string","minLength":1,"maxLength":256},"originator":{"type":"string","minLength":1,"maxLength":64}},"additionalProperties":false}`)
	if err := runtime.RegisterConfiguredRequestCodec("codex-responses-json", 1, schemaRef, schema, requestCodecFactory); err != nil {
		return err
	}
	_, base := provider.NewResponsesCodecs()
	return runtime.RegisterResponseDecoder(codexDecoder{base: base})
}
