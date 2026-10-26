package netpolicy

import (
	"context"
	"errors"
)

// Handle retains only network binding identity, not the frontend's lifetime.
type Handle struct{ binding *binding }

func Capture(ctx context.Context) Handle {
	if ctx == nil {
		return Handle{}
	}
	selected, _ := ctx.Value(bindingContextKey{}).(*binding)
	return Handle{binding: selected}
}

func (h Handle) Validate(ctx context.Context) error {
	if h.binding == nil {
		return ValidateContext(ctx)
	}
	return h.binding.validate(ctx)
}

func (h Handle) Context(parent context.Context) (context.Context, error) {
	if err := h.Validate(parent); err != nil {
		return nil, err
	}
	if h.binding == nil {
		return parent, nil
	}
	if selected, _ := parent.Value(bindingContextKey{}).(*binding); selected != nil && selected != h.binding {
		return nil, ErrStale
	}
	return context.WithValue(parent, bindingContextKey{}, h.binding), nil
}

func IsAdmissionError(err error) bool {
	return errors.Is(err, ErrUnavailable) || errors.Is(err, ErrStale) || errors.Is(err, ErrUnsupportedTransport) || errors.Is(err, errInvalidAssignments) || errors.Is(err, errTransportBudget)
}
