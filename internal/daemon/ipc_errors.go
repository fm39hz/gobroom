package daemon

import "github.com/fm39hz/gobroom/internal/control"

func success(request IPCRequest, result any) IPCResponse {
	return IPCResponse{ID: request.ID, OK: true, Result: result}
}

func failure(request IPCRequest, err error) IPCResponse {
	return IPCResponse{ID: request.ID, Code: control.CodeOf(err), Error: control.MessageOf(err)}
}
