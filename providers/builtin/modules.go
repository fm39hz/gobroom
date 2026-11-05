// Package builtin is the stock binary's composition root for provider modules.
package builtin

import (
	"github.com/fm39hz/gobroom/pkg/provider"
	"github.com/fm39hz/gobroom/providers/codex"
	"github.com/fm39hz/gobroom/providers/opencodefree"
)

func Modules() []provider.RuntimeModule {
	return []provider.RuntimeModule{opencodefree.Module{}, codex.Module{}}
}
