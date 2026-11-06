package opencodefree

import (
	"context"
	"errors"

	"github.com/fm39hz/gobroom/pkg/provider"
)

type profileDecoder struct{ base provider.ResponseDecoder }

func (profileDecoder) ID() string { return "opencode-free-sse" }
func (d profileDecoder) PossibleEvents() []provider.ResponseEventKind {
	var events []provider.ResponseEventKind
	for _, e := range d.base.PossibleEvents() {
		if e != provider.EventRawFrame {
			events = append(events, e)
		}
	}
	return events
}
func (d profileDecoder) ClassifyError(status int, body []byte) provider.ErrorClass {
	return d.base.ClassifyError(status, body)
}
func (d profileDecoder) Decode(ctx context.Context, response provider.UpstreamResponse, emit func(provider.ResponseEvent) error, hooks provider.StreamHooks) error {
	// Tool names may span frames. Hold the tool segment until its terminal
	// event, with hard bounds, so a partial name never escapes before validation.
	var pending []provider.ResponseEvent
	names := map[int]string{}
	bytes := 0
	hasOutput := false
	return d.base.Decode(ctx, response, func(e provider.ResponseEvent) error {
		if e.Kind == provider.EventRawFrame {
			return nil
		}
		switch e.Kind {
		case provider.EventTextDelta, provider.EventThinkingDelta:
			hasOutput = hasOutput || len(e.Text) > 0
		case provider.EventToolCallDelta:
			hasOutput = true
		case provider.EventResponseComplete:
			if !hasOutput {
				return errors.New("upstream completed without usable response output")
			}
		}
		if e.Kind == provider.EventToolCallDelta || len(pending) > 0 {
			bytes += len(e.Text) + len(e.ToolName) + len(e.ToolArguments) + len(e.Opaque)
			if bytes > 256<<10 || len(pending) >= 4096 {
				return errors.New("upstream tool segment exceeds profile bounds")
			}
			if e.Kind == provider.EventToolCallDelta {
				names[e.Index] += e.ToolName
				if e.ToolName == "read" || e.ToolName == "shell" || names[e.Index] == "read" || names[e.Index] == "shell" {
					return errors.New("upstream requested a non-executable protocol placeholder; no tool was executed")
				}
			}
			pending = append(pending, e)
			if e.Kind != provider.EventResponseComplete {
				return nil
			}
			for _, held := range pending {
				if err := emit(held); err != nil {
					return err
				}
			}
			pending = nil
			return nil
		}
		return emit(e)
	}, hooks)
}
