package kernel

import (
	"encoding/json"
	"mime"
	"strings"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/jsonvalue"
	"github.com/fm39hz/gobroom/internal/normalize"
)

// imageInputFeature interprets image format evidence. It is a semantic feature
// primitive; scheduling does not inspect client or provider wire formats.
type imageInputFeature struct{}

func (imageInputFeature) Evaluate(capability Capability, raw json.RawMessage) (bool, string) {
	if capability.State != SupportNative {
		return false, "image input is not native and unconditional"
	}
	var request normalize.ImageInputConstraints
	if err := jsonvalue.UnmarshalStrict(raw, &request); err != nil || len(request.MediaTypes) > 64 || len(request.MediaTypes) == 0 && !request.Unknown {
		return false, "invalid image input constraints"
	}
	requested := make([]string, 0, len(request.MediaTypes))
	for _, format := range request.MediaTypes {
		media, ok := imageMIME(format)
		if !ok {
			return false, "invalid requested image MIME type"
		}
		requested = append(requested, media)
	}
	// An omitted list declares no additional format restriction. It does not
	// turn unknown image support into native support or infer any MIME type.
	if len(capability.Formats) == 0 {
		return true, ""
	}
	if len(capability.Formats) > 64 {
		return false, "image format evidence exceeds its bound"
	}
	allowed := make(map[string]bool, len(capability.Formats))
	for _, format := range capability.Formats {
		media, ok := imageMIME(format)
		if !ok {
			return false, "invalid advertised image MIME type"
		}
		allowed[media] = true
	}
	if request.Unknown {
		return false, "image MIME type is unknown for a format-restricted source"
	}
	for _, media := range requested {
		if !allowed[media] {
			return false, "image MIME type is outside the source format constraint"
		}
	}
	return true, ""
}

func imageMIME(value string) (string, bool) {
	media, _, err := mime.ParseMediaType(value)
	return media, err == nil && strings.HasPrefix(media, "image/") && !strings.Contains(media, "*")
}

func RegisterBuiltinFeatureExtensions(catalog *extensions.Catalog) error {
	schemaRef := extensions.Ref{Kind: extensions.SchemaKind, ID: "gobroom.feature.image-input.constraints", ContractVersion: 1}
	shape, err := extensions.BindSchemaDocument(schemaRef, json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"mediaTypes":{"type":"array","minItems":1,"maxItems":64,"items":{"type":"string","maxLength":256}},"unknown":{"type":"boolean"}},"anyOf":[{"required":["mediaTypes"]},{"required":["unknown"],"properties":{"unknown":{"const":true}}}]}`))
	if err != nil {
		return err
	}
	if err := catalog.RegisterSchema(schemaRef, shape); err != nil {
		return err
	}
	return catalog.Register(extensions.Descriptor{Ref: normalize.ImageInputFeatureRef(), ImplementationVersion: "1", DisplayName: "Image input formats", Description: "Enforces a source's declared image MIME constraints without fetching or guessing media.", InputSchemaRef: &schemaRef}, func(json.RawMessage) (any, error) {
		return imageInputFeature{}, nil
	})
}
