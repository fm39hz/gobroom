package quota

import (
	"errors"

	"github.com/fm39hz/gobroom/internal/extensions"
)

// ConstraintRef identifies a host-admitted budget. Group is an explicit
// versioned budget namespace, not a model prefix guessed from provider data.
// Zero Operation means operation-independent; it is never filled implicitly.
type ConstraintRef struct {
	Subject   SubjectRef     `json:"subject"`
	Group     string         `json:"group"`
	Operation extensions.Ref `json:"operation,omitzero"`
}

func (c ConstraintRef) Validate() error {
	if err := c.Subject.Validate(); err != nil {
		return err
	}
	if !validLabel(c.Group) {
		return errors.New("quota constraint requires a bounded group")
	}
	if c.Operation != (extensions.Ref{}) && (c.Operation.Kind != "operation" || c.Operation.Validate() != nil) {
		return errors.New("quota constraint requires an exact operation or an operation-independent scope")
	}
	return nil
}
