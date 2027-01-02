package daemon

import (
	"context"

	"github.com/fm39hz/gobroom/internal/control"
)

type controlHandler func(*Daemon, context.Context, IPCRequest) (any, error)

// controlHandlers binds every method of the contract to its implementation.
// serve makes the compiler check both against the declared types.
var controlHandlers = map[string]controlHandler{}

func serve[P, R any](method control.Method[P, R], run func(*Daemon, context.Context, P) (R, error)) {
	controlHandlers[method.Name()] = func(d *Daemon, ctx context.Context, request IPCRequest) (any, error) {
		var input P
		if err := control.DecodeParams(request.Params, &input); err != nil {
			return nil, err
		}
		result, err := run(d, ctx, input)
		if err != nil {
			return nil, err
		}
		return result, nil
	}
}

func init() {
	serve(control.AuthSetupAdvance, (*Daemon).controlAuthSetupAdvance)
	serve(control.AuthSetupCancel, (*Daemon).controlAuthSetupCancel)
	serve(control.AuthSetupGet, (*Daemon).controlAuthSetupGet)
	serve(control.AuthSetupStart, (*Daemon).controlAuthSetupStart)
	serve(control.ComboModelsDelete, (*Daemon).controlComboModelsDelete)
	serve(control.ComboModelsList, (*Daemon).controlComboModelsList)
	serve(control.ComboModelsUpsert, (*Daemon).controlComboModelsUpsert)
	serve(control.CompatibilityLossCeilingGet, (*Daemon).controlCompatibilityLossCeilingGet)
	serve(control.CompatibilityLossCeilingSet, (*Daemon).controlCompatibilityLossCeilingSet)
	serve(control.ConfigApply, (*Daemon).controlConfigApply)
	serve(control.ConfigDiff, (*Daemon).controlConfigDiff)
	serve(control.ConfigExport, (*Daemon).controlConfigExport)
	serve(control.ConfigValidate, (*Daemon).controlConfigValidate)
	serve(control.ConnectionsCreate, (*Daemon).controlConnectionsCreate)
	serve(control.ConnectionsDelete, (*Daemon).controlConnectionsDelete)
	serve(control.ConnectionsList, (*Daemon).controlConnectionsList)
	serve(control.ConnectionsPreviewModels, (*Daemon).controlConnectionsPreviewModels)
	serve(control.ConnectionsTest, (*Daemon).controlConnectionsTest)
	serve(control.ConnectionsTestInference, (*Daemon).controlConnectionsTestInference)
	serve(control.ConnectionsTestOperation, (*Daemon).controlConnectionsTestOperation)
	serve(control.ConnectionsUpdate, (*Daemon).controlConnectionsUpdate)
	serve(control.CredentialActivationGet, (*Daemon).controlCredentialActivationGet)
	serve(control.CredentialActivationList, (*Daemon).controlCredentialActivationList)
	serve(control.CredentialActivationRetry, (*Daemon).controlCredentialActivationRetry)
	serve(control.CustomModelsDelete, (*Daemon).controlCustomModelsDelete)
	serve(control.CustomModelsUpsert, (*Daemon).controlCustomModelsUpsert)
	serve(control.DiscoveredModelsList, (*Daemon).controlDiscoveredModelsList)
	serve(control.ExtensionsCatalog, (*Daemon).controlExtensionsCatalog)
	serve(control.HealthList, (*Daemon).controlHealthList)
	serve(control.LogsList, (*Daemon).controlLogsList)
	serve(control.ModelsList, (*Daemon).controlModelsList)
	serve(control.ModelsSetCapability, (*Daemon).controlModelsSetCapability)
	serve(control.NetworkAssignmentsClear, (*Daemon).controlNetworkAssignmentsClear)
	serve(control.NetworkAssignmentsList, (*Daemon).controlNetworkAssignmentsList)
	serve(control.NetworkAssignmentsSet, (*Daemon).controlNetworkAssignmentsSet)
	serve(control.NetworkProfilesDelete, (*Daemon).controlNetworkProfilesDelete)
	serve(control.NetworkProfilesGet, (*Daemon).controlNetworkProfilesGet)
	serve(control.NetworkProfilesList, (*Daemon).controlNetworkProfilesList)
	serve(control.NetworkProfilesUpsert, (*Daemon).controlNetworkProfilesUpsert)
	serve(control.NetworkQuotaGroupsDelete, (*Daemon).controlNetworkQuotaGroupsDelete)
	serve(control.NetworkQuotaGroupsGet, (*Daemon).controlNetworkQuotaGroupsGet)
	serve(control.NetworkQuotaGroupsList, (*Daemon).controlNetworkQuotaGroupsList)
	serve(control.NetworkQuotaGroupsUpsert, (*Daemon).controlNetworkQuotaGroupsUpsert)
	serve(control.PersistenceRetry, (*Daemon).controlPersistenceRetry)
	serve(control.PersistenceGet, (*Daemon).controlPersistenceGet)
	serve(control.PhysicalModelsDelete, (*Daemon).controlPhysicalModelsDelete)
	serve(control.PhysicalModelsList, (*Daemon).controlPhysicalModelsList)
	serve(control.PhysicalModelsPin, (*Daemon).controlPhysicalModelsPin)
	serve(control.PhysicalModelsReconcile, (*Daemon).controlPhysicalModelsReconcile)
	serve(control.PhysicalModelsRefreshStandings, (*Daemon).controlPhysicalModelsRefreshStandings)
	serve(control.PhysicalModelsSplit, (*Daemon).controlPhysicalModelsSplit)
	serve(control.PhysicalModelsSplitPreview, (*Daemon).controlPhysicalModelsSplitPreview)
	serve(control.PhysicalModelsStandings, (*Daemon).controlPhysicalModelsStandings)
	serve(control.PhysicalModelsUpsert, (*Daemon).controlPhysicalModelsUpsert)
	serve(control.ProvidersCatalog, (*Daemon).controlProvidersCatalog)
	serve(control.ProvidersCreate, (*Daemon).controlProvidersCreate)
	serve(control.ProvidersDelete, (*Daemon).controlProvidersDelete)
	serve(control.ProvidersList, (*Daemon).controlProvidersList)
	serve(control.ProvidersRefreshModels, (*Daemon).controlProvidersRefreshModels)
	serve(control.ProvidersUpdate, (*Daemon).controlProvidersUpdate)
	serve(control.QuotaList, (*Daemon).controlQuotaList)
	serve(control.QuotaSet, (*Daemon).controlQuotaSet)
	serve(control.Reload, (*Daemon).controlReload)
	serve(control.Resolve, (*Daemon).controlResolve)
	serve(control.RoutesExplain, (*Daemon).controlRoutesExplain)
	serve(control.Shutdown, (*Daemon).controlShutdown)
	serve(control.StatusGet, (*Daemon).controlStatusGet)
	serve(control.StrategiesList, (*Daemon).controlStrategiesList)
	serve(control.TransformBindingsDelete, (*Daemon).controlTransformBindingsDelete)
	serve(control.TransformBindingsList, (*Daemon).controlTransformBindingsList)
	serve(control.TransformBindingsUpsert, (*Daemon).controlTransformBindingsUpsert)
	serve(control.UsageDetail, (*Daemon).controlUsageDetail)
	serve(control.UsageList, (*Daemon).controlUsageList)
	serve(control.UsagePrune, (*Daemon).controlUsagePrune)
	serve(control.UsageSummaries, (*Daemon).controlUsageSummaries)
}

func (d *Daemon) handleIPC(ctx context.Context, request IPCRequest) IPCResponse {
	if name, renamed := control.Aliases[request.Method]; renamed {
		request.Method = name
	}
	handler, found := controlHandlers[request.Method]
	if !found {
		return failure(request, control.Fail(control.CodeUnknownMethod, "unknown method: "+request.Method))
	}
	result, err := handler(d, ctx, request)
	if err != nil {
		return failure(request, err)
	}
	return success(request, result)
}

// published returns a stored change once the running snapshot includes it.
func published[R any](d *Daemon, result R) (R, error) {
	if _, err := d.server.Reload(); err != nil {
		var none R
		return none, err
	}
	return result, nil
}
