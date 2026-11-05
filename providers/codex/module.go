// Package codex composes Codex's independent OAuth lifecycle and static model
// candidates through GoBroom's public provider contracts.
package codex

import (
	_ "embed"
	"encoding/json"

	"github.com/fm39hz/gobroom/pkg/provider"
)

//go:embed manifest.json
var manifest []byte

var authOptionsSchemaRef = provider.Ref{Kind: provider.SchemaKind, ID: "gobroom.codex.oauth-options", ContractVersion: 1}

var authOptionsSchemaShape = json.RawMessage(`{
	"type":"object",
	"properties":{
		"oauth":{
			"type":"object",
			"properties":{
				"clientId":{"type":"string","minLength":1},
				"authUrl":{"type":"string","format":"uri"},
				"tokenUrl":{"type":"string","format":"uri"},
				"redirectUrl":{"type":"string","format":"uri"},
				"scopes":{"type":"array","items":{"type":"string"}}
			},
			"additionalProperties":false
		},
		"options":{
			"type":["object","null"],
			"properties":{},
			"additionalProperties":false
		}
	},
	"additionalProperties":false
}`)

type Module struct{}

func (Module) ModuleDescriptor() provider.ModuleRef {
	return provider.ModuleRef{ID: "gobroom.providers.codex", Version: "1", HostContractVersion: provider.RuntimeModuleHostContractVersion}
}

func (Module) Register(runtime *provider.RuntimeRegistry) error {
	boundAuthOptionsSchema, err := provider.BindSchemaDocument(authOptionsSchemaRef, authOptionsSchemaShape)
	if err != nil {
		return err
	}
	if err := runtime.RegisterAuthFactoryWithOptionsSchema("codex-oauth", 1, authOptionsSchemaRef, boundAuthOptionsSchema, NewAuthFlow); err != nil {
		return err
	}
	if err := runtime.RegisterModelSource(candidateModels{}); err != nil {
		return err
	}
	if err := registerInference(runtime); err != nil {
		return err
	}
	return runtime.LoadDefinitionJSON(manifest)
}
