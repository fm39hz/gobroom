package modelgraph

import (
	"regexp"
	"slices"
	"strings"
)

// QualifiedIDRule identifies the deterministic rule behind UpstreamName.
// Bump Version when its output changes for any input; reconciliation then
// re-derives the automatic models written by earlier versions.
var QualifiedIDRule = IdentityRuleRef{ID: "qualified-upstream-id", Version: "4"}

// Service tiers that catalogs append to a model ID. They sell the same model
// under different terms.
const (
	TierFree  = "free"
	TierBatch = "batch"
	TierTEE   = "tee"
)

// vendorAliases maps alternative namespaces for a vendor's own models. Gemini's
// API writes "models/" before every name, which says nothing about the vendor.
var vendorAliases = map[string]string{"grok": "x-ai", "kimi": "moonshotai", "deepseek-ai": "deepseek", "zai-org": "z-ai", "models": ""}

// claudeDashedVersion matches Anthropic's native spelling of a minor version,
// such as claude-opus-4-8, but not a trailing date.
var claudeDashedVersion = regexp.MustCompile(`^(claude-.*\d)-(\d)$`)

// UpstreamName is an upstream model ID split into the parts that decide
// identity and display. Dates, sizes and quantizations stay in Model.
type UpstreamName struct {
	Host    string // the server an aggregator's ID addresses; never part of a name
	Folder  string // the path before the vendor, such as a reseller's namespace
	Vendor  string // empty for a bare ID
	Model   string
	Tier    string // empty for the standard tier
	Dynamic bool   // a floating or router-chosen target, not one fixed model
}

// ParseUpstreamName splits one upstream ID. It reports false for IDs outside
// the "folder/vendor/model:tier" shape, which stay opaque. Names of models come
// from CatalogNames, which also knows the rest of the catalog.
func ParseUpstreamName(id UpstreamModelID) (UpstreamName, bool) {
	var name UpstreamName
	value, floating := strings.CutPrefix(strings.ToLower(strings.TrimSpace(string(id))), "~")
	vendor, model := "", value
	if slash := strings.LastIndexByte(value, '/'); slash >= 0 {
		vendor, model = value[:slash], value[slash+1:]
		if slash = strings.LastIndexByte(vendor, '/'); slash >= 0 {
			name.Folder, vendor = vendor[:slash], vendor[slash+1:]
		}
		if vendor == "" {
			return name, false
		}
	}
	if model == "" {
		return name, false
	}
	for _, char := range vendor + model {
		if (char < 'a' || char > 'z') && (char < '0' || char > '9') && !strings.ContainsRune("-_.:", char) {
			return name, false
		}
	}
	if base, suffix, ok := strings.Cut(model, ":"); ok && base != "" && slices.Contains([]string{TierFree, TierBatch, TierTEE}, suffix) {
		model, name.Tier = base, suffix
	} else if base, ok := strings.CutSuffix(model, "-free"); ok && base != "" {
		model, name.Tier = base, TierFree
	}
	if canonical, ok := vendorAliases[vendor]; ok {
		vendor = canonical
	}
	if vendor == "" || vendor == "anthropic" {
		model = claudeDashedVersion.ReplaceAllString(model, "$1.$2")
	}
	tokens := strings.FieldsFunc(model, func(char rune) bool { return strings.ContainsRune("-_.:", char) })
	if len(tokens) == 0 {
		return name, false
	}
	name.Vendor, name.Model = vendor, model
	name.Dynamic = floating || model == "free" || slices.Contains(tokens, "auto") || slices.Contains(tokens, "latest")
	return name, true
}

// Display is the name without its vendor. Tiers stay visible because they
// change what a request costs. Router targets keep a known vendor: "auto" alone
// says nothing about who chooses.
func (n UpstreamName) Display() string {
	base := n.Model
	if n.Router() && n.Vendor != "" {
		base = n.Vendor + "/" + base
	}
	return n.withTier(base)
}

// Router reports whether the ID asks the other side to choose a model, such as
// openrouter/auto, instead of naming one.
func (n UpstreamName) Router() bool {
	if n.Vendor == "" {
		return n.Model == "free" || n.Model == "auto"
	}
	return n.Model == "free" || n.Model == "fusion" || strings.HasPrefix(n.Model, "auto")
}

// Canonical is the vendor-qualified identity, or empty when the name has no
// vendor or names no fixed model.
func (n UpstreamName) Canonical() string {
	if n.Vendor == "" || n.Model == "" || n.Dynamic {
		return ""
	}
	return n.withTier(n.Vendor + "/" + n.Model)
}

// Interactive reports whether the tier belongs in ordinary request routing.
// Batch and TEE offers must be chosen deliberately, never by fallback.
func (n UpstreamName) Interactive() bool { return n.Tier != TierBatch && n.Tier != TierTEE }

func (n UpstreamName) withTier(base string) string {
	if n.Tier == "" {
		return base
	}
	return base + ":" + n.Tier
}
