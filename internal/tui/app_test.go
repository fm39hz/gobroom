package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/fm39hz/gobroom/internal/api"
	"github.com/fm39hz/gobroom/internal/daemon"
	"github.com/fm39hz/gobroom/internal/discovery"
	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/normalize"
	"github.com/fm39hz/gobroom/internal/provider"
	"github.com/fm39hz/gobroom/internal/store"
)

func TestHealthEntryDistinguishesPermanentInvalidationFromCooldown(t *testing.T) {
	entries, err := makeEntries("health.list", json.RawMessage(`{"route-a":{"state":"invalid","Invalid":true,"LastCause":"auth","LastScope":"connection"}}`), nil)
	if err != nil || len(entries) != 1 || entries[0].summary != "invalid · sign-in refused" || !strings.Contains(entries[0].detail, "invalid · not tried until its configuration changes") {
		t.Fatalf("permanent invalidation entry=%#v err=%v", entries, err)
	}
}

func TestQuotaEntryShowsEvidenceAuthorityAndObservationTime(t *testing.T) {
	entries, err := makeEntries("quota.list", json.RawMessage(`[{"ProviderNodeID":"provider","ConnectionID":"connection","ModelRef":"model","WindowName":"daily","Source":"openrouter-quota","Authority":"quota_api","ObservedAt":"2026-10-13T10:00:00Z","Remaining":0}]`), nil)
	if err != nil || len(entries) != 1 || !strings.Contains(entries[0].detail, "openrouter-quota · quota api") || !strings.Contains(entries[0].detail, "Observed   2026-10-13") {
		t.Fatalf("quota evidence inspector=%#v err=%v", entries, err)
	}
}

func TestQuotaEntryLabelsObservationalBalanceAsNonEnforcing(t *testing.T) {
	entries, err := makeEntries("quota.list", json.RawMessage(`[{"ProviderNodeID":"gateway","ConnectionID":"account","WindowName":"balance-usd","Remaining":0,"RoutingEffect":"observe"}]`), nil)
	if err != nil || len(entries) != 1 || !strings.Contains(entries[0].summary, "observe only") || !strings.Contains(entries[0].detail, "never blocks a route") {
		t.Fatalf("observational credit balance entry=%#v err=%v", entries, err)
	}
}

func TestPhysicalModelEntryUsesProviderPrefixAndKeepsCatalogIDInInspector(t *testing.T) {
	providers := []providerNode{{ID: "node-secret-id", Name: "Orca", Prefix: "orca"}}
	raw := json.RawMessage(`[{
  "ID":"catalog-internal-id",
  "NodeID":"node-secret-id",
  "Kind":"discovered",
  "ExternalID":"orcarouter/free/model-v2",
  "DisplayName":"Free Model",
  "Profile":{"input.image":{"state":"native"}}
}]`)
	items, err := makeEntries("models.list", raw, providers)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d rows, want 1", len(items))
	}
	if got, want := items[0].title, "orca/orcarouter/free/model-v2"; got != want {
		t.Fatalf("physical display = %q, want %q", got, want)
	}
	if items[0].routeRef != items[0].title {
		t.Fatalf("combo reference = %q, want displayed physical route %q", items[0].routeRef, items[0].title)
	}
	if strings.Contains(items[0].title, "catalog-internal-id") || strings.Contains(items[0].summary, "node-secret-id") {
		t.Fatalf("internal IDs leaked into dashboard row: %#v", items[0])
	}
	if !strings.Contains(items[0].detail, "catalog-internal-id") {
		t.Fatal("inspector should retain the catalog ID for diagnostics")
	}
}

func TestUsageEntryShowsCompatibilityPlanSummary(t *testing.T) {
	raw := json.RawMessage(`[{
  "ID": 7,
  "LogicalModel": "middle",
  "Status": "ok",
  "CompatibilityPlan": {
    "supported": true,
    "fidelity": "translated",
    "mappings": [{"facet":"tool.calls","disposition":"preserved"},{"facet":"system.prompt","disposition":"translated"}],
    "requestTransformSteps": [{"transformRef":{"kind":"request_transform","id":"normalize-prompt","contractVersion":2},"scope":{"kind":"combo"}}],
    "artifactTransfers": [{"typeRef":{"kind":"artifact_type","id":"image","contractVersion":1},"targetProvider":{"kind":"provider-definition","id":"gemini","contractVersion":1}}],
    "artifactOutputs": [{"role":"generated-image","typeRef":{"kind":"artifact","id":"image.output","contractVersion":1},"minCount":0,"maxCount":1}],
    "transformFailures": [{"bindingId":"model.compress","transformRef":{"kind":"request_transform","id":"compress","contractVersion":1},"scope":{"kind":"model","id":"junior"},"mode":"safe_fail_open","reason":"apply_failed"}]
  }
}]`)
	entries, err := makeEntries("usage.list", raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("got %d usage entries", len(entries))
	}
	for _, want := range []string{"nothing lost", "normalize-prompt", "image → gemini", "model.compress · apply failed · skipped"} {
		if !strings.Contains(entries[0].detail, want) {
			t.Errorf("usage inspector omitted %q: %s", want, entries[0].detail)
		}
	}
	if strings.Contains(entries[0].detail, "tool.calls") {
		t.Errorf("a preserved facet is not news: %s", entries[0].detail)
	}
}

func TestQuotaPaneDecodesRuntimeMapContract(t *testing.T) {
	raw := json.RawMessage(`{"node-a|conn-a|model-a|daily":{"ProviderNodeID":"node-a","ConnectionID":"conn-a","ModelRef":"model-a","WindowName":"daily","Used":9,"Remaining":0,"ResetAt":"2026-09-20T00:00:00Z","Source":"provider"}}`)
	items, err := makeEntries("quota.list", raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].title != "model-a" || !strings.Contains(items[0].detail, "daily") {
		t.Fatalf("unexpected quota pane rows: %#v", items)
	}
}

func TestTransformCatalogDrivesTypedBindingForm(t *testing.T) {
	transformRef := extensions.Ref{Kind: kernel.RequestTransformKind, ID: "fixture.prompt", ContractVersion: 2}
	schemaRef := extensions.Ref{Kind: extensions.SchemaKind, ID: "fixture.prompt.options", ContractVersion: 1}
	descriptor := extensions.Descriptor{Ref: transformRef, ImplementationVersion: "3", DisplayName: "Prompt transform", Description: "Normalize prompt content.", OptionsSchemaRef: &schemaRef, LifecycleCapabilities: []string{"request.before_requirements", "prompt"}, FailureModes: []string{"safe_fail_open"}, ResourceBounds: extensions.ResourceBounds{MaxInputBytes: 4096, MaxOutputBytes: 4096, MaxBufferedBytes: 8192, DeadlineMillis: 100}}
	catalog := extensions.CatalogView{Descriptors: []extensions.Descriptor{descriptor}, Schemas: []extensions.Schema{{Ref: schemaRef, Document: json.RawMessage(`{"type":"object","properties":{"enabled":{"type":"boolean","default":true},"ratio":{"type":"number","description":"Scale factor"},"tags":{"type":"array"}},"required":["ratio"]}`)}}}
	catalogJSON, err := json.Marshal(catalog)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := makeEntries("extensions.catalog", catalogJSON, nil)
	if err != nil || len(entries) != 1 || entries[0].payload.(extensions.Descriptor).Ref != transformRef || !strings.Contains(entries[0].detail, "ratio · number required") {
		t.Fatalf("transform descriptor/schema was not projected: entries=%#v err=%v", entries, err)
	}

	model := newApp("/tmp/gobroom.sock")
	model.width, model.height = 120, 35
	model.activePanel = len(dashboardPanes) - 1
	model.activeTabs[model.activePanel] = len(dashboardPanes[model.activePanel].tabs) - 1
	model.raw[sectionExtensionCatalog] = catalogJSON
	model.setPaneItems(model.activeContextIndex(), entries)
	_, _ = model.updateFocusedAction(tea.KeyPressMsg{Code: 'a', Text: "a"})
	if model.mode != modeForm || model.form == nil || model.form.method != "transform_bindings.upsert" {
		t.Fatalf("catalog n did not open transform binding form: mode=%v form=%#v status=%q", model.mode, model.form, model.status)
	}
	setFormValue(model.form, "scopeKind", string(kernel.TransformScopeModel))
	setFormValue(model.form, "scopeID", "junior")
	setFormValue(model.form, "option:ratio", "0.75")
	setFormValue(model.form, "option:tags", `["system","user"]`)
	params, err := model.form.Params()
	if err != nil {
		t.Fatal(err)
	}
	if params["transformRef"] != transformRef || params["failureMode"] != kernel.TransformFailClosed {
		t.Fatalf("form lost exact transform ref/default failure mode: %#v", params)
	}
	options, ok := params["options"].(map[string]any)
	if !ok || options["enabled"] != true || options["ratio"] != 0.75 || !reflect.DeepEqual(options["tags"], []any{"system", "user"}) {
		t.Fatalf("schema defaults/types were not bound into options: %#v", params["options"])
	}

	model.mode = modeBrowse
	model.form = nil
	model.focus = focusMain
	_, _ = model.updateKey(tea.KeyPressMsg{Code: 'a', Text: "a"})
	if model.mode != modeForm || model.form == nil || model.form.method != "transform_bindings.upsert" || model.focus != focusMain {
		t.Fatalf("inspector n did not preserve focus while opening binding form: mode=%v focus=%v form=%#v", model.mode, model.focus, model.form)
	}
}

func setFormValue(form *formState, key, value string) {
	for index, field := range form.fields {
		if field.key == key {
			form.inputs[index].SetValue(value)
			return
		}
	}
	panic("form field not found: " + key)
}

func TestConnectionFormMasksSecretAndOmitsUnchangedSecret(t *testing.T) {
	form := newResourceForm(int(sectionConnections), &entry{payload: connection{ID: "conn-1", ProviderNodeID: "node-1", Name: "personal", CredentialType: "api_key", Priority: 100}}, "")
	if form == nil {
		t.Fatal("connection editor was not created")
	}
	for i, field := range form.fields {
		if field.key == "secret" {
			form.inputs[i].SetValue("new-secret-value")
		}
	}
	if got := form.inputs[2].View(); strings.Contains(got, "new-secret-value") {
		t.Fatal("secret input rendered the credential in clear text")
	}
	form.inputs[2].SetValue("")
	params, err := form.Params()
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := params["secret"]; exists {
		t.Fatal("blank edit should leave the existing credential untouched")
	}
	if params["id"] != "conn-1" {
		t.Fatalf("connection ID not carried as immutable identity: %#v", params)
	}
}

func TestSelectedConnectionTestShowsReadOnlyCatalogPreview(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.width, model.height = 120, 40
	model.activePanel = int(dashboardConnections)
	model.activeTabs[dashboardConnections] = 1
	model.resize()
	model.setPaneItems(model.activeContextIndex(), []entry{{key: "connection-2", title: "alternate", payload: connection{ID: "connection-2", ProviderNodeID: "provider-1", Name: "alternate", CredentialType: "api_key", Enabled: true}}})
	updated, command := model.updateFocusedAction(tea.KeyPressMsg{Code: 't', Text: "t"})
	if command == nil || updated.(*app).status != "testing selected connection's model-list endpoint (no import)…" {
		t.Fatalf("selected connection test did not start: model=%#v command=%v", updated, command)
	}
	model = updated.(*app)
	_, _ = model.Update(actionMsg{method: "connections.test", result: json.RawMessage(`{"connectionId":"connection-2","endpoint":"https://provider.test/v1/models","modelsFound":2,"preview":[{"id":"model-a"},{"id":"model-b"}],"previewLimit":100,"truncated":false}`)})
	if !strings.Contains(model.status, "2 models") || model.previewTitle != "Connection model-list test · no catalog changes" || !strings.Contains(model.mainPreview(*model.selectedEntry()), "model-a") {
		t.Fatalf("test result preview/status not shown: status=%q title=%q preview=%s", model.status, model.previewTitle, model.mainPreview(*model.selectedEntry()))
	}
	if model.refreshAfter("connections.test") != nil {
		t.Fatal("read-only connection test should not trigger model import or mutate pane data")
	}
}

func TestTUISetupShowsGenericPublicActionsAndPollsDaemon(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.width, model.height = 120, 40
	model.activePanel = int(dashboardConnections)
	model.activeTabs[dashboardConnections] = 1
	model.resize()
	model.setPaneItems(model.activeContextIndex(), []entry{{key: "connection-oauth", title: "oauth account", payload: connection{ID: "connection-oauth", ProviderNodeID: "provider-oauth", Name: "oauth account", CredentialType: "oauth2", Enabled: true}}})
	updated, command := model.updateFocusedAction(tea.KeyPressMsg{Code: 'D', Text: "D"})
	if command == nil || !strings.Contains(updated.(*app).status, "starting connection setup") {
		t.Fatalf("generic setup did not start from selected connection: status=%q", updated.(*app).status)
	}
	model = updated.(*app)
	pending := json.RawMessage(`{"sessionId":"auth-session-1","connectionId":"connection-oauth","status":"awaiting_user","revision":4,"actions":[{"id":"show-code","kind":"display_code","label":"Enter this code","code":"ABCD-EFGH"},{"id":"open-login","kind":"open_url","label":"Open sign-in","url":"https://identity.test/activate"},{"id":"account-details","kind":"input","label":"Provide account details","inputSchemaRef":{"kind":"schema","id":"provider.account","contractVersion":1}}],"expiresAt":"2026-10-07T13:00:00Z","callbackModes":[{"mode":"manual"},{"mode":"loopback"}],"privateState":"private-sentinel"}`)
	updatedModel, poll := model.Update(setupResultMsg{epoch: model.setupEpoch, method: "auth.setup.start", result: pending})
	model = updatedModel.(*app)
	for _, expected := range []string{"display_code", "ABCD-EFGH", "open_url", "identity.test/activate", "input", "Input schema", "Callback: manual", "Callback: loopback"} {
		if !strings.Contains(model.previewExtra, expected) {
			t.Fatalf("public action %q missing from preview: %q", expected, model.previewExtra)
		}
	}
	if !strings.Contains(model.previewExtra, (extensions.Ref{Kind: extensions.SchemaKind, ID: "provider.account", ContractVersion: 1}).Key()) {
		t.Fatal("typed input schema identity was lost")
	}
	if model.setupSessionID != "auth-session-1" || poll == nil || strings.Contains(model.previewExtra, "private-sentinel") || !strings.Contains(model.status, "revision 4") {
		t.Fatalf("generic setup instructions/status are incomplete or private: status=%q preview=%q session=%q", model.status, model.previewExtra, model.setupSessionID)
	}
	completed := json.RawMessage(`{"sessionId":"auth-session-1","connectionId":"connection-oauth","status":"completed","revision":5,"activation":{"status":"active","credentialCommitted":true,"progress":{"servingPublished":true}}}`)
	updatedModel, next := model.Update(setupResultMsg{epoch: model.setupEpoch, sessionID: "auth-session-1", method: "auth.setup.get", revision: model.setupView.Revision, result: completed})
	model = updatedModel.(*app)
	if next != nil || model.setupSessionID != "" || !strings.Contains(model.status, "credential saved") {
		t.Fatalf("completed generic setup was not rendered as terminal: status=%q session=%q", model.status, model.setupSessionID)
	}
}

func TestTUISetupCancellationUsesGenericSession(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.setupSessionID = "setup-session"
	model.setupView.ConnectionID = "account-a"
	model.activeTabs[dashboardConnections] = connectionsTab
	model.setPaneItems(model.activeContextIndex(), []entry{{key: "account-a", payload: connection{ID: "account-a", Enabled: true}}})
	updated, command := model.updateKey(tea.KeyPressMsg{Code: 'O', Text: "O"})
	model = updated.(*app)
	if command == nil || !strings.Contains(model.status, "cancelling connection setup") {
		t.Fatalf("generic setup cancellation did not start: status=%q command=%v", model.status, command)
	}
	updated, _ = model.Update(setupResultMsg{epoch: model.setupEpoch, sessionID: "setup-session", method: "auth.setup.cancel", result: json.RawMessage(`{}`)})
	model = updated.(*app)
	if model.setupSessionID != "" || model.status != "connection setup cancelled" {
		t.Fatalf("generic setup cancellation did not clear session: status=%q session=%q", model.status, model.setupSessionID)
	}
}

func TestTUITestsSelectedConnectionAndShowsNonMutatingPreview(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.width, model.height = 120, 40
	model.activePanel = int(dashboardConnections)
	model.activeTabs[dashboardConnections] = 1
	model.resize()
	model.setPaneItems(model.activeContextIndex(), []entry{{key: "connection-2", title: "alternate", payload: connection{ID: "connection-2", ProviderNodeID: "provider-1", Name: "alternate", CredentialType: "api_key", Enabled: true}}})
	updated, command := model.updateFocusedAction(tea.KeyPressMsg{Code: 't', Text: "t"})
	if command == nil || updated.(*app).status != "testing selected connection's model-list endpoint (no import)…" {
		t.Fatalf("selected connection test did not start: model=%#v command=%v", updated, command)
	}
	model = updated.(*app)
	updated, _ = model.Update(actionMsg{method: "connections.test", result: json.RawMessage(`{"connectionId":"connection-2","endpoint":"https://provider.test/v1/models","modelsFound":2,"preview":[{"id":"model-a"},{"id":"model-b"}],"previewLimit":100,"truncated":false}`)})
	model = updated.(*app)
	if !strings.Contains(model.status, "2 models") || model.previewTitle != "Connection model-list test · no catalog changes" || !strings.Contains(model.mainPreview(*model.selectedEntry()), "model-a") {
		t.Fatalf("test result not shown in context: status=%q preview=%s", model.status, model.mainPreview(*model.selectedEntry()))
	}
}

func TestOAuthProviderConnectionFormDefaultsCredentialTypeFromAuthMode(t *testing.T) {
	form := newConnectionForm(providerNode{ID: "oauth-node", AuthMode: "oauth2"})
	for index, field := range form.fields {
		if field.key == "credentialType" {
			if got := form.inputs[index].Value(); got != "oauth2" {
				t.Fatalf("credential type default=%q", got)
			}
		}
		if field.key == "secret" && form.inputs[index].CharLimit < 4096 {
			t.Fatalf("OAuth secret field is too short for token JSON: limit=%d", form.inputs[index].CharLimit)
		}
	}
}

func TestConnectionFormUsesProviderAuthSetupSchema(t *testing.T) {
	catalog := []provider.DefinitionMetadata{{
		ID: "oauth-device", AuthModes: []provider.AuthModeMetadata{{CredentialType: "oauth2", ID: "device-oauth", SetupSchema: provider.SetupSchema{Fields: []provider.SetupField{
			{Name: "access_token", Type: "string", Required: true, Secret: true},
			{Name: "refresh_token", Type: "string", Secret: true},
			{Name: "expires_at", Type: "datetime"},
		}}}},
	}}
	form := newConnectionFormWithMetadata(providerNode{ID: "node-oauth", DefinitionID: "oauth-device", AuthMode: "oauth2"}, catalog)
	for index, field := range form.fields {
		switch field.key {
		case "name":
			form.inputs[index].SetValue("work account")
		case "auth:access_token":
			if !field.secret {
				t.Fatal("auth schema secret marker was ignored")
			}
			form.inputs[index].SetValue("access-value")
		case "auth:refresh_token":
			form.inputs[index].SetValue("refresh-value")
		case "auth:expires_at":
			form.inputs[index].SetValue("2026-10-06T12:00:00Z")
		}
	}
	params, err := form.Params()
	if err != nil {
		t.Fatal(err)
	}
	var secret map[string]string
	if err := json.Unmarshal([]byte(params["secret"].(string)), &secret); err != nil {
		t.Fatal(err)
	}
	if secret["access_token"] != "access-value" || secret["refresh_token"] != "refresh-value" || secret["expires_at"] != "2026-10-06T12:00:00Z" {
		t.Fatalf("auth setup schema fields were not encoded into connection credential state: %#v", secret)
	}
	for index, field := range form.fields {
		if field.key == "auth:access_token" {
			form.inputs[index].SetValue("")
		}
	}
	if _, err := form.Params(); err == nil || !strings.Contains(err.Error(), "access_token is required") {
		t.Fatalf("required auth schema field was not validated: %v", err)
	}
}

func TestInteractiveConnectionFormUsesGenericOptionalSchemaFields(t *testing.T) {
	catalog := []provider.DefinitionMetadata{{
		ID: "oauth-actions", AuthModes: []provider.AuthModeMetadata{{CredentialType: "oauth2", ID: "oauth2", SetupSchema: provider.SetupSchema{Fields: []provider.SetupField{
			{Name: "access_token", Type: "string", Secret: true},
			{Name: "refresh_token", Type: "string", Secret: true},
		}}}},
	}}
	form := newConnectionFormWithMetadata(providerNode{ID: "node-oauth", DefinitionID: "oauth-actions", AuthMode: "oauth2"}, catalog)
	for index, field := range form.fields {
		if field.key == "name" {
			form.inputs[index].SetValue("new account")
		}
	}
	params, err := form.Params()
	if err != nil {
		t.Fatal(err)
	}
	if secret, ok := params["secret"].(string); !ok || secret != "" {
		t.Fatalf("empty optional schema fields should remain empty, got %#v", params["secret"])
	}
}

func TestConnectionFormCyclesAuthModesAndRebuildsFields(t *testing.T) {
	catalog := []provider.DefinitionMetadata{{
		ID: "dual-auth", DefaultCredentialType: "api_key", AuthModes: []provider.AuthModeMetadata{
			{CredentialType: "api_key", ID: "static-secret", SetupSchema: provider.SetupSchema{Fields: []provider.SetupField{{Name: "secret", Type: "string", Required: true, Secret: true}}}},
			{CredentialType: "oauth2", ID: "oauth2", SetupSchema: provider.SetupSchema{Fields: []provider.SetupField{{Name: "access_token", Type: "string", Secret: true}}}},
		},
	}}
	form := newConnectionFormWithMetadata(providerNode{ID: "node-dual", DefinitionID: "dual-auth", AuthMode: "api_key"}, catalog)
	modeKey, foundModeKey := false, false
	for _, field := range form.fields {
		if field.key == "auth:secret" {
			modeKey = true
		}
	}
	for index, field := range form.fields {
		if field.key == "name" {
			form.inputs[index].SetValue("account")
		}
		if field.key == "credentialType" {
			foundModeKey = true
		}
	}
	if !modeKey || !foundModeKey {
		t.Fatalf("default API-key mode fields missing: %#v", form.fields)
	}
	_, _, _, _, err := form.Update(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	if err != nil {
		t.Fatal(err)
	}
	if form.authModeIndex != 1 || form.inputs[2].Value() != "oauth2" {
		t.Fatalf("auth mode did not cycle to OAuth: index=%d fields=%#v", form.authModeIndex, form.fields)
	}
	accessTokenField := false
	for _, field := range form.fields {
		if field.key == "auth:secret" {
			t.Fatalf("API-key setup fields leaked into OAuth form: %#v", form.fields)
		}
		if field.key == "auth:access_token" {
			accessTokenField = true
		}
	}
	if !accessTokenField {
		t.Fatalf("OAuth setup field missing after mode switch: %#v", form.fields)
	}
	params, err := form.Params()
	if err != nil || params["credentialType"] != "oauth2" || params["secret"] != "" {
		t.Fatalf("selected OAuth mode did not submit deferred credential: params=%#v err=%v", params, err)
	}
}

func TestNoAuthConnectionFormAllowsBlankSecret(t *testing.T) {
	form := newConnectionForm(providerNode{ID: "public-node", AuthMode: "none"})
	for index, field := range form.fields {
		if field.key == "name" {
			form.inputs[index].SetValue("public")
		}
	}
	if _, err := form.Params(); err != nil {
		t.Fatalf("no-auth connection should not require a credential secret: %v", err)
	}
}

func TestStaticAuthConnectionFormRequiresSecret(t *testing.T) {
	form := newConnectionForm(providerNode{ID: "static-node", AuthMode: "api_key"})
	for index, field := range form.fields {
		if field.key == "name" {
			form.inputs[index].SetValue("personal")
		}
	}
	if _, err := form.Params(); err == nil {
		t.Fatal("static credential form should reject an empty secret")
	}
}

func TestDashboardRendersDistinctLazyGitStyleFramesAndAltScreen(t *testing.T) {
	for _, width := range []int{140, 100, 70} {
		model := newApp("/tmp/gobroom.sock")
		model.width, model.height = width, 40
		model.activePanel = int(dashboardSystem)
		model.status = "ready"
		model.resize()
		view := model.View()
		if !view.AltScreen {
			t.Fatalf("width %d: view did not request the alternate screen", width)
		}
		content := ansi.Strip(view.Content)
		if !strings.Contains(content, "[1] Providers") || !strings.Contains(content, "[2] Models") || !strings.Contains(content, "[3] Requests") || !strings.Contains(content, "[4] System") {
			t.Fatalf("width %d: dashboard panes are not independently titled:\n%s", width, view.Content)
		}
		if width == 140 && (!strings.Contains(view.Content, "Discovered") || !strings.Contains(view.Content, "Physical") || !strings.Contains(view.Content, "Combos")) {
			t.Fatalf("wide layout omitted model tabs:\n%s", view.Content)
		}
		if got := lipgloss.Width(view.Content); got > width {
			t.Fatalf("width %d: rendered view is %d cells wide", width, got)
		}
		if got := lipgloss.Height(view.Content); got > 40 {
			t.Fatalf("height 40: rendered view is %d rows tall", got)
		}
	}
}

func TestHLChangesPaneAndJKMovesWithinItWithoutActivatingAnotherPane(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.width, model.height = 140, 40
	model.activePanel = int(dashboardConnections)
	model.activeTabs[dashboardConnections] = 1
	model.resize()
	model.setPaneItems(model.activeContextIndex(), []entry{
		{key: "conn-a", title: "first"},
		{key: "conn-b", title: "second"},
	})
	_, _ = model.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	if model.activePanel != int(dashboardConnections) {
		t.Fatal("j changed the focused pane instead of moving within it")
	}
	if selected := model.selectedEntry(); selected == nil || selected.key != "conn-b" {
		t.Fatalf("j selection = %#v, want second row", selected)
	}
	_, cmd := model.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	if cmd != nil || model.activePanel != int(dashboardModels) {
		t.Fatal("l should focus the next independent dashboard block without fetching it")
	}
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.focus != focusMain {
		t.Fatal("enter should focus the inspector, not activate a dashboard pane")
	}
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.focus != focusMain {
		t.Fatal("enter in the main context must not pop back to its parent")
	}
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if model.focus != focusDashboard {
		t.Fatal("esc should return to the parent block")
	}
}

func TestLazyGitBlockNavigationWrapsAndDoesNotEscapeMainContext(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.width, model.height = 140, 40
	model.resize()
	model.activePanel = 0
	_, _ = model.Update(tea.KeyPressMsg{Code: 'h', Text: "h"})
	if model.activePanel != len(dashboardPanes)-1 {
		t.Fatalf("h from first block selected %d, want wrapped last block", model.activePanel)
	}
	_, _ = model.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	if model.activePanel != 0 {
		t.Fatalf("l from last block selected %d, want wrapped first block", model.activePanel)
	}
	_, _ = model.Update(tea.KeyPressMsg{Code: '0', Text: "0"})
	if model.focus != focusMain {
		t.Fatal("0 did not focus the main context")
	}
	_, _ = model.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	if model.activePanel != 0 || model.focus != focusMain {
		t.Fatal("side-block navigation leaked into the main context")
	}
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if model.focus != focusDashboard {
		t.Fatal("Esc did not pop back to the side context")
	}
}

func TestScreenModesFollowNormalHalfFullProgression(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.width, model.height = 140, 40
	model.resize()
	model.screenMode = 1
	half := model.View().Content
	if !strings.Contains(half, "[1] Providers") || !strings.Contains(half, "[0] Main") {
		t.Fatalf("half mode must retain active side and main contexts:\n%s", half)
	}
	model.screenMode = 2
	fullSide := model.View().Content
	if !strings.Contains(fullSide, "[1] Providers") || strings.Contains(fullSide, "[2] Models") {
		t.Fatalf("full side mode must show only the active block:\n%s", fullSide)
	}
	model.focus = focusMain
	fullMain := model.View().Content
	if !strings.Contains(fullMain, "[0] Main") || strings.Contains(fullMain, "[2] Providers") {
		t.Fatalf("full main mode must show only the main context:\n%s", fullMain)
	}
}

func TestModelsOwnMostSideHeightAndEnterOpensMainWorkspace(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.width, model.height = 140, 40
	model.activePanel = int(dashboardModels)
	model.activeTabs[dashboardModels] = physicalTab
	model.resize()
	heights := model.dashboardFrameHeights(33)
	for index, height := range heights {
		if index != int(dashboardModels) && heights[dashboardModels] <= height {
			t.Fatalf("Models height=%d must exceed block %d height=%d", heights[dashboardModels], index, height)
		}
	}
	model.setPaneItems(model.activeContextIndex(), []entry{{
		key: "qwen", title: "qwen", modelRef: "qwen", modelKind: "physical",
		payload: physicalModel{Name: "qwen", Policy: strategySpec{Ref: kernel.StrategyRef("ordered-fallback", 1)}, Enabled: true},
	}})
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.focus != focusMain || model.mode != modeBrowse || model.form != nil || model.workspace == nil || model.workspace.physical == nil {
		t.Fatalf("Enter did not open the Physical main workspace: focus=%v mode=%v workspace=%#v", model.focus, model.mode, model.workspace)
	}
}

func TestSpaceSelectsWithinContextAndComboTabComposesSelectedPhysicalModels(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.width, model.height = 140, 40
	model.activePanel = int(dashboardModels)
	model.activeTabs[dashboardModels] = physicalTab
	model.resize()
	model.setPaneItems(model.activeContextIndex(), []entry{
		{key: "qwen-3.7-max", title: "qwen-3.7-max", modelRef: "qwen-3.7-max", modelKind: "physical", payload: physicalModel{Name: "qwen-3.7-max", Enabled: true}},
		{key: "deepseek-v4", title: "deepseek-v4", modelRef: "deepseek-v4", modelKind: "physical", payload: physicalModel{Name: "deepseek-v4", Enabled: true}},
	})
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	if model.selectedCount() != 1 {
		t.Fatalf("Space selected %d rows, want 1", model.selectedCount())
	}
	_, _ = model.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
	if model.mode != modeForm || model.form == nil {
		t.Fatal("c should open a model-composition editor from selected model entities")
	}
	if width := model.form.inputs[0].Width(); width < 20 {
		t.Fatalf("family name input width = %d; want a pane-width editor", width)
	}
	if got, want := model.form.memberLabels(), []string{"physical:qwen-3.7-max"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("preselected model members = %q, want %q", got, want)
	}
}

func TestComboWorkspaceFiltersViaSourcePrefixButShowsOneCanonicalPhysicalRow(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.width, model.height = 140, 40
	model.activePanel = int(dashboardModels)
	model.activeTabs[dashboardModels] = comboTab
	model.providers = []providerNode{{ID: "node-orca", Name: "Orca", Prefix: "orca"}, {ID: "node-openrouter", Name: "OpenRouter", Prefix: "openrouter"}}
	model.raw = map[sectionID]json.RawMessage{
		sectionDiscovered: json.RawMessage(`[
{"id":"route-orca","providerNodeId":"node-orca","providerPrefix":"orca","kind":"discovered","externalId":"deepseek-v4-flash-free","displayName":"DeepSeek Free"},
{"id":"route-openrouter","providerNodeId":"node-openrouter","providerPrefix":"openrouter","kind":"discovered","externalId":"deepseek-v4-flash-0731:free","displayName":"DeepSeek Free"},
{"id":"route-other","providerNodeId":"node-openrouter","providerPrefix":"openrouter","kind":"discovered","externalId":"qwen-3.8-max","displayName":"Qwen"}]`),
		sectionPhysical: json.RawMessage(`[
{"name":"deepseek-v4-flash","sources":[{"routeId":"route-orca"},{"routeId":"route-openrouter"}],"policy":{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1}},"enabled":true},
{"name":"qwen-3.8-max","sources":[{"routeId":"route-other"}],"policy":{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1}},"enabled":true}]`),
		sectionComboModels: json.RawMessage(`[{"name":"junior","members":[],"strategy":{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1}},"enabled":true}]`),
	}
	model.setPaneItems(model.activeContextIndex(), []entry{{key: "junior", title: "junior", payload: comboModel{Name: "junior", Enabled: true}}})
	_, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd != nil || model.workspace == nil || model.workspace.combo == nil {
		t.Fatal("opening local Combo workspace should not issue a daemon request")
	}
	model.workspace.candidates.SetFilterText("orca/")
	model.workspace.candidates.SetFilterState(list.FilterApplied)
	visible := model.workspace.candidates.VisibleItems()
	if len(visible) != 1 {
		t.Fatalf("prefix filter produced %d candidate rows, want one canonical Physical row", len(visible))
	}
	item, ok := visible[0].(entry)
	if !ok || item.title != "deepseek-v4-flash" || item.modelKind != "physical" {
		t.Fatalf("prefix match should display the canonical Physical identity, got %#v", visible[0])
	}
	if !strings.Contains(item.detail, "orca/deepseek-v4-flash-free") {
		t.Fatalf("inspector should retain the source route that matched the query: %s", item.detail)
	}
}

func TestComboWorkspacePreservesOrderAndSupportsExplicitMemberReorder(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.width, model.height = 140, 40
	model.activePanel = int(dashboardModels)
	model.activeTabs[dashboardModels] = comboTab
	model.raw = map[sectionID]json.RawMessage{
		sectionDiscovered: json.RawMessage(`[]`),
		sectionPhysical: json.RawMessage(`[
{"name":"alpha","sources":[],"policy":{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1}},"enabled":true},
{"name":"omega","sources":[],"policy":{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1}},"enabled":true},
{"name":"tau","sources":[],"policy":{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1}},"enabled":true}]`),
		sectionComboModels: json.RawMessage(`[]`),
	}
	original := comboModel{Name: "junior", Members: []modelReference{{Kind: "physical", ID: "omega", Weight: 3}, {Kind: "physical", ID: "alpha", Weight: 1}}, Strategy: strategySpec{Ref: kernel.StrategyRef("weighted-fallback", 1)}, Enabled: true}
	model.raw[sectionComboModels], _ = json.Marshal([]comboModel{original})
	model.setPaneItems(model.activeContextIndex(), []entry{{key: "junior", title: "junior", modelRef: "junior", modelKind: "combo", payload: original}})
	_, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd != nil || model.workspace == nil || model.workspace.combo == nil {
		t.Fatal("opening local Combo workspace unexpectedly issued a daemon request")
	}
	w := model.workspace
	if got := w.combo.Members; !equalModelReferences(got, original.Members) {
		t.Fatalf("opening picker changed existing order: got %#v want %#v", got, original.Members)
	}
	w.rows.SetFilterText("omega")
	w.rows.SetFilterState(list.FilterApplied)
	w.candidates.SetFilterState(list.Unfiltered)
	w.candidates.SetFilterText("")
	// Add tau; additions append in explicit selection order.
	w.column = 1
	w.candidates.Select(2)
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	want := []modelReference{{Kind: "physical", ID: "omega", Weight: 3}, {Kind: "physical", ID: "alpha", Weight: 1}, {Kind: "physical", ID: "tau", Weight: 1}}
	if got := w.combo.Members; !equalModelReferences(got, want) {
		t.Fatalf("new member did not append: got %#v want %#v", got, want)
	}
	if w.rows.FilterInput.Value() != "omega" || w.rows.FilterState() != list.FilterApplied {
		t.Fatalf("editing candidates reset independent member-pane filter: query=%q state=%v", w.rows.FilterInput.Value(), w.rows.FilterState())
	}
	if selected, ok := w.rows.SelectedItem().(entry); !ok || selected.modelRef != "omega" {
		t.Fatalf("editing candidates moved workspace member cursor: %#v", w.rows.SelectedItem())
	}
	w.column = 0
	w.rows.Select(0)
	_, _ = model.Update(tea.KeyPressMsg{Code: '+', Text: "+"})
	want[0].Weight = 4
	if got := w.combo.Members; !equalModelReferences(got, want) {
		t.Fatalf("typed member weight edit got %#v want %#v", got, want)
	}
	w.rows.SetFilterState(list.Unfiltered)
	w.rows.SetFilterText("")
	// Candidate rows sort alphabetically, while the separate member pane owns
	// execution order. Explicit J moves alpha after tau.
	w.column = 0
	w.rows.Select(1)
	_, _ = model.Update(tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl})
	want = []modelReference{{Kind: "physical", ID: "omega", Weight: 4}, {Kind: "physical", ID: "tau", Weight: 1}, {Kind: "physical", ID: "alpha", Weight: 1}}
	if got := w.combo.Members; !equalModelReferences(got, want) {
		t.Fatalf("explicit member reorder got %#v want %#v", got, want)
	}
	w.candidates.SetFilterText("omega")
	w.candidates.SetFilterState(list.FilterApplied)
	if got := w.combo.Members; !equalModelReferences(got, want) {
		t.Fatalf("filtering changed ordered Combo membership: got %#v want %#v", got, want)
	}
	// Removing the focused selected member removes only that item.
	w.candidates.SetFilterState(list.Unfiltered)
	w.column = 0
	w.rows.Select(1) // tau in the ordered member list
	_, _ = model.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
	want = []modelReference{{Kind: "physical", ID: "omega", Weight: 4}, {Kind: "physical", ID: "alpha", Weight: 1}}
	if got := w.combo.Members; !equalModelReferences(got, want) {
		t.Fatalf("removing member changed unrelated order: got %#v want %#v", got, want)
	}
	requests := make(chan daemon.IPCRequest, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	socket := t.TempDir() + "/control.sock"
	server := daemon.NewIPCServer(socket, func(_ context.Context, request daemon.IPCRequest) daemon.IPCResponse {
		requests <- request
		return daemon.IPCResponse{ID: request.ID, OK: true, Result: map[string]any{}}
	})
	if err := server.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	model.ipcPath = socket
	_, command := model.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if command == nil {
		t.Fatal("ctrl+s did not submit Combo membership to the daemon")
	}
	_ = command()
	request := <-requests
	if request.Method != "combo_models.upsert" {
		t.Fatalf("save method = %q, want combo_models.upsert", request.Method)
	}
	encoded, err := json.Marshal(request.Params)
	if err != nil {
		t.Fatal(err)
	}
	var saved comboModel
	if err := json.Unmarshal(encoded, &saved); err != nil {
		t.Fatal(err)
	}
	if !equalModelReferences(saved.Members, want) {
		t.Fatalf("saved members=%#v want=%#v", saved.Members, want)
	}
	if saved.Strategy.Ref != kernel.StrategyRef("weighted-fallback", 1) {
		t.Fatalf("strategy primitive was not preserved: %+v", saved.Strategy)
	}
	if len(saved.Strategy.Config) != 0 {
		t.Fatalf("weighted strategy unexpectedly received options: %#v", saved.Strategy.Config)
	}
}

func TestComboWorkspaceUsesIndependentPanesAndLazyGitNavigation(t *testing.T) {
	raw := map[sectionID]json.RawMessage{
		sectionDiscovered: json.RawMessage(`[]`),
		sectionPhysical: json.RawMessage(`[
{"name":"alpha","sources":[],"policy":{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1}},"enabled":true},
{"name":"omega","sources":[],"policy":{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1}},"enabled":true}]`),
		sectionComboModels: json.RawMessage(`[]`),
	}
	value := comboModel{Name: "junior", Members: []modelReference{{Kind: "physical", ID: "omega"}}, Enabled: true}
	raw[sectionComboModels], _ = json.Marshal([]comboModel{value})
	var model *app
	for _, width := range []int{140, 88, 60} {
		model = newApp("/tmp/gobroom.sock")
		model.width, model.height = width, 40
		model.activePanel = int(dashboardModels)
		model.activeTabs[dashboardModels] = comboTab
		model.raw = raw
		model.setPaneItems(model.activeContextIndex(), []entry{{key: "junior", title: "junior", payload: value}})
		if _, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
			t.Fatal("local Combo workspace unexpectedly called daemon")
		}
		view := model.render()
		if !strings.Contains(view, "Candidates") || !strings.Contains(view, "omega") || !strings.Contains(view, "alpha") {
			t.Fatalf("width %d: Combo workspace did not render both independent panes:\n%s", width, view)
		}
		if got := lipgloss.Width(view); got > width {
			t.Fatalf("width %d: Combo editor rendered %d cells", width, got)
		}
	}
	if model.workspace.column != 0 {
		t.Fatalf("member pane should receive sidebar Enter focus, got %d", model.workspace.column)
	}
	_, _ = model.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	if model.workspace.column != 1 {
		t.Fatal("l did not focus candidate pane")
	}
	_, _ = model.Update(tea.KeyPressMsg{Code: 'h', Text: "h"})
	if model.workspace.column != 0 {
		t.Fatal("h did not focus ordered members pane")
	}
	_, _ = model.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	_, _ = model.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	if model.workspace.candidates.Index() != 1 {
		t.Fatalf("j did not move within the focused candidate pane: index=%d", model.workspace.candidates.Index())
	}
	_, _ = model.Update(tea.KeyPressMsg{Code: 'v', Text: "v"})
	if !model.workspace.details {
		t.Fatal("v did not show details for the focused candidate")
	}
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if model.workspace.details || model.focus != focusMain {
		t.Fatal("Esc should close details and preserve workspace context")
	}
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if model.focus != focusDashboard {
		t.Fatal("Esc should return to the sidebar")
	}
}

func TestTUIToggleComboExposurePreservesStrategyAndMemberPolicy(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.activePanel = int(dashboardModels)
	model.activeTabs[dashboardModels] = comboTab
	value := comboModel{
		Name: "junior", Members: []modelReference{{Kind: "physical", ID: "qwen", Weight: 3}},
		Strategy: strategySpec{Ref: kernel.StrategyRef("round-robin-fallback", 1), Config: map[string]any{"stickyLimit": 2}}, Enabled: true,
	}
	model.setPaneItems(model.activeContextIndex(), []entry{{key: "junior", title: "junior", modelRef: "junior", modelKind: "combo", payload: value}})
	requests := make(chan daemon.IPCRequest, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	socket := t.TempDir() + "/control.sock"
	server := daemon.NewIPCServer(socket, func(_ context.Context, request daemon.IPCRequest) daemon.IPCResponse {
		requests <- request
		return daemon.IPCResponse{ID: request.ID, OK: true, Result: map[string]any{}}
	})
	if err := server.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	model.ipcPath = socket
	command := model.toggleExposure()
	if command == nil {
		t.Fatal("Combo exposure action did not call daemon")
	}
	_ = command()
	request := <-requests
	if request.Method != "combo_models.upsert" || request.Params["discoverable"] != true {
		t.Fatalf("exposure request=%#v", request)
	}
	encoded, err := json.Marshal(request.Params)
	if err != nil {
		t.Fatal(err)
	}
	var saved comboModel
	if err := json.Unmarshal(encoded, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Strategy.Ref != value.Strategy.Ref {
		t.Fatalf("strategy was lost: %+v", saved.Strategy)
	}
	if saved.Strategy.Config["stickyLimit"] != float64(2) {
		t.Fatalf("strategy options were lost: %#v", saved.Strategy.Config)
	}
	if len(saved.Members) != 1 || saved.Members[0].Weight != 3 {
		t.Fatalf("member edge options were lost: %#v", saved.Members)
	}
}

func TestComboEditorSaveAndExposureReachOpenAIModelsProjection(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/combo-flow.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, name := range []string{"glm-5.3", "qwen-3.7-max"} {
		if err := db.UpsertPhysicalModel(store.PhysicalModel{Name: name, Policy: store.StrategySpec{Ref: kernel.StrategyRef("ordered-fallback", 1)}, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	initial := store.ComboModel{Name: "junior", Members: []store.ModelReference{{Kind: store.PhysicalReference, ID: "qwen-3.7-max", Weight: 3}}, Strategy: store.StrategySpec{Ref: kernel.StrategyRef("weighted-fallback", 1)}, Enabled: true}
	if err := db.UpsertComboModel(initial); err != nil {
		t.Fatal(err)
	}
	server := api.NewServer(db)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	requests := make(chan daemon.IPCRequest, 4)
	socket := t.TempDir() + "/control.sock"
	ipc := daemon.NewIPCServer(socket, func(_ context.Context, request daemon.IPCRequest) daemon.IPCResponse {
		requests <- request
		if request.Method != "combo_models.upsert" {
			return daemon.IPCResponse{ID: request.ID, OK: false, Error: "unexpected method " + request.Method}
		}
		data, err := json.Marshal(request.Params)
		if err != nil {
			return daemon.IPCResponse{ID: request.ID, OK: false, Error: err.Error()}
		}
		var combo store.ComboModel
		if err := json.Unmarshal(data, &combo); err != nil {
			return daemon.IPCResponse{ID: request.ID, OK: false, Error: err.Error()}
		}
		if err := db.UpsertComboModel(combo); err != nil {
			return daemon.IPCResponse{ID: request.ID, OK: false, Error: err.Error()}
		}
		if _, err := server.Control().Reload(); err != nil {
			return daemon.IPCResponse{ID: request.ID, OK: false, Error: err.Error()}
		}
		return daemon.IPCResponse{ID: request.ID, OK: true, Result: combo}
	})
	if err := ipc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer ipc.Close()

	model := newApp(socket)
	model.width, model.height = 120, 40
	model.activePanel = int(dashboardModels)
	model.activeTabs[dashboardModels] = comboTab
	model.raw = map[sectionID]json.RawMessage{
		sectionDiscovered:  json.RawMessage(`[]`),
		sectionPhysical:    json.RawMessage(`[ {"name":"glm-5.3","sources":[],"policy":{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1}},"enabled":true}, {"name":"qwen-3.7-max","sources":[],"policy":{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1}},"enabled":true} ]`),
		sectionComboModels: json.RawMessage(`[{"name":"junior","members":[{"kind":"physical","id":"qwen-3.7-max","weight":3}],"strategy":{"ref":{"kind":"strategy","id":"weighted-fallback","contractVersion":1}},"enabled":true}]`),
	}
	model.setPaneItems(model.activeContextIndex(), []entry{{key: "junior", title: "junior", modelRef: "junior", modelKind: "combo", payload: comboModel{Name: "junior", Members: []modelReference{{Kind: "physical", ID: "qwen-3.7-max", Weight: 3}}, Strategy: strategySpec{Ref: kernel.StrategyRef("weighted-fallback", 1)}, Enabled: true}}})
	updated, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(*app)
	if cmd != nil || model.mode != modeBrowse || model.workspace == nil {
		t.Fatal("opening Combo editor unexpectedly called daemon")
	}
	model.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	model.workspace.candidates.Select(0) // glm-5.3, displayed once as a canonical candidate
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	_, save := model.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if save == nil {
		t.Fatal("Combo editor did not submit its ordered member graph")
	}
	updated, _ = model.Update(save())
	model = updated.(*app)
	firstRequest := <-requests
	if firstRequest.Params["discoverable"] != false {
		t.Fatalf("saving membership unexpectedly exposed Combo: %#v", firstRequest.Params)
	}
	saved, err := db.ComboModel("junior")
	qwen, qwenErr := db.PhysicalModel("qwen-3.7-max")
	glm, glmErr := db.PhysicalModel("glm-5.3")
	if err != nil || qwenErr != nil || glmErr != nil || len(saved.Members) != 2 || saved.Members[0].ID != qwen.ID || saved.Members[1].ID != glm.ID || saved.Members[0].Weight != 3 || saved.Members[1].Weight != 1 {
		t.Fatalf("saved ordered Combo=%#v err=%v", saved, err)
	}
	var savedTUI comboModel
	savedJSON, _ := json.Marshal(saved)
	if err := json.Unmarshal(savedJSON, &savedTUI); err != nil {
		t.Fatal(err)
	}
	model.setPaneItems(model.activeContextIndex(), []entry{{key: "junior", title: "junior", modelRef: "junior", modelKind: "combo", payload: savedTUI}})
	_, staged := model.Update(tea.KeyPressMsg{Code: 'p', Text: "p"})
	if staged != nil || !model.workspace.dirty {
		t.Fatal("focused Combo exposure should be staged")
	}
	_, expose := model.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if expose == nil {
		t.Fatal("focused Combo exposure did not submit on save")
	}
	updated, _ = model.Update(expose())
	model = updated.(*app)
	secondRequest := <-requests
	if secondRequest.Params["discoverable"] != true {
		t.Fatalf("exposure request did not enable Combo: %#v", secondRequest.Params)
	}
	recorder := httptest.NewRecorder()
	server.HandlerWithOptions(api.HandlerOptions{DataPlane: true}).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /v1/models status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var models struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &models); err != nil {
		t.Fatal(err)
	}
	if len(models.Data) != 1 || models.Data[0]["id"] != "junior" {
		t.Fatalf("exposed Combo projection=%#v, want only junior", models.Data)
	}
}

func TestDiscoveredPhysicalComboOnboardingPublishesThroughModelsAPI(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/onboarding.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	node, err := db.CreateProviderNode(store.CreateProviderNodeInput{Name: "XKiro", Prefix: "xkiro", BaseURL: "https://provider.test/v1", Protocol: "openai_chat"})
	if err != nil {
		t.Fatal(err)
	}
	routes := []discoveredRoute{
		{ID: "route-xkiro", ProviderNodeID: node.ID, ProviderPrefix: node.Prefix, Kind: "discovered", ExternalID: "qwen/qwen3.7-max:free", DisplayName: "Qwen"},
		{ID: "route-ocg", ProviderNodeID: node.ID, ProviderPrefix: node.Prefix, Kind: "discovered", ExternalID: "qwen3.7-max", DisplayName: "Qwen"},
	}
	for _, route := range routes {
		if err := db.UpsertCatalogModel(store.UpsertCatalogModelInput{ID: route.ID, ProviderNodeID: node.ID, Kind: route.Kind, ExternalID: route.ExternalID, DisplayName: route.DisplayName}); err != nil {
			t.Fatal(err)
		}
	}
	apiServer := api.NewServer(db)
	requests := make(chan daemon.IPCRequest, 6)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	socket := t.TempDir() + "/control.sock"
	ipc := daemon.NewIPCServer(socket, func(_ context.Context, request daemon.IPCRequest) daemon.IPCResponse {
		requests <- request
		data, err := json.Marshal(request.Params)
		if err != nil {
			return daemon.IPCResponse{ID: request.ID, OK: false, Error: err.Error()}
		}
		switch request.Method {
		case "physical_models.upsert":
			var value store.PhysicalModel
			if err := json.Unmarshal(data, &value); err != nil {
				return daemon.IPCResponse{ID: request.ID, OK: false, Error: err.Error()}
			}
			if err := db.UpsertPhysicalModel(value); err != nil {
				return daemon.IPCResponse{ID: request.ID, OK: false, Error: err.Error()}
			}
			if _, err := apiServer.Control().Reload(); err != nil {
				return daemon.IPCResponse{ID: request.ID, OK: false, Error: err.Error()}
			}
			return daemon.IPCResponse{ID: request.ID, OK: true, Result: value}
		case "combo_models.upsert":
			var value store.ComboModel
			if err := json.Unmarshal(data, &value); err != nil {
				return daemon.IPCResponse{ID: request.ID, OK: false, Error: err.Error()}
			}
			if err := db.UpsertComboModel(value); err != nil {
				return daemon.IPCResponse{ID: request.ID, OK: false, Error: err.Error()}
			}
			if _, err := apiServer.Control().Reload(); err != nil {
				return daemon.IPCResponse{ID: request.ID, OK: false, Error: err.Error()}
			}
			return daemon.IPCResponse{ID: request.ID, OK: true, Result: value}
		default:
			return daemon.IPCResponse{ID: request.ID, OK: false, Error: "unexpected method " + request.Method}
		}
	})
	if err := ipc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer ipc.Close()

	model := newApp(socket)
	model.width, model.height = 120, 40
	model.activePanel = int(dashboardModels)
	model.activeTabs[dashboardModels] = discoveredTab
	rawRoutes, err := json.Marshal(routes)
	if err != nil {
		t.Fatal(err)
	}
	model.raw = map[sectionID]json.RawMessage{sectionDiscovered: rawRoutes, sectionPhysical: json.RawMessage(`[]`), sectionComboModels: json.RawMessage(`[]`)}
	model.setPaneItems(model.activeContextIndex(), []entry{{key: routes[0].ID, title: "xkiro/" + routes[0].ExternalID, payload: routes[0]}})
	_, _ = model.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
	if model.form == nil || model.form.method != "physical_models.upsert" || len(model.form.typedSources) != 2 {
		t.Fatalf("Discovered→Physical review did not preload equivalent routes: %#v", model.form)
	}
	model.form.inputs[0].SetValue("qwen-3.7-max")
	_, savePhysical := model.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if savePhysical == nil {
		t.Fatal("Physical review did not submit")
	}
	updated, _ := model.Update(savePhysical())
	model = updated.(*app)
	if request := <-requests; request.Method != "physical_models.upsert" {
		t.Fatalf("first onboarding request=%q, want Physical save", request.Method)
	}
	physical, err := db.PhysicalModel("qwen-3.7-max")
	if err != nil || !physical.Enabled || len(physical.Sources) != 2 {
		t.Fatalf("saved Physical=%#v err=%v", physical, err)
	}

	model.activeTabs[dashboardModels] = physicalTab
	model.setPaneItems(model.activeContextIndex(), []entry{{key: physical.Name, title: physical.Name, modelRef: physical.Name, modelKind: "physical", payload: physicalModel{Name: physical.Name, Policy: strategySpec{Ref: physical.Policy.Ref, Config: physical.Policy.Config}, Sources: []routeReference{{RouteID: routes[0].ID}, {RouteID: routes[1].ID}}, Enabled: true}}})
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	_, _ = model.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
	if model.form == nil || model.form.method != "combo_models.upsert" || len(model.form.typedMembers) != 1 || model.form.typedMembers[0].ID != physical.Name {
		t.Fatalf("Physical→Combo did not preselect the model: %#v", model.form)
	}
	model.form.inputs[0].SetValue("junior")
	_, saveCombo := model.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if saveCombo == nil {
		t.Fatal("Combo editor did not submit")
	}
	updated, _ = model.Update(saveCombo())
	model = updated.(*app)
	if request := <-requests; request.Method != "combo_models.upsert" || request.Params["discoverable"] != false {
		t.Fatalf("Combo creation should remain private until explicit exposure: %#v", request)
	}
	combo, err := db.ComboModel("junior")
	if err != nil || !combo.Enabled || combo.Discoverable || len(combo.Members) != 1 || combo.Members[0].ID != physical.ID {
		t.Fatalf("saved private Combo=%#v err=%v", combo, err)
	}

	model.activeTabs[dashboardModels] = comboTab
	var comboTUI comboModel
	comboData, _ := json.Marshal(combo)
	if err := json.Unmarshal(comboData, &comboTUI); err != nil {
		t.Fatal(err)
	}
	model.setPaneItems(model.activeContextIndex(), []entry{{key: combo.Name, title: combo.Name, modelRef: combo.Name, modelKind: "combo", payload: comboTUI}})
	_, expose := model.Update(tea.KeyPressMsg{Code: 'p', Text: "p"})
	if expose == nil {
		t.Fatal("Combo exposure key did not submit")
	}
	updated, _ = model.Update(expose())
	model = updated.(*app)
	if request := <-requests; request.Method != "combo_models.upsert" || request.Params["discoverable"] != true {
		t.Fatalf("explicit exposure request=%#v", request)
	}
	recorder := httptest.NewRecorder()
	apiServer.HandlerWithOptions(api.HandlerOptions{DataPlane: true}).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /v1/models status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var published struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &published); err != nil {
		t.Fatal(err)
	}
	if len(published.Data) != 1 || published.Data[0]["id"] != "junior" {
		t.Fatalf("joined onboarding published=%#v, want only junior", published.Data)
	}
}

func TestConnectionModelListToPublicComboOnboardingEndToEnd(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if strings.HasSuffix(request.URL.Path, "/chat/completions") {
			var body struct {
				Model  string `json:"model"`
				Stream bool   `json:"stream"`
			}
			if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
				t.Errorf("decode upstream chat request: %v", err)
				http.Error(writer, "bad request", http.StatusBadRequest)
				return
			}
			wantKey := map[string]string{"qwen/qwen3.7-max:free": "Bearer xkiro-test-key", "qwen3.7-max": "Bearer ocg-test-key"}[body.Model]
			if wantKey == "" || request.Header.Get("Authorization") != wantKey {
				t.Errorf("upstream chat model/credential mismatch: model=%q authorization=%q", body.Model, request.Header.Get("Authorization"))
				http.Error(writer, "unexpected model or credential", http.StatusUnauthorized)
				return
			}
			if body.Stream {
				writer.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(writer, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"streamed answer\"},\"finish_reason\":null}]}\n\ndata: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
				return
			}
			writer.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(writer, `{"id":"fixture","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"json answer"},"finish_reason":"stop"}]}`)
			return
		}
		var models string
		switch request.URL.Path {
		case "/xkiro/v1/models":
			if request.Header.Get("Authorization") != "Bearer xkiro-test-key" {
				t.Errorf("xkiro model-list credential=%q", request.Header.Get("Authorization"))
			}
			models = `{"data":[{"id":"qwen/qwen3.7-max:free"}]}`
		case "/ocg/v1/models":
			if request.Header.Get("Authorization") != "Bearer ocg-test-key" {
				t.Errorf("ocg model-list credential=%q", request.Header.Get("Authorization"))
			}
			models = `{"data":[{"id":"qwen3.7-max"}]}`
		default:
			t.Errorf("unexpected model-list path %q", request.URL.Path)
			http.NotFound(writer, request)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, models)
	}))
	defer upstream.Close()

	db, err := store.Open(t.TempDir() + "/complete-onboarding.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var nodes []store.ProviderNode
	var connections []store.ConnectionRecord
	runtimeRegistry, err := provider.NewRuntimeRegistry()
	if err != nil {
		t.Fatal(err)
	}
	bindings, err := runtimeRegistry.BuildBindings()
	if err != nil {
		t.Fatal(err)
	}
	discoveryService := discovery.Service{Store: db, Client: upstream.Client(), Bindings: bindings,
		AcquireCredential: func(ctx context.Context, route kernel.Route, scope kernel.CredentialLeaseScope) (*kernel.CredentialLease, error) {
			credential, ok := db.ConnectionCredentialByID(route.CredentialID)
			if !ok || credential.Type != "api_key" || credential.OperationalGeneration() != route.HealthGeneration.Connection {
				return nil, fmt.Errorf("fixture API-key binding is unavailable")
			}
			binding, err := db.ConnectionCredentialBinding(ctx, route.CredentialID)
			if err != nil {
				return nil, err
			}
			return kernel.NewCredentialLease(scope, kernel.Credential{Generation: credential.Revision, ConnectionID: credential.ID, Type: credential.Type, Secret: credential.Secret}, time.Now().Add(time.Minute), func(ctx context.Context) error {
				live, err := db.ConnectionCredentialBinding(ctx, route.CredentialID)
				if err != nil || live != binding {
					return fmt.Errorf("fixture credential was changed")
				}
				return nil
			}, nil)
		}}
	extensionSnapshot, err := runtimeRegistry.FreezeCatalog()
	if err != nil {
		t.Fatal(err)
	}
	strategyCatalog, err := kernel.NewStrategyCatalog(extensionSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	apiServer := api.NewServerWithRuntimeBindings(db, bindings, strategyCatalog)
	apiServer.SetExecutor(func(ctx context.Context, request normalize.Request, writer http.ResponseWriter) error {
		engine, err := kernel.New(apiServer.Control().Snapshot(), kernel.AlwaysOpenGate{}, 8)
		if err != nil {
			return err
		}
		defer engine.Close()
		for _, binding := range bindings {
			engine.Adapters[binding.AdapterID] = binding.Adapter
		}
		engine.AcquireCredential = func(ctx context.Context, route kernel.Route) (*kernel.CredentialLease, error) {
			return discoveryService.AcquireCredential(ctx, route, kernel.CredentialLeaseScopeForRoute(route))
		}
		return engine.Execute(ctx, request, kernel.Credential{}, writer)
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	socket := t.TempDir() + "/complete-onboarding.sock"
	ipc := daemon.NewIPCServer(socket, func(ctx context.Context, request daemon.IPCRequest) daemon.IPCResponse {
		fail := func(err error) daemon.IPCResponse {
			return daemon.IPCResponse{ID: request.ID, OK: false, Error: err.Error()}
		}
		success := func(value any) daemon.IPCResponse {
			return daemon.IPCResponse{ID: request.ID, OK: true, Result: value}
		}
		var input struct {
			NodeID           string   `json:"nodeId"`
			ConnectionID     string   `json:"connectionId"`
			ModelIDs         []string `json:"modelIds"`
			EntitlementsOnly bool     `json:"entitlementsOnly"`
		}
		encoded, marshalErr := json.Marshal(request.Params)
		if marshalErr != nil {
			return fail(marshalErr)
		}
		if err := json.Unmarshal(encoded, &input); err != nil {
			return fail(err)
		}
		switch request.Method {
		case "providers.create":
			var input store.CreateProviderNodeInput
			if err := json.Unmarshal(encoded, &input); err != nil {
				return fail(err)
			}
			item, err := db.CreateProviderNode(input)
			if err != nil {
				return fail(err)
			}
			nodes = append(nodes, item)
			if _, err := apiServer.Control().Reload(); err != nil {
				return fail(err)
			}
			return success(item)
		case "connections.create":
			var input store.CreateConnectionInput
			if err := json.Unmarshal(encoded, &input); err != nil {
				return fail(err)
			}
			item, err := db.CreateConnection(input)
			if err != nil {
				return fail(err)
			}
			connections = append(connections, item)
			if _, err := apiServer.Control().Reload(); err != nil {
				return fail(err)
			}
			return success(item)
		case "connections.test":
			var result discovery.ConnectionTestResult
			var err error
			if input.NodeID == "" {
				node, resolveErr := db.ProviderNodeByConnection(input.ConnectionID)
				if resolveErr != nil {
					return fail(resolveErr)
				}
				input.NodeID = node.ID
			}
			result, err = discoveryService.TestConnection(ctx, input.NodeID, input.ConnectionID)
			if err != nil {
				return fail(err)
			}
			return success(result)
		case "connections.preview_models":
			node, err := db.ProviderNodeByConnection(input.ConnectionID)
			if err != nil {
				return fail(err)
			}
			result, err := discoveryService.PreviewConnectionModels(ctx, node.ID, input.ConnectionID)
			if err != nil {
				return fail(err)
			}
			return success(result)
		case "providers.refresh_models":
			result, err := discoveryService.ImportConnectionModels(ctx, input.NodeID, input.ConnectionID, discovery.ModelImportOptions{ModelIDs: input.ModelIDs, EntitlementsOnly: input.EntitlementsOnly})
			if err != nil {
				return fail(err)
			}
			if _, err := apiServer.Control().Reload(); err != nil {
				return fail(err)
			}
			return success(result)
		case "providers.list":
			result, err := db.ProviderNodes()
			if err != nil {
				return fail(err)
			}
			return success(result)
		case "connections.list":
			result, err := db.Connections("")
			if err != nil {
				return fail(err)
			}
			return success(result)
		case "models.list":
			result, err := db.Models()
			if err != nil {
				return fail(err)
			}
			return success(result)
		case "discovered_models.list":
			result, err := db.DiscoveredRoutes("")
			if err != nil {
				return fail(err)
			}
			return success(result)
		case "physical_models.list":
			result, err := db.PhysicalModels()
			if err != nil {
				return fail(err)
			}
			return success(result)
		case "physical_models.upsert":
			var value store.PhysicalModel
			if err := json.Unmarshal(encoded, &value); err != nil {
				return fail(err)
			}
			if err := db.UpsertPhysicalModel(value); err != nil {
				return fail(err)
			}
			if _, err := apiServer.Control().Reload(); err != nil {
				return fail(err)
			}
			return success(value)
		case "combo_models.list":
			result, err := db.ComboModels()
			if err != nil {
				return fail(err)
			}
			return success(result)
		case "combo_models.upsert":
			var value store.ComboModel
			if err := json.Unmarshal(encoded, &value); err != nil {
				return fail(err)
			}
			if err := db.UpsertComboModel(value); err != nil {
				return fail(err)
			}
			if _, err := apiServer.Control().Reload(); err != nil {
				return fail(err)
			}
			return success(value)
		default:
			return daemon.IPCResponse{ID: request.ID, OK: false, Error: "unexpected method " + request.Method}
		}
	})
	if err := ipc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer ipc.Close()

	model := newApp(socket)
	model.width, model.height = 120, 40
	model.activePanel = int(dashboardConnections)
	empty := json.RawMessage(`[]`)
	model.raw = map[sectionID]json.RawMessage{sectionProviders: empty, sectionConnections: empty, sectionModels: empty, sectionDiscovered: empty, sectionPhysical: empty, sectionComboModels: empty}
	model.setPaneItems(model.activeContextIndex(), nil)
	run := func(stage string, command tea.Cmd) {
		t.Helper()
		if command == nil {
			t.Fatalf("%s: expected TUI command", stage)
		}
		result := command()
		if action, ok := result.(actionMsg); ok && action.err != nil {
			t.Fatalf("IPC action %s failed: %v", action.method, action.err)
		}
		updated, refresh := model.Update(result)
		model = updated.(*app)
		if refresh == nil {
			return
		}
		switch batch := refresh().(type) {
		case tea.BatchMsg:
			for _, child := range batch {
				message, ok := child().(fetchMsg)
				if !ok {
					t.Fatalf("refresh command returned %T, want fetchMsg", message)
				}
				updated, _ := model.Update(message)
				model = updated.(*app)
			}
		case fetchMsg:
			updated, _ := model.Update(batch)
			model = updated.(*app)
		default:
			t.Fatalf("refresh command returned %T, want batch or fetchMsg", batch)
		}
	}
	typeIntoActiveField := func(value string) {
		t.Helper()
		_, _ = model.Update(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
		_, _ = model.Update(tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl})
		for _, character := range value {
			_, _ = model.Update(tea.KeyPressMsg{Code: character, Text: string(character)})
		}
	}
	for _, item := range []struct{ name, prefix, key string }{
		{"XKiro", "xkiro", "xkiro-test-key"},
		{"OCG", "ocg", "ocg-test-key"},
	} {
		model.activeTabs[dashboardConnections] = 0
		_, createProvider := model.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
		if createProvider != nil || model.form == nil || model.form.method != "providers.create" {
			t.Fatalf("new-provider action did not open editor: mode=%v form=%#v", model.mode, model.form)
		}
		setFormValue(model.form, "name", item.name)
		setFormValue(model.form, "prefix", item.prefix)
		setFormValue(model.form, "baseURL", upstream.URL+"/"+item.prefix+"/v1")
		setFormValue(model.form, "protocol", "openai_chat")
		setFormValue(model.form, "modelsPath", "/models")
		setFormValue(model.form, "authMode", "api_key")
		_, saveProvider := model.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		run(item.prefix+" provider creation", saveProvider)
		providerIndex := -1
		for index, row := range model.active().items {
			if value, ok := row.payload.(providerNode); ok && value.Prefix == item.prefix {
				providerIndex = index
				break
			}
		}
		if providerIndex < 0 {
			t.Fatalf("created provider %q missing from Providers pane: %#v", item.prefix, model.active().items)
		}
		model.active().list.Select(providerIndex)
		_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		_, createConnection := model.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
		if createConnection != nil || model.form == nil || model.form.method != "connections.create" {
			t.Fatalf("selected provider did not open connection form: mode=%v form=%#v", model.mode, model.form)
		}
		setFormValue(model.form, "name", "primary")
		setFormValue(model.form, "credentialType", "api_key")
		setFormValue(model.form, "secret", item.key)
		_, saveConnection := model.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		run(item.prefix+" connection creation", saveConnection)
	}
	model.activeTabs[dashboardConnections] = 1
	model.openProvider = providerNode{} // the accounts of every provider
	model.rebuildDashboardPane(model.activeContextIndex())
	selectConnection := func(prefix string) connection {
		t.Helper()
		var nodeID string
		for _, node := range nodes {
			if node.Prefix == prefix {
				nodeID = node.ID
				break
			}
		}
		for index, row := range model.active().items {
			if value, ok := row.payload.(connection); ok && value.ProviderNodeID == nodeID {
				model.active().list.Select(index)
				return value
			}
		}
		t.Fatalf("connection for provider %q missing from Connections pane: %#v", prefix, model.active().items)
		return connection{}
	}
	for _, prefix := range []string{"xkiro", "ocg"} {
		selectConnection(prefix)
		_, testCommand := model.Update(tea.KeyPressMsg{Code: 't', Text: "t"})
		run(prefix+" connection test", testCommand)
		if !strings.Contains(model.status, "1 models") {
			t.Fatalf("%s connection test was not surfaced: %s", prefix, model.status)
		}
		selectConnection(prefix)
		_, previewCommand := model.Update(tea.KeyPressMsg{Code: 'i', Text: "i"})
		run(prefix+" model preview", previewCommand)
		if model.mode != modeModelImport || len(model.importPreview.Models) != 1 || !model.importSelected[model.importPreview.Models[0].ID] {
			t.Fatalf("%s model preview did not open with its exact ID selected: %#v", prefix, model.importPreview)
		}
		_, importCommand := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		run(prefix+" model import", importCommand)
		if model.mode != modeBrowse {
			t.Fatalf("%s import did not return to browse mode: %v", prefix, model.mode)
		}
	}

	model.activePanel = int(dashboardModels)
	model.activeTabs[dashboardModels] = discoveredTab
	model.active().list.Select(0)
	_, group := model.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
	if group != nil || model.form == nil || model.form.method != "physical_models.upsert" || len(model.form.typedSources) != 2 {
		method, sourceCount := "", 0
		if model.form != nil {
			method, sourceCount = model.form.method, len(model.form.typedSources)
		}
		t.Fatalf("imported provider variants did not become one Physical review: method=%q sources=%d status=%q", method, sourceCount, model.status)
	}
	typeIntoActiveField("qwen-3.7-max")
	_, savePhysical := model.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	run("Physical save", savePhysical)
	physical, err := db.PhysicalModel("qwen-3.7-max")
	if err != nil || len(physical.Sources) != 2 {
		t.Fatalf("persisted imported Physical=%#v err=%v", physical, err)
	}

	model.activeTabs[dashboardModels] = physicalTab
	if len(model.active().items) != 1 || model.active().items[0].modelRef != physical.Name {
		t.Fatalf("saved Physical was not present in its pane: %#v", model.active().items)
	}
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	_, _ = model.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
	if model.form == nil || len(model.form.typedMembers) != 1 || model.form.typedMembers[0].ID != physical.Name {
		t.Fatalf("Combo form did not preselect imported Physical: %#v", model.form)
	}
	typeIntoActiveField("junior")
	_, saveCombo := model.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	run("Combo save", saveCombo)
	model.activeTabs[dashboardModels] = comboTab
	if len(model.active().items) != 1 || model.active().items[0].modelRef != "junior" {
		t.Fatalf("saved Combo was not present in its pane: %#v", model.active().items)
	}
	_, expose := model.Update(tea.KeyPressMsg{Code: 'p', Text: "p"})
	run("Combo exposure", expose)
	recorder := httptest.NewRecorder()
	apiServer.HandlerWithOptions(api.HandlerOptions{DataPlane: true}).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /v1/models status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var published struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &published); err != nil {
		t.Fatal(err)
	}
	if len(published.Data) != 1 || published.Data[0]["id"] != "junior" {
		t.Fatalf("full connection onboarding published=%#v, want only junior", published.Data)
	}
	for _, chatCase := range []struct {
		name, body, want string
	}{
		{"JSON", `{"model":"junior","stream":false,"messages":[{"role":"user","content":"hello"}]}`, "json answer"},
		{"SSE", `{"model":"junior","stream":true,"messages":[{"role":"user","content":"hello"}]}`, "streamed answer"},
	} {
		t.Run("public chat "+chatCase.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(chatCase.body))
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			apiServer.HandlerWithOptions(api.HandlerOptions{DataPlane: true}).ServeHTTP(recorder, request)
			if recorder.Code != http.StatusOK {
				t.Fatalf("POST /v1/chat/completions status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			if chatCase.name == "JSON" {
				var response struct {
					Choices []struct {
						Message struct {
							Content string `json:"content"`
						} `json:"message"`
						FinishReason string `json:"finish_reason"`
					} `json:"choices"`
				}
				if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
					t.Fatalf("decode public JSON chat response: %v; body=%s", err, recorder.Body.String())
				}
				if len(response.Choices) != 1 || response.Choices[0].Message.Content != chatCase.want || response.Choices[0].FinishReason != "stop" {
					t.Fatalf("public JSON completion=%#v, want assistant content %q and terminal finish_reason stop", response.Choices, chatCase.want)
				}
				return
			}
			body := recorder.Body.String()
			if !strings.Contains(body, `"content":"`+chatCase.want+`"`) || !strings.Contains(body, `"finish_reason":"stop"`) || strings.Count(body, "data: [DONE]") != 1 {
				t.Fatalf("public SSE response lacks content, terminal finish reason, or exactly one DONE marker: %q", body)
			}
		})
	}
}

func TestSelectedConnectionModelImportReviewsAndSubmitsOnlyCheckedIDs(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.width, model.height = 120, 40
	model.activePanel = int(dashboardConnections)
	model.activeTabs[dashboardConnections] = 1
	model.setPaneItems(model.activeContextIndex(), []entry{{key: "conn-a", title: "account A", payload: connection{ID: "conn-a", ProviderNodeID: "node-a", Name: "account A", Enabled: true}}})
	requests := make(chan daemon.IPCRequest, 8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	socket := t.TempDir() + "/control.sock"
	server := daemon.NewIPCServer(socket, func(_ context.Context, request daemon.IPCRequest) daemon.IPCResponse {
		requests <- request
		if request.Method == "connections.preview_models" {
			return daemon.IPCResponse{ID: request.ID, OK: true, Result: map[string]any{
				"providerNodeId": "node-a", "connectionId": "conn-a", "endpoint": "https://provider.test/v1/models",
				"modelsFound": 3, "previewLimit": 5000, "complete": true,
				"models": []map[string]any{{"id": "model-a", "displayName": "A"}, {"id": "model-b", "displayName": "B"}, {"id": "model-c", "displayName": "C"}},
			}}
		}
		return daemon.IPCResponse{ID: request.ID, OK: true, Result: map[string]any{"models": 2, "available": 3, "complete": true}}
	})
	if err := server.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	model.ipcPath = socket
	updated, previewCommand := model.Update(tea.KeyPressMsg{Code: 'i', Text: "i"})
	model = updated.(*app)
	if previewCommand == nil {
		t.Fatal("i did not request a read-only catalog preview")
	}
	updated, _ = model.Update(previewCommand())
	model = updated.(*app)
	if model.mode != modeModelImport || len(model.importPreview.Models) != 3 || len(model.importSelected) != 3 {
		t.Fatalf("preview did not open selectable import review: mode=%v preview=%#v selected=%#v", model.mode, model.importPreview, model.importSelected)
	}
	if item, ok := model.importPicker.Items()[0].(entry); !ok || !strings.Contains(item.title, "new") {
		t.Fatalf("review rows must visibly distinguish new/already-imported entries: %#v", model.importPicker.Items()[0])
	}
	model.importPicker.Select(1) // deselect model-b, retain the other checked IDs
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	updated, importCommand := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(*app)
	if importCommand == nil {
		t.Fatal("Enter did not import the reviewed selection")
	}
	importResult := importCommand()
	previewRequest := <-requests
	importRequest := <-requests
	if previewRequest.Method != "connections.preview_models" || importRequest.Method != "providers.refresh_models" {
		t.Fatalf("request sequence=%q then %q", previewRequest.Method, importRequest.Method)
	}
	if importRequest.Params["nodeId"] != "node-a" || importRequest.Params["connectionId"] != "conn-a" {
		t.Fatalf("selected connection context lost: %#v", importRequest.Params)
	}
	selectedIDs, ok := importRequest.Params["modelIds"].([]any)
	if !ok || len(selectedIDs) != 2 || selectedIDs[0] != "model-a" || selectedIDs[1] != "model-c" {
		t.Fatalf("import did not submit exact checked upstream IDs: %#v", importRequest.Params["modelIds"])
	}
	updated, refresh := model.Update(importResult)
	model = updated.(*app)
	if refresh == nil {
		t.Fatal("successful model import did not refresh management panes")
	}
	refreshResult := refresh()
	refreshMessage, ok := refreshResult.(tea.BatchMsg)
	if !ok {
		t.Fatalf("model import refresh should batch pane queries, got %T", refreshResult)
	}
	refreshedDiscovered := false
	for _, command := range refreshMessage {
		result, ok := command().(fetchMsg)
		if !ok {
			t.Fatalf("refresh pane command returned %T, want fetchMsg", result)
		}
		if result.section == sectionDiscovered {
			refreshedDiscovered = true
		}
	}
	if !refreshedDiscovered {
		t.Fatal("successful import must refresh Discovered so imported routes immediately enter the Physical workflow")
	}
	for range len(refreshMessage) {
		<-requests
	}
	updated, previewCommand = model.Update(tea.KeyPressMsg{Code: 'i', Text: "i"})
	model = updated.(*app)
	updated, _ = model.Update(previewCommand())
	model = updated.(*app)
	_, _ = model.Update(tea.KeyPressMsg{Code: 'A', Text: "A"})
	updated, entitlementsCommand := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(*app)
	if entitlementsCommand == nil {
		t.Fatal("empty selection should still allow applying account-entitlement evidence")
	}
	_ = entitlementsCommand()
	secondPreview, entitlementApply := <-requests, <-requests
	if secondPreview.Method != "connections.preview_models" {
		t.Fatalf("second review method=%q", secondPreview.Method)
	}
	if entitlementApply.Method != "providers.refresh_models" {
		t.Fatalf("entitlement-only method=%q", entitlementApply.Method)
	}
	modelIDs, ok := entitlementApply.Params["modelIds"].([]any)
	if !ok || len(modelIDs) != 0 {
		t.Fatalf("empty selection should be explicit entitlements-only apply: %#v", entitlementApply.Params["modelIds"])
	}
}

func TestStaticCatalogImportPreselectsOnlyExistingConnectionAssignments(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.width, model.height = 120, 40
	model.activePanel = int(dashboardConnections)
	model.activeTabs[dashboardConnections] = 1
	model.setPaneItems(model.activeContextIndex(), []entry{{key: "conn-a", title: "account A", payload: connection{ID: "conn-a", ProviderNodeID: "node-a", Name: "account A", Enabled: true}}})
	requests := make(chan daemon.IPCRequest, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	socket := t.TempDir() + "/static-catalog.sock"
	server := daemon.NewIPCServer(socket, func(_ context.Context, request daemon.IPCRequest) daemon.IPCResponse {
		requests <- request
		if request.Method == "connections.preview_models" {
			return daemon.IPCResponse{ID: request.ID, OK: true, Result: map[string]any{
				"providerNodeId": "node-a", "connectionId": "conn-a", "endpoint": "static model catalog",
				"evidence": string(provider.ModelCatalogProviderRegistry), "assignedModelIds": []string{"model-a"},
				"modelsFound": 2, "previewLimit": 5000, "complete": true,
				"models": []map[string]any{{"id": "model-a", "displayName": "A"}, {"id": "model-b", "displayName": "B"}},
			}}
		}
		return daemon.IPCResponse{ID: request.ID, OK: true, Result: map[string]any{"models": 2, "available": 0, "catalogModels": 2, "evidence": string(provider.ModelCatalogProviderRegistry), "complete": true}}
	})
	if err := server.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	model.ipcPath = socket
	updated, previewCommand := model.Update(tea.KeyPressMsg{Code: 'i', Text: "i"})
	model = updated.(*app)
	if previewCommand == nil {
		t.Fatal("i did not request the static catalog preview")
	}
	updated, _ = model.Update(previewCommand())
	model = updated.(*app)
	if model.mode != modeModelImport || !model.importSelected["model-a"] || model.importSelected["model-b"] {
		t.Fatalf("static catalog selection was not scoped to prior assignments: selected=%#v preview=%#v", model.importSelected, model.importPreview)
	}
	model.importPicker.Select(1)
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	model = updated.(*app)
	_, importCommand := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if importCommand == nil {
		t.Fatal("Enter did not apply static catalog assignments")
	}
	importResult := importCommand()
	previewRequest := <-requests
	importRequest := <-requests
	selectedIDs, ok := importRequest.Params["modelIds"].([]any)
	if previewRequest.Method != "connections.preview_models" || importRequest.Method != "providers.refresh_models" || !ok || len(selectedIDs) != 2 {
		t.Fatalf("static assignment request sequence=%#v then %#v", previewRequest, importRequest)
	}
	updated, _ = model.Update(importResult)
	model = updated.(*app)
	if !strings.Contains(model.status, "upstream access unverified") {
		t.Fatalf("static catalog assignment was presented as observed availability: %q", model.status)
	}
}

func equalModelReferences(a, b []modelReference) bool {
	if len(a) != len(b) {
		return false
	}
	for index := range a {
		if a[index] != b[index] {
			return false
		}
	}
	return true
}

func TestTypedFormsBindMembersWithoutStringEncodedPersistence(t *testing.T) {
	physical := newPhysicalModelForm([]routeReference{{RouteID: "route-a"}, {RouteID: "route-b"}})
	physical.inputs[0].SetValue("qwen-3.7-max")
	params, err := physical.Params()
	if err != nil {
		t.Fatal(err)
	}
	if sources, ok := params["sources"].([]routeReference); !ok || len(sources) != 2 || sources[1].RouteID != "route-b" {
		t.Fatalf("physical sources are not typed: %#v", params["sources"])
	}
	combo := newComboModelForm([]modelReference{{Kind: "physical", ID: "qwen-3.7-max"}, {Kind: "combo", ID: "free"}})
	combo.inputs[0].SetValue("junior")
	params, err = combo.Params()
	if err != nil {
		t.Fatal(err)
	}
	if members, ok := params["members"].([]modelReference); !ok || len(members) != 2 || members[1].Kind != "combo" {
		t.Fatalf("combo members are not typed: %#v", params["members"])
	}
}

func TestComboEditFormRoundTripsPrimitiveOptionsAndMemberWeight(t *testing.T) {
	value := comboModel{
		Name:         "junior",
		Members:      []modelReference{{Kind: "physical", ID: "qwen", Weight: 4}},
		Strategy:     strategySpec{Ref: kernel.StrategyRef("round-robin-fallback", 1), Config: map[string]any{"stickyLimit": 3}},
		Discoverable: true, Enabled: true,
	}
	selected := entry{payload: value}
	form := newResourceForm(0, &selected, "")
	if form == nil {
		t.Fatal("Combo edit form was not created")
	}
	params, err := form.Params()
	if err != nil {
		t.Fatal(err)
	}
	strategy, ok := params["strategy"].(strategySpec)
	if !ok || strategy.Ref != value.Strategy.Ref || strategy.Config["stickyLimit"] != float64(3) {
		t.Fatalf("strategy primitive/options were not preserved: %#v", params["strategy"])
	}
	members, ok := params["members"].([]modelReference)
	if !ok || len(members) != 1 || members[0].Weight != 4 {
		t.Fatalf("typed member weight was not preserved: %#v", params["members"])
	}
	for index, field := range form.fields {
		if field.key == "strategyOptions" {
			form.inputs[index].SetValue("[")
			if _, err := form.Params(); err == nil {
				t.Fatal("invalid strategy options JSON should be rejected before save")
			}
			return
		}
	}
	t.Fatal("strategy options JSON field is missing from Combo editor")
}

func TestProviderCreateFormLetsDaemonDeriveProtocolDefinition(t *testing.T) {
	form := newResourceForm(int(sectionProviders), nil, "")
	if got := form.providerPreset; got != "openai" || form.inputs[0].Value() != "OpenAI" {
		t.Fatalf("provider form did not start with OpenAI preset: preset=%q name=%q", got, form.inputs[0].Value())
	}
	form.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	if form.providerPreset != "anthropic" || form.inputs[0].Value() != "Anthropic" || form.inputs[2].Value() != "https://api.anthropic.com/v1" {
		t.Fatalf("Ctrl+P did not apply Anthropic preset: preset=%q name=%q url=%q", form.providerPreset, form.inputs[0].Value(), form.inputs[2].Value())
	}
	params, err := form.Params()
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := params["definitionId"]; exists {
		t.Fatalf("provider form should not pin OpenAI definition when protocol is changed: %#v", params)
	}
	if params["protocol"] != "anthropic" {
		t.Fatalf("protocol=%#v", params["protocol"])
	}
	form.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	if form.providerPreset != "custom" || form.inputs[2].Value() != "" {
		t.Fatalf("Ctrl+P did not switch to an empty custom provider form: preset=%q url=%q", form.providerPreset, form.inputs[2].Value())
	}
}

func TestProviderEditFormPreservesExactDefinitionContractVersion(t *testing.T) {
	node := providerNode{ID: "node-v2", Name: "Versioned", Prefix: "versioned", BaseURL: "https://provider.test/v1", Protocol: "openai_chat", DefinitionID: "openai-compatible-chat", DefinitionContractVersion: 2, ModelsPath: "/models", AuthMode: "api_key", Enabled: true}
	form := newResourceForm(int(sectionProviders), &entry{key: node.ID, payload: node}, "")
	params, err := form.Params()
	if err != nil {
		t.Fatal(err)
	}
	if params["definitionId"] != node.DefinitionID || params["definitionContractVersion"] != uint64(2) {
		t.Fatalf("provider edit form did not preserve exact definition ref: %#v", params)
	}
}

func TestComboFormOpensSearchableStrategyCatalogAndAppliesSchemaDefaults(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.width, model.height = 120, 40
	model.strategyCatalog = kernel.StrategyDefinitions()
	model.rebuildStrategyPicker()
	model.form = newComboModelForm(nil)
	model.form.inputs[0].SetValue("junior")
	model.form.focus(1)
	model.mode = modeForm
	updated, _ := model.updateKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(*app)
	if model.mode != modeStrategyPicker {
		t.Fatalf("Enter on strategy field opened mode %v, want strategy picker", model.mode)
	}
	for _, width := range []int{140, 88, 60} {
		model.width = width
		model.resize()
		view := ansi.Strip(model.render())
		if got := lipgloss.Width(view); got > width {
			t.Fatalf("strategy picker width %d rendered %d cells", width, got)
		}
		if !strings.Contains(view, "╭─ Strategy ─") || !strings.Contains(view, "enter select") {
			t.Fatalf("strategy picker omitted catalog/contract panes at width %d:\n%s", width, view)
		}
	}
	model.strategyPicker.SetFilterText("stickyLimit")
	visible := model.strategyPicker.VisibleItems()
	if len(visible) != 1 {
		t.Fatalf("strategy search returned %d rows, want one sticky strategy: %#v", len(visible), visible)
	}
	row, ok := visible[0].(entry)
	if !ok || row.key != "strategy:round-robin-fallback@1" || !strings.Contains(row.detail, "stickyLimit") {
		t.Fatalf("search result lacks canonical strategy/options contract: %#v", visible[0])
	}
	updated, _ = model.updateKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(*app)
	if model.mode != modeForm || model.form.inputs[1].Value() != "round-robin-fallback" || model.form.inputs[2].Value() != `{"stickyLimit":1}` {
		t.Fatalf("strategy choice/defaults not applied: mode=%v strategy=%q options=%q", model.mode, model.form.inputs[1].Value(), model.form.inputs[2].Value())
	}
	params, err := model.form.Params()
	if err != nil {
		t.Fatal(err)
	}
	strategy := params["strategy"].(strategySpec)
	if strategy.Ref != kernel.StrategyRef("round-robin-fallback", 1) || strategy.Config["stickyLimit"] != float64(1) {
		t.Fatalf("selected primitive did not produce validated typed config: %#v", strategy)
	}
}

func TestModelTabsRetainCursorFilterAndSelectionIndependently(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.width, model.height = 120, 40
	model.activePanel = int(dashboardModels)
	model.setPaneItems(model.contextIndex(int(dashboardModels), discoveredTab), []entry{{key: "route-a", title: "g4f/qwen-a"}, {key: "route-b", title: "orca/qwen-b"}})
	model.setPaneItems(model.contextIndex(int(dashboardModels), physicalTab), []entry{{key: "physical-a", title: "qwen-a"}})
	model.activeTabs[dashboardModels] = discoveredTab
	discovered := &model.panels[model.contextIndex(int(dashboardModels), discoveredTab)]
	discovered.list.SetFilterText("g4f/")
	discovered.list.SetFilterState(list.FilterApplied)
	discovered.list.Select(1)
	discovered.selected["route-b"] = true
	_, _ = model.Update(tea.KeyPressMsg{Code: ']', Text: "]"})
	if got := model.active().definition.view; got != "physical" {
		t.Fatalf("tab = %q, want physical", got)
	}
	_, _ = model.Update(tea.KeyPressMsg{Code: '[', Text: "["})
	if model.active().list.FilterInput.Value() != "g4f/" || model.active().list.Index() != 1 || !model.active().selected["route-b"] {
		t.Fatalf("discovered context state was not retained: query=%q index=%d selected=%v", model.active().list.FilterInput.Value(), model.active().list.Index(), model.active().selected)
	}
	if model.panels[model.contextIndex(int(dashboardModels), physicalTab)].selected["route-b"] {
		t.Fatal("selection leaked between separate management tabs")
	}
}

func TestModelWorkspaceUsesTypedViewsAndSeparatesPhysicalMapping(t *testing.T) {
	providers := []providerNode{{ID: "xkiro", Name: "XKiro", Prefix: "xkiro"}, {ID: "ocg", Name: "OCG", Prefix: "ocg"}}
	workspace, err := (modelWorkspaceClient{providers: providers}).Build(
		json.RawMessage(`[{"id":"r1","providerNodeId":"xkiro","providerPrefix":"xkiro","kind":"discovered","externalId":"qwen/qwen3.7-max:free"},{"id":"r2","providerNodeId":"ocg","providerPrefix":"ocg","kind":"discovered","externalId":"qwen3.7-max"}]`),
		json.RawMessage(`[{"name":"qwen-3.7-max","sources":[{"routeId":"r1"},{"routeId":"r2"}],"policy":{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1}},"discoverable":false,"enabled":true}]`),
		json.RawMessage(`[{"name":"junior","strategy":{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1}},"members":[{"kind":"physical","id":"qwen-3.7-max"}],"discoverable":true,"enabled":true}]`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(workspace.Discovered) != 2 || len(workspace.Physical) != 1 || len(workspace.Combos) != 1 {
		t.Fatalf("unexpected typed workspace counts: discovered=%d physical=%d combos=%d", len(workspace.Discovered), len(workspace.Physical), len(workspace.Combos))
	}
	if workspace.Physical[0].title != "qwen-3.7-max" || !strings.Contains(workspace.Physical[0].detail, "xkiro/qwen/qwen3.7-max:free") {
		t.Fatalf("physical view lacks canonical identity or discovered routes: %#v", workspace.Physical[0])
	}
	if workspace.Combos[0].title != "junior" || !workspace.Combos[0].exposed {
		t.Fatalf("combo model or inline exposure missing: %#v", workspace.Combos[0])
	}
}

func TestSourcePickerBuildsFamilyFromProviderVariants(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.width, model.height = 140, 40
	model.setPickerItems([]entry{
		{key: "route-xkiro", title: "xkiro/qwen/qwen3.7-max:free", routeRef: "xkiro/qwen/qwen3.7-max:free", payload: discoveredRoute{ID: "xkiro-r", ProviderPrefix: "xkiro", ExternalID: "qwen/qwen3.7-max:free"}},
		{key: "route-ocg", title: "ocg/qwen3.7-max", routeRef: "ocg/qwen3.7-max", payload: discoveredRoute{ID: "ocg-r", ProviderPrefix: "ocg", ExternalID: "qwen3.7-max"}},
		{key: "route-g4f", title: "g4f/Qwen:qwen3.7-max", routeRef: "g4f/Qwen:qwen3.7-max", payload: discoveredRoute{ID: "g4f-r", ProviderPrefix: "g4f", ExternalID: "Qwen:qwen3.7-max"}},
	})
	model.mode = modeSourcePicker
	_, _ = model.updateSourcePickerKey(tea.KeyPressMsg{Code: tea.KeySpace})
	_, _ = model.updateSourcePickerKey(tea.KeyPressMsg{Code: 'j', Text: "j"})
	_, _ = model.updateSourcePickerKey(tea.KeyPressMsg{Code: tea.KeySpace})
	_, _ = model.updateSourcePickerKey(tea.KeyPressMsg{Code: 'j', Text: "j"})
	_, _ = model.updateSourcePickerKey(tea.KeyPressMsg{Code: tea.KeySpace})
	_, _ = model.updateSourcePickerKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.mode != modeForm || model.form == nil {
		t.Fatal("Enter should pass selected provider variants to the canonical model editor")
	}
	if len(model.form.typedSources) != 3 || model.form.typedSources[0].Fidelity != "alias" || len(model.form.typedSources[0].Evidence) == 0 {
		t.Fatalf("typed source references=%#v", model.form.typedSources)
	}
	if note := model.form.typedSources[0].Evidence[0].Note; !strings.Contains(note, "qwen-3.7-max") {
		t.Fatalf("suggested alias evidence should retain the reviewed canonical identity, got %#v", model.form.typedSources[0].Evidence)
	}
	if got := model.form.inputs[0].Value(); got != "qwen-3.7-max" {
		t.Fatalf("canonical physical name suggestion=%q want qwen-3.7-max", got)
	}
	if !strings.Contains(model.form.title, "Review suggested Physical") {
		t.Fatalf("suggestion must remain reviewable, title=%q", model.form.title)
	}
	params, err := model.form.Params()
	if err != nil {
		t.Fatal(err)
	}
	if params["name"] != "qwen-3.7-max" || len(params["sources"].([]routeReference)) != 3 {
		t.Fatalf("suggested identity and bulk sources were not ready for save: %#v", params)
	}
}

func TestDiscoveredGroupingSuggestsEquivalentRoutesFromWholeCatalog(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.width, model.height = 140, 40
	model.activePanel = int(dashboardModels)
	model.activeTabs[dashboardModels] = discoveredTab
	routes := []discoveredRoute{
		{ID: "xkiro-route", ProviderPrefix: "xkiro", ExternalID: "qwen/qwen3.7-max:free"},
		{ID: "ocg-route", ProviderPrefix: "ocg", ExternalID: "qwen3.7-max"},
		{ID: "g4f-route", ProviderPrefix: "g4f", ExternalID: "Qwen:qwen3.7-max"},
		{ID: "other-revision", ProviderPrefix: "other", ExternalID: "qwen3.7-max-2025"},
	}
	rawRoutes, err := json.Marshal(routes)
	if err != nil {
		t.Fatal(err)
	}
	model.raw = map[sectionID]json.RawMessage{sectionDiscovered: rawRoutes}
	model.setPaneItems(model.activeContextIndex(), []entry{{key: routes[0].ID, title: "xkiro/qwen/qwen3.7-max:free", payload: routes[0]}})
	_, _ = model.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
	if model.mode != modeForm || model.form == nil {
		t.Fatalf("f should open a reviewed Physical draft, mode=%v form=%#v", model.mode, model.form)
	}
	if got := model.form.memberLabels(); len(got) != 3 {
		t.Fatalf("draft should include all equivalent catalog routes but not other revisions: %#v", got)
	}
	if !strings.Contains(model.status, "catalog matched 3 equivalent route(s)") {
		t.Fatalf("auto-matched routes should be explicitly disclosed for review, status=%q", model.status)
	}
	if got := model.form.inputs[0].Value(); got != "qwen-3.7-max" {
		t.Fatalf("canonical Physical suggestion=%q", got)
	}
}

func TestDiscoveredBulkGroupingMergesMatchingPhysicalSourcesForReview(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.width, model.height = 140, 40
	model.activePanel = int(dashboardModels)
	model.activeTabs[dashboardModels] = discoveredTab
	model.raw = map[sectionID]json.RawMessage{
		sectionPhysical: json.RawMessage(`[{"name":"qwen-3.7-max","sources":[{"routeId":"existing-route","fidelity":"exact"}],"policy":{"ref":{"kind":"strategy","id":"ordered-fallback","contractVersion":1}},"discoverable":true,"enabled":true}]`),
	}
	model.setPaneItems(model.activeContextIndex(), []entry{
		{key: "existing-route", title: "existing/qwen3.7-max", payload: discoveredRoute{ID: "existing-route", ProviderPrefix: "existing", ExternalID: "qwen3.7-max"}},
		{key: "xkiro-route", title: "xkiro/qwen/qwen3.7-max:free", payload: discoveredRoute{ID: "xkiro-route", ProviderPrefix: "xkiro", ExternalID: "qwen/qwen3.7-max:free"}},
		{key: "ocg-route", title: "ocg/qwen3.7-max", payload: discoveredRoute{ID: "ocg-route", ProviderPrefix: "ocg", ExternalID: "qwen3.7-max"}},
	})
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	_, _ = model.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	_, _ = model.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	_, _ = model.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	_, _ = model.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
	if model.mode != modeForm || model.form == nil {
		t.Fatalf("bulk grouping did not open review form: mode=%v form=%#v status=%s", model.mode, model.form, model.status)
	}
	if got := model.form.memberLabels(); len(got) != 3 || got[0] != "existing-route" || got[1] != "xkiro-route" || got[2] != "ocg-route" {
		t.Fatalf("review form did not preserve existing sources and append selected variants: %#v", got)
	}
	if model.form.typedSources[0].Fidelity != "exact" || model.form.extra["strategyRef"] != (extensions.Ref{Kind: "strategy", ID: "ordered-fallback", ContractVersion: 1}) {
		t.Fatalf("merge did not preserve existing source evidence/policy: %#v", model.form)
	}
	for _, field := range model.form.fields {
		if field.key == "name" {
			t.Fatalf("editing an existing physical identity unexpectedly exposed a rename field: %#v", model.form.fields)
		}
	}
	if !strings.Contains(model.form.title, "qwen-3.7-max") || !strings.Contains(model.status, "existing Physical") {
		t.Fatalf("existing canonical group review was not explained: title=%q status=%q", model.form.title, model.status)
	}
	params, err := model.form.Params()
	if err != nil {
		t.Fatal(err)
	}
	if params["name"] != "qwen-3.7-max" || len(params["sources"].([]routeReference)) != 3 {
		t.Fatalf("review merge payload did not preserve identity and deduplicated sources: %#v", params)
	}
}

func TestConnectionCustomModelAssignmentPickerScopesAndSerializesConnections(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.width, model.height = 140, 40
	model.activePanel = int(dashboardConnections)
	model.providers = []providerNode{{ID: "node-a", Name: "Provider A", Prefix: "provider-a"}}
	connections := []connection{
		{ID: "conn-a", ProviderNodeID: "node-a", Name: "Account A", CredentialType: "api_key", Enabled: true},
		{ID: "conn-b", ProviderNodeID: "node-a", Name: "Account B", CredentialType: "api_key", Enabled: true},
		{ID: "conn-other", ProviderNodeID: "node-b", Name: "Other provider account", CredentialType: "api_key", Enabled: true},
	}
	encodedConnections, err := json.Marshal(connections)
	if err != nil {
		t.Fatal(err)
	}
	model.raw = map[sectionID]json.RawMessage{sectionConnections: encodedConnections}
	model.activeTabs[dashboardConnections] = connectionsTab
	model.setPaneItems(model.activeContextIndex(), []entry{{key: "conn-a", title: "Account A", payload: connections[0]}})
	runMenu(model, "new custom model")
	if model.form == nil || model.form.method != "custom_models.upsert" || !reflect.DeepEqual(model.form.typedConnectionIDs, []string{"conn-a"}) {
		t.Fatalf("connection action did not scope custom model to selected account: %#v", model.form)
	}
	model.form.memberMode = true
	if cmd := model.openCustomConnectionPicker(); cmd != nil {
		t.Fatal("opening connection assignment picker should not issue a daemon request")
	}
	if len(model.sourceItems) != 2 || !model.pickerSelected["conn-a"] {
		t.Fatalf("picker must show only same-provider connections and preselect caller account: items=%#v selected=%#v", model.sourceItems, model.pickerSelected)
	}
	model.picker.Select(1)
	if selected, ok := model.picker.SelectedItem().(entry); !ok || selected.key != "conn-b" {
		t.Fatalf("picker selection=%#v want conn-b (index=%d visible=%#v state=%v)", model.picker.SelectedItem(), model.picker.Index(), model.picker.VisibleItems(), model.picker.FilterState())
	}
	_, _ = model.updateSourcePickerKey(tea.KeyPressMsg{Code: tea.KeySpace})
	_, _ = model.updateSourcePickerKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.mode != modeForm || !reflect.DeepEqual(model.form.typedConnectionIDs, []string{"conn-a", "conn-b"}) {
		t.Fatalf("selected connection IDs did not return to the model editor: mode=%v ids=%v", model.mode, model.form.typedConnectionIDs)
	}
	model.form.inputs[0].SetValue("custom-qwen")
	model.form.inputs[1].SetValue("vendor/qwen3.7-max")
	model.form.inputs[2].SetValue("Qwen 3.7 Max")
	params, err := model.form.Params()
	if err != nil {
		t.Fatal(err)
	}
	if params["providerNodeId"] != "node-a" || !reflect.DeepEqual(params["connectionIds"], []string{"conn-a", "conn-b"}) {
		t.Fatalf("custom assignment payload lost provider/account scope: %#v", params)
	}
}

func TestConnectionInferenceProbeFormPinsExactConnectionAndModel(t *testing.T) {
	model := newApp("/tmp/gobroom.sock")
	model.width, model.height = 120, 32
	model.activePanel = int(dashboardConnections)
	model.activeTabs[dashboardConnections] = connectionsTab
	selected := connection{ID: "conn-probe", ProviderNodeID: "node", Name: "probe account", CredentialType: "api_key", Enabled: true}
	model.setPaneItems(model.activeContextIndex(), []entry{{key: selected.ID, title: selected.Name, payload: selected}})
	runMenu(model, "try a model")
	if model.form == nil || model.form.method != "connections.test_inference" {
		t.Fatalf("T did not open the inference probe form: %#v", model.form)
	}
	model.form.inputs[0].SetValue("vendor/custom-model")
	params, err := model.form.Params()
	if err != nil {
		t.Fatal(err)
	}
	if params["connectionId"] != selected.ID || params["modelId"] != "vendor/custom-model" {
		t.Fatalf("probe request lost exact account/model scope: %#v", params)
	}
	updated, _ := model.Update(actionMsg{method: "connections.test_inference", result: json.RawMessage(`{"connectionId":"conn-probe","modelId":"vendor/custom-model","operation":"chat","endpoint":"https://provider.test/v1/chat/completions","httpStatus":200,"responseBytes":128}`)})
	model = updated.(*app)
	if !strings.Contains(model.status, "vendor/custom-model") || !strings.Contains(model.previewTitle, "one output token") {
		t.Fatalf("inference probe result was not surfaced safely: status=%q preview=%q", model.status, model.previewTitle)
	}
}

func TestOperationProbeFormBindsOnlyDeclaredNonChatOperations(t *testing.T) {
	operationRef := extensions.Ref{Kind: "operation", ID: "audio.transcribe", ContractVersion: 2}
	definition := provider.DefinitionMetadata{ID: "audio-provider", Operations: []provider.OperationMetadata{
		{ID: provider.OperationChat, TaskRef: &extensions.Ref{Kind: "operation", ID: "chat.generate", ContractVersion: 1}, Primitives: map[string]provider.PrimitiveRef{
			"endpoint": {ID: "http-json"}, "transport": {ID: "http"}, "requestCodec": {ID: "chat"}, "responseDecoder": {ID: "chat"},
		}},
		{ID: provider.OperationAudio, TaskRef: &operationRef, Primitives: map[string]provider.PrimitiveRef{
			"endpoint": {ID: "http-json"}, "transport": {ID: "http"}, "requestCodec": {ID: "multipart"}, "responseDecoder": {ID: "json"},
		}},
		{ID: "incomplete", TaskRef: &operationRef, Primitives: map[string]provider.PrimitiveRef{"endpoint": {ID: "http-json"}}},
	}}
	model := newApp("/tmp/gobroom.sock")
	model.providers = []providerNode{{ID: "node-a", DefinitionID: definition.ID}}
	model.providerCatalog = []provider.DefinitionMetadata{definition}
	model.activePanel = int(dashboardConnections)
	model.activeTabs[dashboardConnections] = 1
	model.setPaneItems(model.activeContextIndex(), []entry{{key: "conn-a", title: "account", payload: connection{ID: "conn-a", ProviderNodeID: "node-a", Enabled: true}}})
	updated, command := tea.Model(model), runMenu(model, "try an operation")
	model = updated.(*app)
	if command != nil || model.form == nil || model.form.method != "connections.test_operation" {
		t.Fatalf("P did not open operation probe form: command=%v form=%#v", command, model.form)
	}
	if !strings.Contains(model.form.title, "audio") || len(model.form.operationChoices) != 1 || model.form.operationChoices[0].ID != provider.OperationAudio {
		t.Fatalf("operation probe choices included non-executable/chat bindings: title=%q choices=%#v", model.form.title, model.form.operationChoices)
	}
	setFormValue(model.form, "operation", string(provider.OperationAudio))
	setFormValue(model.form, "modelId", "vendor/asr-v4")
	setFormValue(model.form, "payload", `{"audio_url":"https://assets.test/sample.wav"}`)
	params, err := model.form.Params()
	if err != nil {
		t.Fatal(err)
	}
	if params["connectionId"] != "conn-a" || params["operationId"] != string(provider.OperationAudio) || params["modelId"] != "vendor/asr-v4" || string(params["payload"].(json.RawMessage)) != `{"audio_url":"https://assets.test/sample.wav"}` {
		t.Fatalf("typed operation probe params=%#v", params)
	}
	setFormValue(model.form, "operation", "chat")
	if _, err := model.form.Params(); err == nil || !strings.Contains(err.Error(), "not an available non-chat probe") {
		t.Fatalf("operation outside declared non-chat choices was accepted: %v", err)
	}
	setFormValue(model.form, "operation", string(provider.OperationAudio))
	setFormValue(model.form, "payload", "not-json")
	if _, err := model.form.Params(); err == nil || !strings.Contains(err.Error(), "valid JSON") {
		t.Fatalf("malformed operation payload was accepted: %v", err)
	}
	updated, _ = model.Update(actionMsg{method: "connections.test_operation", result: json.RawMessage(`{"connectionId":"conn-a","operation":"audio","task":"audio.transcribe","modelId":"vendor/asr-v4","httpStatus":200,"responseBytes":32,"responseJSON":true}`)})
	model = updated.(*app)
	if !strings.Contains(model.status, "audio / vendor/asr-v4") || !strings.Contains(model.previewTitle, "payload not retained") {
		t.Fatalf("operation probe response summary exposed wrong fields: status=%q preview=%q", model.status, model.previewTitle)
	}
}
