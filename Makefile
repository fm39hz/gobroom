BIN      := gobroom
DAEMON   := gobroomd
VERSION  := $(shell git describe --tags --long --dirty --match 'v*' 2>/dev/null | sed -E 's/^v//; s/-([0-9]+)-g/.r\1.g/; s/-/./g')
LDFLAGS  := -s -w $(if $(VERSION),-X main.version=$(VERSION))
REMOTE   := origin
BRANCH   := master
BENCHTIME ?= 1s
BENCHCPU  ?= 1,4
BENCHCOUNT ?= 1

.PHONY: help build build-daemon build-all run run-daemon tui test check-installed-cli test-installed-usage test-installed-session test-conformance test-conformance-transform-boundaries test-external-provider-module test-model-workflow test-v race bench perf perf-usage perf-usage-proxy fmt vet install install-all clean reload status

help: ## list targets
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}; {printf "  %-16s %s\n", $$1, $$2}'

build: ## build CLI
	go build -ldflags='$(LDFLAGS)' -o $(BIN) ./cmd/gobroom

build-daemon: ## build daemon
	go build -ldflags='$(LDFLAGS)' -o $(DAEMON) ./cmd/gobroomd

build-all: build build-daemon ## build client and daemon

run: ## run CLI (ARGS='status')
	go run -ldflags='$(LDFLAGS)' ./cmd/gobroom $(ARGS)

run-daemon: ## run daemon in foreground
	go run -ldflags='$(LDFLAGS)' ./cmd/gobroomd $(ARGS)

tui: ## run bundled TUI
	go run -ldflags='$(LDFLAGS)' ./cmd/gobroom

status: ## query daemon status over IPC
	go run ./cmd/gobroom status

reload: ## reload daemon snapshot over IPC
	go run ./cmd/gobroom reload

test: test-external-provider-module ## unit and integration tests, including the separate-module provider API
	go test ./...

.PHONY: test-provider-e2e test-live-providers
test-provider-e2e: ## actionable TUI -> daemon -> JSON/SSE -> restart (fake upstream)
	go test ./internal/tui -run '^Test(Workspace|BuildWorkspace|ComboWorkspace|TUICatalogSearch|TUIModelEditorsPreserveSemanticPolicies|ConnectionModelListToPublicComboOnboardingEndToEnd|ProviderTUIWorkflowReachesDaemonInferenceAndRestart)' -count=1

test-live-providers: ## opt-in real provider TUI workflow (mutates test models; incurs upstream usage)
	@test -n "$(GOBROOM_LIVE_IPC)" && test -n "$(GOBROOM_LIVE_CASES_FILE)" || { echo 'Set GOBROOM_LIVE_IPC and GOBROOM_LIVE_CASES_FILE explicitly' >&2; exit 1; }
	GOBROOM_LIVE_IPC="$(GOBROOM_LIVE_IPC)" GOBROOM_LIVE_CASES_FILE="$(GOBROOM_LIVE_CASES_FILE)" go test ./internal/tui -run '^TestLiveProviderTUIWorkflow$$' -count=1 -v -timeout=5m

check-installed-cli:
	@case "$(GOBROOM_TEST_CLI)" in /*) ;; *) echo 'Set GOBROOM_TEST_CLI to the absolute installed CLI path' >&2; exit 1;; esac
	@test -f "$(GOBROOM_TEST_CLI)" && test -x "$(GOBROOM_TEST_CLI)" || { echo 'GOBROOM_TEST_CLI must be an executable file' >&2; exit 1; }

test-installed-usage: check-installed-cli ## installed-client acceptance (requires GOBROOM_TEST_CLI=/absolute/path)
	GOBROOM_TEST_CLI="$(GOBROOM_TEST_CLI)" go test ./internal/daemon -run '^TestInstalledCLI(RawUsageCaptureAndDetailPolicy|UsagePresence|AttemptUsage|UsageHistoryWithoutModule|ReportedChargeProtocolAcceptance)$$' -race -count=3
	cd examples/external-provider-module && GOWORK=off GOBROOM_TEST_CLI="$(GOBROOM_TEST_CLI)" go test ./... -run '^TestInstalledCLIUsagePreservesPresenceAndPrivacy$$' -race -count=3

test-installed-session: check-installed-cli ## installed session persistence failure acceptance
	GOBROOM_TEST_CLI="$(GOBROOM_TEST_CLI)" go test ./internal/daemon -run '^TestInstalledCLISessionPersistenceFailureVisibility$$' -race -count=3

.PHONY: test-installed-client-failure
test-installed-client-failure: check-installed-cli ## installed client catalog/control and independent failure dialect
	cd examples/external-provider-module && GOWORK=off GOBROOM_TEST_CLI="$(GOBROOM_TEST_CLI)" go test ./... -run '^Test(InstalledCLIClientFailureCatalogAndControl|IndependentClientFailure)' -race -count=3

.PHONY: test-installed-portability
test-installed-portability: check-installed-cli ## independent module fresh-target import/restart acceptance
	cd examples/external-provider-module && GOWORK=off GOBROOM_TEST_CLI="$(GOBROOM_TEST_CLI)" go test ./... -run '^Test(InstalledCLIModuleBundle|IndependentModuleBundle)' -race -count=3

.PHONY: test-installed-sg1
test-installed-sg1: check-installed-cli ## tools/budget/scoped-history and loss/renderer composition
	cd examples/external-provider-module && GOWORK=off GOBROOM_TEST_CLI="$(GOBROOM_TEST_CLI)" go test ./... -run '^Test(SG1|InstalledCLISG1)' -race -count=3

.PHONY: test-installed-callback-race
test-installed-callback-race: check-installed-cli ## callback completion versus public credential replacement
	cd examples/external-provider-module && GOWORK=off GOBROOM_TEST_CLI="$(GOBROOM_TEST_CLI)" go test ./... -run '^Test(PublicCallbackReplacement|InstalledCLICallbackReplacementRace)' -race -count=3

.PHONY: test-installed-qoder-vertical
test-installed-qoder-vertical: check-installed-cli ## source-backed encoded/signing provider deployment
	cd examples/external-provider-module && GOWORK=off GOBROOM_TEST_CLI="$(GOBROOM_TEST_CLI)" go test ./... -run '^Test(QoderNative|QoderEnvelope|QoderFixtureBody|InstalledCLIQoderNative)' -race -count=3

.PHONY: test-installed-model-data
test-installed-model-data: check-installed-cli ## private per-account discovered model data serving/restart
	cd examples/external-provider-module && GOWORK=off GOBROOM_TEST_CLI="$(GOBROOM_TEST_CLI)" go test ./... -run '^Test(IndependentModuleModelExecution|InstalledCLIModelExecution)' -race -count=3

.PHONY: test-installed-model-probes
test-installed-model-probes: check-installed-cli ## shared native context in selected-account chat and operation probes
	cd examples/external-provider-module && GOWORK=off GOBROOM_TEST_CLI="$(GOBROOM_TEST_CLI)" go test ./... -run '^Test(IndependentModuleModelContext|InstalledCLIModelContext)' -race -count=3

.PHONY: test-installed-configured-models
test-installed-configured-models: check-installed-cli ## manifest model extraction, native serving and probe adoption
	cd examples/external-provider-module && GOWORK=off GOBROOM_TEST_CLI="$(GOBROOM_TEST_CLI)" go test ./... -run '^Test(IndependentModuleConfiguredModelSource|InstalledCLIConfiguredModelSource|IndependentModuleModelExecution|InstalledCLIModelExecution|IndependentModuleModelContext|InstalledCLIModelContext)' -race -count=3

.PHONY: test-installed-public-policies
test-installed-public-policies: check-installed-cli ## public strategy and capability workflows via installed CLI
	cd examples/external-provider-module && GOWORK=off GOBROOM_TEST_CLI="$(GOBROOM_TEST_CLI)" go test ./... -run '^Test(IndependentModule|InstalledCLI)(PolicyExtension|CapabilityExtension)$$' -race -count=3

.PHONY: test-installed-http-followups
test-installed-http-followups: check-installed-cli ## scoped provider polling through configured networking and installed CLI
	cd examples/external-provider-module && GOWORK=off GOBROOM_TEST_CLI="$(GOBROOM_TEST_CLI)" go test ./... -run '^Test((IndependentModule|InstalledCLI)HTTPFollowups|HTTPFollowupDefaultPolicyUsesTypedBinding)$$' -race -count=3

.PHONY: test-installed-network-client-foundation
test-installed-network-client-foundation: check-installed-cli ## standalone network-getter and installed follow-up regression (not connection config)
	cd examples/external-provider-module && GOWORK=off GOBROOM_TEST_CLI="$(GOBROOM_TEST_CLI)" go test ./... -run '^Test(PublicNetworkClientGetterPreservesStandaloneClient|IndependentModuleHTTPFollowups|InstalledCLIHTTPFollowups|HTTPFollowupDefaultPolicyUsesTypedBinding)$$' -race -count=3

.PHONY: test-installed-connection-networks
test-installed-connection-networks: check-installed-cli ## stored profiles through installed CLI, public endpoint and restart
	GOBROOM_TEST_CLI="$(GOBROOM_TEST_CLI)" go test ./internal/daemon -run '^Test(InstalledCLIConnectionNetworkWorkflow|NetworkProfileControlsKeepOptionsPrivateAndRejectBadReplacement)$$' -race -count=3
	cd examples/external-provider-module && GOWORK=off go test ./... -run '^TestExternalModuleNetworkPlan' -race -count=3

test-conformance: test-conformance-transform-boundaries test-external-provider-module ## architectural extension change simulations (M15)
	go test ./cmd/gobroom -run '^TestTransform' -count=1
	go test ./cmd/gobroom -run '^Test(ConfigCommands|DecodeJSONInput|RouteExplainPreservesRequestNumberTokens)' -count=1
	go test ./internal/runtime/sessionstore -run '^TestCache(Preload|SaveReportsOverflow)' -count=1
	go test ./internal/controlplane ./internal/daemon -run '^Test(ConfigBundleExcludes|ConfigApplyRejections)' -count=1
	go test ./internal/usage ./internal/store ./internal/kernel ./internal/api ./internal/daemon -run '^Test(Worker|PreparedUsage|SaveUsageEventCanceled|KernelUsage|DrainUsage|DaemonUsage|DaemonAccountingQueueFailure|DaemonStopDrainsAcceptedUsage|StatusIncludesHealthyUsage|UsagePersistence|UsageDrainTimeout|FallbackCompatibilityPlan)' -count=1
	go test ./internal/kernel ./internal/provider ./internal/runtime/sessionstore ./internal/api -run 'Continuity|Invalidate|SessionStoreVersion' -count=1
	go test ./internal/kernel ./internal/provider ./internal/adapter/openai ./internal/adapter/renderers -run 'ProviderResponse|ResponseContinuity|TerminalError|ProviderErrors|HealthySSE|FailedJSON|Normalize' -count=1
	go test ./internal/kernel ./internal/api ./internal/adapter/renderers -run 'ClientFailure|TypedClient|ContinuityFailure' -count=1
	go test ./internal/kernel -run '^TestReplayWithKey' -count=1
	go test ./internal/adapter/anthropic ./internal/adapter/gemini -run 'TerminalError|JSONTerminal' -count=1
	go test ./internal/store ./internal/runtime ./internal/kernel -run 'PreparedRuntime|PreparedUsage|HealthKeys|OwnsNestedLossEvidence' -count=1
	go test ./internal/daemon -run '^(TestCallbackIngress|TestProxiedHTTPS)' -count=1
	go test ./internal/daemon -run '^(TestAuthorizationSetup|TestAuthorizationComposition)' -count=1
	go test ./internal/tui -run '^(TestSetup|TestTUISetup|TestAuthCompletion|TestWipeSetup)' -count=1
	go test ./internal/store ./internal/discovery ./internal/kernel ./internal/daemon -run '^(TestImportConnectionCatalog|TestDiscovery|TestCredentialLeaseHTTP|TestOperationProbeValidatesExactNonChatPayloadAndDoesNotRecordUsage|TestIPCInferenceProbeWorksWithoutModelDiscoveryOperation)' -count=1
	go test ./internal/runtime ./internal/daemon -run '^(TestQuotaLease|TestOpportunisticQuota|TestQuotaRequestKey|TestAcquireQuotaCredentialLease|TestQuotaCredentialLease)' -count=1
	go test ./internal/kernel ./internal/store ./internal/daemon -run '^(TestCredentialLease|TestConnectionCredentialBinding|TestIssueCredentialLease|TestRefreshCredentialLease|TestAcquireCredentialLease)' -count=1
	go test ./internal/daemon -run '^TestCallOperationProbe' -count=1
	go test ./internal/store ./internal/daemon -run '^Test(Credential|CanceledCredential|ResolveCredential|RefreshCredential|DeviceAuthorizationDoesNotOverwrite)' -count=1
	go test ./internal/store ./internal/daemon -run '^(TestProviderDefinitionChangesRevokeCredentialRevision|TestProviderRenameAndNoopDefinitionDoNotRotateCredentialRevision|TestProviderDefinitionRollbackRestoresCredentialRevisionAndOwner|TestAuthorizationCompletionRejectsProviderDefinitionRebind)$$' -count=1
	go test ./internal/discovery -run '^TestDiscoveryCredentialBindingRequiresExactOwnerAndMode$$' -count=1
	go test ./internal/controlplane ./internal/api ./internal/daemon ./internal/tui ./cmd/gobroom -run '^Test(Reload|ModelsProjection|SuccessfulHook|NoHookStatus|StatusDegrades|AuthorizationCommitReports|AuthCompletion|ConnectionActivation)' -count=1
	go test ./internal/kernel ./internal/provider ./internal/daemon -run '^Test(CredentialRecovery|HTTPJSONAuthRecovery|AuthModeRecovery)' -count=1
	go test ./internal/store ./internal/runtime ./internal/daemon -run '^Test(CredentialRenewal|PrincipalReplacement|RouteGenerationsSeparate|RenewalReset|AuthRuntime|ProviderAuthRuntime|ConnectionAuthRuntime|HealthLanes|DiscoveryRecovery|HealthAuthentication|HealthGenerationReplacement|ReplayHealthObservation|HealthHalfOpen|AuthHealthPersistence|RenewalCommit)' -count=1
	go test ./internal/store ./internal/runtime -run '^Test(SQLiteWriteTransactions|HealthObservation|HealthSpoolIdentity)' -count=1
	go test ./internal/provider -run '^TestOAuthAuthRefreshesAgainstTokenEndpoint$$' -count=1
	go test ./internal/provider -run '^Test(CredentialState|CustomAuthRefreshState)' -count=1
	go test ./internal/provider ./internal/daemon ./cmd/gobroom -run '^Test(AuthorizationState|AuthorizationTransition|GenericAuthorizationSetup|GenericAuthorizationPreparation|ConnectionSetup|SetupSubmit|SetupRequired|IPCEnvelopePreservesJSONNumbers)' -count=1
	go test ./internal/provider ./internal/daemon -run '^Test(AuthorizationCallback|AuthorizationTransitionCallback|AuthorizationCodeLoopback)' -count=1
	go test ./internal/provider ./internal/daemon -run '^Test(DeviceAuthorizationDriver|AuthorizationAwait|OAuthFactoryPreservesCode|GenericAuthorizationAwait|GenericAuthorizationRemoved)' -count=1
	go test ./internal/provider -run '^Test(AuthorizationCode|OAuthAuthorizationCode|OAuthSetup)' -count=1
	go test ./internal/kernel -run '^TestUnauthorizedRefreshRetriesWhenRuntimeContextChanges$$' -count=1
	go test ./internal/extensions ./internal/normalize ./internal/store ./internal/operations ./internal/provider ./internal/api ./internal/kernel ./internal/adapter/openai ./internal/adapter/anthropic ./internal/adapter/gemini ./internal/adapter/renderers ./internal/controlplane ./internal/daemon ./internal/tui ./cmd/gobroom -run '^(TestCatalogPinsSchemaAndModuleVersionsAndValidatesBeforeFactory|TestDependencyLockPinsOnlyReachableStaticModulesAndHostContracts|TestModuleOwnershipCannotBeSpoofedOrRegisteredNested|TestStaticProviderModuleAddsOperationUsedByManifestWithoutKernelChanges|TestRuntimeRejectsUnsupportedProviderModuleHostContract|TestCatalogRejectsRemoteSchemaReferencesDuringFreeze|TestCatalogRequiresCompleteDependencyGraphAndRejectsCycles|TestCatalogOptionsWithoutSchemaAreRejectedAndSnapshotIsImmutable|TestChatDefinitionCompilesTypedInputAndPinsReplayContract|TestRegisteredNonChatOperationValidatesItsOwnPayload|TestPrimitiveReferencesRequireTheExactContractVersion|TestGenericProviderManifestBindsProtocolsAndSemanticTasks|TestDefinitionBuildsConfiguredOAuthAuthFlow|TestDefinitionCatalogExposesGenericSetupMetadataWithoutSecrets|TestProviderSpecificDeviceOAuthFlowUsesGenericAuthExtensionContract|TestNamespacedOperationIngressRegistersWithoutServerRouteBranch|TestClientIngressCannotReturnDifferentOperationThanDeclared|TestOperationSchemaFailureUsesClientErrorBoundary|TestProviderDefinitionMetadataIsAvailableThroughGenericControlAPI|TestExtensionCatalogEndpointExposesContractVersionsAndOptionsSchemas|TestNewFeatureExtensionNegotiatesTypedConstraintsWithoutKernelBranch|TestFeatureEvaluatorsBindFromVersionedExtensionCatalog|TestRuntimeRegistryContributesVersionedFeatureEvaluatorsToSharedCatalog|TestKernelRunsOnlyRouteWhoseRegisteredFeatureEvaluatorAcceptsRequest|TestKernelRoutesNewOperationUsingGenericRouteTaskContract|TestNewStrategyExtensionAppearsInCatalogAndSchedulerWithoutKernelBranch|TestRuntimeRegistryStoresStrategyImplementationsByExactVersion|TestRequestTransformRegistryRunsBeforeKernelRequirementsAndProviderEncoding|TestTransformRegistriesProjectScopedCompatibilitySteps|TestRuntimeBindingAcceptsNewNamespacedOperationWithoutOperationSwitch|TestRuntimeBindingExecutesSelectedEndpointAndCodecs|TestManifestBindsTypedQuotaWindowOptionsAndCredentialHeader|TestHTTPJSONQuotaOptionsExpandNestedWindowsWithoutProviderBranches|TestComposedSemanticPipelineDoesNotReplayAcceptedUpstreamResponse|TestDaemonPersistsManifestClassifiedQuotaEvidenceAcrossRestart|TestConnectionFormUsesProviderAuthSetupSchema|TestRootHelpAndTypedCommandsDoNotRequireSeparateTUIBinary|TestNodeLossPoliciesFlowDownAndPermittedLossIsRecordedInUsage|TestMultipartOperationIngressSpoolsDeclaredArtifact|TestMultipartOperationIngressReleasesPartialSpoolsOnDecodeFailure|TestMultipartIngressBindingsMustMatchOperationArtifactPorts|TestMultipartOperationExecutesThroughHTTPKernelAndAdapter|TestKernelGrantsMultipartBodyOnlyToDeclaredOperationRecipient|TestCompatibilityPlanComposesFacetMappingsInStageOrder|TestComposedCompatibilityPlanRetainsTransformAndArtifactStages|TestCompatibilityPlanFailsClosedForRequiredUnknownOrUnsupportedFacet|TestCompatibilityPlanRequiresNamedAndGrantedLosses|TestCompatibilityPlanBoundsLossEvidenceAndRejectsConflictingDeclarations|TestCompatibilityPlanIgnoresUnrequestedUnsupportedFacet|TestCompatibilityPlanRejectsUnscopedDegradationAndInvalidDeclarations|TestKernelRejectsAdapterWithoutRequiredFacetDeclarationBeforeDispatch|TestComposedAdapterRejectsRendererEventMissingFromDecoderContract|TestGeminiCompatibilityPlanRejectsUnsupportedRequestFacetsBeforeDispatch|TestKernelRejectsGeminiContinuityBeforePreparingUpstreamRequest|TestOpenAIChatRendererPlansRequiredSemanticEvents|TestActiveSemanticTransformDisablesOpenAIWirePassthrough|TestWirePassthroughRejectsSemanticResponseTransform|TestKernelDoesNotReplayAcceptedResponseAfterSemanticFailure|TestComposedSemanticPipelineDoesNotReplayAcceptedUpstreamResponse|TestKernelDoesNotFallbackAfterAmbiguousDispatchedRequest|TestReplaySafetyAllowsPostDispatchReplayOnlyForConfirmedRejection|TestDataPlaneAccessLogRecordsSafeRequestSummaryAndPreservesStreaming|TestLogsListReturnsRecentStructuredRecordsWithBoundedLimit|TestRegisteringTransformDoesNotActivateItWithoutEnabledBinding|TestResponseTransformRegistrationNeedsAnEnabledMatchingScope|TestSQLitePragmasApplyToEveryPooledConnection|TestCloneRequestIsolatesNestedTransformMutation|TestModelScopedTransformUsesBranchLocalInputBeforeFallback|TestConnectionScopedTransformIsCandidateLocal|TestTransformBindingsRoundTripThroughTypedConfigBundle|TestDiffBundleDetectsTransformBindingUpdates|TestTransformOptionsUseVersionedSharedExtensionSchema|TestRequestTransformRejectsUndeclaredMutationTransactionally)$$' -count=1
	go test ./internal/provider -run '^(TestHTTPJSONQuotaSourceComposesMultipleReportsWithPartialSuccess)$$' -count=1
	go test ./internal/provider -run '^TestDeepSeekQuotaManifestAggregatesCurrencyBalanceAvailability$$' -count=1
	go test ./internal/provider -run '^TestStaticProviderModuleAddsOperationUsedByManifestWithoutKernelChanges$$' -count=1
	go test ./internal/provider -run '^TestProviderDefinitionVersionsBindSideBySideByExactRef$$' -count=1
	go test ./internal/daemon -run '^TestDaemonCompositionRootRegistersStaticProviderModule$$' -count=1
	go test ./internal/kernel -run '^TestRequiredRequestFacetsSeparateReasoningBudgetFromEffort$$' -count=1
	go test ./internal/kernel -run '^(TestKernelLoadsAndSavesProviderSessionContinuity|TestKernelFailsClosedWhenSessionStateCannotBeLoaded|TestMemorySessionStoreExpiresStateAndCopiesOpaqueData)$$' -count=1
	go test ./internal/kernel -run '^TestSnapshotReloadDoesNotBlockStreamsAndPinsActiveRequests$$' -count=1
	go test ./internal/kernel -run '^(TestKernelRejectsResponseSignatureFromWrongIssuer|TestComposedAdapterBindsSignatureEventToProviderIssuer|TestResponseTransformCannotRewriteSignatureIssuer)$$' -count=1
	go test ./internal/adapter/gemini -run '^TestGeminiReasonsAboutBudgetSeparatelyFromEffort$$' -count=1
	go test ./internal/adapter/gemini -run '^TestGeminiSignatureHistoryRequiresExactSessionIssuerAttestation$$' -count=1
	go test ./internal/adapter/gemini -run '^TestGeminiToolCallWithoutProviderIDGetsStableResponseIdentity$$' -count=1
	go test ./internal/normalize -run '^TestResponsesReasoningBudgetRemainsSeparateFromEffort$$' -count=1
	go test ./internal/kernel -run '^TestGeminiRuntimeBindingExecutesOpenAIChatToolRoundTrip$$' -count=1
	go test ./internal/kernel -run '^TestGeminiRuntimeBindingMapsOpenAIResponsesThroughGeminiAndBack$$' -count=1
	go test ./internal/kernel -run '^TestRequestTransformCannotAppendOpaqueMessageMetadata$$' -count=1
	go test ./internal/adapter/openai -run '^(TestOpenAIChatBudgetRequiresExactNativeSourceEvidence|TestNativeResponsesBudgetRequiresExactUnmodifiedSourceEvidence|TestNativeChatReasoningMutationRequiresDeclaredModeMapping|TestNativeResponsesReasoningMutationRequiresDeclaredModeMapping|TestKernelExcludesTransformedUnsupportedResponsesReasoningBeforeDispatch|TestMalformedAnthropicReasoningCannotBeReclaimedByOpenAIChatCodec|TestParserUnsupportedAnthropicToolChoiceCannotBeReclaimedByOpenAIChatCodec)$$' -count=1
	go test ./internal/adapter/openai -run '^TestKernelPreservesNativeChatSSEWithoutTransforms$$' -count=1
	go test ./internal/adapter/openai -run '^(TestKernelPreservesNativeResponsesJSONWithoutTransforms|TestKernelRendersResponsesJSONItemsAsAnthropicToolUseBlocks|TestKernelMapsOpenAIChatRequestThroughResponsesAndBack|TestKernelMapsResponsesIngressThroughOpenAIChatAndBack|TestKernelStreamsResponsesIngressThroughOpenAIChatAndBack|TestKernelRestoresResponsesContinuityFromClientSession|TestResponsesJSONSemanticDecoderRejectsIncompleteStatus|TestOpenAIChatRendererReencodesTransformedToolCallWithStableCorrelation|TestKernelRunsAnthropicMessagesThroughOpenAIChatAndBack|TestKernelRejectsMissingClientRendererBeforeDispatch|TestKernelStreamsInterleavedToolLifecycleToAnthropicClient|TestKernelRejectsIncompleteToolIdentityWithoutSuccessfulStreamEnd|TestKernelInterruptedCrossProtocolStreamStaysIncompleteAndDoesNotFallback|TestKernelInterruptedChatProviderResponsesStreamDoesNotCompleteOrFallback)$$' -count=1
	go test ./internal/adapter/openai -run '^TestKernelInterruptedChatProviderResponsesStreamDoesNotCompleteOrFallback$$' -count=1
	go test ./internal/adapter/renderers -run '^(TestAnthropicMessagesRendererRejectsIncompleteOrDuplicateToolIdentity|TestOpenAIChatRendererSeparatesResponsesItemsAndFinishesOnce|TestOpenAIChatRendererRejectsIncompleteOrDuplicateToolCalls|TestOpenAIResponsesRendererPreservesExactNativeWire|TestOpenAIResponsesRendererProjectsSemanticJSON|TestOpenAIResponsesRendererStreamsItemLifecycleAndFinalEnvelope|TestOpenAIResponsesRendererDoesNotCompleteInterruptedStream)$$' -count=1
	go test ./internal/adapter/anthropic -run '^(TestReasoningBudgetRaisesAnthropicOutputLimitOnlyWithNamedLossApproval|TestKernelAppliesOnlyApprovedAnthropicReasoningBudgetLossToWire)$$' -count=1
	go test ./internal/kernel ./internal/provider ./internal/controlplane -run '^(TestExactStrategyRefOptionsReachTopLevelSchedulerPrimitive|TestRuntimeRegistryStoresStrategyImplementationsByExactVersion|TestControlPlaneRejectsUnregisteredStrategyVersionInsteadOfFallingBackByID|TestValidateBundleResolvesExactStrategyRefsAndOptions|TestStrategyStateIsScopedToExactContractRefAcrossReloads|TestPrimitiveFactoriesWithSameIDBindOnlyTheirExactContractVersion|TestVersionedPrimitiveRefsSelectExactAdapterComponents|TestAuthPrimitiveVersionsBindTheirOwnFactoriesAndSchemas)$$' -count=1
	go test ./internal/controlplane -run '^(TestModelLossPoliciesRoundTripThroughConfigBundle|TestDiffBundleDetectsServerLossCeilingChanges|TestConfigBundleRejectsPreviousContractVersion|TestBundleExportsUnusedUnresolvedProviderWithoutInventingBehavior|TestBundleEmbedsOnlySecretFreeProviderDefinitionsAndPersistsThem|TestBundleRejectsProviderDefinitionPayloadDifferentFromPinnedDescriptor)$$' -count=1
	go test ./internal/provider -run '^TestProviderDefinitionPortabilityRequiresSecretsAndOpaqueOptionsToStayExternal$$' -count=1
	go test ./internal/daemon -run '^(TestConfigApplyPersistsPortableProviderDefinitionAndRequiresRestart|TestDaemonLoadsPortableProviderDefinitionFromStoreBeforeRuntimeBinding)$$' -count=1
	go test ./internal/store -run '^TestCompatibilityLossCeilingValidationAndClear$$' -count=1
	go test ./internal/store -run '^TestNormalizedRuntimePrimitivesPersistSeparately$$' -count=1
	go test ./internal/store -run '^TestTransformBindingFailureModeMigrationDefaultsClosed$$' -count=1
	go test ./internal/tui -run '^TestUsageEntryShowsCompatibilityPlanSummary$$' -count=1
	go test ./internal/kernel -run '^TestExplainCompatibilityUsesModelPathAndDoesNotDispatch$$' -count=1
	go test ./internal/daemon -run '^TestRouteExplainIPCPreflightsRequestCompatibility$$' -count=1
	go test ./internal/operations -run '^TestOperationArtifactOutputsAreTypedBoundedAndRecipientScoped$$' -count=1
	go test ./internal/operations -run '^TestOperationCompilesRequirementsFromTypedArtifactMetadata$$' -count=1
	go test ./internal/extensions -run '^TestArtifactContractEnforcesOwnerScopeSensitivityAndBoundedBodyRef$$' -count=1
	go test ./internal/kernel -run '^TestKernelGrantsMultipartBodyOnlyToDeclaredOperationRecipient$$' -count=1
	go test ./internal/artifacts -run '^(TestResponseArtifactScopeStreamsAuthorizesAndReleasesLease|TestResponseArtifactScopeRejectsUnauthorizedRecipientWithoutSpooling|TestResponseArtifactScopeEnforcesAggregateOperationOutputBound)$$' -count=1
	go test ./internal/kernel -run '^TestKernelTransfersProviderResponseArtifactThroughAuthorizedRendererLease$$' -count=1
	go test ./internal/kernel -run '^TestResponseTransformCannotRewriteArtifactReference$$' -count=1
	go test ./internal/kernel -run '^TestResponseTransformDoesNotRewriteProviderUsageAccounting$$' -count=1
	go test ./internal/kernel -run '^(TestRequestTransformSafeFailOpenRollsBackAndReportsWithoutErrorText|TestTransformCannotFailOpenProtectedIdentityOrUndeclaredDescriptorMode|TestResponseTransformSafeFailOpenOnlyBeforeOutput|TestResponseSafeFailOpenStopsAfterFirstRenderedEvent|TestKernelRecordsRequestTransformSafeFailOpenInUsagePlan)$$' -count=1
	go test ./internal/provider -run '^TestRuntimeCatalogPinsTransformFailureModes$$' -count=1
	go test ./internal/normalize -run '^TestIdempotencyKeyIsRequestScopedAndValidated$$' -count=1
	go test ./internal/provider -run '^(TestProviderOperationBindsOnlyValidIdempotencyPolicies|TestProviderDefinitionRejectsRemovedHeaderOnlyFieldInEveryJSONBoundary)$$' -count=1
	go test ./internal/kernel -run '^(TestIdempotencyPolicyRequiresExplicitBoundedRetention|TestReplayWithKeyExpiresBeforeAnotherDispatch|TestReplayWithKeyCancellationDuringPreparePreventsDispatch)$$' -count=1
	go test ./internal/kernel -run '^(TestPreparedBytesReplayFreezesPayloadAndRenewsBodyBoundAuthorization|TestReplayWithKeyRequiresPreparedFactoryAndStableAction)$$' -count=1
	go test ./internal/kernel -run '^(TestHTTPTransportDoesNotRedirectPreparedActions|TestHTTPTransportDoesNotImplicitlyReplayAfterAmbiguousEmptyBodyDispatch)$$' -count=1
	go test ./internal/artifacts -run '^TestInlineResponseDisclosurePreservesConnectionReplayScope$$' -count=1
	go test ./internal/ingress -run '^TestJSONOperationIngressBindsInlineArtifactsAndRejectsBodyLeases$$' -count=1
	go test ./internal/runtime ./internal/store ./internal/daemon -run '^(TestOperation|TestConnectionAuthFailure)' -count=1
	go test ./internal/kernel ./internal/tui -run '^(TestWorkloadClassIncludesExactOperationWithoutAStringDSL|TestHealthEntryShowsIndependentOperationEvidence|TestQuotaEntryIdentityIncludesExactOperation)$$' -count=1
	go test ./internal/kernel -run '^(TestKernel(CanceledRender|OperationDeadline|CallerDeadline|ProviderRenderTimeout|TypedLocalRender|TypedProviderRender|RenderFailureDiscards|UntypedRender)|TestComposedAdapter(ResponseFailure|LatchesIgnored|TagsRenderer|TagsUnexpectedEOF|CanceledContext)|TestProvider(UsageSurvives|CompletionIsStaged|UsageHappy)|TestUnknownProviderUsage|TestResponseCommitWriter)' -count=1
	go test ./internal/api -run '^(TestClientDisconnectCancelsDataPlaneExecution|TestTrackingWriterPreservesFlushError)$$' -count=1
	go test ./internal/controlplane -run '^TestLoaderBuildsTypedPhysicalAndComboGraph$$' -count=1
	go test ./internal/kernel -run '^(TestReplayWithKeyRetriesOnceWithinIssuerAndDerivesProviderScopedHeader|TestReplayWithKeyNeverFallsBackAcrossIssuerAfterAmbiguousRetry|TestReplayWithKeyWithoutClientProofDoesNotRetryAmbiguousDispatch)$$' -count=1
	go test ./internal/operations ./internal/kernel -run '^(TestOperationPayloadBoundRejectsOversizedBodyBeforeSchemaDecode|TestComposedSemanticPipelineBoundsEachDecodedResponseEvent|TestResponseCommitWriterEnforcesOperationOutputBound)$$' -count=1
	go test ./internal/extensions ./internal/operations -run '^(TestArtifactContractEnforcesOwnerScopeSensitivityAndBoundedBodyRef|TestOperationAcceptsOnlyRegisteredOwnedArtifacts)$$' -count=1
	go test ./internal/artifacts -run '^(TestFileStoreStreamsBoundedOwnerScopedLeases|TestFileStoreEnforcesPerBodyTotalAndContextBounds|TestFileStorePrunesExpiredBodyReferences|TestContextArtifactAccessRequiresExactRecipientAndPolicy)$$' -count=1
	go test ./internal/kernel -run '^(TestKernelEnforcesExactOperationEventSchemaAtAdapterBoundary|TestKernelValidatesProjectedOperationResultAtCompleteEvent)$$' -count=1
	go test ./internal/operations -run '^TestOperationResultSchemaRequiresBoundedProjectorAtRegistration$$' -count=1
	go test ./internal/provider -run '^(TestMultipartRequestCodecStreamsConfiguredArtifactFields|TestRuntimeBindingBindsManifestConfiguredMultipartCodecOptions|TestManifestMultipartCodecFramesBinaryBodyThroughKernelAndTypedResult|TestMultipartRequestCodecFailsClosedForUnmappedArtifactsAndStreamMode)$$' -count=1
	go test ./internal/provider -run '^TestMultipartRequestCodecDeclaresExactArtifactRoleCompatibility$$' -count=1
	go test ./internal/tui -run '^TestTUISetup' -count=1
	go test ./internal/adapter/renderers -run '^(TestAnthropicMessagesRendererProjectsCanonicalTextAndTools|TestAnthropicMessagesRendererBuildsNonStreamingMessage|TestAnthropicSemanticThinkingRequiresAndPreservesIssuerSignature)$$' -count=1
	go test ./internal/adapter/openai -run '^TestOpenAIChatDecoderRendersAnthropicMessagesFromSemanticEvents$$' -count=1
	go test ./internal/adapter/openai -run '^TestOpenAIResponsesDecoderPreservesToolIdentityForAnthropicEgress$$' -count=1
	go test ./internal/adapter/anthropic -run '^TestAnthropicDecoderEmitsThinkingSignatureAsCanonicalEvent$$' -count=1
	go test ./internal/normalize -run '^(TestAnthropicMessagesNormalizeToTypedConversationToolsAndOptions|TestAnthropicOpaqueThinkingAndToolResultErrorsBecomeExplicitFacets)$$' -count=1
	go test ./internal/normalize -run '^(TestAnthropicAdaptiveEffortBecomesTypedReasoningIntent|TestAnthropicMalformedThinkingIntentIsExplicitlyUnsupported)$$' -count=1
	go test ./internal/adapter/openai -run '^(TestAnthropicMessagesRequestMapsToOpenAIChatFromTypedIR|TestAnthropicThinkingIntentIsRejectedByOpenAIChatCompatibilityBeforeEncoding|TestKernelExcludesOpenAIChatRouteForAnthropicThinkingBeforeDispatch)$$' -count=1
	go test ./internal/adapter/openai -run '^(TestAnthropicMessagesRequestMapsToOpenAIResponsesFromTypedIR|TestAnthropicThinkingBudgetIsRejectedByResponsesBeforeEncoding|TestAnthropicEffortRouteRequiresSignedThinkingEgress|TestKernelExcludesOpenAIResponsesRouteForAnthropicThinkingBudgetBeforeDispatch)$$' -count=1
	go test ./internal/store -run '^TestCredentialCompareAndSwapDoesNotOverwriteNewerCredential$$' -count=1

	go test ./internal/daemon -run '^(TestDaemonOwnsOAuthStatePKCEExchangeAndRejectsCallbackReplay|TestAuthorizationCodeExchangeCannotOverwriteNewerConnectionCredential|TestAuthorizationCodeLoopbackCallbackCompletesWithoutFrontendExchangeCall|TestDaemonOwnsDeviceAuthorizationPollingAndKeepsDeviceCodePrivate)$$' -count=1
	go test ./internal/daemon -run '^TestLoopbackCallbackAddressRejectsNonLocalAndInvalidRedirects$$' -count=1
	go test ./internal/daemon -run '^(TestAuthorizationCancellationFencesLateSuccessfulToken|TestDeviceAuthorizationStartCancelsAndDrainsBeforeLateSuccess)$$' -count=1
	go test ./internal/daemon -run '^TestDeviceAuthorizationReservesConnectionBeforeStartingProviderFlow$$' -count=1
	go test ./internal/runtime/sessionstore -run '^TestCachePersistsSessionStateOffTheReadPath$$' -count=1

test-conformance-transform-boundaries:
	go test ./internal/kernel -run 'Transform' -count=1
	go test ./internal/normalize -run '^TestChatStreamOptions' -count=1
	go test ./internal/adapter/renderers -run '^TestOpenAIChat(SemanticStream|FailedFinish|NativePassthrough)' -count=1
	go test ./internal/adapter/openai -run '^(TestChatTransformRegistryToWireEncodesCanonicalMessageSuffix|TestNativeChatMessageRejectsUnmappedCanonicalContentParts|TestNativeChatMessageRejectsUnmappedAddedMessageFields|TestNativeResponsesConvertsCanonicalNestedChatToolCallMetadata|TestNativeResponsesRejectsOpaqueNestedChatToolCallMetadata|TestNativeResponsesRejectsReorderedFunctionCallsWhenMessagesChange|TestNativeResponsesRejectsUnmappedAddedMessageFields|TestNativeResponsesOverlayRejectsSourceMessageRoleChange)$$' -count=1
	go test ./internal/adapter/anthropic -run '^(TestNativeAnthropicOverlayAppendsTypedMessagesAndToolResults|TestNativeAnthropicOverlayRejectsAdditionsInsertedBetweenSourceMessages|TestNativeAnthropicOverlayRejectsUnrepresentableAddedContent|TestNativeAnthropicOverlayRejectsReorderedSourceMessages|TestNativeAnthropicOverlayRejectsSourceMessageRoleChange|TestNativeAnthropicAddedMessageRejectsUnmappedFields)$$' -count=1
	go test ./internal/adapter/anthropic -run '^TestKernelMapsOpenAIResponsesThroughAnthropicMessagesAndBack$$' -count=1
	go test ./internal/api -run '^TestClientDisconnectCancelsDataPlaneExecution$$' -count=1
	go test ./internal/daemon -run '^TestDaemonStopCancelsActiveHTTPRequestBeforeDraining$$' -count=1
	go test ./internal/daemon -run '^(TestDaemonHTTPBindFailureDoesNotPublishOrInitialize|TestDaemonControlBindFailureRollsBackDataPort|TestDaemonIPCFailureRollsBackHTTPAndAllowsRetry|TestDaemonPublishesBoundListenersAndReleasesThemOnStop)$$' -count=1
	go test ./internal/daemon -run '^(TestIPCSocketOwnershipSurvivesContentionAndOwnerCrash|TestIPCServerPreservesNonSocketPaths|TestIPCServerPreservesActiveUnmanagedSocket|TestIPCServerClosePreservesReplacementPath|TestIPCServerCancellationReleasesOwnership|TestDaemonIPCConflictDoesNotInitializeAnotherDatabase|TestDaemonInitializationFailureReleasesReservedSockets|TestDaemonRetainsIPCOwnershipUntilCleanupCompletes)$$' -count=1
	go test ./internal/daemon -run '^(TestCallIPCCancellationReachesHandler|TestIPCCloseDrainsHandlersBeforeReleasingOwnership|TestIPCCloseUnblocksPartialRequestBody|TestIPCRejectsInvalidOrOversizedEnvelopeBeforeDispatch|TestDaemonStopDrainsIPCBeforeClosingStore|TestDaemonIPCShutdownAcknowledgesAndWaitReturns|TestDaemonWaitPreservesCleanupError)$$' -count=1
	go test ./internal/daemon -run '^TestDaemonIPCReloadAndDeviceAuthRemainResponsiveDuringHTTPStream$$' -count=1

test-external-provider-module: ## compile a separate Go module against the public provider/daemon APIs
	cd examples/external-provider-module && GOWORK=off go test ./... -count=1

test-model-workflow: ## focused connection → Discovered → Physical → Combo onboarding acceptance
	go test ./internal/tui -run '^(TestSuggestPhysicalNameGroupsEquivalentProviderIDs|TestSuggestPhysicalNameDoesNotMergeDifferentRevisions|TestSuggestPhysicalNameHandlesSingleProviderRoute|TestSuggestPhysicalNameRemovesMixedCaseProviderNamespace|TestMatchingDiscoveredRoutesUsesCanonicalIdentityAndStableOrder|TestSourcePickerBuildsFamilyFromProviderVariants|TestDiscoveredGroupingSuggestsEquivalentRoutesFromWholeCatalog|TestDiscoveredBulkGroupingMergesMatchingPhysicalSourcesForReview|TestConnectionCustomModelAssignmentPickerScopesAndSerializesConnections|TestSelectedConnectionModelImportReviewsAndSubmitsOnlyCheckedIDs|TestDiscoveredPhysicalComboOnboardingPublishesThroughModelsAPI|TestConnectionModelListToPublicComboOnboardingEndToEnd|TestComboPickerFiltersViaSourcePrefixButShowsOneCanonicalPhysicalRow|TestComboEditorSaveAndExposureReachOpenAIModelsProjection)$$' -count=1
	go test ./internal/store -run '^TestCustomRouteExpandsOnlyToExplicitlyAssignedConnections$$' -count=1
	go test ./internal/controlplane -run '^TestCustomModelConnectionAssignmentsRoundTripThroughConfigBundle$$' -count=1
	go test ./internal/discovery -run '^(TestInferenceProbeWorksWithoutModelListOperationAndDoesNotImport|TestInferenceProbeRequiresAnInferenceOperation|TestOperationProbeValidatesExactNonChatPayloadAndDoesNotRecordUsage)$$' -count=1
	go test ./internal/daemon -run '^TestIPCOperationProbeSchemaRejectsPayloadBeforeAdapterDispatch$$' -count=1
	go test ./internal/daemon -run '^TestIPCInferenceProbeWorksWithoutModelDiscoveryOperation$$' -count=1
	go test ./internal/tui ./cmd/gobroom -run '^(TestConnectionInferenceProbeFormPinsExactConnectionAndModel|TestOperationProbeFormBindsOnlyDeclaredNonChatOperations|TestRootHelpAndTypedCommandsDoNotRequireSeparateTUIBinary)$$' -count=1

test-v: ## verbose tests
	go test ./... -count=1 -v

race: ## race detector
	go test -race ./...

bench: ## benchmarks
	go test ./... -bench=. -benchmem -run=^$$

perf: ## local direct/proxy JSON/SSE baseline (BENCHTIME=1s BENCHCPU=1,4 BENCHCOUNT=1)
	cd examples/external-provider-module && GOWORK=off go test -run '^$$' -bench '^BenchmarkOpenAIChatProxy$$' -benchmem -benchtime=$(BENCHTIME) -count=$(BENCHCOUNT) -cpu=$(BENCHCPU) ./...

.PHONY: perf-process
perf-process: ## isolated installed daemon RSS and latency (explicit GOBROOM_TEST_DAEMON)
	@case "$(GOBROOM_TEST_DAEMON)" in /*) ;; *) echo 'Set GOBROOM_TEST_DAEMON to the absolute installed daemon path' >&2; exit 1;; esac
	@test -f "$(GOBROOM_TEST_DAEMON)" && test -x "$(GOBROOM_TEST_DAEMON)" || { echo 'GOBROOM_TEST_DAEMON must be executable' >&2; exit 1; }
	cd examples/external-provider-module && GOWORK=off GOBROOM_TEST_DAEMON="$(GOBROOM_TEST_DAEMON)" go test ./... -run '^TestInstalledDaemonProcessPerformance$$' -count=1 -v -timeout=50m

perf-usage: ## selected accounting helpers, not full inference or storage
	cd examples/external-provider-module && GOWORK=off go test -run '^$$' -bench '^(BenchmarkUsageCommon|BenchmarkUsageExtensions|BenchmarkUsageRawCapture)$$' -benchmem -benchtime=$(BENCHTIME) -count=$(BENCHCOUNT) -cpu=$(BENCHCPU) ./...

perf-usage-proxy: ## paired ordinary/extension JSON/SSE proxy with SQLite
	cd examples/external-provider-module && GOWORK=off go test -run '^$$' -bench '^BenchmarkUsageProxy$$' -benchmem -benchtime=$(BENCHTIME) -count=$(BENCHCOUNT) -cpu=$(BENCHCPU) ./...

fmt: ## gofmt all Go files
	gofmt -w $$(find . -name '*.go' -not -path './tools/*')

vet: ## go vet
	go vet ./...

install: build build-daemon ## install client and daemon into GOPATH/bin
	go install -ldflags='$(LDFLAGS)' ./cmd/gobroom
	go install -ldflags='$(LDFLAGS)' ./cmd/gobroomd

install-all: install ## install binaries and user systemd unit
	mkdir -p ~/.config/systemd/user
	cp dist/gobroomd.service ~/.config/systemd/user/gobroomd.service
	systemctl --user daemon-reload
	systemctl --user enable gobroomd 2>/dev/null || true
	systemctl --user restart gobroomd
	@for attempt in $$(seq 1 15); do \
		if timeout 1s "$(abspath $(BIN))" status >/dev/null 2>&1; then exit 0; fi; \
		sleep 0.1; \
	done; \
	systemctl --user status gobroomd --no-pager -l; \
	echo "gobroomd IPC socket did not become ready" >&2; exit 1

clean: ## remove local binaries
	rm -f $(BIN) $(DAEMON)
