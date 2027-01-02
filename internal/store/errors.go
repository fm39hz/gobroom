package store

import (
	"errors"
	"fmt"
)

// ErrNotFound matches every error for a record the caller named that does not
// exist.
var ErrNotFound = errors.New("record not found")

type notFoundError struct{ message string }

func (e *notFoundError) Error() string        { return e.message }
func (e *notFoundError) Is(target error) bool { return target == ErrNotFound }

func notFoundf(format string, args ...any) error {
	return &notFoundError{message: fmt.Sprintf(format, args...)}
}
