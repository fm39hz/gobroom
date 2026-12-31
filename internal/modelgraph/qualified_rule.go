package modelgraph

import (
	"slices"
	"strings"
)

// QualifiedIDRule identifies the deterministic rule behind QualifiedIdentity.
// Bump Version when its output changes for any input.
var QualifiedIDRule = IdentityRuleRef{ID: "qualified-upstream-id", Version: "1"}

// QualifiedIdentity derives a canonical identity from an upstream ID that is
// already vendor-qualified, such as "z-ai/glm-5.3". Two providers publishing the
// same qualified ID name the same vendor's model. Only letter case is folded:
// tiers, dates, sizes and quantizations stay part of the identity. Bare IDs
// carry no vendor and floating names ("auto", "latest") name no fixed model, so
// neither resolves.
func QualifiedIdentity(id UpstreamModelID) (string, bool) {
	value := strings.ToLower(strings.TrimSpace(string(id)))
	vendor, model, ok := strings.Cut(value, "/")
	if !ok || vendor == "" || model == "" {
		return "", false
	}
	for _, char := range vendor + model {
		if (char < 'a' || char > 'z') && (char < '0' || char > '9') && !strings.ContainsRune("-_.:", char) {
			return "", false
		}
	}
	tokens := strings.FieldsFunc(model, func(char rune) bool { return strings.ContainsRune("-_.:", char) })
	if len(tokens) == 0 || slices.Contains(tokens, "auto") || slices.Contains(tokens, "latest") {
		return "", false
	}
	return value, true
}
