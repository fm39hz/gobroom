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

type formState struct {
	title, method      string
	problem            string // why it was not accepted
	fields             []fieldSpec
	initial            map[string]string
	inputs             []textinput.Model
	active             int
	width              int
	typedSources       []routeReference
	typedMembers       []modelReference
	typedConnectionIDs []string
	memberMode         bool
	memberCursor       int
	extra              map[string]any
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
	f := &formState{title: title, method: method, fields: specs, initial: values, extra: map[string]any{}}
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
		f.inputs[i] = input
	}
	if len(specs) > 0 {
		f.focus(f.edge(false))
	}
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
		{key: "id", label: "Name", placeholder: "unique name", help: "Unique name of this use of the transform"},
		{key: "scopeKind", label: "Applies to", choices: []choice{
			{string(control.TransformScopeDaemon), "every request", ""},
			{string(control.TransformScopeModel), "one model", ""},
			{string(control.TransformScopeRoute), "one route", ""},
			{string(control.TransformScopeProvider), "one provider", ""},
			{string(control.TransformScopeConnection), "one account", ""},
		}},
		{key: "scopeID", label: "Its ID", placeholder: "blank for every request", help: "ID of the model, route, provider or account"},
		{key: "order", label: "Order", placeholder: "0", help: "Lower numbers run first"},
		{key: "enabled", label: "Enabled", toggle: true},
		{key: "failureMode", label: "When it fails", choices: []choice{
			{string(control.TransformFailClosed), "stop the request", ""},
			{string(control.TransformSafeFailOpen), "go on without it", "Only where skipping it is safe"},
		}},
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
		field := fieldSpec{key: "option:" + name, label: label, placeholder: placeholder, help: property.Description, toggle: property.Type == "boolean"}
		for _, value := range property.Enum {
			field.choices = append(field.choices, choice{value: fmt.Sprint(value), label: fmt.Sprint(value)})
		}
		if field.toggle && required[name] {
			values["option:"+name] = "false"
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
		fields = append(fields, field)
		optionSpecs[name] = transformOptionSpec{typeName: property.Type, required: required[name]}
	}
	f := buildForm("Use a transform · "+descriptor.DisplayName, control.TransformBindingsUpsert.Name(), fields, values)
	f.transformOptions = optionSpecs
	f.extra["transformRef"] = descriptor.Ref
	return f
}

func newResourceForm(section int, selected *entry, providerID string) *formState {
	values := map[string]string{}
	if selected != nil {
		switch value := selected.payload.(type) {
		case providerNode:
			values = map[string]string{"name": value.Name, "prefix": value.Prefix, "baseURL": value.BaseURL, "protocol": value.Protocol, "definitionId": value.DefinitionID, "definitionContractVersion": strconv.FormatUint(value.DefinitionContractVersion, 10), "modelsPath": value.ModelsPath, "authMode": value.AuthMode}
			f := buildForm("Edit provider · "+value.Name, control.ProvidersUpdate.Name(), providerFields(), values)
			f.extra["id"] = value.ID
			return f
		case connection:
			values = map[string]string{"name": value.Name, "credentialType": value.CredentialType, "priority": strconv.Itoa(value.Priority), "billing": cmp.Or(string(value.Billing), "auto")}
			f := buildForm("Edit account · "+value.Name, control.ConnectionsUpdate.Name(), connectionEditFields(), values)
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
		values = map[string]string{"providerNodeId": providerID, "credentialType": "api_key", "priority": "100", "billing": "auto"}
		return buildForm("Add account", control.ConnectionsCreate.Name(), connectionFields(values["providerNodeId"]), values)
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
	values := map[string]string{"preset": preset, "protocol": "openai_chat", "authMode": "api_key", "definitionContractVersion": "1", "modelsPath": "/models"}
	if profile, ok := control.ProviderPreset(preset); ok {
		values["name"] = profile.DisplayName
		values["prefix"] = profile.ID
		values["baseURL"] = profile.BaseURL
		values["protocol"] = profile.Protocol
		values["modelsPath"] = profile.ModelsPath
		values["authMode"] = profile.AuthMode
	}
	fields := append([]fieldSpec{{key: "preset", label: "Provider", choices: presetChoices}}, providerFields()...)
	return buildForm("Add provider", control.ProvidersCreate.Name(), fields, values)
}

func newConnectionFormWithMetadata(node providerNode, catalog []control.ProviderDefinition) *formState {
	credentialType := node.AuthMode
	if credentialType == "" {
		credentialType = "api_key"
	}
	values := map[string]string{"providerNodeId": node.ID, "credentialType": credentialType, "priority": "100", "billing": "auto"}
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
		return buildForm("Add account", control.ConnectionsCreate.Name(), connectionFields(values["providerNodeId"]), values)
	}
	return buildForm(accountFormTitle(node), control.ConnectionsCreate.Name(), connectionFields(values["providerNodeId"]), values)
}

func newConnectionModeForm(node providerNode, modes []control.AuthMode, modeIndex int, values map[string]string) *formState {
	mode := modes[modeIndex]
	values["providerNodeId"] = node.ID
	values["credentialType"] = mode.CredentialType
	if values["priority"] == "" {
		values["priority"] = "100"
	}
	fields := []fieldSpec{ownerField(node.ID), {key: "name", label: "Name", placeholder: "e.g. personal", help: accountNameHelp}}
	signIn := fieldSpec{key: "credentialType", label: "Sign-in", choices: signInOptions(modes)}
	fields = append(fields, signIn)
	for _, field := range mode.SetupSchema.Fields {
		fields = append(fields, fieldSpec{key: "auth:" + field.Name, label: setupLabel(field.Name), help: field.Description, secret: field.Secret, authName: field.Name})
	}
	fields = append(fields, accountCostFields()...)
	form := buildForm(accountFormTitle(node), control.ConnectionsCreate.Name(), fields, values)
	form.connectionNode = node
	form.authModes = append([]control.AuthMode(nil), modes...)
	form.authModeIndex = modeIndex
	form.authSchema = append([]control.SetupField(nil), mode.SetupSchema.Fields...)
	form.hasAuthSchema = true
	return form
}

func (f *formState) setConnectionAuthMode(mode int) {
	if mode < 0 || mode >= len(f.authModes) {
		return
	}
	values := make(map[string]string, len(f.fields))
	for index, field := range f.fields {
		if field.authName == "" {
			values[field.key] = f.inputs[index].Value()
		}
	}
	replacement := newConnectionModeForm(f.connectionNode, f.authModes, mode, values)
	replacement.focus(formFieldIndex(replacement, f.fields[f.active].key))
	f.replaceWith(replacement)
}

func physicalModelFields() []fieldSpec {
	return append(modelFields("qwen-3.7-max", "policy", "policyOptions"), moreField,
		fieldSpec{key: "allowCompatibleSources", label: "Compatible revisions", help: "Also use sources that are a compatible revision of this model", toggle: true, advanced: true},
		fieldSpec{key: "allowDynamicSources", label: "Dynamic routes", help: "Also use routes whose upstream model can change", toggle: true, advanced: true})
}

// modelFields are what Physical models and Combos share.
func modelFields(example, strategy, options string) []fieldSpec {
	return []fieldSpec{
		{key: "name", label: "Name", placeholder: "e.g. " + example, help: "The model name clients ask for"},
		{key: strategy, label: "Strategy"},
		{key: options, label: "Strategy options", placeholder: "{}", help: "A number or a JSON object, as the strategy defines it", advanced: true},
		{key: "discoverable", label: "Exposed to clients", help: "Listed in /v1/models", toggle: true},
	}
}

func physicalModelEditFields() []fieldSpec { return physicalModelFields()[1:] }

func comboModelFields() []fieldSpec {
	return append(modelFields("junior", "strategy", "strategyOptions"), moreField)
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
	return []fieldSpec{
		{key: "name", label: "Name", placeholder: "e.g. OpenRouter", help: "Only shown here"},
		{key: "prefix", label: "Prefix", placeholder: "e.g. openrouter", help: "Starts the ID of every route, such as openrouter/glm-5.3"},
		{key: "baseURL", label: "Base URL", placeholder: "e.g. https://api.example/v1", help: "The provider's API address, up to the version"},
		{key: "protocol", label: "Protocol", choices: protocolChoices},
		{key: "authMode", label: "Sign-in", choices: signInChoices},
		moreField,
		{key: "modelsPath", label: "Models path", placeholder: "/models", help: "Where the model list is, after the base URL", advanced: true},
		{key: "definitionId", label: "Definition", placeholder: "follows the protocol", help: "The built-in adapter for this provider; blank follows the protocol", advanced: true},
		{key: "definitionContractVersion", label: "Definition version", placeholder: "1", help: "Contract version of that adapter", advanced: true},
	}
}

const accountNameHelp = "Tells this account apart from others of the same provider"

// ownerField is asked for only when the form was not opened from a provider.
func ownerField(providerID string) fieldSpec {
	return fieldSpec{key: "providerNodeId", label: "Provider ID", help: "Open the provider first to fill this in", hidden: providerID != ""}
}

func accountCostFields() []fieldSpec {
	return []fieldSpec{
		{key: "billing", label: "Billing", choices: billingChoices},
		{key: "priority", label: "Priority", placeholder: "100", help: "Lower numbers are used first"},
	}
}

func connectionFields(providerID string) []fieldSpec {
	return append([]fieldSpec{
		ownerField(providerID),
		{key: "name", label: "Name", placeholder: "e.g. personal", help: accountNameHelp},
		{key: "credentialType", label: "Sign-in", choices: signInChoices},
		{key: "secret", label: "Key or token", placeholder: "blank when no sign-in is needed", help: "An API key, or OAuth tokens as JSON", secret: true},
	}, accountCostFields()...)
}

func accountFormTitle(node providerNode) string { return join("Add account", node.Name) }

// setupLabel turns a name such as access_token into words.
func setupLabel(name string) string {
	if name == "secret" {
		return "Key"
	}
	words := strings.ReplaceAll(name, "_", " ")
	return strings.ToUpper(words[:min(1, len(words))]) + words[min(1, len(words)):]
}

func connectionEditFields() []fieldSpec {
	return append(append([]fieldSpec{
		{key: "name", label: "Name", placeholder: "e.g. personal", help: accountNameHelp},
		{key: "secret", label: "New key", placeholder: "blank keeps the current one", help: "Replaces the stored key or token", secret: true},
	}, accountCostFields()...), moreField,
		fieldSpec{key: "credentialType", label: "Sign-in", choices: signInChoices, advanced: true})
}

func newCustomModelForm(providerNodeID string, connectionIDs []string, existing *catalogModel) *formState {
	form := buildForm("Add a model ID", control.CustomModelsUpsert.Name(), append(customModelFields(), moreField, fieldSpec{key: "id", label: "Catalog ID", placeholder: "generated on save", advanced: true}), nil)
	form.extra["providerNodeId"] = providerNodeID
	form.extra["kind"] = "custom"
	if existing != nil {
		form = buildForm("Edit model ID", control.CustomModelsUpsert.Name(), customModelFields(), map[string]string{"externalId": existing.ExternalID, "displayName": existing.DisplayName})
		form.extra["id"] = existing.ID
		form.extra["providerNodeId"] = existing.NodeID
		form.extra["kind"] = existing.Kind
		form.extra["profile"] = existing.Profile
		form.extra["limits"] = existing.Limits
	}
	form.typedConnectionIDs = append([]string(nil), connectionIDs...)
	return form
}

func customModelFields() []fieldSpec {
	return []fieldSpec{
		{key: "externalId", label: "Model ID", placeholder: "e.g. vendor/model-name", help: "Exactly as the provider spells it"},
		{key: "displayName", label: "Name", placeholder: "e.g. My model", help: "Only shown here"},
	}
}

func newInferenceTestForm(connectionID string) *formState {
	form := buildForm("Try a model · the provider may charge for it", control.ConnectionsTestInference.Name(), []fieldSpec{{key: "modelId", label: "Model ID", placeholder: "e.g. vendor/model-name", help: "Exactly as the provider spells it"}}, nil)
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
	operations := make([]choice, 0, len(choices))
	for _, operation := range choices {
		operations = append(operations, choice{value: string(operation.ID), label: string(operation.ID)})
	}
	form := buildForm("Try an operation · it may cost money or create things", control.ConnectionsTestOperation.Name(), []fieldSpec{
		{key: "operation", label: "Operation", choices: operations},
		{key: "modelId", label: "Model ID", placeholder: "e.g. vendor/model-name", help: "Exactly as the provider spells it"},
		{key: "payload", label: "Request", placeholder: `{"input":"..."}`, help: "The operation's JSON body, on one line"},
		{key: "artifactFiles", label: "Files", placeholder: `[]`, help: `JSON list: [{"role":"…","path":"/local/file","mediaType":"…"}]`},
	}, map[string]string{"operation": operations[0].value})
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
		if key == "esc" {
			if f.memberMode {
				f.memberMode = false
				f.focus(f.active)
				return f, nil, false, nil, nil
			}
			return nil, nil, false, nil, nil
		}
		if key == "ctrl+s" {
			if f.hasMembers() && f.method != control.CustomModelsUpsert.Name() && f.memberCount() == 0 {
				f.memberMode = true
				f.inputs[f.active].Blur()
				return f, nil, false, nil, fmt.Errorf("nothing is in it yet · a adds from a list")
			}
			params, err := f.Params()
			f.goTo(err)
			return f, nil, true, params, err
		}
		if f.hasMembers() {
			if f.memberMode {
				switch key {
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
					if f.memberCursor < f.memberCount()-1 {
						f.memberCursor++
					} else if key == "down" { // the next j would be typed into the field
						f.leaveMembers(false)
					}
				case "k", "up":
					if f.memberCursor > 0 {
						f.memberCursor--
					} else if key == "up" {
						f.leaveMembers(true)
					}
				case "left":
					f.leaveMembers(true)
				}
				return f, nil, false, nil, nil
			}
		}
		if f.updateField(key, keyMsg.Key().Text) {
			return f, nil, false, nil, nil
		}
		switch key {
		case "down", "enter":
			next := f.neighbour(1)
			if next < 0 && f.hasMembers() {
				f.enterMembers(0)
				return f, nil, false, nil, nil
			}
			if next < 0 {
				next = f.edge(false)
			}
			f.focus(next)
			return f, nil, false, nil, nil
		case "up":
			next := f.neighbour(-1)
			if next < 0 && f.hasMembers() {
				f.enterMembers(max(0, f.memberCount()-1))
				return f, nil, false, nil, nil
			}
			if next < 0 {
				next = f.edge(true)
			}
			f.focus(next)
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

// The fields and the members below them are one circle.
func (f *formState) enterMembers(cursor int) {
	f.memberMode, f.memberCursor = true, cursor
	f.inputs[f.active].Blur()
}

func (f *formState) leaveMembers(up bool) {
	f.memberMode = false
	f.focus(f.edge(up))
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
		if field.key == moreField.key || field.key == "preset" {
			continue // these steer the form
		}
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
					return nil, fieldError{field.key, field.label + " must be a positive number"}
				}
				params[field.key] = number
				continue
			}
			number, err := strconv.Atoi(value)
			if err != nil {
				return nil, fieldError{field.key, field.label + " must be a whole number"}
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
			return nil, fieldError{required, fieldName(f, required) + " is required"}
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
			return nil, fieldError{"credentialType", "choose one of the provider's ways to sign in"}
		}
		if f.hasAuthSchema {
			for _, field := range f.authSchema {
				if field.Required && authValues[field.Name] == "" {
					return nil, fieldError{"auth:" + field.Name, setupLabel(field.Name) + " is required"}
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
				return nil, fieldError{"secret", "a key or token is required for this way to sign in"}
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
