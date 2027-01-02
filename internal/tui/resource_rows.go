package tui

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/extensions"
)

func providerEntry(value providerNode) entry {
	verdict := value.Name + " · enabled"
	if !value.Enabled {
		verdict = value.Name + " · disabled, none of its accounts is used"
	}
	r := newReport(verdict)
	r.row("Models", when(value.Prefix != "", "named "+value.Prefix+"/…"))
	r.row("Endpoint", value.BaseURL)
	r.row("Speaks", string(value.Protocol))
	r.row("Sign-in", strings.ReplaceAll(string(value.AuthMode), "_", " "))
	r.ids("Definition", fmt.Sprintf("%s@%d", value.DefinitionID, value.DefinitionContractVersion), "ID", value.ID)
	item := entry{key: value.ID, title: value.Name, summary: join(value.Prefix, when(!value.Enabled, "disabled")), parentID: value.ID, payload: value}
	item.show(r)
	return item
}

func connectionEntry(value connection, provider string) entry {
	title, verdict := value.Name, value.Name+" · ready to use"
	switch {
	case value.NeedsSignIn:
		title += " · not signed in"
		verdict = value.Name + " · not signed in, press D"
	case !value.Enabled:
		verdict = value.Name + " · disabled, not used for requests"
	}
	r := newReport(verdict)
	r.row("Provider", provider)
	r.row("Signs in", strings.ReplaceAll(string(value.CredentialType), "_", " "))
	r.row("Email", value.Email)
	r.row("Priority", fmt.Sprintf("%d · lower is tried first", value.Priority))
	r.row("Billing", billingText(string(value.Billing)))
	r.ids("ID", value.ID)
	item := entry{key: value.ID, title: title, summary: join(fmt.Sprintf("priority %d", value.Priority), when(!value.Enabled, "disabled")), parentID: value.ProviderNodeID, payload: value}
	item.show(r)
	return item
}

func billingText(billing string) string {
	switch billing {
	case "":
		return "worked out from the provider's prices and balance"
	case "free":
		return "free, as you declared"
	case "free_models":
		return "only models priced at zero, as you declared"
	case "plan":
		return "subscription, as you declared"
	}
	return "paid per token, as you declared"
}

func catalogModelEntry(value catalogModel, name, provider string) entry {
	supported, _ := capabilityWords(value.Profile)
	r := newReport("In the catalog of " + cmp.Or(provider, "an unknown provider"))
	r.row("Added", when(value.Kind == "custom", "by hand"))
	r.row("Accounts", when(len(value.ConnectionIDs) > 0, plural(len(value.ConnectionIDs), "account")+" assigned"))
	r.capabilities(value.Profile)
	r.ids("Upstream", value.ExternalID, "Catalog", value.ID)
	item := entry{key: value.ID, title: name, summary: strings.Join(supported, ", "), parentID: value.NodeID, routeRef: name, payload: value}
	item.show(r)
	return item
}

func discoveredEntry(value discoveredRoute, provider string, priorities map[string]int) entry {
	usable := 0
	for _, evidence := range value.ConnectionAvailability {
		if connectionEvidenceAllowsRoute(evidence) {
			usable++
		}
	}
	verdict, problem := "Usable through "+plural(usable, "account"), ""
	switch {
	case !value.Enabled:
		verdict, problem = "Disabled, never used", "disabled"
	case usable == 0 && len(value.ConnectionAvailability) == 0:
		verdict, problem = "Not usable · no account is known to have it", "no account"
	case usable == 0:
		verdict, problem = "Not usable · no account may use it", "no usable account"
	}
	// The server is where the route is, not what it offers.
	offer, server := strings.TrimPrefix(value.ExternalID, value.Server+":"), ansi.Truncate(cmp.Or(value.ServerName, value.Server), 24, "…")
	name := value.ProviderPrefix + "/" + offer
	r := newReport(verdict)
	r.row("Provider", provider)
	r.row("Server", server)
	r.row("Limits", limitsText(value.Limits))
	r.capabilities(value.Profile)
	r.row("Added", when(value.Kind == "custom", "by hand"))
	if len(value.ConnectionAvailability) > 0 {
		r.section("Accounts")
		for _, evidence := range value.ConnectionAvailability {
			account := evidence.ConnectionName
			if account == "" {
				account = evidence.ConnectionID
			}
			if account == "" {
				account = "unknown account"
			}
			priority := ""
			if number, ok := priorities[evidence.ConnectionID]; ok {
				priority = fmt.Sprintf("priority %d", number)
			}
			status := evidence.Status
			if status == "" {
				status = "never checked"
			}
			r.line(join(account, status, when(!evidence.Enabled, "account disabled"), priority))
		}
	}
	r.ids("Upstream", value.ExternalID, "Route", value.ID)
	item := entry{key: value.ID, title: name, summary: join(problem, provider, server, contextText(value.Limits)), parentID: value.ProviderNodeID, routeRef: name, kind: "source", payload: value}
	item.show(r)
	return item
}

// physicalEntry describes a model by the routes that can serve it. users are
// the Combos that contain it.
func physicalEntry(value physicalModel, routes map[string]entry, users []string, providers []providerNode, ranks standings) entry {
	type source struct{ name, facts, problem string }
	sources := make([]source, 0, len(value.Sources))
	usable := 0
	for _, reference := range value.Sources {
		row, ok := routes[reference.RouteID]
		if !ok {
			sources = append(sources, source{name: reference.RouteID, problem: "no longer in any catalog"})
			continue
		}
		route := row.payload.(discoveredRoute)
		item := source{name: row.title}
		item.facts = join(when(route.ProviderNodeID != "", providerLabel(route.ProviderNodeID, providers)), limitsText(route.Limits), when(reference.Fidelity != "" && reference.Fidelity != "exact", string(reference.Fidelity)))
		if hasAvailableAccount(route) {
			usable++
		} else {
			item.problem, _, _ = strings.Cut(row.summary, " · ")
		}
		sources = append(sources, item)
	}
	total := len(value.Sources)
	verdict, state := "Ready · "+plural(total, "route"), "" // a row names only what is wrong
	switch {
	case !value.Enabled:
		verdict, state = "Disabled", "disabled"
	case total == 0:
		verdict, state = "Cannot answer · it has no route", "no route"
	case usable == 0:
		verdict, state = "Cannot answer · none of its "+plural(total, "route")+" is usable", "no usable route"
	case usable < total:
		verdict = fmt.Sprintf("Ready · %d of %d routes usable", usable, total)
		state = fmt.Sprintf("%d/%d routes", usable, total)
	}

	guaranteed, available := value.Projection.Limits, value.Projection.AvailableLimits
	if none := (control.TokenLimits{}); guaranteed == none && available == none {
		guaranteed = value.Limits
	}
	r := newReport(verdict)
	r.row("Clients", exposureText(value.Discoverable))
	r.row("Used by", strings.Join(users, ", "))
	r.row("Tries", when(total > 1, strategyMeaning(value.Policy.Ref.ID)))
	r.row("Limits", limitsText(guaranteed))
	if available != guaranteed && available != (control.TokenLimits{}) {
		r.row("Up to", join(limitsText(available), "on some routes"))
	}
	profile := value.Projection.Guaranteed
	if len(profile) == 0 {
		profile = value.Profile
	}
	r.capabilities(profile)
	supported, _ := capabilityWords(profile)
	some, _ := capabilityWords(value.Projection.Available)
	some = slices.DeleteFunc(some, func(name string) bool { return slices.Contains(supported, name) })
	r.row("Some have", strings.Join(some, ", "))
	r.row("Reasoning", reasoningOverride(value.Reasoning))
	if total > 0 {
		r.section("Routes")
		for index, item := range sources {
			r.line(fmt.Sprintf("%d  %s", index+1, item.name))
			if item.problem != "" {
				r.bad("   ! " + item.problem)
			}
			if item.facts != "" {
				r.quiet("   " + item.facts)
			}
		}
	}
	ranks.costReport(r, value.ID, routes)
	ranks.report(r, value.ID)
	r.ids("ID", value.ID)
	summary := join(state, when(value.Discoverable, "exposed"))
	item := entry{key: value.Name, title: value.Name, summary: summary, modelRef: value.Name, modelKind: "physical", publicName: value.Name, exposed: value.Discoverable, inUse: value.Discoverable || len(users) > 0, payload: value}
	item.show(r)
	ranks.annotate(&item, value.ID)
	return item
}

func comboEntry(value comboModel, names map[string]string) entry {
	verdict := "Ready · " + plural(len(value.Members), "member")
	if !value.Enabled {
		verdict = "Disabled"
	} else if len(value.Members) == 0 {
		verdict = "Cannot answer · it has no member"
	}
	r := newReport(verdict)
	r.row("Clients", exposureText(value.Discoverable))
	r.row("Tries", when(len(value.Members) > 1, strategyMeaning(value.Strategy.Ref.ID)))
	r.row("Reasoning", reasoningOverride(value.Reasoning))
	if len(value.Members) > 0 {
		r.section("Members")
		for index, member := range value.Members {
			weight := ""
			if comboUsesWeights(value) {
				weight = fmt.Sprintf("weight %d", max(1, member.Weight))
			}
			name := modelIdentity(names[modelReferenceKey(member)], member.ID)
			r.line(fmt.Sprintf("%d  %s", index+1, join(name, when(member.Kind != "physical", string(member.Kind)), weight)))
		}
	}
	r.ids("ID", value.ID)
	item := entry{key: value.Name, title: value.Name, summary: join(plural(len(value.Members), "member"), when(value.Discoverable, "exposed"), when(!value.Enabled, "disabled")), modelRef: value.Name, modelKind: "combo", publicName: value.Name, exposed: value.Discoverable, payload: value}
	item.show(r)
	return item
}

func quotaEntry(value quotaSnapshot, providers []providerNode) (entry, error) {
	name := value.ModelRef
	if name == "" {
		name = value.WindowName
	}
	operation := ""
	if value.OperationRef.ID != "" {
		operation = value.OperationRef.Key()
		name += " · " + operation
	}
	left := "amount left unknown"
	if value.Remaining != nil {
		left = fmt.Sprintf("%.0f left", *value.Remaining)
		if *value.Remaining <= 0 {
			left = "used up"
		}
		if value.Limit != nil {
			left += fmt.Sprintf(" of %.0f", *value.Limit)
		}
	}
	observeOnly := value.RoutingEffect == "observe"
	resets, resetsShort := "", ""
	if value.ResetAt != nil {
		resets, resetsShort = fullTime(*value.ResetAt), "resets "+shortTime(*value.ResetAt)
	}
	r := newReport(name + " · " + left)
	r.row("Window", value.WindowName)
	r.row("Used", when(value.Used > 0, fmt.Sprintf("%.0f", value.Used)))
	r.row("Resets", resets)
	if observeOnly {
		r.row("Routing", "observe only, never blocks a route")
	} else {
		r.row("Routing", "routes stop when it is used up")
	}
	r.row("Operation", operation)
	r.row("Provider", providerLabel(value.ProviderNodeID, providers))
	r.row("Known from", join(value.Source, strings.ReplaceAll(value.Authority.String(), "_", " ")))
	r.row("Observed", fullTime(value.ObservedAt))
	r.ids("Connection", value.ConnectionID)
	identity := control.QuotaIdentity{Provider: value.ProviderNodeID, Connection: value.ConnectionID, Model: value.ModelRef, Window: value.WindowName, Operation: value.OperationRef}
	key, err := identity.MarshalText()
	if err != nil {
		return entry{}, err
	}
	item := entry{key: string(key), title: name, summary: join(left, when(observeOnly, "observe only"), resetsShort), parentID: value.ProviderNodeID, payload: value}
	item.show(r)
	return item, nil
}

func transformBindingEntry(value control.TransformBinding) entry {
	scope := string(value.Scope.Kind)
	if value.Scope.ID != "" {
		scope += " " + value.Scope.ID
	}
	state := "enabled"
	if !value.Enabled {
		state = "disabled"
	}
	r := newReport(value.TransformRef.ID + " · " + state)
	r.row("Applies to", scope)
	r.row("Order", fmt.Sprintf("%d", value.Order))
	r.row("If it fails", failureModeText(string(value.FailureMode)))
	var options any
	if len(value.Options) > 0 && json.Unmarshal(value.Options, &options) == nil && !isBlank(options) {
		r.section("Options")
		r.line(pretty(options))
	}
	r.ids("Binding", value.ID, "Transform", value.TransformRef.Key())
	item := entry{key: value.ID, title: value.ID, summary: join(value.TransformRef.ID, scope, when(!value.Enabled, state)), payload: value}
	item.show(r)
	return item
}

func failureModeText(mode string) string {
	switch mode {
	case "", "fail_closed":
		return "the request stops"
	case "safe_fail_open":
		return "the request continues without it"
	}
	return mode
}

func transformEntry(descriptor extensions.Descriptor, schemas map[extensions.Ref]extensions.Schema) entry {
	kind := "Changes the request"
	if descriptor.Ref.Kind == control.ResponseTransformKind {
		kind = "Changes the answer"
	}
	r := newReport(descriptor.DisplayName)
	if descriptor.Description != "" {
		r.line(descriptor.Description)
	}
	r.line("")
	r.row("Kind", kind)
	r.row("May touch", strings.Join(descriptor.LifecycleCapabilities, ", "))
	modes := []string{failureModeText("fail_closed")}
	for _, mode := range descriptor.FailureModes {
		if text := failureModeText(mode); !slices.Contains(modes, text) {
			modes = append(modes, text)
		}
	}
	r.row("If it fails", strings.Join(modes, ", or "))
	if descriptor.OptionsSchemaRef != nil {
		if options := schemaOptions(schemas[*descriptor.OptionsSchemaRef]); len(options) > 0 {
			r.section("Options")
			for _, option := range options {
				r.line(option)
			}
		}
	}
	r.ids("Transform", descriptor.Ref.Key(), "Version", descriptor.ImplementationVersion)
	item := entry{key: descriptor.Ref.Key(), title: descriptor.DisplayName, summary: strings.ToLower(kind), filterValue: descriptor.DisplayName + " " + descriptor.Ref.Key() + " " + descriptor.Description, payload: descriptor}
	item.show(r)
	return item
}

func schemaOptions(schema extensions.Schema) []string {
	var document struct {
		Properties map[string]struct {
			Type        string `json:"type"`
			Description string `json:"description"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if len(schema.Document) == 0 || json.Unmarshal(schema.Document, &document) != nil {
		return nil
	}
	options := make([]string, 0, len(document.Properties))
	for name, field := range document.Properties {
		text := name + " · " + field.Type + when(slices.Contains(document.Required, name), " required")
		options = append(options, text+when(field.Description != "", " — "+field.Description))
	}
	slices.Sort(options)
	return options
}
