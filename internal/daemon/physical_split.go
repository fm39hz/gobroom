package daemon

import (
	"context"
	"fmt"

	"github.com/fm39hz/gobroom/internal/store"
)

func (d *Daemon) handlePhysicalSplitIPC(ctx context.Context, request IPCRequest) (IPCResponse, bool) {
	switch request.Method {
	case "physical_models.split_preview", "physical_models.split":
	default:
		return IPCResponse{}, false
	}
	if d.store == nil || d.server == nil {
		return fail(request, "physical model control is unavailable"), true
	}
	if request.Method == "physical_models.split_preview" {
		var input store.PhysicalSplitPreviewInput
		if err := decodeNetworkParams(request.Params, &input); err != nil {
			return fail(request, err.Error()), true
		}
		draft, err := d.store.PreviewPhysicalSplit(ctx, input)
		if err != nil {
			return fail(request, err.Error()), true
		}
		return success(request, draft), true
	}
	var draft store.PhysicalSplitDraft
	if err := decodeNetworkParams(request.Params, &draft); err != nil {
		return fail(request, err.Error()), true
	}
	result, err := d.store.SplitPhysicalModel(ctx, draft)
	if err != nil {
		return fail(request, err.Error()), true
	}
	if _, err := d.server.Reload(); err != nil {
		return fail(request, fmt.Sprintf("physical source split committed but snapshot publication failed: %v", err)), true
	}
	return success(request, result), true
}
