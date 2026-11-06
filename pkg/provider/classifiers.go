package provider

import core "github.com/fm39hz/gobroom/internal/provider"

// HTTPJSONClassifier exposes the existing host classifier for module
// composition; it does not add another error or deadline parser.
type HTTPJSONClassifier interface {
	ErrorClassifier
	OutcomeClassifier
	ResponseOutcomeClassifier
}

func NewHTTPJSONClassifier(options HTTPJSONErrorClassifierOptions) (HTTPJSONClassifier, error) {
	configured, err := (core.HTTPJSONErrorClassifier{}).WithOptions(ErrorClassifierOptions{HTTPJSON: &options})
	if err != nil {
		return nil, err
	}
	return configured.(HTTPJSONClassifier), nil
}
