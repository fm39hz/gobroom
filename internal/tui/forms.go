package tui

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/extensions"
)

type fieldSpec struct {
	key, label, placeholder string
	secret                  bool
	authName                string
}

type formState struct {
	title, method      string
	problem            string // why it was not accepted
	fields             []fieldSpec
	inputs             []textinput.Model
	active             int
	typedSources       []routeReference
	typedMembers       []modelReference
	typedConnectionIDs []string
	memberInput        textinput.Model
	memberMode         bool
	addingMember       bool
	memberCursor       int
	extra              map[string]any
	providerPreset     string
	authSchema         []control.SetupField
	hasAuthSchema      bool
	connectionNode     providerNode
	authModes          []control.AuthMode
	authModeIndex      int
	transformOptions   map[string]transformOptionSpec
	operationChoices   []control.ProviderOperation
	setup              *setupFormBinding
}

type transformOptionSpec struct {
	typeName string
	required bool
}

func buildForm(title, method string, specs []fieldSpec, values map[string]string) *formState {
	f := &formState{title: title, method: method, fields: specs, extra: map[string]any{}}
	f.inputs = make([]textinput.Model, len(specs))
	for i, spec := range specs {
		input := textinput.New()
		input.Prompt = ""
		input.Placeholder = spec.placeholder
		input.SetWidth(64)
		input.SetValue(values[spec.key])
		input.CharLimit = 512
		if spec.secret {
			input.CharLimit = 16 * 1024
			input.EchoMode = textinput.EchoPassword
			input.EchoCharacter = '•'
		}
		if i == 0 {
			input.Focus()
		} else {
			input.Blur()
		}
		f.inputs[i] = input
	}
	f.memberInput = textinput.New()
	f.memberInput.Prompt = ""
	f.memberInput.Placeholder = "physical route / logical model / combo"
	f.memberInput.CharLimit = 512
	f.memberInput.SetWidth(64)
	f.memberInput.Blur()
	return f
}

func newTransformBindingForm(descriptor extensions.Descriptor, catalogJSON json.RawMessage, existing *control.TransformBinding) *formState {
	var catalog extensions.CatalogView
	_ = json.Unmarshal(catalogJSON, &catalog)
	var optionsSchema json.RawMessage
	if descriptor.OptionsSchemaRef != nil {
		for _, schema := range catalog.Schemas {
			if schema.Ref == *descriptor.OptionsSchemaRef {
				optionsSchema = schema.Document
				break
			}
		}
	}
	properties := map[string]json.RawMessage{}
	var requiredNames []string
	if len(optionsSchema) > 0 {
		var document struct {
			Properties map[string]json.RawMessage `json:"properties"`
			Required   []string                   `json:"required"`
		}
		if json.Unmarshal(optionsSchema, &document) == nil {
			properties = document.Properties
			requiredNames = document.Required
		}
	}
	required := make(map[string]bool, len(requiredNames))
	for _, name := range requiredNames {
		required[name] = true
	}
	values := map[string]string{"id": descriptor.Ref.ID + ".daemon", "scopeKind": string(control.TransformScopeDaemon), "enabled": "true", "order": "0", "failureMode": string(control.TransformFailClosed)}
	if existing != nil {
		values["id"] = existing.ID
		values["scopeKind"] = string(existing.Scope.Kind)
		values["scopeID"] = existing.Scope.ID
		values["enabled"] = strconv.FormatBool(existing.Enabled)
		values["order"] = strconv.Itoa(existing.Order)
		values["failureMode"] = string(existing.FailureMode)
	}
	var currentOptions map[string]json.RawMessage
	if existing != nil && len(existing.Options) > 0 {
		_ = json.Unmarshal(existing.Options, &currentOptions)
	}
	fields := []fieldSpec{
		{key: "id", label: "Binding ID", placeholder: "unique instance name"},
		{key: "scopeKind", label: "Scope", placeholder: "daemon | model | route | provider | connection"},
		{key: "scopeID", label: "Scope ID", placeholder: "empty for daemon scope"},
		{key: "order", label: "Order", placeholder: "0"},
		{key: "enabled", label: "Enabled", placeholder: "true | false"},
		{key: "failureMode", label: "Failure mode", placeholder: "fail_closed | safe_fail_open"},
	}
	optionSpecs := make(map[string]transformOptionSpec, len(properties))
	optionNames := make([]string, 0, len(properties))
	for name := range properties {
		optionNames = append(optionNames, name)
	}
	sort.Strings(optionNames)
	for _, name := range optionNames {
		var property struct {
			Type        string          `json:"type"`
			Title       string          `json:"title"`
			Description string          `json:"description"`
			Default     json.RawMessage `json:"default"`
			Enum        []any           `json:"enum"`
		}
		_ = json.Unmarshal(properties[name], &property)
		label := property.Title
		if label == "" {
			label = name
		}
		placeholder := property.Description
		if len(property.Enum) > 0 {
			placeholder = "one of: " + strings.Trim(strings.ReplaceAll(fmt.Sprint(property.Enum), " ", " | "), "[]")
		}
		if len(property.Default) > 0 {
			var defaultValue any
			if json.Unmarshal(property.Default, &defaultValue) == nil {
				if property.Type == "object" || property.Type == "array" {
					if encoded, err := json.Marshal(defaultValue); err == nil {
						values["option:"+name] = string(encoded)
					}
				} else {
					values["option:"+name] = fmt.Sprint(defaultValue)
				}
			}
		}
		if raw := currentOptions[name]; len(raw) > 0 {
			var value any
			if json.Unmarshal(raw, &value) == nil {
				if property.Type == "object" || property.Type == "array" {
					values["option:"+name] = string(raw)
				} else {
					values["option:"+name] = fmt.Sprint(value)
				}
			}
		}
		fields = append(fields, fieldSpec{key: "option:" + name, label: label, placeholder: placeholder})
		optionSpecs[name] = transformOptionSpec{typeName: property.Type, required: required[name]}
	}
	f := buildForm("Configure transform binding · "+descriptor.DisplayName, control.TransformBindingsUpsert.Name(), fields, values)
	f.transformOptions = optionSpecs
	f.extra["transformRef"] = descriptor.Ref
	return f
}

func (f *formState) SetWidth(width int) {
	for index := range f.inputs {
		f.inputs[index].SetWidth(width)
	}
	f.memberInput.SetWidth(width)
}

func newResourceForm(section int, selected *entry, providerID string) *formState {
	values := map[string]string{}
	if selected != nil {
		switch value := selected.payload.(type) {
		case providerNode:
			values = map[string]string{"name": value.Name, "prefix": value.Prefix, "baseURL": value.BaseURL, "protocol": value.Protocol, "definitionId": value.DefinitionID, "definitionContractVersion": strconv.FormatUint(value.DefinitionContractVersion, 10), "modelsPath": value.ModelsPath, "authMode": value.AuthMode}
			f := buildForm("Edit provider", control.ProvidersUpdate.Name(), providerFields(), values)
			f.extra["id"] = value.ID
			return f
		case connection:
			values = map[string]string{"name": value.Name, "credentialType": value.CredentialType, "priority": strconv.Itoa(value.Priority), "billing": cmp.Or(string(value.Billing), "auto")}
			f := buildForm("Edit connection", control.ConnectionsUpdate.Name(), connectionEditFields(), values)
			f.extra["id"] = value.ID
			return f
		case catalogModel:
			if value.Kind != "custom" {
				return nil
			}
			return newCustomModelForm(value.NodeID, value.ConnectionIDs, &value)
		case physicalModel:
			options, err := strategyOptionsJSON(value.Policy.Config)
			if err != nil {
				return nil
			}
			f := buildForm("Edit physical model", control.PhysicalModelsUpsert.Name(), physicalModelEditFields(), map[string]string{"policy": value.Policy.Ref.ID, "policyOptions": options, "discoverable": strconv.FormatBool(value.Discoverable), "allowCompatibleSources": strconv.FormatBool(value.AllowCompatibleSources), "allowDynamicSources": strconv.FormatBool(value.AllowDynamicSources)})
			f.extra["strategyRef"] = value.Policy.Ref
			f.extra["name"] = value.Name
			f.extra["profile"] = value.Profile
			f.extra["lossPolicy"] = value.LossPolicy
			f.extra["identity"] = value.Identity
			f.extra["limits"] = value.Limits
			f.extra["reasoning"] = value.Reasoning
			f.extra["enabled"] = value.Enabled
			f.typedSources = append([]routeReference(nil), value.Sources...)
			return f
		case comboModel:
			options, err := strategyOptionsJSON(value.Strategy.Config)
			if err != nil {
				return nil
			}
			f := buildForm("Edit combo model", control.ComboModelsUpsert.Name(), comboModelEditFields(), map[string]string{"strategy": value.Strategy.Ref.ID, "strategyOptions": options, "discoverable": strconv.FormatBool(value.Discoverable)})
			f.extra["strategyRef"] = value.Strategy.Ref
			f.extra["lossPolicy"] = value.LossPolicy
			f.extra["reasoning"] = value.Reasoning
			f.extra["name"] = value.Name
			f.extra["enabled"] = value.Enabled
			f.typedMembers = append([]modelReference(nil), value.Members...)
			return f
		}
	}

	switch sectionID(section) {
	case sectionProviders:
		return newProviderPresetForm("openai")
	case sectionConnections:
		values = map[string]string{"providerNodeId": providerID, "priority": "100"}
		return buildForm("Add connection", control.ConnectionsCreate.Name(), connectionFields(), values)
	case sectionModels:
		return newCustomModelForm(providerID, nil, nil)
	case sectionPhysical:
		f := buildForm("Create physical model", control.PhysicalModelsUpsert.Name(), physicalModelFields(), map[string]string{"policy": "ordered-fallback", "policyOptions": "{}", "discoverable": "false", "allowCompatibleSources": "false", "allowDynamicSources": "false"})
		f.extra["strategyRef"] = control.StrategyRef("ordered-fallback", 1)
		return f
	case sectionComboModels:
		f := buildForm("Create combo model", control.ComboModelsUpsert.Name(), comboModelFields(), map[string]string{"strategy": "ordered-fallback", "strategyOptions": "{}", "discoverable": "false"})
		f.extra["strategyRef"] = control.StrategyRef("ordered-fallback", 1)
		return f
	default:
		return nil
	}
}

func newProviderPresetForm(preset string) *formState {
	values := map[string]string{"definitionContractVersion": "1", "modelsPath": "/models"}
	if profile, ok := control.ProviderPreset(preset); ok {
		values["name"] = profile.DisplayName
		values["prefix"] = profile.ID
		values["baseURL"] = profile.BaseURL
		values["protocol"] = profile.Protocol
		values["modelsPath"] = profile.ModelsPath
		values["authMode"] = profile.AuthMode
	}
	form := buildForm("Add provider", control.ProvidersCreate.Name(), providerFields(), values)
	form.providerPreset = preset
	return form
}

func (f *formState) cycleProviderPreset() {
	if f == nil || f.method != control.ProvidersCreate.Name() {
		return
	}
	next := map[string]string{"openai": "anthropic", "anthropic": "custom", "custom": "openai"}[f.providerPreset]
	if next == "" {
		next = "openai"
	}
	replacement := newProviderPresetForm(next)
	active := min(f.active, len(replacement.inputs)-1)
	for index := range replacement.inputs {
		replacement.inputs[index].Blur()
	}
	replacement.active = active
	replacement.inputs[active].Focus()
	*f = *replacement
}

func newConnectionForm(node providerNode) *formState {
	return newConnectionFormWithMetadata(node, nil)
}

func newConnectionFormWithMetadata(node providerNode, catalog []control.ProviderDefinition) *formState {
	credentialType := node.AuthMode
	if credentialType == "" {
		credentialType = "api_key"
	}
	values := map[string]string{"providerNodeId": node.ID, "credentialType": credentialType, "priority": "100"}
	for _, definition := range catalog {
		if definition.ID != node.DefinitionID || definition.ContractVersion != node.DefinitionContractVersion {
			continue
		}
		modeIndex := -1
		for index := range definition.AuthModes {
			if definition.AuthModes[index].CredentialType == credentialType {
				modeIndex = index
				break
			}
		}
		if modeIndex < 0 {
			for index := range definition.AuthModes {
				if definition.AuthModes[index].CredentialType == definition.DefaultCredentialType {
					modeIndex = index
					break
				}
			}
		}
		if modeIndex >= 0 {
			return newConnectionModeForm(node, definition.AuthModes, modeIndex, values)
		}
		return buildForm("Add connection", control.ConnectionsCreate.Name(), connectionFields(), values)
	}
	return buildForm("Add connection", control.ConnectionsCreate.Name(), connectionFields(), values)
}

func newConnectionModeForm(node providerNode, modes []control.AuthMode, modeIndex int, values map[string]string) *formState {
	mode := modes[modeIndex]
	values["providerNodeId"] = node.ID
	values["credentialType"] = mode.CredentialType
	if values["priority"] == "" {
		values["priority"] = "100"
	}
	fields := []fieldSpec{{key: "providerNodeId", label: "Provider node ID", placeholder: "selected provider"}, {key: "name", label: "Name", placeholder: "account name"}, {key: "credentialType", label: "Credential type · ctrl+o cycles", placeholder: mode.CredentialType}}
	for _, field := range mode.SetupSchema.Fields {
		fields = append(fields, fieldSpec{key: "auth:" + field.Name, label: field.Name, placeholder: field.Description, secret: field.Secret, authName: field.Name})
	}
	fields = append(fields, fieldSpec{key: "priority", label: "Priority", placeholder: "100"}, fieldSpec{key: "billing", label: "Billing · auto, free, free_models, plan, metered", placeholder: "auto"})
	form := buildForm("Add connection", control.ConnectionsCreate.Name(), fields, values)
	form.connectionNode = node
	form.authModes = append([]control.AuthMode(nil), modes...)
	form.authModeIndex = modeIndex
	form.authSchema = append([]control.SetupField(nil), mode.SetupSchema.Fields...)
	form.hasAuthSchema = true
	return form
}

func (f *formState) cycleConnectionAuthMode() {
	if f == nil || len(f.authModes) < 2 {
		return
	}
	values := make(map[string]string, len(f.fields))
	activeKey := ""
	if f.active >= 0 && f.active < len(f.fields) {
		activeKey = f.fields[f.active].key
	}
	for index, field := range f.fields {
		if field.authName == "" && field.key != "credentialType" {
			values[field.key] = f.inputs[index].Value()
		}
	}
	replacement := newConnectionModeForm(f.connectionNode, f.authModes, (f.authModeIndex+1)%len(f.authModes), values)
	for index := range replacement.fields {
		if replacement.fields[index].key == activeKey {
			replacement.focus(index)
			break
		}
	}
	*f = *replacement
}

func physicalModelFields() []fieldSpec {
	return []fieldSpec{{key: "name", label: "Public Physical model name", placeholder: "qwen-3.7-max · stable client-facing identity"}, {key: "policy", label: "Source selection strategy", placeholder: "Enter opens catalog · controls how source routes are selected"}, {key: "policyOptions", label: "Strategy options · JSON or integer", placeholder: "{} · round-robin-fallback also accepts a stickyLimit integer"}, {key: "discoverable", label: "List in /v1/models", placeholder: "true"}, {key: "allowCompatibleSources", label: "Accept compatible source revisions", placeholder: "false"}, {key: "allowDynamicSources", label: "Accept dynamic source routes", placeholder: "false"}}
}

func physicalModelEditFields() []fieldSpec { return physicalModelFields()[1:] }

func comboModelFields() []fieldSpec {
	return []fieldSpec{{key: "name", label: "Public Combo model name", placeholder: "junior · stable client-facing identity"}, {key: "strategy", label: "Member selection strategy", placeholder: "Enter opens catalog · controls how ordered members are used"}, {key: "strategyOptions", label: "Strategy options · JSON or integer", placeholder: "{} · round-robin-fallback also accepts a stickyLimit integer"}, {key: "discoverable", label: "List in /v1/models", placeholder: "false"}}
}

func comboModelEditFields() []fieldSpec { return comboModelFields()[1:] }

func newPhysicalModelForm(sources []routeReference) *formState {
	f := newResourceForm(int(sectionPhysical), nil, "")
	f.typedSources = append([]routeReference(nil), sources...)
	f.memberCursor = max(0, len(sources)-1)
	return f
}

func newComboModelForm(members []modelReference) *formState {
	f := newResourceForm(int(sectionComboModels), nil, "")
	f.typedMembers = append([]modelReference(nil), members...)
	f.memberCursor = max(0, len(members)-1)
	return f
}

func strategyOptionsJSON(options map[string]any) (string, error) {
	if len(options) == 0 {
		return "{}", nil
	}
	data, err := json.Marshal(options)
	if err != nil {
		return "", fmt.Errorf("encode strategy options: %w", err)
	}
	return string(data), nil
}

func providerFields() []fieldSpec {
	return []fieldSpec{{key: "name", label: "Name", placeholder: "OpenRouter"}, {key: "prefix", label: "Prefix", placeholder: "openrouter"}, {key: "baseURL", label: "Base URL", placeholder: "https://api.example/v1"}, {key: "protocol", label: "Protocol", placeholder: "leave blank · derived from definition"}, {key: "definitionId", label: "Provider definition ID", placeholder: "leave blank · derived from protocol"}, {key: "definitionContractVersion", label: "Definition contract version", placeholder: "1"}, {key: "modelsPath", label: "Models path", placeholder: "/models"}, {key: "authMode", label: "Auth mode", placeholder: "api_key | oauth2 | none"}}
}

func connectionFields() []fieldSpec {
	return []fieldSpec{{key: "providerNodeId", label: "Provider node ID", placeholder: "select a provider, then press c"}, {key: "name", label: "Name", placeholder: "personal key"}, {key: "credentialType", label: "Credential type", placeholder: "api_key | oauth2 | none"}, {key: "secret", label: "Credential secret", placeholder: "API key or OAuth token JSON; blank for none", secret: true}, {key: "priority", label: "Priority", placeholder: "100"}, {key: "billing", label: "Billing · auto, free, free_models, plan, metered", placeholder: "auto"}}
}

func connectionEditFields() []fieldSpec {
	return []fieldSpec{{key: "name", label: "Name", placeholder: "personal key"}, {key: "credentialType", label: "Credential type", placeholder: "api_key"}, {key: "secret", label: "Replace API key (blank keeps current)", secret: true}, {key: "priority", label: "Priority", placeholder: "100"}, {key: "billing", label: "Billing · auto, free, free_models, plan, metered", placeholder: "auto"}}
}

func newCustomModelForm(providerNodeID string, connectionIDs []string, existing *catalogModel) *formState {
	form := buildForm("Add custom upstream model", control.CustomModelsUpsert.Name(), []fieldSpec{{key: "id", label: "Catalog ID (auto if blank)", placeholder: "generated on save"}, {key: "externalId", label: "Exact upstream model ID", placeholder: "model-name"}, {key: "displayName", label: "Display name", placeholder: "Model name"}}, nil)
	form.extra["providerNodeId"] = providerNodeID
	form.extra["kind"] = "custom"
	if existing != nil {
		form = buildForm("Edit custom upstream model", control.CustomModelsUpsert.Name(), []fieldSpec{{key: "externalId", label: "Exact upstream model ID", placeholder: "model-name"}, {key: "displayName", label: "Display name", placeholder: "Model name"}}, map[string]string{"externalId": existing.ExternalID, "displayName": existing.DisplayName})
		form.extra["id"] = existing.ID
		form.extra["providerNodeId"] = existing.NodeID
		form.extra["kind"] = existing.Kind
		form.extra["profile"] = existing.Profile
		form.extra["limits"] = existing.Limits
	}
	form.typedConnectionIDs = append([]string(nil), connectionIDs...)
	return form
}

func newInferenceTestForm(connectionID string) *formState {
	form := buildForm("Inference dry-run · may incur provider cost", control.ConnectionsTestInference.Name(), []fieldSpec{{key: "modelId", label: "Exact upstream model ID", placeholder: "vendor/model-name"}}, nil)
	form.extra["connectionId"] = connectionID
	return form
}

func newOperationTestForm(connectionID string, definition *control.ProviderDefinition) *formState {
	if definition == nil {
		return nil
	}
	choices := make([]control.ProviderOperation, 0, len(definition.Operations))
	for _, operation := range definition.Operations {
		if operation.TaskRef == nil || operation.TaskRef.ID == string(control.OperationChatGenerate) {
			continue
		}
		usable := true
		for _, primitive := range []string{"endpoint", "transport", "requestCodec", "responseDecoder"} {
			if operation.Primitives[primitive].ID == "" {
				usable = false
				break
			}
		}
		if usable {
			choices = append(choices, operation)
		}
	}
	if len(choices) == 0 {
		return nil
	}
	labels := make([]string, 0, len(choices))
	for _, choice := range choices {
		labels = append(labels, string(choice.ID))
	}
	form := buildForm("Operation probe · may incur cost or create resources · available: "+strings.Join(labels, ", "), control.ConnectionsTestOperation.Name(), []fieldSpec{
		{key: "operation", label: "Provider operation ID", placeholder: "exact ID from available operations"},
		{key: "modelId", label: "Exact upstream model ID", placeholder: "vendor/model-name"},
		{key: "payload", label: "Operation payload JSON (one line)", placeholder: `{"input":"..."}`},
		{key: "artifactFiles", label: "Artifact files JSON (role, local path, mediaType)", placeholder: `[]`},
	}, nil)
	form.extra["connectionId"] = connectionID
	form.operationChoices = choices
	form.inputs[2].CharLimit = 64 << 10
	form.inputs[3].SetValue("[]")
	form.inputs[3].CharLimit = 64 << 10
	return form
}

func decodeProbeFileSpecs(raw string) ([]control.ProbeFileSpec, error) {
	if strings.TrimSpace(raw) == "" {
		return []control.ProbeFileSpec{}, nil
	}
	return control.DecodeProbeFileSpecs(strings.NewReader(raw))
}

func (f *formState) Update(msg tea.Msg) (*formState, tea.Cmd, bool, map[string]any, error) {
	keyMsg, isKey := msg.(tea.KeyPressMsg)
	if isKey {
		key := keyMsg.String()
		if key == "ctrl+o" && f.method == control.ConnectionsCreate.Name() && len(f.authModes) > 1 {
			f.cycleConnectionAuthMode()
			return f, nil, false, nil, nil
		}
		if key == "ctrl+p" && f.method == control.ProvidersCreate.Name() {
			f.cycleProviderPreset()
			return f, nil, false, nil, nil
		}
		if !f.memberMode && !f.addingMember && f.active >= 0 && f.active < len(f.fields) {
			fieldKey := f.fields[f.active].key
			if fieldKey == "discoverable" || fieldKey == "allowCompatibleSources" || fieldKey == "allowDynamicSources" {
				if key == "space" {
					value, _ := strconv.ParseBool(f.inputs[f.active].Value())
					f.inputs[f.active].SetValue(strconv.FormatBool(!value))
					return f, nil, false, nil, nil
				}
				if keyMsg.Key().Text != "" || key == "backspace" || key == "delete" {
					return f, nil, false, nil, nil
				}
			}
		}
		if key == "esc" {
			if f.addingMember {
				f.addingMember = false
				f.memberInput.Blur()
				return f, nil, false, nil, nil
			}
			if f.memberMode {
				f.memberMode = false
				if len(f.inputs) > 0 {
					f.inputs[len(f.inputs)-1].Focus()
				}
				return f, nil, false, nil, nil
			}
			return nil, nil, false, nil, nil
		}
		if key == "ctrl+s" {
			if f.hasMembers() && f.method != control.CustomModelsUpsert.Name() && f.memberCount() == 0 {
				return f, nil, false, nil, fmt.Errorf("add a source or member before saving")
			}
			params, err := f.Params()
			return f, nil, true, params, err
		}
		if f.hasMembers() {
			if f.addingMember {
				if key == "enter" {
					if err := f.addMember(strings.TrimSpace(f.memberInput.Value())); err != nil {
						return f, nil, false, nil, err
					}
					f.memberInput.Reset()
					f.memberInput.Blur()
					f.addingMember = false
					return f, nil, false, nil, nil
				}
				input, cmd := f.memberInput.Update(msg)
				f.memberInput = input
				return f, cmd, false, nil, nil
			}
			if f.memberMode {
				switch key {
				case "a":
					f.addingMember = true
					return f, f.memberInput.Focus(), false, nil, nil
				case "d", "x":
					f.removeMember()
					return f, nil, false, nil, nil
				case "ctrl+k":
					f.moveMember(-1)
					return f, nil, false, nil, nil
				case "ctrl+j":
					f.moveMember(1)
					return f, nil, false, nil, nil
				case "j", "down":
					f.memberCursor = min(f.memberCursor+1, max(0, f.memberCount()-1))
					return f, nil, false, nil, nil
				case "k", "up":
					f.memberCursor = max(f.memberCursor-1, 0)
					return f, nil, false, nil, nil
				case "esc", "left":
					f.memberMode = false
					f.inputs[max(0, len(f.inputs)-1)].Focus()
					return f, nil, false, nil, nil
				}
			}
			if key == "right" && f.active == len(f.fields)-1 {
				f.memberMode = true
				f.inputs[f.active].Blur()
				return f, nil, false, nil, nil
			}
		}
		if key == "tab" || key == "down" || key == "enter" {
			if f.active == len(f.inputs)-1 && f.hasMembers() {
				f.memberMode = true
				f.inputs[f.active].Blur()
				return f, nil, false, nil, nil
			}
			f.focus((f.active + 1) % len(f.inputs))
			return f, nil, false, nil, nil
		}
		if key == "shift+tab" || key == "up" {
			f.focus((f.active + len(f.inputs) - 1) % len(f.inputs))
			return f, nil, false, nil, nil
		}
	}
	input, cmd := f.inputs[f.active].Update(msg)
	f.inputs[f.active] = input
	return f, cmd, false, nil, nil
}

func (f *formState) focus(index int) {
	if len(f.inputs) == 0 {
		return
	}
	f.inputs[f.active].Blur()
	f.active = index
	f.inputs[f.active].Focus()
}

func (f *formState) moveMember(delta int) {
	to := f.memberCursor + delta
	if to < 0 || to >= f.memberCount() {
		return
	}
	switch f.method {
	case control.PhysicalModelsUpsert.Name():
		f.typedSources[f.memberCursor], f.typedSources[to] = f.typedSources[to], f.typedSources[f.memberCursor]
	case control.ComboModelsUpsert.Name():
		f.typedMembers[f.memberCursor], f.typedMembers[to] = f.typedMembers[to], f.typedMembers[f.memberCursor]
	default:
		return
	}
	f.memberCursor = to
}

func (f *formState) hasMembers() bool {
	if f.extra["workspaceOwnerEdit"] == true {
		return false
	}
	return f.method == control.PhysicalModelsUpsert.Name() || f.method == control.ComboModelsUpsert.Name() || f.method == control.CustomModelsUpsert.Name()
}

func (f *formState) memberCount() int {
	switch f.method {
	case control.PhysicalModelsUpsert.Name():
		return len(f.typedSources)
	case control.ComboModelsUpsert.Name():
		return len(f.typedMembers)
	case control.CustomModelsUpsert.Name():
		return len(f.typedConnectionIDs)
	default:
		return 0
	}
}

func (f *formState) memberLabels() []string {
	switch f.method {
	case control.PhysicalModelsUpsert.Name():
		result := make([]string, 0, len(f.typedSources))
		for _, source := range f.typedSources {
			result = append(result, source.RouteID)
		}
		return result
	case control.ComboModelsUpsert.Name():
		result := make([]string, 0, len(f.typedMembers))
		for _, member := range f.typedMembers {
			label := string(member.Kind) + ":" + member.ID
			if member.Weight > 0 {
				label += fmt.Sprintf(" (weight %d)", member.Weight)
			}
			result = append(result, label)
		}
		return result
	case control.CustomModelsUpsert.Name():
		result := make([]string, 0, len(f.typedConnectionIDs))
		for _, connectionID := range f.typedConnectionIDs {
			result = append(result, "connection:"+connectionID)
		}
		return result
	default:
		return nil
	}
}

func (f *formState) addMember(raw string) error {
	if raw == "" {
		return nil
	}
	switch f.method {
	case control.PhysicalModelsUpsert.Name():
		f.typedSources = append(f.typedSources, routeReference{RouteID: raw})
	case control.ComboModelsUpsert.Name():
		var member modelReference
		if err := json.Unmarshal([]byte(raw), &member); err != nil {
			return fmt.Errorf("member must be JSON with kind and id: %w", err)
		}
		if (member.Kind != "physical" && member.Kind != "combo") || member.ID == "" {
			return fmt.Errorf("member kind must be physical or combo and id is required")
		}
		f.typedMembers = append(f.typedMembers, member)
	case control.CustomModelsUpsert.Name():
		f.typedConnectionIDs = append(f.typedConnectionIDs, raw)
	default:
		return fmt.Errorf("this editor does not accept members")
	}
	f.memberCursor = f.memberCount() - 1
	return nil
}

func (f *formState) removeMember() {
	if f.memberCount() == 0 {
		return
	}
	switch f.method {
	case control.PhysicalModelsUpsert.Name():
		f.typedSources = append(f.typedSources[:f.memberCursor], f.typedSources[f.memberCursor+1:]...)
	case control.ComboModelsUpsert.Name():
		f.typedMembers = append(f.typedMembers[:f.memberCursor], f.typedMembers[f.memberCursor+1:]...)
	case control.CustomModelsUpsert.Name():
		f.typedConnectionIDs = append(f.typedConnectionIDs[:f.memberCursor], f.typedConnectionIDs[f.memberCursor+1:]...)
	default:
		return
	}
	if f.memberCursor >= f.memberCount() {
		f.memberCursor = max(0, f.memberCount()-1)
	}
}

func (f *formState) Params() (map[string]any, error) {
	if f.method == "physical_models.split.input" {
		params := map[string]any{}
		for i, field := range f.fields {
			if value := strings.TrimSpace(f.inputs[i].Value()); value != "" {
				params[field.key] = value
			}
		}
		if params["targetName"] == nil {
			return nil, fmt.Errorf("target Physical name is required")
		}
		return params, nil
	}
	if f.method == control.AuthSetupAdvance.Name() {
		return f.setupActionParams()
	}
	if f.method == control.TransformBindingsUpsert.Name() {
		return f.transformBindingParams()
	}
	params := make(map[string]any, len(f.fields)+2)
	authValues := map[string]string{}
	for index, field := range f.fields {
		value := strings.TrimSpace(f.inputs[index].Value())
		if field.authName != "" {
			if value != "" {
				authValues[field.authName] = value
			}
			continue
		}
		if field.key == "id" && f.method == control.CustomModelsUpsert.Name() && value == "" {
			id, err := newCatalogID()
			if err != nil {
				return nil, fmt.Errorf("generate catalog ID: %w", err)
			}
			value = id
		}
		if field.key == "id" && (f.method == control.ProvidersUpdate.Name() || f.method == control.ConnectionsUpdate.Name()) {
			params[field.key] = value
			continue
		}
		if field.key == "priority" || field.key == "stickyLimit" || field.key == "definitionContractVersion" {
			if value == "" {
				if field.key == "priority" {
					continue
				}
				value = "1"
			}
			if field.key == "definitionContractVersion" {
				number, err := strconv.ParseUint(value, 10, 64)
				if err != nil || number == 0 {
					return nil, fmt.Errorf("%s must be a positive contract version", field.label)
				}
				params[field.key] = number
				continue
			}
			number, err := strconv.Atoi(value)
			if err != nil {
				return nil, fmt.Errorf("%s must be an integer", field.label)
			}
			params[field.key] = number
			continue
		}
		if field.key == "discoverable" {
			exposed, err := strconv.ParseBool(value)
			if err != nil {
				return nil, fmt.Errorf("%s must be true or false", field.label)
			}
			params[field.key] = exposed
			continue
		}
		if field.key == "allowCompatibleSources" || field.key == "allowDynamicSources" {
			allowed, err := strconv.ParseBool(value)
			if err != nil {
				return nil, fmt.Errorf("%s must be true or false; press Space to toggle", field.label)
			}
			params[field.key] = allowed
			continue
		}
		if field.key == "secret" && value == "" {
			continue
		}
		if value != "" {
			params[field.key] = value
		}
	}
	for key, value := range f.extra {
		// These steer the form; the daemon's contract does not know them.
		if key == "workspaceOwnerEdit" || key == "strategyRef" {
			continue
		}
		params[key] = value
	}
	for _, required := range requiredFields(f.method) {
		if value, ok := params[required]; !ok || value == "" {
			return nil, fmt.Errorf("%s is required", required)
		}
	}
	if f.method == control.ConnectionsTestInference.Name() {
		connectionID, _ := params["connectionId"].(string)
		modelID, _ := params["modelId"].(string)
		if connectionID == "" || modelID == "" {
			return nil, fmt.Errorf("an enabled connection and exact upstream model ID are required")
		}
	}
	if f.method == control.ConnectionsTestOperation.Name() {
		operationID, _ := params["operation"].(string)
		modelID, _ := params["modelId"].(string)
		payloadText, _ := params["payload"].(string)
		if operationID == "" || modelID == "" || payloadText == "" {
			return nil, fmt.Errorf("operation, exact upstream model ID and JSON payload are required")
		}
		allowed := false
		for _, choice := range f.operationChoices {
			if string(choice.ID) == operationID && choice.TaskRef != nil && choice.TaskRef.ID != string(control.OperationChatGenerate) {
				allowed = true
				break
			}
		}
		if !allowed {
			return nil, fmt.Errorf("provider operation %q is not an available non-chat probe", operationID)
		}
		payload := json.RawMessage(payloadText)
		if !json.Valid(payload) {
			return nil, fmt.Errorf("operation payload must be valid JSON")
		}
		params["operationId"] = operationID
		params["payload"] = payload
		params["connectionId"] = f.extra["connectionId"]
		files, err := decodeProbeFileSpecs(fmt.Sprint(params["artifactFiles"]))
		if err != nil {
			return nil, err
		}
		params["artifactFiles"] = files
	}
	if f.method == control.ConnectionsCreate.Name() {
		credentialType, _ := params["credentialType"].(string)
		if len(f.authModes) > 0 && (f.authModeIndex < 0 || f.authModeIndex >= len(f.authModes) || credentialType != f.authModes[f.authModeIndex].CredentialType) {
			return nil, fmt.Errorf("use ctrl+o to select one of the provider's declared credential types")
		}
		if f.hasAuthSchema {
			for _, field := range f.authSchema {
				if field.Required && authValues[field.Name] == "" {
					return nil, fmt.Errorf("%s is required", field.Name)
				}
			}
			if credentialType != "none" && len(f.authSchema) == 0 {
				return nil, fmt.Errorf("provider auth flow %q declares no setup fields", credentialType)
			}
			if credentialType != "none" && len(f.authSchema) > 0 {
				if len(f.authSchema) == 1 && f.authSchema[0].Name == "secret" {
					params["secret"] = authValues["secret"]
				} else {
					hasValue := false
					for _, value := range authValues {
						if value != "" {
							hasValue = true
							break
						}
					}
					if hasValue {
						encoded, err := json.Marshal(authValues)
						if err != nil {
							return nil, fmt.Errorf("encode auth setup values: %w", err)
						}
						params["secret"] = string(encoded)
					} else {
						params["secret"] = ""
					}
				}
			}
		} else if credentialType != "none" {
			if secret, ok := params["secret"].(string); !ok || secret == "" {
				return nil, fmt.Errorf("credential secret is required for %q auth", credentialType)
			}
		}
	}
	if f.method == control.CustomModelsUpsert.Name() {
		providerNodeID, _ := params["providerNodeId"].(string)
		if providerNodeID == "" {
			return nil, fmt.Errorf("choose a provider before adding a custom model")
		}
		if len(f.typedConnectionIDs) == 0 {
			return nil, fmt.Errorf("assign this custom model to at least one connection")
		}
		params["connectionIds"] = append([]string(nil), f.typedConnectionIDs...)
	}
	if f.method == control.PhysicalModelsUpsert.Name() {
		if strings.TrimSpace(fmt.Sprint(params["name"])) == "" {
			return nil, fmt.Errorf("Physical model name is required")
		}
		policyRef, ok := f.extra["strategyRef"].(extensions.Ref)
		policyName, _ := params["policy"].(string)
		if !ok || policyName != policyRef.ID {
			return nil, fmt.Errorf("choose an exact source-policy strategy version")
		}
		delete(params, "policy")
		options, err := strategyOptionsFromParams(params, "policyOptions", policyRef)
		if err != nil {
			return nil, err
		}
		params["policy"] = strategySpec{Ref: policyRef, Config: options}
		params["sources"] = append([]routeReference(nil), f.typedSources...)
		if identity, ok := f.extra["identity"]; ok {
			params["identity"] = identity
		}
		if limits, ok := f.extra["limits"]; ok {
			params["limits"] = limits
		}
		if reasoning, ok := f.extra["reasoning"]; ok {
			params["reasoning"] = reasoning
		}
		if _, ok := params["enabled"]; !ok {
			params["enabled"] = true
		}
		if _, ok := params["profile"]; !ok {
			params["profile"] = map[string]capability{}
		}
	}
	if f.method == control.ComboModelsUpsert.Name() {
		if strings.TrimSpace(fmt.Sprint(params["name"])) == "" {
			return nil, fmt.Errorf("Combo model name is required")
		}
		strategyRef, ok := f.extra["strategyRef"].(extensions.Ref)
		strategyName, _ := params["strategy"].(string)
		if !ok || strategyName != strategyRef.ID {
			return nil, fmt.Errorf("choose an exact combo strategy version")
		}
		delete(params, "strategy")
		options, err := strategyOptionsFromParams(params, "strategyOptions", strategyRef)
		if err != nil {
			return nil, err
		}
		params["strategy"] = strategySpec{Ref: strategyRef, Config: options}
		params["members"] = append([]modelReference(nil), f.typedMembers...)
		if reasoning, ok := f.extra["reasoning"]; ok {
			params["reasoning"] = reasoning
		}
		if _, ok := params["enabled"]; !ok {
			params["enabled"] = true
		}
	}
	return params, nil
}

func (f *formState) transformBindingParams() (map[string]any, error) {
	transformRef, ok := f.extra["transformRef"].(extensions.Ref)
	if !ok {
		return nil, fmt.Errorf("transform descriptor is missing")
	}
	values := make(map[string]string, len(f.fields))
	options := make(map[string]any, len(f.transformOptions))
	for index, field := range f.fields {
		value := strings.TrimSpace(f.inputs[index].Value())
		if !strings.HasPrefix(field.key, "option:") {
			values[field.key] = value
			continue
		}
		name := strings.TrimPrefix(field.key, "option:")
		spec := f.transformOptions[name]
		if value == "" {
			if spec.required {
				return nil, fmt.Errorf("transform option %s is required", name)
			}
			continue
		}
		var parsed any
		var err error
		switch spec.typeName {
		case "string", "":
			parsed = value
		case "boolean":
			parsed, err = strconv.ParseBool(value)
		case "integer":
			parsed, err = strconv.ParseInt(value, 10, 64)
		case "number":
			parsed, err = strconv.ParseFloat(value, 64)
		case "object", "array":
			err = json.Unmarshal([]byte(value), &parsed)
		default:
			err = fmt.Errorf("unsupported option type %q; enter JSON", spec.typeName)
		}
		if err != nil {
			return nil, fmt.Errorf("transform option %s: %w", name, err)
		}
		options[name] = parsed
	}
	id := strings.TrimSpace(values["id"])
	if id == "" {
		return nil, fmt.Errorf("binding ID is required")
	}
	scopeKind := control.TransformScopeKind(strings.TrimSpace(values["scopeKind"]))
	if scopeKind == "" {
		return nil, fmt.Errorf("scope is required")
	}
	order := 0
	if text := values["order"]; text != "" {
		parsed, err := strconv.Atoi(text)
		if err != nil {
			return nil, fmt.Errorf("order must be an integer")
		}
		order = parsed
	}
	enabled, err := strconv.ParseBool(values["enabled"])
	if err != nil {
		return nil, fmt.Errorf("enabled must be true or false")
	}
	failureMode := control.TransformFailureMode(values["failureMode"])
	if failureMode == "" {
		failureMode = control.TransformFailClosed
	}
	return map[string]any{
		"id": id, "transformRef": transformRef, "enabled": enabled,
		"scope": control.TransformScope{Kind: scopeKind, ID: strings.TrimSpace(values["scopeID"])},
		"order": order, "failureMode": failureMode, "options": options,
	}, nil
}

func strategyOptionsFromParams(params map[string]any, key string, ref extensions.Ref) (map[string]any, error) {
	text, _ := params[key].(string)
	delete(params, key)
	text = strings.TrimSpace(text)
	options := map[string]any{}
	sticky := ref == control.StrategyRef("round-robin-fallback", 1)
	if text != "" {
		if limit, err := strconv.Atoi(text); sticky && err == nil {
			options["stickyLimit"] = float64(limit)
		} else if err := json.Unmarshal([]byte(text), &options); err != nil {
			return nil, fmt.Errorf("strategy options must be a JSON object: %w", err)
		}
		if options == nil {
			return nil, fmt.Errorf("strategy options must be a JSON object, not null")
		}
	}
	if !sticky {
		return options, nil
	}
	catalog, err := control.BuiltinStrategies()
	if err != nil {
		return nil, err
	}
	if text == "" {
		return catalog.DefaultOptions(ref)
	}
	if err := catalog.Validate(ref, options); err != nil {
		return nil, fmt.Errorf("strategy options: %w", err)
	}
	return options, nil
}

func requiredFields(method string) []string {
	switch method {
	case control.ProvidersCreate.Name():
		return []string{"name", "prefix", "baseURL", "protocol"}
	case control.ProvidersUpdate.Name():
		return []string{"id"}
	case control.ConnectionsCreate.Name():
		return []string{"providerNodeId", "name", "credentialType"}
	case control.ConnectionsUpdate.Name():
		return []string{"id"}
	case control.CustomModelsUpsert.Name():
		return []string{"id", "providerNodeId", "externalId", "displayName"}
	case control.PhysicalModelsUpsert.Name():
		return []string{"name", "policy"}
	case control.ComboModelsUpsert.Name():
		return []string{"name", "strategy"}
	default:
		return nil
	}
}

func newCatalogID() (string, error) {
	var value [8]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return "model_" + hex.EncodeToString(value[:]), nil
}
