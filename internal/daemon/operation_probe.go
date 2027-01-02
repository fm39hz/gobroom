package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/fm39hz/gobroom/internal/artifacts"
	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/ingress"
	"github.com/fm39hz/gobroom/internal/normalize"
)

func (d *Daemon) serveOperationProbe(w http.ResponseWriter, r *http.Request) {
	failProbe := func(err error) {
		status, code := http.StatusBadRequest, control.CodeOf(err)
		var oversized *http.MaxBytesError
		if errors.As(err, &oversized) {
			status, code = http.StatusRequestEntityTooLarge, control.CodeTooLarge
		}
		_ = writeIPCResponse(w, status, IPCResponse{Code: code, Error: err.Error()})
	}
	if d.providerRegistry == nil || d.artifactStore == nil {
		failProbe(control.Fail(control.CodeUnavailable, "probe runtime or artifact store is unavailable"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, control.MaxMessageBytes)
	reader, err := r.MultipartReader()
	if err != nil {
		failProbe(fmt.Errorf("operation probe requires multipart form-data"))
		return
	}
	part, err := reader.NextPart()
	if err != nil {
		failProbe(fmt.Errorf("probe metadata must be the first part"))
		return
	}
	if part.FormName() != "request" || part.FileName() != "" {
		_ = part.Close()
		failProbe(fmt.Errorf("probe request metadata must precede all files"))
		return
	}
	encoded, err := io.ReadAll(io.LimitReader(part, control.MaxProbeMetadataBytes+1))
	_ = part.Close()
	if err != nil || len(encoded) > control.MaxProbeMetadataBytes {
		failProbe(fmt.Errorf("probe metadata exceeds size limit or could not be read"))
		return
	}
	var metadata control.ProbeUpload
	if err := control.DecodeProbeJSON(encoded, &metadata); err != nil {
		failProbe(err)
		return
	}
	if len(metadata.Files) > control.MaxProbeFiles {
		failProbe(fmt.Errorf("too many probe files"))
		return
	}
	for _, artifact := range metadata.Request.Artifacts {
		if artifact.Body != nil {
			failProbe(fmt.Errorf("probe metadata cannot reference daemon body leases"))
			return
		}
	}
	snapshot, err := d.providerRegistry.OperationSnapshot()
	if err != nil {
		failProbe(err)
		return
	}
	service := d.discoveryService(snapshot)
	definition, task, ports, err := service.OperationProbeContract(r.Context(), metadata.Request)
	if err != nil {
		failProbe(err)
		return
	}
	byRole := make(map[string]extensions.ArtifactInput, len(ports))
	counts := make(map[string]int, len(ports))
	for _, port := range ports {
		byRole[port.Role] = port
	}
	for _, artifact := range metadata.Request.Artifacts {
		port, ok := byRole[artifact.Role]
		if !ok || port.TypeRef != artifact.TypeRef {
			failProbe(fmt.Errorf("inline probe artifact role/type is not declared"))
			return
		}
		counts[artifact.Role]++
	}
	codec := ingress.MultipartOperationIngress{CodecID: "gobroom.operation-probe", IngressContractVersion: 1, Operation: normalize.Operation(task.ID), OperationContractVersion: task.ContractVersion}
	seen := map[string]bool{"request": true}
	for _, file := range metadata.Files {
		port, ok := byRole[file.Role]
		if !ok || file.Field == "" || seen[file.Field] {
			failProbe(fmt.Errorf("probe upload field/role is undeclared or repeated"))
			return
		}
		seen[file.Field] = true
		counts[file.Role]++
		descriptor, ok := snapshot.ExtensionCatalog().Descriptor(port.TypeRef)
		if !ok || descriptor.ResourceBounds.MaxInputBytes <= 0 {
			failProbe(fmt.Errorf("probe artifact has no positive size bound"))
			return
		}
		codec.Bindings = append(codec.Bindings, ingress.MultipartArtifactBinding{Field: file.Field, Role: file.Role, TypeRef: port.TypeRef, MaxBytes: min(descriptor.ResourceBounds.MaxInputBytes, int64(control.MaxMessageBytes))})
	}
	for _, port := range ports {
		if counts[port.Role] < port.MinCount || counts[port.Role] > port.MaxCount {
			failProbe(fmt.Errorf("probe artifact role %q requires %d..%d values", port.Role, port.MinCount, port.MaxCount))
			return
		}
	}
	requestJSON, err := json.Marshal(struct {
		Model     string                   `json:"model"`
		Payload   json.RawMessage          `json:"operationPayload"`
		Artifacts []extensions.ArtifactRef `json:"artifacts,omitempty"`
	}{metadata.Request.ModelID, metadata.Request.Payload, metadata.Request.Artifacts})
	if err != nil {
		failProbe(err)
		return
	}
	ctx := artifacts.WithStore(r.Context(), d.artifactStore)
	decoded, err := codec.DecodeParts(r.WithContext(ctx), reader, requestJSON)
	if err != nil {
		failProbe(err)
		return
	}
	cleaned := false
	cleanup := func() error {
		if cleaned {
			return nil
		}
		cleaned = true
		var releaseErr error
		for _, artifact := range decoded.Artifacts {
			if artifact.Body != nil {
				releaseErr = errors.Join(releaseErr, d.artifactStore.Release(artifact.Owner, *artifact.Body))
			}
		}
		return releaseErr
	}
	defer cleanup()
	metadata.Request.Artifacts = decoded.Artifacts
	metadata.Request.ExpectedOperation, metadata.Request.ExpectedProvider = task, definition
	result, err := service.TestOperation(ctx, metadata.Request)
	err = errors.Join(err, cleanup())
	if err != nil {
		failProbe(err)
		return
	}
	if err := ctx.Err(); err != nil {
		failProbe(err)
		return
	}
	_ = writeIPCResponse(w, http.StatusOK, IPCResponse{OK: true, Result: result})
}
