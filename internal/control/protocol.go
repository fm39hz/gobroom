// Package control is the contract between the daemon and its frontends: the
// envelope, every method with its parameter and result types, and the client.
//
// Frontends import this package and never the daemon, kernel or store. Wire
// types that already have an owner are aliases to it, so each has exactly one
// definition and a changed field breaks the build on both sides.
package control

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/fm39hz/gobroom/internal/jsonvalue"
)

const (
	// EndpointPath carries the protocol version.
	EndpointPath       = "/ipc/v1"
	OperationProbePath = EndpointPath + "/operation-probe"
	MaxMessageBytes    = 32 << 20
)

type Request struct {
	ID     string         `json:"id"`
	Method string         `json:"method"`
	Params map[string]any `json:"params,omitempty"`
}

type Response struct {
	ID     string `json:"id"`
	OK     bool   `json:"ok"`
	Result any    `json:"result,omitempty"`
	// Code classifies Error for programs. It is set on every failure.
	Code  ErrorCode `json:"code,omitempty"`
	Error string    `json:"error,omitempty"`
}

// ErrorCode is the stable, machine-readable half of a control error. Messages
// are for people and may change; frontends branch on the code.
type ErrorCode string

const (
	CodeInvalidRequest ErrorCode = "invalid_request" // the envelope itself is unusable
	CodeUnknownMethod  ErrorCode = "unknown_method"
	CodeInvalidParams  ErrorCode = "invalid_params"
	CodeNotFound       ErrorCode = "not_found"
	CodeDenied         ErrorCode = "denied"   // host policy forbids the call
	CodeConflict       ErrorCode = "conflict" // current state forbids the change
	CodeUnavailable    ErrorCode = "unavailable"
	CodeCancelled      ErrorCode = "cancelled"
	CodeTooLarge       ErrorCode = "too_large"
	CodeFailed         ErrorCode = "failed"
)

// Error is a refusal with a code. Method is set once it reached a caller.
type Error struct {
	Method  string
	Code    ErrorCode
	Message string
}

func (e *Error) Error() string {
	if e.Method == "" {
		return e.Message
	}
	return fmt.Sprintf("IPC %s: %s", e.Method, e.Message)
}

// Fail builds the error a method returns to refuse a call.
func Fail(code ErrorCode, message string) error { return &Error{Code: code, Message: message} }

// Method names one control call and fixes its parameter and result types.
type Method[P, R any] struct{ name string }

func (m Method[P, R]) Name() string { return m.name }

// Spec is a method without its static types, for enumeration.
type Spec struct {
	Name           string
	Params, Result reflect.Type
}

var specs []Spec

// Methods lists the whole protocol in declaration order.
func Methods() []Spec { return append([]Spec(nil), specs...) }

func define[P, R any](name string) Method[P, R] {
	specs = append(specs, Spec{Name: name, Params: reflect.TypeFor[P](), Result: reflect.TypeFor[R]()})
	return Method[P, R]{name: name}
}

// DecodeParams binds parameters to a method's input. Names match without regard
// to case; unknown and repeated names are refused. The error says where but
// never echoes a value, because parameters can be private.
func DecodeParams(params map[string]any, target any) error {
	if params == nil {
		params = map[string]any{}
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return Fail(CodeInvalidParams, "parameters are not valid JSON")
	}
	place, err := jsonvalue.UnmarshalParams(raw, target)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, jsonvalue.ErrUnknownName):
		return Fail(CodeInvalidParams, "unknown parameter "+place)
	default:
		return Fail(CodeInvalidParams, strings.TrimSpace("invalid parameter "+place))
	}
}

// EncodeParams turns a typed input into envelope parameters.
func EncodeParams(input any) (map[string]any, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var params map[string]any
	err = decoder.Decode(&params)
	return params, err
}

// DecodeEnvelope reads exactly one envelope.
func DecodeEnvelope(reader io.Reader, target any) error {
	decoder := json.NewDecoder(reader)
	decoder.UseNumber()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("only one IPC envelope is allowed per request")
		}
		return err
	}
	return nil
}
