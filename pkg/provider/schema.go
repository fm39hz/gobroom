package provider

import (
	"encoding/json"

	"github.com/fm39hz/gobroom/internal/extensions"
)

// BindSchemaDocument binds a JSON shape to its exact registry identity and
// supported dialect. APIs accepting full documents (not shape factories) use
// this to avoid manually constructing registry URIs or overriding $id.
func BindSchemaDocument(ref Ref, shape json.RawMessage) (json.RawMessage, error) {
	return extensions.BindSchemaDocument(ref, shape)
}
