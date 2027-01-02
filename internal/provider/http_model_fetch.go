package provider

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/fm39hz/gobroom/internal/kernel"
)

type endpointStatusError struct {
	endpoint string
	status   int
}

func (err endpointStatusError) Error() string {
	return fmt.Sprintf("%s endpoint returned HTTP %d", err.endpoint, err.status)
}

// FetchAccountJSON reads what a provider says about an account with the same
// guards as a model list: bounded, without redirects and without leaking the
// response body or URL into errors.
func FetchAccountJSON(ctx context.Context, input ModelSourceInput, maxBytes int64) ([]byte, error) {
	body, err := fetchModelSourceJSON(ctx, input, maxBytes)
	if status, ok := errors.AsType[endpointStatusError](err); ok {
		status.endpoint = "account"
		return nil, status
	}
	return body, err
}

type modelSourceHTTPError struct{ cause error }

func (modelSourceHTTPError) Error() string     { return "model endpoint request failed" }
func (err modelSourceHTTPError) Unwrap() error { return err.cause }

// The guarded client/credential presentation is shared across model sources.
// Never return provider response bodies or credential-bearing URLs as errors.
func fetchModelSourceJSON(ctx context.Context, input ModelSourceInput, maxBytes int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if maxBytes <= 0 || maxBytes > 8<<20 {
		return nil, errors.New("invalid model response byte bound")
	}
	if err := input.Credential.ValidateRuntimeContext(); err != nil {
		return nil, err
	}
	if input.URL == "" {
		return nil, errors.New("resolved model endpoint URL is required")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, input.URL, nil)
	if err != nil {
		return nil, modelSourceHTTPError{cause: err}
	}
	request.Header = input.Headers.Clone()
	if request.Header == nil {
		request.Header = make(http.Header)
	}
	request.Header.Set("Accept", "application/json")
	if err := kernel.ApplyCredentialPresentation(request.Header, input.Credential, input.Presentation); err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 2 * time.Minute}
	if input.Client != nil {
		copy := *input.Client
		client = &copy
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(request)
	if err != nil {
		return nil, modelSourceHTTPError{cause: err}
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, endpointStatusError{endpoint: "models", status: response.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if err != nil {
		return nil, modelSourceHTTPError{cause: err}
	}
	if int64(len(body)) > maxBytes {
		return nil, errors.New("model response exceeds byte bound")
	}
	return body, nil
}
