package tui

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/extensions"
)

// fieldSpec describes one row of a form. A field with choices is picked with
// the arrow keys and a toggle is switched with Space; neither is typed.
type fieldSpec struct {
	key, label, placeholder string
	help                    string // one line, shown while the field is active
	secret                  bool
	authName                string
	choices                 []choice
	toggle                  bool
	advanced                bool // only under "More settings"
	hidden                  bool // known from where the form was opened
}

type choice struct{ value, label, help string }

// moreField is the row that shows or hides the advanced fields after it.
var moreField = fieldSpec{key: "more", label: "More settings", help: "Rarely needed"}

// fieldError is a problem with one field, so the form can go there.
type fieldError struct{ key, message string }

func (e fieldError) Error() string { return e.message }

var (
	protocolChoices = []choice{
		{"openai_chat", "OpenAI Chat Completions", "What most compatible providers speak"},
		{"openai_responses", "OpenAI Responses", "The newer OpenAI API"},
		{"anthropic", "Anthropic Messages", "Claude and compatible providers"},
		{"gemini", "Google Gemini", "The native Gemini API"},
	}
	signInChoices = []choice{
		{"api_key", "API key", "Each account has its own key"},
		{"oauth2", "Browser sign-in (OAuth)", "Each account signs in on the provider's page"},
		{"none", "None", "The provider asks for nothing"},
	}
	billingChoices = []choice{
		{"auto", "Automatic", "The provider's prices and balance are right"},
		{"free", "Everything is free", "Nothing on this account costs money"},
		{"free_models", "Only free models", "Paid models of this account are hidden"},
		{"plan", "Subscription", "The account has a plan; models in it cost nothing extra"},
		{"metered", "Pay per token", "Every request is charged"},
	}
	presetChoices = []choice{
		{"openai", "OpenAI", "Fills in the fields below"},
		{"anthropic", "Anthropic", "Fills in the fields below"},
		{"custom", "Other provider", "Anything that speaks one of the protocols"},
	}
)

// options are the choices of a field. A stored value this version does not
// know stays available, so that saving does not change it.
func (f *formState) options(index int) []choice {
	spec, value := f.fields[index], f.inputs[index].Value()
	if len(spec.choices) == 0 || value == "" || slices.ContainsFunc(spec.choices, func(c choice) bool { return c.value == value }) {
		return spec.choices
	}
	return append(slices.Clone(spec.choices), choice{value: value, label: value})
}

func (f *formState) chosen(index int) (choice, int) {
	for at, option := range f.options(index) {
		if option.value == f.inputs[index].Value() {
			return option, at
		}
	}
	return choice{label: "choose one"}, -1
}

// choose moves the active field to another of its choices.
func (f *formState) choose(delta int) {
	options := f.options(f.active)
	_, at := f.chosen(f.active)
	if at < 0 && delta < 0 {
		at = 0
	}
	next := options[(at+delta+len(options))%len(options)].value
	switch key := f.fields[f.active].key; {
	case key == "preset":
		f.replaceWith(newProviderPresetForm(next))
	case key == "credentialType" && len(f.authModes) > 0:
		f.setConnectionAuthMode(slices.IndexFunc(f.authModes, func(mode control.AuthMode) bool { return mode.CredentialType == next }))
	default:
		f.inputs[f.active].SetValue(next)
		if key == "protocol" {
			f.followProtocol(next)
		}
	}
}

// replaceWith swaps in a form with other fields, at the same size.
func (f *formState) replaceWith(form *formState) {
	if f.width > 0 {
		form.SetWidth(f.width)
	}
	*f = *form
}

// followProtocol drops the definition of another protocol; the daemon picks
// the one that fits. The original pair comes back together.
func (f *formState) followProtocol(protocol string) {
	definition, version := "", "1"
	if protocol == f.initial["protocol"] {
		definition, version = f.initial["definitionId"], cmp.Or(f.initial["definitionContractVersion"], "1")
	}
	if index := formFieldIndex(f, "definitionId"); index >= 0 {
		f.inputs[index].SetValue(definition)
	}
	if index := formFieldIndex(f, "definitionContractVersion"); index >= 0 {
		f.inputs[index].SetValue(version)
	}
}

func (f *formState) showsMore() bool {
	index := formFieldIndex(f, moreField.key)
	return index < 0 || f.inputs[index].Value() == "true"
}

func (f *formState) visible(index int) bool {
	spec := f.fields[index]
	if spec.key == "strategyOptions" || spec.key == "policyOptions" {
		return f.showsMore() || f.takesTurns()
	}
	return !spec.hidden && (!spec.advanced || f.showsMore())
}

// takesTurns says whether the strategy has the one option people change.
func (f *formState) takesTurns() bool {
	ref, _ := f.extra["strategyRef"].(extensions.Ref)
	return ref == control.StrategyRef("round-robin-fallback", 1)
}

// neighbour is the next visible field in a direction, or -1 past the end.
func (f *formState) neighbour(delta int) int {
	for index := f.active + delta; index >= 0 && index < len(f.fields); index += delta {
		if f.visible(index) {
			return index
		}
	}
	return -1
}

// edge is the first or the last visible field.
func (f *formState) edge(last bool) int {
	at := 0
	for index := range f.fields {
		if f.visible(index) {
			at = index
			if !last {
				break
			}
		}
	}
	return at
}

// goTo makes the field behind a problem active, also when it was hidden.
func (f *formState) goTo(err error) {
	var problem fieldError
	if !errors.As(err, &problem) {
		return
	}
	index := formFieldIndex(f, problem.key)
	if index < 0 {
		return
	}
	if !f.visible(index) {
		f.inputs[formFieldIndex(f, moreField.key)].SetValue("true")
	}
	f.memberMode = false
	f.focus(index)
}

func (f *formState) label(index int) string {
	if key := f.fields[index].key; (key == "strategyOptions" || key == "policyOptions") && f.takesTurns() {
		return "Requests per turn"
	}
	return f.fields[index].label
}

// labelWidth counts hidden fields too, so that showing them moves nothing.
func (f *formState) labelWidth(width int) int {
	longest := 0
	for index := range f.fields {
		longest = max(longest, lipgloss.Width(f.label(index)))
	}
	return min(longest, 28, width/3)
}

// SetWidth fits the inputs beside their labels in a popup of this width.
func (f *formState) SetWidth(width int) {
	f.width = width
	room := max(8, width-f.labelWidth(width)-5)
	for index := range f.inputs {
		f.inputs[index].SetWidth(room)
	}
}

func (f *formState) fieldRow(index, width int) string {
	active := !f.memberMode && index == f.active
	marker, style := "  ", muted
	if active {
		marker, style = "› ", accentStyle
	}
	column := f.labelWidth(width)
	label := padRight(ansi.Truncate(f.label(index), column, "…"), column)
	return style.Render(marker+label) + "  " + f.fieldValue(index, active)
}

func (f *formState) fieldValue(index int, active bool) string {
	spec := f.fields[index]
	value := f.inputs[index].Value()
	switch {
	case spec.key == moreField.key:
		hidden := 0
		for _, field := range f.fields {
			if field.advanced {
				hidden++
			}
		}
		if value == "true" {
			return muted.Render("shown")
		}
		return muted.Render(fmt.Sprintf("%d hidden", hidden))
	case spec.toggle:
		if value == "true" {
			return "[x] On"
		}
		return "[ ] Off"
	case len(spec.choices) > 0:
		option, at := f.chosen(index)
		if !active {
			return option.label
		}
		return boldStyle.Render(option.label) + muted.Render(fmt.Sprintf("  ‹ %d of %d ›", at+1, len(f.options(index))))
	case spec.key == "strategy" || spec.key == "policy":
		return value + muted.Render(" · "+strategyMeaning(value))
	default:
		return f.inputs[index].View()
	}
}

// fieldHelp explains the active field in one line.
func (f *formState) fieldHelp() string {
	if f.memberMode {
		if f.method == control.CustomModelsUpsert.Name() {
			return "Only these accounts get its requests"
		}
		return "Used from top to bottom, unless the strategy says otherwise"
	}
	spec := f.fields[f.active]
	switch {
	case len(spec.choices) > 0:
		option, _ := f.chosen(f.active)
		return cmp.Or(option.help, spec.help)
	case spec.key == "strategy" || spec.key == "policy":
		return "Which one answers a request, and which comes next when it fails"
	}
	return spec.help
}

const tabHasNoOption = "Tab changes a choice, and there is none here · Ctrl+N / Ctrl+P move between fields"

// hasOptions reports whether Tab has something to change. It never moves:
// a key that moves from some fields and changes others would change by accident.
func (f *formState) hasOptions() bool {
	if f.memberMode || f.setup != nil {
		return false // a setup form cycles its own options
	}
	spec := f.fields[f.active]
	return spec.toggle || spec.key == moreField.key || len(spec.choices) > 0
}

// fieldKeys names the key that changes the active field, if typing does not.
func (f *formState) fieldKeys() string {
	spec := f.fields[f.active]
	switch {
	case spec.key == moreField.key:
		return "tab show / hide"
	case spec.toggle:
		return "tab on / off"
	case len(spec.choices) > 0:
		return "tab choose"
	case spec.key == "strategy" || spec.key == "policy":
		return "tab choose"
	}
	return ""
}

// updateField handles the keys of fields that are not typed.
func (f *formState) updateField(key string, text string) bool {
	spec := f.fields[f.active]
	typed := text != "" || key == "backspace" || key == "delete"
	switch {
	case spec.toggle || spec.key == moreField.key:
		if key == "space" || key == "tab" || key == "shift+tab" || key == "enter" && !spec.toggle {
			on, _ := strconv.ParseBool(f.inputs[f.active].Value())
			f.inputs[f.active].SetValue(strconv.FormatBool(!on))
			return true
		}
		return typed
	case len(spec.choices) > 0:
		switch key {
		case "right", "space", "tab":
			f.choose(1)
			return true
		case "left", "shift+tab":
			f.choose(-1)
			return true
		}
		return typed
	case spec.key == "strategy" || spec.key == "policy":
		return typed // Enter opens the list
	}
	return false
}

// signInOptions are the ways to sign in a provider definition declares.
func signInOptions(modes []control.AuthMode) []choice {
	options := make([]choice, 0, len(modes))
	for _, mode := range modes {
		option := choice{value: mode.CredentialType, label: mode.CredentialType}
		for _, known := range signInChoices {
			if known.value == mode.CredentialType {
				option = known
			}
		}
		options = append(options, option)
	}
	return options
}

func fieldName(f *formState, key string) string {
	if index := formFieldIndex(f, key); index >= 0 {
		return strings.TrimSpace(f.fields[index].label)
	}
	return key
}
