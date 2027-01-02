package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/tui"
	"github.com/spf13/cobra"
)

var version = "dev"

var (
	ipcPath    string
	outputJSON bool
)

func main() {
	root := newRootCommand(control.DefaultSocketPath(), tui.Run)
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type tuiRunner func(ipcPath, appVersion string) error

func newRootCommand(defaultIPC string, runTUI tuiRunner) *cobra.Command {
	ipcPath = defaultIPC
	root := &cobra.Command{
		Use:     "gobroom",
		Short:   "GoBroom control client",
		Version: version,
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return runTUI(ipcPath, version)
		},
	}
	root.PersistentFlags().StringVar(&ipcPath, "ipc", ipcPath, "daemon IPC socket")
	root.PersistentFlags().BoolVar(&outputJSON, "json", true, "print JSON output")

	root.AddCommand(simpleCommand("status", "show daemon status", control.StatusGet))
	root.AddCommand(simpleCommand("reload", "reload daemon snapshot", control.Reload))
	root.AddCommand(simpleCommand("shutdown", "stop daemon after draining requests", control.Shutdown))
	var resolveModel string
	resolve := &cobra.Command{Use: "resolve", Short: "resolve a published model", RunE: func(*cobra.Command, []string) error {
		return run(control.Resolve, control.ResolveParams{Model: resolveModel})
	}}
	resolve.Flags().StringVar(&resolveModel, "model", "", "published model name")
	root.AddCommand(resolve)
	root.AddCommand(resourceCommands()...)
	root.AddCommand(newNetworkCommand())
	root.AddCommand(extensionCommands())
	root.AddCommand(transformCommands())
	root.AddCommand(healthCommand(), quotaCommand(), persistenceCommand(), usageCommand(), usageSummaryCommand(), usagePruneCommand(), logsCommand(), routeExplainCommand(), compatibilityCommand(), configExportCommand(), configValidateCommand(), configDiffCommand(), configApplyCommand())
	return root
}

// simpleCommand calls a method with no input beyond its defaults.
func simpleCommand[P, R any](use, short string, method control.Method[P, R]) *cobra.Command {
	return &cobra.Command{Use: use, Short: short, RunE: func(*cobra.Command, []string) error {
		var defaults P
		return run(method, defaults)
	}}
}

func persistenceCommand() *cobra.Command {
	command := &cobra.Command{Use: "persistence", Short: "inspect and retry runtime persistence"}
	command.AddCommand(&cobra.Command{Use: "status", Short: "show pending and dead-letter persistence records", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		return run(control.PersistenceGet, control.None{})
	}})
	command.AddCommand(&cobra.Command{Use: "retry", Short: "requeue durable dead-letter records", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		return run(control.PersistenceRetry, control.None{})
	}})
	return command
}

func resourceCommands() []*cobra.Command {
	providers := &cobra.Command{Use: "providers", Short: "manage provider nodes"}
	providers.AddCommand(listCommand("list", control.ProvidersList))
	providers.AddCommand(listCommand("catalog", control.ProvidersCatalog))
	var providerID string
	var newProvider control.CreateProviderInput
	create := &cobra.Command{Use: "create", Short: "create provider node", RunE: func(*cobra.Command, []string) error {
		return run(control.ProvidersCreate, newProvider)
	}}
	create.Flags().StringVar(&newProvider.Name, "name", "", "display name")
	create.Flags().StringVar(&newProvider.Prefix, "prefix", "", "wire prefix")
	create.Flags().StringVar(&newProvider.BaseURL, "base-url", "", "provider base URL")
	create.Flags().StringVar(&newProvider.Protocol, "protocol", "", "wire protocol (defaults from provider definition)")
	create.Flags().StringVar(&newProvider.DefinitionID, "definition-id", "", "provider definition ID (defaults from protocol, or openai-compatible-chat)")
	create.Flags().Uint64Var(&newProvider.DefinitionContractVersion, "definition-contract-version", 1, "exact provider-definition contract version")
	create.Flags().StringVar(&newProvider.ModelsPath, "models-path", "/models", "models endpoint path")
	create.Flags().StringVar(&newProvider.AuthMode, "auth-mode", "", "credential type (defaults from provider definition)")
	providers.AddCommand(create)
	var providerChanges control.UpdateProviderInput
	update := &cobra.Command{Use: "update", Short: "update provider node", RunE: func(*cobra.Command, []string) error {
		return run(control.ProvidersUpdate, providerChanges)
	}}
	bindProviderFlags(update, &providerChanges)
	providers.AddCommand(update)
	providers.AddCommand(idCommand("delete", "delete provider node", control.ProvidersDelete, "id", &providerID, byID))
	refresh := idCommand("refresh-models", "refresh provider model catalog", control.ProvidersRefreshModels, "nodeID", &providerID, func(id string) control.RefreshModelsInput { return control.RefreshModelsInput{NodeID: id} })
	var refreshConnectionID string
	refresh.Flags().StringVar(&refreshConnectionID, "connection-id", "", "enabled connection to use (defaults to highest priority)")
	refresh.RunE = func(*cobra.Command, []string) error {
		return run(control.ProvidersRefreshModels, control.RefreshModelsInput{NodeID: providerID, ConnectionID: refreshConnectionID, Reconcile: true})
	}
	providers.AddCommand(refresh)

	connections := &cobra.Command{Use: "connections", Short: "manage provider connections"}
	var nodeID, connID string
	connections.AddCommand(idCommand("list", control.ConnectionsList.Name(), control.ConnectionsList, "nodeID", &nodeID, func(id string) control.ConnectionFilter {
		return control.ConnectionFilter{NodeID: id}
	}))
	var activationLimit int
	activationList := &cobra.Command{Use: "activation-list", Short: "list credential activation jobs", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		return run(control.CredentialActivationList, control.LimitParams{Limit: &activationLimit})
	}}
	activationList.Flags().IntVar(&activationLimit, "limit", 128, "maximum activation jobs to return")
	connections.AddCommand(activationList)
	activationGet := &cobra.Command{Use: "activation-get", Short: "show a connection's credential activation", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		return run(control.CredentialActivationGet, control.ConnectionKey{ConnectionID: connID})
	}}
	activationGet.Flags().StringVar(&connID, "connection-id", "", "connection ID")
	connections.AddCommand(activationGet)
	activationRetry := &cobra.Command{Use: "activation-retry", Short: "retry a connection's credential activation", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		return run(control.CredentialActivationRetry, control.ConnectionKey{ConnectionID: connID})
	}}
	activationRetry.Flags().StringVar(&connID, "connection-id", "", "connection ID")
	connections.AddCommand(activationRetry)
	var newConnection control.CreateConnectionInput
	createConn := &cobra.Command{Use: "create", Short: "create connection", RunE: func(*cobra.Command, []string) error {
		return run(control.ConnectionsCreate, newConnection)
	}}
	createConn.Flags().StringVar(&newConnection.ProviderNodeID, "node-id", "", "provider node ID")
	createConn.Flags().StringVar(&newConnection.Name, "name", "", "connection name")
	createConn.Flags().StringVar(&newConnection.CredentialType, "credential-type", "", "credential type (defaults from provider definition)")
	createConn.Flags().StringVar(&newConnection.Secret, "secret", "", "credential secret")
	createConn.Flags().StringVar(&newConnection.Billing, "billing", "", "how the account pays: free, free_models (only models priced at zero), plan or metered")
	newConnection.Priority = createConn.Flags().Int("priority", 100, "selection priority, lowest first")
	connections.AddCommand(createConn)
	var connectionChanges control.UpdateConnectionInput
	var newPriority int
	updateConn := &cobra.Command{Use: "update", Short: "update connection", RunE: func(cmd *cobra.Command, _ []string) error {
		if cmd.Flags().Changed("priority") {
			connectionChanges.Priority = &newPriority
		}
		return run(control.ConnectionsUpdate, connectionChanges)
	}}
	updateConn.Flags().StringVar(&connectionChanges.ID, "id", "", "connection ID")
	updateConn.Flags().StringVar(&connectionChanges.Name, "name", "", "connection name")
	updateConn.Flags().StringVar(&connectionChanges.CredentialType, "credential-type", "", "credential type")
	updateConn.Flags().StringVar(&connectionChanges.Secret, "secret", "", "new secret")
	updateConn.Flags().StringVar(&connectionChanges.Billing, "billing", "", "how the account pays: auto, free, free_models (only models priced at zero), plan or metered")
	updateConn.Flags().IntVar(&newPriority, "priority", 0, "selection priority, lowest first (omit to keep the current one)")
	connections.AddCommand(updateConn)
	connections.AddCommand(idCommand("delete", "delete connection", control.ConnectionsDelete, "id", &connID, byID))
	testConn := &cobra.Command{Use: "test", Short: "test one connection's model-list endpoint without importing", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		return run(control.ConnectionsTest, control.ConnectionKey{ConnectionID: connID})
	}}
	testConn.Flags().StringVar(&connID, "connection-id", "", "enabled connection ID")
	connections.AddCommand(testConn)
	var probeModelID string
	testInference := &cobra.Command{Use: "test-inference", Short: "send a one-token inference probe to an exact upstream model", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		if probeModelID == "" {
			return fmt.Errorf("--model-id is required for an inference probe")
		}
		return run(control.ConnectionsTestInference, control.InferenceTestInput{ConnectionID: connID, ModelID: probeModelID})
	}}
	testInference.Flags().StringVar(&connID, "connection-id", "", "enabled connection ID")
	testInference.Flags().StringVar(&probeModelID, "model-id", "", "exact upstream model ID (probe may incur provider cost)")
	connections.AddCommand(testInference)
	var probeOperationID, probeOperationModelID, probePayloadFile, probeArtifactsFile string
	testOperation := &cobra.Command{Use: "test-operation", Short: "send a schema-validated payload through one provider operation (may incur cost or create resources)", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if probeOperationID == "" || probeOperationModelID == "" || probePayloadFile == "" {
			return fmt.Errorf("--operation, --model-id and --payload-file are required")
		}
		if err := validateOperationStdin(probePayloadFile, probeArtifactsFile); err != nil {
			return err
		}
		payload, err := readOperationPayload(cmd.InOrStdin(), probePayloadFile)
		if err != nil {
			return err
		}
		if !json.Valid(payload) {
			return fmt.Errorf("operation payload must be valid JSON")
		}
		files, err := readProbeFiles(cmd.InOrStdin(), probeArtifactsFile)
		if err != nil {
			return err
		}
		response, err := control.CallOperationProbe(cmd.Context(), ipcPath, control.OperationProbeInput{
			ConnectionID: connID,
			OperationID:  probeOperationID,
			ModelID:      probeOperationModelID,
			Payload:      payload,
		}, files)
		if err != nil {
			return err
		}
		return printResult(response.Result)
	}}
	testOperation.Flags().StringVar(&connID, "connection-id", "", "enabled connection ID")
	testOperation.Flags().StringVar(&probeOperationID, "operation", "", "exact provider operation binding ID")
	testOperation.Flags().StringVar(&probeOperationModelID, "model-id", "", "exact upstream model ID")
	testOperation.Flags().StringVar(&probePayloadFile, "payload-file", "", "operation input JSON file or - for stdin; request may incur provider cost")
	testOperation.Flags().StringVar(&probeArtifactsFile, "artifacts-file", "", "JSON array of local artifact files or - for stdin")
	connections.AddCommand(testOperation)
	connections.AddCommand(setupCommand())
	previewConnModels := &cobra.Command{Use: "preview-models", Short: "review one connection's full model catalog without importing", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		return run(control.ConnectionsPreviewModels, control.ConnectionKey{ConnectionID: connID})
	}}
	previewConnModels.Flags().StringVar(&connID, "connection-id", "", "enabled connection ID")
	connections.AddCommand(previewConnModels)
	var selectedModelIDs []string
	var entitlementsOnly bool
	refreshConnModels := &cobra.Command{Use: "refresh-models", Short: "import all or selected models using one connection", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		input := control.RefreshModelsInput{NodeID: nodeID, ConnectionID: connID, Reconcile: !entitlementsOnly, EntitlementsOnly: entitlementsOnly}
		if entitlementsOnly && len(selectedModelIDs) > 0 {
			return fmt.Errorf("--entitlements-only cannot be combined with --model-id")
		}
		if !entitlementsOnly {
			input.ModelIDs = selectedModelIDs
		}
		return run(control.ProvidersRefreshModels, input)
	}}
	refreshConnModels.Flags().StringVar(&nodeID, "node-id", "", "provider node ID")
	refreshConnModels.Flags().StringVar(&connID, "connection-id", "", "enabled connection ID")
	refreshConnModels.Flags().StringArrayVar(&selectedModelIDs, "model-id", nil, "exact upstream model ID to import (repeat to select a subset; omit for all)")
	refreshConnModels.Flags().BoolVar(&entitlementsOnly, "entitlements-only", false, "record the connection's catalog evidence without importing route IDs")
	connections.AddCommand(refreshConnModels)

	models := &cobra.Command{Use: "models", Short: "manage model catalog"}
	models.AddCommand(listCommand("list", control.ModelsList))
	var modelID, modelNodeID, modelKind, externalID, displayName string
	var modelConnectionIDs []string
	custom := &cobra.Command{Use: "upsert", Short: "upsert custom model", RunE: func(*cobra.Command, []string) error {
		if modelKind == "custom" && len(modelConnectionIDs) == 0 {
			return fmt.Errorf("--connection-id is required for custom models")
		}
		return run(control.CustomModelsUpsert, control.UpsertCatalogModelInput{ID: modelID, ProviderNodeID: modelNodeID, Kind: modelKind, ExternalID: externalID, DisplayName: displayName, ConnectionIDs: modelConnectionIDs})
	}}
	custom.Flags().StringVar(&modelID, "id", "", "catalog ID")
	custom.Flags().StringVar(&modelNodeID, "node-id", "", "provider node ID")
	custom.Flags().StringVar(&modelKind, "kind", "custom", "model kind")
	custom.Flags().StringVar(&externalID, "external-id", "", "upstream model ID")
	custom.Flags().StringVar(&displayName, "display-name", "", "display name")
	custom.Flags().StringArrayVar(&modelConnectionIDs, "connection-id", nil, "connection ID assigned to this custom model (repeat to assign multiple accounts)")
	var capabilityName, capabilityState string
	capability := &cobra.Command{Use: "set-capability", Short: "assert what a route supports when its provider publishes nothing", Long: "Record your own evidence for one route capability. It takes precedence over provider metadata and survives catalog refresh. Use --state unknown to withdraw it.", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		return run(control.ModelsSetCapability, control.CapabilityAssertion{ID: modelID, Capability: capabilityName, State: control.SupportState(capabilityState)})
	}}
	capability.Flags().StringVar(&modelID, "id", "", "catalog route ID")
	capability.Flags().StringVar(&capabilityName, "capability", "tools.function", "tools.function, reasoning, input.image, input.audio, input.video or input.pdf")
	capability.Flags().StringVar(&capabilityState, "state", "", "native, unsupported or unknown")
	_ = capability.MarkFlagRequired("id")
	_ = capability.MarkFlagRequired("state")
	models.AddCommand(custom, capability, idCommand("delete", "delete catalog model", control.CustomModelsDelete, "id", &modelID, byID))

	physical := &cobra.Command{Use: "physical-models", Short: "manage physical model identities"}
	var physicalID, physicalName, physicalPolicy, physicalPolicyOptions string
	var physicalPolicyVersion uint64
	var physicalSources []string
	var physicalAllowedLosses, physicalDeniedLosses []string
	var physicalDiscoverable bool
	var allowCompatibleSources, allowDynamicSources bool
	physical.AddCommand(listCommand("list", control.PhysicalModelsList))
	physical.AddCommand(physicalSplitCommands()...)
	physical.AddCommand(&cobra.Command{Use: "reconcile", Short: "assign unbound catalog routes to private Physical models", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		return run(control.PhysicalModelsReconcile, control.None{})
	}})
	physical.AddCommand(physicalRankingCommands()...)
	physicalUpsert := &cobra.Command{Use: "upsert", Short: "create or update a physical model", RunE: func(*cobra.Command, []string) error {
		sources := make([]control.RouteReference, 0, len(physicalSources))
		for _, source := range physicalSources {
			sources = append(sources, control.RouteReference{RouteID: source, Fidelity: "alias", Evidence: []control.Evidence{{Source: "user_assertion", Confidence: 0.5, Note: "manually grouped by config author"}}})
		}
		policyOptions := map[string]any{}
		if strings.TrimSpace(physicalPolicyOptions) != "" {
			if err := json.Unmarshal([]byte(physicalPolicyOptions), &policyOptions); err != nil || policyOptions == nil {
				if err == nil {
					err = fmt.Errorf("must be a JSON object")
				}
				return fmt.Errorf("policy options: %w", err)
			}
		}
		return run(control.PhysicalModelsUpsert, control.PhysicalModel{ID: physicalID, Name: physicalName, Sources: sources, Policy: control.StrategySpec{Ref: control.StrategyRef(physicalPolicy, physicalPolicyVersion), Config: policyOptions}, LossPolicy: control.LossPolicy{Allow: physicalAllowedLosses, Deny: physicalDeniedLosses}, AllowCompatibleSources: allowCompatibleSources, AllowDynamicSources: allowDynamicSources, Discoverable: physicalDiscoverable, Enabled: true})
	}}
	physicalUpsert.Flags().StringVar(&physicalID, "id", "", "stable Physical ID; include to rename without changing identity")
	physicalUpsert.Flags().StringVar(&physicalName, "name", "", "physical model name")
	physicalUpsert.Flags().StringArrayVar(&physicalSources, "source", nil, "discovered route ID (repeat for multiple sources)")
	physicalUpsert.Flags().StringVar(&physicalPolicy, "policy", "ordered-fallback", "source policy primitive ID")
	physicalUpsert.Flags().Uint64Var(&physicalPolicyVersion, "policy-version", 1, "exact source policy contract version")
	physicalUpsert.Flags().StringVar(&physicalPolicyOptions, "policy-options", "{}", "JSON object validated against the selected strategy schema")
	physicalUpsert.Flags().BoolVar(&physicalDiscoverable, "discoverable", false, "include this model in /v1/models")
	physicalUpsert.Flags().BoolVar(&allowCompatibleSources, "allow-compatible-sources", false, "allow compatible revisions as Physical candidates")
	physicalUpsert.Flags().BoolVar(&allowDynamicSources, "allow-dynamic-sources", false, "allow dynamic upstream routing sources")
	physicalUpsert.Flags().StringArrayVar(&physicalAllowedLosses, "allow-loss", nil, "allow a named semantic loss on this model path (repeatable)")
	physicalUpsert.Flags().StringArrayVar(&physicalDeniedLosses, "deny-loss", nil, "deny a named semantic loss on this model path (repeatable; denial wins)")
	physical.AddCommand(physicalUpsert, idCommand("delete", "delete physical model", control.PhysicalModelsDelete, "id", &physicalID, byModelKey))

	typedCombos := &cobra.Command{Use: "combo-models", Short: "manage typed combo models"}
	var typedComboID, typedComboName, typedComboStrategy string
	var typedComboStrategyVersion uint64
	var typedComboOptions string
	var typedMembers []string
	var comboAllowedLosses, comboDeniedLosses []string
	var comboDiscoverable bool
	typedCombos.AddCommand(listCommand("list", control.ComboModelsList))
	typedCombos.AddCommand(listCommand("strategies", control.StrategiesList))
	typedComboUpsert := &cobra.Command{Use: "upsert", Short: "create or update a combo model", RunE: func(*cobra.Command, []string) error {
		members := make([]control.ModelReference, 0, len(typedMembers))
		for index, raw := range typedMembers {
			var member control.ModelReference
			if err := json.Unmarshal([]byte(raw), &member); err != nil {
				return fmt.Errorf("member %d: invalid JSON: %w", index+1, err)
			}
			if (member.Kind != "physical" && member.Kind != "combo") || member.ID == "" {
				return fmt.Errorf("member %d: kind must be physical or combo and id is required", index+1)
			}
			member.Weight = max(member.Weight, 0)
			members = append(members, member)
		}
		options := map[string]any{}
		if strings.TrimSpace(typedComboOptions) != "" {
			if err := json.Unmarshal([]byte(typedComboOptions), &options); err != nil || options == nil {
				if err == nil {
					err = fmt.Errorf("must be a JSON object")
				}
				return fmt.Errorf("strategy options: %w", err)
			}
		}
		return run(control.ComboModelsUpsert, control.ComboModel{ID: typedComboID, Name: typedComboName, Members: members, Strategy: control.StrategySpec{Ref: control.StrategyRef(typedComboStrategy, typedComboStrategyVersion), Config: options}, LossPolicy: control.LossPolicy{Allow: comboAllowedLosses, Deny: comboDeniedLosses}, Discoverable: comboDiscoverable, Enabled: true})
	}}
	typedComboUpsert.Flags().StringVar(&typedComboID, "id", "", "stable Combo ID; include to rename without changing identity")
	typedComboUpsert.Flags().StringVar(&typedComboName, "name", "", "combo model name")
	typedComboUpsert.Flags().StringArrayVar(&typedMembers, "member", nil, `ordered typed member JSON, e.g. {"kind":"physical","id":"qwen-3.7-max","weight":3}`)
	typedComboUpsert.Flags().StringVar(&typedComboStrategy, "strategy", "ordered-fallback", "execution strategy primitive ID")
	typedComboUpsert.Flags().Uint64Var(&typedComboStrategyVersion, "strategy-version", 1, "exact execution strategy contract version")
	typedComboUpsert.Flags().StringVar(&typedComboOptions, "strategy-options", "{}", "JSON object validated against the selected strategy schema")
	typedComboUpsert.Flags().BoolVar(&comboDiscoverable, "discoverable", false, "include this combo in /v1/models")
	typedComboUpsert.Flags().StringArrayVar(&comboAllowedLosses, "allow-loss", nil, "allow a named semantic loss on this model path (repeatable)")
	typedComboUpsert.Flags().StringArrayVar(&comboDeniedLosses, "deny-loss", nil, "deny a named semantic loss on this model path (repeatable; denial wins)")
	typedCombos.AddCommand(typedComboUpsert, idCommand("delete", "delete combo model", control.ComboModelsDelete, "id", &typedComboID, byModelKey))

	return []*cobra.Command{providers, connections, models, physical, typedCombos}
}

func extensionCommands() *cobra.Command {
	command := &cobra.Command{Use: "extensions", Short: "inspect versioned extension contracts"}
	command.AddCommand(listCommand("catalog", control.ExtensionsCatalog))
	return command
}

func healthCommand() *cobra.Command {
	return listCommand("health", control.HealthList)
}
func quotaCommand() *cobra.Command { return listCommand("quota", control.QuotaList) }
func usageCommand() *cobra.Command {
	command := listCommand("usage", control.UsageList)
	command.AddCommand(usageDetailCommand())
	return command
}
func usageSummaryCommand() *cobra.Command {
	return listCommand("usage-summary", control.UsageSummaries)
}
func logsCommand() *cobra.Command {
	var limit int
	command := &cobra.Command{Use: "logs", Short: "show recent daemon and data-plane logs", RunE: func(*cobra.Command, []string) error {
		return run(control.LogsList, control.LimitParams{Limit: &limit})
	}}
	command.Flags().IntVar(&limit, "limit", 100, "number of recent records (1-256)")
	return command
}
func usagePruneCommand() *cobra.Command {
	var before string
	cmd := &cobra.Command{Use: "usage-prune", Short: "prune usage before a cutoff", RunE: func(*cobra.Command, []string) error {
		return run(control.UsagePrune, control.PruneParams{Before: before})
	}}
	cmd.Flags().StringVar(&before, "before", "", "RFC3339 cutoff")
	return cmd
}

func configExportCommand() *cobra.Command {
	return listCommand("config-export", control.ConfigExport)
}
func configValidateCommand() *cobra.Command {
	return &cobra.Command{Use: "config-validate", Short: "validate config bundle JSON", RunE: func(cmd *cobra.Command, _ []string) error {
		raw, err := decodeJSONInput(cmd.InOrStdin())
		if err != nil {
			return err
		}
		return invoke(control.ConfigValidate.Name(), raw)
	}}
}
func configDiffCommand() *cobra.Command {
	return &cobra.Command{Use: "config-diff", Short: "show config bundle dry-run diff", RunE: func(cmd *cobra.Command, _ []string) error {
		raw, err := decodeJSONInput(cmd.InOrStdin())
		if err != nil {
			return err
		}
		return invoke(control.ConfigDiff.Name(), raw)
	}}
}
func configApplyCommand() *cobra.Command {
	return &cobra.Command{Use: "config-apply", Short: "atomically apply a config bundle JSON", RunE: func(cmd *cobra.Command, _ []string) error {
		raw, err := decodeJSONInput(cmd.InOrStdin())
		if err != nil {
			return err
		}
		return invoke(control.ConfigApply.Name(), raw)
	}}
}
func routeExplainCommand() *cobra.Command {
	var model, requestClass, sessionID, requestFile, requestPath string
	var minContext int64
	var exactEffort bool
	cmd := &cobra.Command{Use: "route-explain", Short: "explain route order and optional request compatibility", RunE: func(cmd *cobra.Command, _ []string) error {
		input := control.ExplainInput{Model: model, RequestClass: requestClass, SessionID: sessionID}
		if minContext < 0 || (requestFile == "" && (minContext > 0 || exactEffort)) {
			return fmt.Errorf("context and effort checks require --request-file and a nonnegative context minimum")
		}
		if minContext > 0 {
			input.MinimumContextTokens = &minContext
		}
		if exactEffort {
			input.RequireExactEffort = &exactEffort
		}
		if requestFile != "" {
			var body map[string]any
			var err error
			if requestFile == "-" {
				body, err = decodeJSONInput(cmd.InOrStdin())
			} else {
				var file *os.File
				file, err = os.Open(requestFile)
				if err == nil {
					defer file.Close()
					body, err = decodeJSONInput(file)
				}
			}
			if err != nil {
				return fmt.Errorf("read compatibility request: %w", err)
			}
			if body == nil {
				return fmt.Errorf("compatibility request must be a JSON object")
			}
			if input.Request, err = json.Marshal(body); err != nil {
				return fmt.Errorf("encode compatibility request: %w", err)
			}
			input.RequestPath = requestPath
		}
		return run(control.RoutesExplain, input)
	}}
	cmd.Flags().StringVar(&model, "model", "", "exposed model")
	cmd.Flags().StringVar(&requestClass, "request-class", "", "request class bucket")
	cmd.Flags().StringVar(&sessionID, "session", "", "session affinity ID")
	cmd.Flags().StringVar(&requestFile, "request-file", "", "request JSON file to preflight (use - for stdin)")
	cmd.Flags().Int64Var(&minContext, "min-context-tokens", 0, "minimum total context window required on the selected route")
	cmd.Flags().BoolVar(&exactEffort, "require-exact-effort", false, "require native support for the sample request effort")
	cmd.Flags().StringVar(&requestPath, "path", "/v1/chat/completions", "client API path used to normalize the sample request")
	return cmd
}

func compatibilityCommand() *cobra.Command {
	command := &cobra.Command{Use: "compatibility", Short: "manage semantic compatibility policy"}
	ceiling := &cobra.Command{Use: "loss-ceiling", Short: "manage the server-wide named-loss ceiling"}
	ceiling.AddCommand(listCommand("get", control.CompatibilityLossCeilingGet))
	var allowOnly bool
	var allowed, denied []string
	set := &cobra.Command{Use: "set", Short: "set the server-wide loss ceiling", RunE: func(*cobra.Command, []string) error {
		return run(control.CompatibilityLossCeilingSet, control.LossPolicyCeiling{AllowOnly: allowOnly, Allow: allowed, Deny: denied})
	}}
	set.Flags().BoolVar(&allowOnly, "allow-only", false, "require every enabled model loss to be listed in --allow")
	set.Flags().StringArrayVar(&allowed, "allow", nil, "named loss admitted by the server ceiling (repeatable)")
	set.Flags().StringArrayVar(&denied, "deny", nil, "named loss denied by the server ceiling (repeatable; denial wins)")
	ceiling.AddCommand(set)
	command.AddCommand(ceiling)
	return command
}

func listCommand[P, R any](use string, method control.Method[P, R]) *cobra.Command {
	return simpleCommand(use, method.Name(), method)
}

func idCommand[P, R any](use, short string, method control.Method[P, R], flag string, value *string, input func(string) P) *cobra.Command {
	cmd := &cobra.Command{Use: use, Short: short, RunE: func(*cobra.Command, []string) error {
		return run(method, input(*value))
	}}
	cmd.Flags().StringVar(value, flag, "", flag)
	return cmd
}

func byID(id string) control.IDParams       { return control.IDParams{ID: id} }
func byModelKey(id string) control.ModelKey { return control.ModelKey{ID: id} }

func bindProviderFlags(cmd *cobra.Command, input *control.UpdateProviderInput) {
	cmd.Flags().StringVar(&input.ID, "id", "", "provider node ID")
	cmd.Flags().StringVar(&input.Name, "name", "", "display name")
	cmd.Flags().StringVar(&input.Prefix, "prefix", "", "wire prefix")
	cmd.Flags().StringVar(&input.BaseURL, "base-url", "", "provider base URL")
	cmd.Flags().StringVar(&input.Protocol, "protocol", "", "protocol")
	cmd.Flags().StringVar(&input.DefinitionID, "definition-id", "", "provider definition ID")
	cmd.Flags().Uint64Var(&input.DefinitionContractVersion, "definition-contract-version", 0, "exact provider-definition contract version")
	cmd.Flags().StringVar(&input.ModelsPath, "models-path", "", "models endpoint path")
	cmd.Flags().StringVar(&input.AuthMode, "auth-mode", "", "authentication mode")
}

func readOperationPayload(stdin io.Reader, path string) (json.RawMessage, error) {
	reader := stdin
	var file *os.File
	if path == "-" {
	} else {
		var err error
		file, err = os.Open(path)
		if err != nil {
			return nil, fmt.Errorf("read operation payload: %w", err)
		}
		defer file.Close()
		reader = file
	}
	raw, err := io.ReadAll(io.LimitReader(reader, 128*1024+1))
	if err != nil {
		return nil, fmt.Errorf("read operation payload: %w", err)
	}
	if len(raw) > 128*1024 {
		return nil, fmt.Errorf("operation payload exceeds 128 KiB")
	}
	return json.RawMessage(raw), nil
}

func validateOperationStdin(payloadPath, artifactsPath string) error {
	if payloadPath == "-" && artifactsPath == "-" {
		return fmt.Errorf("--payload-file and --artifacts-file cannot both use stdin")
	}
	return nil
}

func readProbeFiles(stdin io.Reader, path string) ([]control.ProbeFileSpec, error) {
	if path == "" {
		return nil, nil
	}
	reader := stdin
	var file *os.File
	if path == "-" {
	} else {
		var err error
		file, err = os.Open(path)
		if err != nil {
			return nil, fmt.Errorf("read artifacts manifest: %w", err)
		}
		defer file.Close()
		reader = file
	}
	files, err := control.DecodeProbeFileSpecs(reader)
	if err != nil {
		return nil, fmt.Errorf("decode artifacts manifest: %w", err)
	}
	return files, nil
}

// run prints the daemon's answer as it came, so fields newer than this client
// stay visible.
func run[P, R any](method control.Method[P, R], input P) error {
	params, err := control.EncodeParams(input)
	if err != nil {
		return fmt.Errorf("cannot encode %s request", method.Name())
	}
	return invoke(method.Name(), params)
}

func invoke(method string, params map[string]any) error {
	response, err := control.Do(context.Background(), ipcPath, control.Request{ID: "cli", Method: method, Params: params})
	if err != nil {
		return err
	}
	return printResult(response.Result)
}

func printResult(result any) error {
	if outputJSON {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(result)
	}
	_, err := fmt.Fprintln(os.Stdout, result)
	return err
}
