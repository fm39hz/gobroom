package daemon

import (
	"context"

	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/controlplane"
	"github.com/fm39hz/gobroom/internal/extensions"
)

func (d *Daemon) controlCompatibilityLossCeilingGet(_ context.Context, _ control.None) (control.LossCeilingView, error) {
	ceiling, configured, err := d.store.CompatibilityLossCeiling()
	if err != nil {
		return control.LossCeilingView{}, err
	}
	return control.LossCeilingView{Configured: configured, Ceiling: ceiling}, nil
}

func (d *Daemon) controlCompatibilityLossCeilingSet(_ context.Context, ceiling control.LossPolicyCeiling) (control.Status, error) {
	if err := d.store.SetCompatibilityLossCeiling(ceiling); err != nil {
		return control.Status{}, err
	}
	if _, err := d.server.Reload(); err != nil {
		return control.Status{}, err
	}
	return d.server.Status(), nil
}

func (d *Daemon) controlConfigExport(_ context.Context, _ control.None) (control.ConfigBundle, error) {
	bundle, err := controlplane.ExportBundle(d.store, d.strategyCatalog.Extensions())
	if err != nil {
		return control.ConfigBundle{}, err
	}
	return bundle, nil
}

func (d *Daemon) controlConfigValidate(_ context.Context, bundle control.ConfigBundle) (control.BundleValidation, error) {
	_, candidateStrategies, err := d.runtimeForBundle(bundle)
	if err != nil {
		return control.BundleValidation{}, err
	}
	if err := controlplane.ValidateBundleWithStrategies(bundle, candidateStrategies); err != nil {
		return control.BundleValidation{}, err
	}
	if d.kernel != nil {
		if err := d.kernel.ValidateTransformBindings(bundle.TransformBindings); err != nil {
			return control.BundleValidation{}, err
		}
	}
	return control.BundleValidation{Valid: true, Version: bundle.Version}, nil
}

func (d *Daemon) controlConfigDiff(_ context.Context, desired control.ConfigBundle) (control.BundleDiff, error) {
	_, candidateStrategies, err := d.runtimeForBundle(desired)
	if err != nil {
		return control.BundleDiff{}, err
	}
	currentRuntime, _, err := d.runtimeWithProviderDefinitions(nil)
	if err != nil {
		return control.BundleDiff{}, err
	}
	currentCatalog, err := currentRuntime.FreezeCatalog()
	if err != nil {
		return control.BundleDiff{}, err
	}
	current, err := controlplane.ExportBundle(d.store, currentCatalog)
	if err != nil {
		return control.BundleDiff{}, err
	}
	diff, err := controlplane.DiffBundle(current, desired, candidateStrategies)
	if err != nil {
		return control.BundleDiff{}, err
	}
	if d.kernel != nil {
		if err := d.kernel.ValidateTransformBindings(desired.TransformBindings); err != nil {
			return control.BundleDiff{}, err
		}
	}
	return diff, nil
}

func (d *Daemon) controlConfigApply(ctx context.Context, bundle control.ConfigBundle) (control.ApplyResult, error) {
	candidateRegistry, candidateStrategies, err := d.runtimeForBundle(bundle)
	if err != nil {
		return control.ApplyResult{}, err
	}
	if d.kernel != nil {
		if err := d.kernel.ValidateTransformBindings(bundle.TransformBindings); err != nil {
			return control.ApplyResult{}, err
		}
	}
	if err := d.applyNetworkBundle(ctx, bundle, candidateStrategies); err != nil {
		return control.ApplyResult{}, err
	}
	restartRequired := false
	for _, definition := range bundle.ProviderDefinitions {
		if !d.providerRegistry.HasDefinition(definition) && candidateRegistry.HasDefinition(definition) {
			restartRequired = true
			break
		}
	}
	if restartRequired {
		d.appendLog("warn", "portable provider definitions applied; daemon restart required to bind the new frozen catalog")
		status := d.server.Status()
		status.Status = "applied"
		return control.ApplyResult{Status: status, RestartRequired: true, Message: "restart gobroomd to activate provider definitions"}, nil
	}
	if _, err := d.server.Reload(); err != nil {
		return control.ApplyResult{}, err
	}
	d.appendLog("info", "typed config bundle applied")
	return control.ApplyResult{Status: d.server.Status()}, nil
}

func (d *Daemon) controlExtensionsCatalog(_ context.Context, _ control.None) (extensions.CatalogView, error) {
	if d.providerRegistry == nil {
		return extensions.CatalogView{}, control.Fail(control.CodeUnavailable, "extension catalog unavailable")
	}
	return d.extensionCatalog, nil
}

func (d *Daemon) controlTransformBindingsList(_ context.Context, _ control.None) ([]control.TransformBinding, error) {
	items, err := d.store.TransformBindings()
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (d *Daemon) controlTransformBindingsUpsert(_ context.Context, binding control.TransformBinding) (control.TransformBinding, error) {
	if err := d.upsertTransformBinding(binding); err != nil {
		return control.TransformBinding{}, err
	}
	return binding, nil
}

func (d *Daemon) controlTransformBindingsDelete(_ context.Context, input control.IDParams) (control.Deleted, error) {
	id := input.ID
	if id == "" {
		return control.Deleted{}, control.Fail(control.CodeInvalidParams, "id is required")
	}
	if err := d.deleteTransformBinding(id); err != nil {
		return control.Deleted{}, err
	}
	return control.Deleted{ID: id}, nil
}

func (d *Daemon) controlStrategiesList(_ context.Context, _ control.None) ([]control.StrategyDefinition, error) {
	return d.strategyDefinitions, nil
}
