package provider

import "github.com/fm39hz/gobroom/internal/normalize"

// ImageInputConstraints is the typed input contract of input.image@1.
type ImageInputConstraints = normalize.ImageInputConstraints

func ImageInputFeatureRef() Ref { return normalize.ImageInputFeatureRef() }

// CompileImageInputRequirements lets custom operation compilers reuse the
// ordinary image MIME contract without duplicating ingress or URI parsing.
func CompileImageInputRequirements(request NormalizedRequest) ([]FeatureRequirement, error) {
	return normalize.CompileImageInputRequirements(request)
}
