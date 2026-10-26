package netpolicy

import (
	"context"
	"errors"
	"net/http"
)

type bindingContextKey struct{}

// HTTPClient applies the host's selected connection network to the supplied
// protocol client. Standalone callers retain their original client behavior.
func HTTPClient(ctx context.Context, fallback *http.Client) (*http.Client, error) {
	if ctx == nil {
		return nil, errors.New("network client requires a context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if fallback == nil {
		fallback = http.DefaultClient
	}
	selected, _ := ctx.Value(bindingContextKey{}).(*binding)
	if selected == nil {
		return fallback, nil
	}
	if err := selected.validate(ctx); err != nil {
		return nil, err
	}
	return selected.client(fallback)
}

func ValidateContext(ctx context.Context) error {
	if ctx == nil {
		return errors.New("network binding requires a context")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if selected, _ := ctx.Value(bindingContextKey{}).(*binding); selected != nil {
		return selected.validate(ctx)
	}
	return nil
}

// ContextRevision is an opaque admission identity, never a proxy endpoint.
func ContextRevision(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if selected, _ := ctx.Value(bindingContextKey{}).(*binding); selected != nil {
		return selected.revision
	}
	return ""
}
