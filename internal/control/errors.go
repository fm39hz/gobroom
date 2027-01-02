package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/fm39hz/gobroom/internal/netpolicy"
	"github.com/fm39hz/gobroom/internal/store"
)

// CodeOf classifies any error a control method may return. It is the only
// place where domain errors map to protocol codes.
func CodeOf(err error) ErrorCode {
	var own *Error
	switch {
	case errors.As(err, &own):
		return own.Code
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return CodeCancelled
	case errors.Is(err, store.ErrNotFound), errors.Is(err, sql.ErrNoRows):
		return CodeNotFound
	case errors.Is(err, store.ErrNetworkConfigConflict), errors.Is(err, store.ErrPhysicalSplitStale), errors.Is(err, store.ErrModelReferenced), errors.Is(err, netpolicy.ErrStale):
		return CodeConflict
	case errors.Is(err, store.ErrCredentialBindingUnavailable), errors.Is(err, netpolicy.ErrUnavailable):
		return CodeUnavailable
	default:
		return CodeFailed
	}
}

// MessageOf is the text shown to people.
func MessageOf(err error) string {
	return strings.ReplaceAll(err.Error(), sql.ErrNoRows.Error(), store.ErrNotFound.Error())
}

// HTTPStatus is the status the HTTP control API answers with.
func (code ErrorCode) HTTPStatus() int {
	switch code {
	case "":
		return http.StatusOK
	case CodeInvalidRequest, CodeInvalidParams:
		return http.StatusBadRequest
	case CodeDenied:
		return http.StatusForbidden
	case CodeUnknownMethod, CodeNotFound:
		return http.StatusNotFound
	case CodeConflict:
		return http.StatusConflict
	case CodeTooLarge:
		return http.StatusRequestEntityTooLarge
	case CodeUnavailable, CodeCancelled:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

// WriteHTTPError answers an HTTP control request that failed.
func WriteHTTPError(w http.ResponseWriter, err error) {
	code := CodeOf(err)
	WriteHTTPResult(w, code.HTTPStatus(), struct {
		Error string    `json:"error"`
		Code  ErrorCode `json:"code"`
	}{MessageOf(err), code})
}

// WriteHTTPResult answers an HTTP control request that succeeded.
func WriteHTTPResult(w http.ResponseWriter, status int, result any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(result)
}

// DecodeHTTPBody reads the one JSON value of a bounded HTTP control request.
func DecodeHTTPBody(w http.ResponseWriter, r *http.Request, limit int64, target any) error {
	err := DecodeEnvelope(http.MaxBytesReader(w, r.Body, limit), target)
	var oversized *http.MaxBytesError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &oversized):
		return Fail(CodeTooLarge, "request body exceeds size limit")
	default:
		return Fail(CodeInvalidRequest, "request body must be one JSON object")
	}
}
