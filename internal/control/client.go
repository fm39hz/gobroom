package control

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
)

// Call runs one method and decodes its typed result. Fields a newer daemon
// added are ignored.
func Call[P, R any](ctx context.Context, path string, method Method[P, R], input P) (R, error) {
	var result R
	params, err := EncodeParams(input)
	if err != nil {
		return result, err
	}
	response, err := Do(ctx, path, Request{Method: method.Name(), Params: params})
	if err != nil {
		return result, err
	}
	return DecodeResult(method, response)
}

// DecodeResult binds a raw response to the result type of its method.
func DecodeResult[P, R any](_ Method[P, R], response Response) (R, error) {
	var result R
	raw, err := json.Marshal(response.Result)
	if err == nil {
		err = json.Unmarshal(raw, &result)
	}
	return result, err
}

// Do sends one envelope as is. Use it only where the method is chosen at run
// time; a refusal is returned as *Error.
func Do(ctx context.Context, path string, request Request) (Response, error) {
	if err := ctx.Err(); err != nil {
		return Response{}, err
	}
	payload, err := json.Marshal(request)
	if err != nil {
		return Response{}, err
	}
	if len(payload) > MaxMessageBytes {
		return Response{}, fmt.Errorf("IPC request exceeds size limit")
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://gobroom.local"+EndpointPath, bytes.NewReader(payload))
	if err != nil {
		return Response{}, err
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	return callRequest(ctx, path, httpRequest, request.Method)
}

func callRequest(ctx context.Context, path string, httpRequest *http.Request, method string) (Response, error) {
	var dialer net.Dialer
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", path)
		},
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	httpResponse, err := client.Do(httpRequest)
	if err != nil {
		if ctx.Err() != nil {
			return Response{}, ctx.Err()
		}
		return Response{}, err
	}
	defer httpResponse.Body.Close()
	limited := &io.LimitedReader{R: httpResponse.Body, N: MaxMessageBytes + 1}
	var response Response
	decodeErr := DecodeEnvelope(limited, &response)
	if ctx.Err() != nil {
		return Response{}, ctx.Err()
	}
	if limited.N == 0 {
		return Response{}, fmt.Errorf("IPC response exceeds size limit")
	}
	if decodeErr != nil {
		return Response{}, decodeErr
	}
	if !response.OK {
		return response, &Error{Method: method, Code: response.Code, Message: response.Error}
	}
	if httpResponse.StatusCode != http.StatusOK {
		return response, fmt.Errorf("IPC %s: HTTP status %d", method, httpResponse.StatusCode)
	}
	return response, nil
}
