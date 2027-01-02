package daemon

import (
	"context"
	"fmt"

	"github.com/fm39hz/gobroom/internal/control"
)

var errPhysicalUnavailable = control.Fail(control.CodeUnavailable, "physical model control is unavailable")

func (d *Daemon) controlPhysicalModelsSplitPreview(ctx context.Context, input control.PhysicalSplitPreview) (control.PhysicalSplitDraft, error) {
	if d.store == nil || d.server == nil {
		return control.PhysicalSplitDraft{}, errPhysicalUnavailable
	}
	return d.store.PreviewPhysicalSplit(ctx, input)
}

func (d *Daemon) controlPhysicalModelsSplit(ctx context.Context, draft control.PhysicalSplitDraft) (control.PhysicalSplitResult, error) {
	if d.store == nil || d.server == nil {
		return control.PhysicalSplitResult{}, errPhysicalUnavailable
	}
	result, err := d.store.SplitPhysicalModel(ctx, draft)
	if err != nil {
		return control.PhysicalSplitResult{}, err
	}
	if _, err := d.server.Reload(); err != nil {
		return control.PhysicalSplitResult{}, control.Fail(control.CodeFailed, fmt.Sprintf("physical source split committed but snapshot publication failed: %v", err))
	}
	return result, nil
}
