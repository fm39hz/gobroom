package modelgraph

import (
	"strings"
	"unicode"
)

// CatalogID is one model as a provider's catalog lists it.
type CatalogID struct {
	ProviderID string
	UpstreamID UpstreamModelID
	// Declared is the name the catalog itself gives the model next to its ID.
	// Aggregators publish it because their ID is an address: "server:model".
	Declared string
}

// CatalogNames reads upstream IDs in the light of the whole catalog. One ID
// alone cannot tell an address from a tag ("server:glm-5.3", "gpt-oss:120b"),
// a reseller's folder from a vendor, or whose model a bare name is.
type CatalogNames struct {
	addressed map[string]bool            // providers whose IDs are addresses
	vendors   map[string]bool            // vendors that a provider lists directly
	exact     map[string]map[string]bool // model name to its vendors
	spellings map[string]map[string]bool // spelling-free name to "vendor/model"
}

// NewCatalogNames learns vendors and spellings from IDs that are plain names.
// What sits behind an address or a folder is somebody's relabelling, so it is
// read with that knowledge and never adds to it.
func NewCatalogNames(ids []CatalogID) CatalogNames {
	names := CatalogNames{map[string]bool{}, map[string]bool{}, map[string]map[string]bool{}, map[string]map[string]bool{}}
	for _, id := range ids {
		if host, _ := declaredHost(id); host != "" {
			names.addressed[id.ProviderID] = true
		}
	}
	for _, id := range ids {
		host, rest := names.splitHost(id)
		name, ok := ParseUpstreamName(UpstreamModelID(rest))
		if !ok || host != "" || name.Folder != "" || name.Vendor == "" {
			continue
		}
		names.vendors[name.Vendor] = true
		if !name.Dynamic {
			add(names.exact, name.Model, name.Vendor)
			add(names.spellings, spelling(name.Model), name.Vendor+"/"+name.Model)
		}
	}
	return names
}

func add(sets map[string]map[string]bool, key, value string) {
	if sets[key] == nil {
		sets[key] = map[string]bool{}
	}
	sets[key][value] = true
}

// Name returns the parts of an ID that say which model it is. An ID that fits
// no known shape becomes a name without a vendor; one that names no model at
// all, such as a server on its own, has an empty Model.
func (c CatalogNames) Name(id CatalogID) UpstreamName {
	host, rest := c.splitHost(id)
	name, ok := ParseUpstreamName(UpstreamModelID(rest))
	if !ok {
		return UpstreamName{Host: host, Model: rest}
	}
	name.Host = host
	relayed := host != "" || name.Folder != ""
	if relayed && name.Vendor != "" && !c.vendors[name.Vendor] {
		// A reseller or an uploader. What they call gpt-6 need not be OpenAI's,
		// so the name is readable but claims no identity.
		name.Vendor = ""
		return name
	}
	if name.Dynamic || name.Vendor != "" && (!relayed || c.exact[name.Model][name.Vendor]) {
		return name
	}
	if vendor := only(c.exact[name.Model]); vendor != "" && name.Vendor == "" {
		name.Vendor = vendor
		return name
	}
	if len(c.exact[name.Model]) > 0 {
		return name
	}
	vendor, model, _ := strings.Cut(only(c.spellings[spelling(name.Model)]), "/")
	if model != "" && (name.Vendor == "" || name.Vendor == vendor) {
		name.Vendor, name.Model = vendor, model
	}
	return name
}

func only(set map[string]bool) string {
	if len(set) != 1 {
		return ""
	}
	for value := range set {
		return value
	}
	return ""
}

// splitHost separates the server an ID addresses from the model on it.
func (c CatalogNames) splitHost(id CatalogID) (host, rest string) {
	if host, rest := declaredHost(id); host != "" {
		return host, rest
	}
	value := strings.TrimSpace(string(id.UpstreamID))
	if c.addressed[id.ProviderID] {
		if host, rest, ok := strings.Cut(value, ":"); ok && host != "" {
			return host, rest
		}
		return "", value
	}
	// A tag ends an ID, so a colon before a slash can only end an address.
	if slash := strings.LastIndexByte(value, '/'); slash > 0 {
		if colon := strings.LastIndexByte(value[:slash], ':'); colon > 0 {
			return value[:colon], value[colon+1:]
		}
	}
	return "", value
}

func declaredHost(id CatalogID) (host, rest string) {
	declared := strings.TrimSpace(id.Declared)
	head, ok := strings.CutSuffix(strings.TrimSpace(string(id.UpstreamID)), declared)
	if declared == "" || !ok {
		return "", ""
	}
	if host, ok = strings.CutSuffix(head, ":"); !ok || host == "" {
		return "", ""
	}
	return host, declared
}

// spelling reduces a name to its words and numbers, so that gemma4:31b,
// gemma-4-31b and gpt-6-1-sol, gpt-6.1-sol meet. Numbers stay apart: 5.3 and 53
// are different versions.
func spelling(model string) string {
	var result strings.Builder
	previous := ' '
	for _, char := range model {
		separator := strings.ContainsRune("-_.:", char)
		if separator {
			char = ' '
		}
		if char == ' ' && previous == ' ' {
			continue
		}
		if unicode.IsDigit(char) && unicode.IsLetter(previous) {
			result.WriteByte(' ')
		}
		result.WriteRune(char)
		previous = char
	}
	return strings.TrimSpace(result.String())
}
