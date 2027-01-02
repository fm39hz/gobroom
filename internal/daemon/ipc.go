package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"

	"github.com/fm39hz/gobroom/internal/control"
)

type IPCHandler func(context.Context, IPCRequest) IPCResponse

type IPCServer struct {
	path           string
	handler        IPCHandler
	afterReply     func(IPCRequest, IPCResponse)
	operationProbe http.HandlerFunc
	events         http.HandlerFunc
	mu             sync.Mutex
	run            *ipcRun
}

func NewIPCServer(path string, handler IPCHandler) *IPCServer {
	return &IPCServer{path: path, handler: handler}
}

func (s *IPCServer) runningLocked() bool {
	if s.run == nil {
		return false
	}
	select {
	case <-s.run.closed:
		return false
	default:
		return true
	}
}

func (s *IPCServer) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runningLocked() {
		return fmt.Errorf("IPC server is already started or draining")
	}
	socket, err := acquireIPCSocket(ctx, s.path)
	if err != nil {
		return err
	}
	if err := s.startLocked(ctx, socket, true); err != nil {
		_ = socket.close()
		return err
	}
	return nil
}

func (s *IPCServer) startReserved(ctx context.Context, socket *ipcSocket) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runningLocked() {
		return fmt.Errorf("IPC server is already started or draining")
	}
	return s.startLocked(ctx, socket, false)
}

func (s *IPCServer) startLocked(ctx context.Context, socket *ipcSocket, ownsSocket bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+control.EndpointPath, s.serveRequest)
	if s.operationProbe != nil {
		mux.HandleFunc("POST "+control.OperationProbePath, s.operationProbe)
	}
	if s.events != nil {
		mux.HandleFunc("GET "+control.EventsPath, s.events)
	}
	s.run = newIPCRun(ctx, socket, ownsSocket, mux)
	return nil
}

func (s *IPCServer) serveRequest(writer http.ResponseWriter, request *http.Request) {
	if request.ContentLength > control.MaxMessageBytes {
		_ = writeIPCResponse(writer, http.StatusRequestEntityTooLarge, IPCResponse{Code: control.CodeTooLarge, Error: "IPC request exceeds size limit"})
		return
	}
	request.Body = http.MaxBytesReader(writer, request.Body, control.MaxMessageBytes)
	var envelope IPCRequest
	if err := control.DecodeEnvelope(request.Body, &envelope); err != nil {
		status, code := http.StatusBadRequest, control.CodeInvalidRequest
		var oversized *http.MaxBytesError
		if errors.As(err, &oversized) {
			status, code = http.StatusRequestEntityTooLarge, control.CodeTooLarge
		}
		_ = writeIPCResponse(writer, status, failure(envelope, control.Fail(code, err.Error())))
		return
	}
	response := s.handler(request.Context(), envelope)
	if err := request.Context().Err(); err != nil {
		response = failure(envelope, control.Fail(control.CodeCancelled, err.Error()))
	}
	_ = writeIPCResponse(writer, http.StatusOK, response)
	if s.afterReply != nil {
		s.afterReply(envelope, response)
	}
}

func writeIPCResponse(writer http.ResponseWriter, status int, response IPCResponse) error {
	payload, err := json.Marshal(response)
	if err != nil || len(payload) > control.MaxMessageBytes {
		status = http.StatusInternalServerError
		code, message := control.CodeFailed, "IPC response cannot be encoded"
		if err == nil {
			code, message = control.CodeTooLarge, "IPC response exceeds size limit"
		}
		payload, _ = json.Marshal(IPCResponse{ID: response.ID, Code: code, Error: message})
	}
	writer.Header().Set("Content-Type", "application/json")
	// An explicit length lets shutdown acknowledge its response completely
	// before cancellation closes the connection; no final chunk is required.
	writer.Header().Set("Content-Length", strconv.Itoa(len(payload)))
	writer.WriteHeader(status)
	if _, err := writer.Write(payload); err != nil {
		return err
	}
	return http.NewResponseController(writer).Flush()
}

// Close cancels request contexts, closes connections and waits for handlers to
// return. Concurrent closes share the same drain; ownership remains held until
// that drain completes (and, for a daemon reservation, until store cleanup).
func (s *IPCServer) Close() error {
	s.mu.Lock()
	run := s.run
	s.mu.Unlock()
	if run == nil {
		return nil
	}
	return run.close()
}
