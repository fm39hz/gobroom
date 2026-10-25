package discovery

import (
	"context"
	"errors"
)

// Preparation runs provider code with private native values. Keep the cause
// available to Go callers, but never use its uncontrolled text in probe output.
type probePreparationError struct{ cause error }

func (err probePreparationError) Error() string {
	if errors.Is(err.cause, context.Canceled) {
		return "provider request preparation canceled"
	}
	if errors.Is(err.cause, context.DeadlineExceeded) {
		return "provider request preparation deadline exceeded"
	}
	return "provider request preparation failed"
}
func (err probePreparationError) Unwrap() error   { return err.cause }
func safeProbePreparationError(cause error) error { return probePreparationError{cause: cause} }
