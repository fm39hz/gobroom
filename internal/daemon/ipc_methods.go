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

// catalogTopics is what a change to providers, accounts or models can touch.
var catalogTopics = []control.Topic{
	control.TopicStatus, control.TopicProviders, control.TopicModels, control.TopicPhysical, control.TopicCombos,
	control.TopicStandings, control.TopicHealth, control.TopicQuota,
}

// change binds a method that alters state and names what frontends must read
// again. A failed change is announced too: it may have been stored in part.
func change[P, R any](method control.Method[P, R], run func(*Daemon, context.Context, P) (R, error), topics ...control.Topic) {
	serve(method, func(d *Daemon, ctx context.Context, input P) (R, error) {
		defer d.events.publish(topics...)
		return run(d, ctx, input)
	})
	announced[method.Name()] = topics
}

var announced = map[string][]control.Topic{}

func init() {
	serve(control.AuthSetupAdvance, (*Daemon).controlAuthSetupAdvance)
	serve(control.AuthSetupCancel, (*Daemon).controlAuthSetupCancel)
	serve(control.AuthSetupGet, (*Daemon).controlAuthSetupGet)
	serve(control.AuthSetupStart, (*Daemon).controlAuthSetupStart)
	change(control.ComboModelsDelete, (*Daemon).controlComboModelsDelete, control.TopicCombos, control.TopicStandings, control.TopicStatus)
	serve(control.ComboModelsList, (*Daemon).controlComboModelsList)
	change(control.ComboModelsUpsert, (*Daemon).controlComboModelsUpsert, control.TopicCombos, control.TopicStandings, control.TopicStatus)
	serve(control.CompatibilityLossCeilingGet, (*Daemon).controlCompatibilityLossCeilingGet)
	change(control.CompatibilityLossCeilingSet, (*Daemon).controlCompatibilityLossCeilingSet, control.TopicStatus)
	change(control.ConfigApply, (*Daemon).controlConfigApply, control.Topics...)
	serve(control.ConfigDiff, (*Daemon).controlConfigDiff)
	serve(control.ConfigExport, (*Daemon).controlConfigExport)
	serve(control.ConfigValidate, (*Daemon).controlConfigValidate)
	change(control.ConnectionsCreate, (*Daemon).controlConnectionsCreate, catalogTopics...)
	change(control.ConnectionsDelete, (*Daemon).controlConnectionsDelete, catalogTopics...)
	serve(control.ConnectionsList, (*Daemon).controlConnectionsList)
	serve(control.ConnectionsPreviewModels, (*Daemon).controlConnectionsPreviewModels)
	serve(control.ConnectionsTest, (*Daemon).controlConnectionsTest)
	serve(control.ConnectionsTestInference, (*Daemon).controlConnectionsTestInference)
	serve(control.ConnectionsTestOperation, (*Daemon).controlConnectionsTestOperation)
	change(control.ConnectionsUpdate, (*Daemon).controlConnectionsUpdate, catalogTopics...)
	serve(control.CredentialActivationGet, (*Daemon).controlCredentialActivationGet)
	serve(control.CredentialActivationList, (*Daemon).controlCredentialActivationList)
	change(control.CredentialActivationRetry, (*Daemon).controlCredentialActivationRetry, catalogTopics...)
	change(control.CustomModelsDelete, (*Daemon).controlCustomModelsDelete, catalogTopics...)
	change(control.CustomModelsUpsert, (*Daemon).controlCustomModelsUpsert, catalogTopics...)
	serve(control.DiscoveredModelsList, (*Daemon).controlDiscoveredModelsList)
	serve(control.ExtensionsCatalog, (*Daemon).controlExtensionsCatalog)
	serve(control.HealthList, (*Daemon).controlHealthList)
	serve(control.LogsList, (*Daemon).controlLogsList)
	serve(control.ModelsList, (*Daemon).controlModelsList)
	change(control.ModelsSetCapability, (*Daemon).controlModelsSetCapability, catalogTopics...)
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
	change(control.PhysicalModelsDelete, (*Daemon).controlPhysicalModelsDelete, catalogTopics...)
	serve(control.PhysicalModelsList, (*Daemon).controlPhysicalModelsList)
	change(control.PhysicalModelsPin, (*Daemon).controlPhysicalModelsPin, control.TopicStandings)
	change(control.PhysicalModelsReconcile, (*Daemon).controlPhysicalModelsReconcile, catalogTopics...)
	serve(control.PhysicalModelsRefreshStandings, (*Daemon).controlPhysicalModelsRefreshStandings)
	change(control.PhysicalModelsSplit, (*Daemon).controlPhysicalModelsSplit, catalogTopics...)
	serve(control.PhysicalModelsSplitPreview, (*Daemon).controlPhysicalModelsSplitPreview)
	serve(control.PhysicalModelsStandings, (*Daemon).controlPhysicalModelsStandings)
	change(control.PhysicalModelsUpsert, (*Daemon).controlPhysicalModelsUpsert, catalogTopics...)
	serve(control.ProvidersCatalog, (*Daemon).controlProvidersCatalog)
	change(control.ProvidersCreate, (*Daemon).controlProvidersCreate, catalogTopics...)
	change(control.ProvidersDelete, (*Daemon).controlProvidersDelete, catalogTopics...)
	serve(control.ProvidersList, (*Daemon).controlProvidersList)
	change(control.ProvidersRefreshModels, (*Daemon).controlProvidersRefreshModels, catalogTopics...)
	change(control.ProvidersUpdate, (*Daemon).controlProvidersUpdate, catalogTopics...)
	serve(control.QuotaList, (*Daemon).controlQuotaList)
	serve(control.QuotaSet, (*Daemon).controlQuotaSet)
	change(control.Reload, (*Daemon).controlReload, control.Topics...)
	serve(control.Resolve, (*Daemon).controlResolve)
	serve(control.RoutesExplain, (*Daemon).controlRoutesExplain)
	serve(control.Shutdown, (*Daemon).controlShutdown)
	serve(control.StatusGet, (*Daemon).controlStatusGet)
	serve(control.StrategiesList, (*Daemon).controlStrategiesList)
	change(control.TransformBindingsDelete, (*Daemon).controlTransformBindingsDelete, control.TopicTransforms, control.TopicStatus)
	serve(control.TransformBindingsList, (*Daemon).controlTransformBindingsList)
	change(control.TransformBindingsUpsert, (*Daemon).controlTransformBindingsUpsert, control.TopicTransforms, control.TopicStatus)
	serve(control.UsageDetail, (*Daemon).controlUsageDetail)
	serve(control.UsageList, (*Daemon).controlUsageList)
	change(control.UsagePrune, (*Daemon).controlUsagePrune, control.TopicUsage)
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
