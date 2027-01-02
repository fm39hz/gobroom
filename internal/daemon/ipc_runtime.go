package daemon

import (
	"context"
	"fmt"
	"time"

	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/quota"
	"github.com/fm39hz/gobroom/internal/runtime"
)

func (d *Daemon) controlStatusGet(_ context.Context, _ control.None) (control.Status, error) {
	return d.server.Status(), nil
}

func (d *Daemon) controlCredentialActivationList(ctx context.Context, input control.LimitParams) ([]control.CredentialActivationView, error) {
	limit := 0
	if input.Limit != nil {
		limit = *input.Limit
	}
	items, err := d.store.CredentialActivations(ctx, limit)
	if err != nil {
		return nil, err
	}
	views := make([]CredentialActivationView, 0, len(items))
	for _, item := range items {
		views = append(views, d.currentActivationView(item))
	}
	return views, nil
}

func (d *Daemon) controlCredentialActivationGet(ctx context.Context, input control.ConnectionKey) (control.CredentialActivationView, error) {
	if input.ConnectionID == "" {
		return control.CredentialActivationView{}, control.Fail(control.CodeInvalidParams, "connectionId is required")
	}
	activation, found, err := d.store.CredentialActivation(ctx, input.ConnectionID)
	if err != nil {
		return control.CredentialActivationView{}, err
	}
	if !found {
		return control.CredentialActivationView{}, control.Fail(control.CodeNotFound, "credential activation not found")
	}
	return d.currentActivationView(activation), nil
}

func (d *Daemon) controlCredentialActivationRetry(ctx context.Context, input control.ConnectionKey) (control.CredentialActivationView, error) {
	if input.ConnectionID == "" {
		return control.CredentialActivationView{}, control.Fail(control.CodeInvalidParams, "connectionId is required")
	}
	return d.retryCredentialActivation(ctx, input.ConnectionID)
}

func (d *Daemon) controlReload(_ context.Context, _ control.None) (control.Status, error) {
	if _, err := d.server.Reload(); err != nil {
		return control.Status{}, err
	}
	d.appendLog("info", "snapshot reloaded")
	return d.server.Status(), nil
}

func (d *Daemon) controlHealthList(_ context.Context, _ control.None) (map[string]control.RouteHealthView, error) {
	if d.policy == nil {
		return nil, control.Fail(control.CodeUnavailable, "runtime policy unavailable")
	}
	health := d.policy.Health.Snapshot()
	if d.store == nil {
		return health, nil
	}
	names, err := d.connectionNames()
	if err != nil {
		return nil, err
	}
	for id, view := range health {
		view.ConnectionName = names[view.ConnectionID]
		health[id] = view
	}
	return health, nil
}

func (d *Daemon) connectionNames() (map[string]string, error) {
	connections, err := d.store.Connections("")
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(connections))
	for _, connection := range connections {
		names[connection.ID] = connection.Name
	}
	return names, nil
}

func (d *Daemon) controlQuotaList(_ context.Context, _ control.None) (map[control.QuotaIdentity]control.QuotaSnapshot, error) {
	if d.policy == nil {
		return nil, control.Fail(control.CodeUnavailable, "runtime policy unavailable")
	}
	return d.policy.Quotas(), nil
}

func (d *Daemon) controlPersistenceGet(_ context.Context, _ control.None) (control.PersistenceStatus, error) {
	if d.persistenceSpool == nil {
		return runtime.PersistenceSpoolStatus{}, nil
	}
	return d.persistenceSpool.Status(), nil
}

func (d *Daemon) controlPersistenceRetry(_ context.Context, _ control.None) (control.RequeueResult, error) {
	if d.persistenceSpool == nil {
		return control.RequeueResult{}, control.Fail(control.CodeUnavailable, "durable runtime persistence spool is disabled")
	}
	requeued, err := d.persistenceSpool.RequeueDeadLetters()
	if err != nil {
		return control.RequeueResult{}, err
	}
	if requeued > 0 {
		d.appendLog("info", fmt.Sprintf("requeued %d runtime persistence dead letters", requeued))
	}
	return control.RequeueResult{Requeued: requeued}, nil
}

func (d *Daemon) controlUsageDetail(ctx context.Context, input control.UsageDetailRequest) (control.UsageDetailRecord, error) {
	if input.ID <= 0 {
		return control.UsageDetailRecord{}, control.Fail(control.CodeInvalidParams, "usage detail requires a positive event ID and boolean options")
	}
	if err := d.usagePolicy.Authorize(input.UsageDetailOptions); err != nil {
		return control.UsageDetailRecord{}, err
	}
	item, err := d.fetchUsageDetail(ctx, input.ID, input.UsageDetailOptions)
	if err != nil {
		return control.UsageDetailRecord{}, control.Fail(control.CodeNotFound, "usage detail is unavailable")
	}
	return item, nil
}

func (d *Daemon) controlUsageList(_ context.Context, input control.LimitParams) ([]control.UsageRecord, error) {
	limit := 100
	if input.Limit != nil && *input.Limit > 0 {
		limit = *input.Limit
	}
	items, err := d.store.UsageEvents(limit)
	if err != nil {
		return nil, err
	}
	names, err := d.connectionNames()
	if err != nil {
		return nil, err
	}
	for index := range items {
		items[index].ConnectionName = names[items[index].ConnectionID]
	}
	return items, nil
}

func (d *Daemon) controlUsageSummaries(_ context.Context, _ control.None) ([]control.UsageSummary, error) {
	items, err := d.store.UsageSummary(30)
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (d *Daemon) controlUsagePrune(ctx context.Context, input control.PruneParams) (control.PruneResult, error) {
	cutoff := input.Before
	before, err := time.Parse(time.RFC3339, cutoff)
	if err != nil {
		return control.PruneResult{}, control.Fail(control.CodeInvalidParams, "before must be RFC3339")
	}
	deleted, err := d.store.PruneUsage(ctx, before)
	if err != nil {
		return control.PruneResult{}, err
	}
	d.appendLog("info", fmt.Sprintf("pruned %d usage events", deleted))
	return control.PruneResult{Deleted: deleted, Before: before}, nil
}

func (d *Daemon) controlLogsList(_ context.Context, input control.LimitParams) ([]control.LogRecord, error) {
	limit := 100
	if input.Limit != nil {
		if *input.Limit < 1 || *input.Limit > 256 {
			return nil, control.Fail(control.CodeInvalidParams, "limit must be an integer between 1 and 256")
		}
		limit = *input.Limit
	}
	d.logMu.RLock()
	start := len(d.logs) - limit
	if start < 0 {
		start = 0
	}
	logs := append([]LogRecord(nil), d.logs[start:]...)
	d.logMu.RUnlock()
	return logs, nil
}

func (d *Daemon) controlQuotaSet(_ context.Context, snapshot control.QuotaSnapshot) (control.QuotaSnapshot, error) {
	if d.policy == nil {
		return control.QuotaSnapshot{}, control.Fail(control.CodeUnavailable, "runtime policy unavailable")
	}
	if snapshot.Generation == "" && !d.policy.Health.AttachQuotaGeneration(&snapshot) {
		return control.QuotaSnapshot{}, control.Fail(control.CodeConflict, "quota snapshot does not match an active provider/connection/model")
	}
	if snapshot.Authority == quota.AuthorityUnknown {
		snapshot.Authority = quota.AuthorityExplicit
	}
	resolved, accepted := d.policy.UpsertQuota(snapshot)
	if !accepted {
		return control.QuotaSnapshot{}, control.Fail(control.CodeConflict, "quota snapshot belongs to an obsolete provider configuration")
	}
	d.publishQuota(resolved)
	if err := d.store.SaveQuotaSnapshot(resolved); err != nil {
		return control.QuotaSnapshot{}, err
	}
	return resolved, nil
}

func (d *Daemon) controlShutdown(_ context.Context, _ control.None) (control.Updated, error) {
	return control.Updated{Status: "stopping"}, nil
}
