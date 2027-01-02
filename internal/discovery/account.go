package discovery

import (
	"context"
	"fmt"
	"strings"

	"github.com/fm39hz/gobroom/internal/access"
	"github.com/fm39hz/gobroom/internal/provider"
)

const accountReportLimit = 256 << 10

// ReadAccount asks the provider about the account behind one connection. It
// returns the principal the answer is about, so that a report about a replaced
// key can be told apart. It reads only below the provider's own base URL.
func (s Service) ReadAccount(ctx context.Context, nodeID, connectionID string, reader access.Reader) (access.Report, string, error) {
	ctx, node, selected, credential, err := s.selectConnection(ctx, nodeID, connectionID)
	if err != nil {
		return access.Report{}, "", err
	}
	binding, ok := s.Bindings[provider.RuntimeBindingKey(node.DefinitionRef(), provider.OperationModels)]
	if !ok || binding.ModelSource == nil {
		return access.Report{}, "", fmt.Errorf("provider definition %q has no authenticated reads", node.DefinitionID)
	}
	input, lease, _, err := s.openConnection(ctx, node, selected, credential, binding)
	if err != nil {
		return access.Report{}, "", err
	}
	defer lease.Release()
	report, err := reader.Read(ctx, func(ctx context.Context, path string) ([]byte, error) {
		request := input
		request.URL = strings.TrimRight(node.BaseURL, "/") + path
		return provider.FetchAccountJSON(ctx, request, accountReportLimit)
	})
	return report, credential.PrincipalGeneration, err
}
