// Package opencodefree composes the public OpenCode lane from Gobroom provider
// primitives. It owns upstream wire requirements, never scheduler policy.
package opencodefree

import (
	_ "embed"

	"github.com/fm39hz/gobroom/pkg/provider"
)

//go:embed manifest.json
var manifest []byte

type Module struct{}

func (Module) ModuleDescriptor() provider.ModuleRef {
	return provider.ModuleRef{ID: "gobroom.providers.opencodefree", Version: "1", HostContractVersion: provider.RuntimeModuleHostContractVersion}
}
func (Module) Register(runtime *provider.RuntimeRegistry) error {
	classifier, err := newOutcomeClassifier()
	if err != nil {
		return err
	}
	if err = runtime.RegisterErrorClassifier(classifier); err != nil {
		return err
	}
	if err := registerNetwork(runtime); err != nil {
		return err
	}
	if err := runtime.RegisterRequestCodec(newChatCodec(true)); err != nil {
		return err
	}
	_, decoder := provider.NewChatCodecs()
	if err := runtime.RegisterResponseDecoder(profileDecoder{base: decoder}); err != nil {
		return err
	}
	source, err := newModelsSource()
	if err != nil {
		return err
	}
	if err = runtime.RegisterModelSource(source); err != nil {
		return err
	}
	return runtime.LoadDefinitionJSON(manifest)
}
