package control

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const MaxProbeMetadataBytes = 128 << 10
const MaxProbeFiles = 32

// ProbeFileSpec belongs to the frontend machine only. Path is never serialized
// into upload metadata, interpreted by the daemon, or returned in probe results.
type ProbeFileSpec struct {
	Role      string `json:"role"`
	Path      string `json:"path"`
	MediaType string `json:"mediaType,omitempty"`
}

// DecodeProbeFileSpecs is shared by interactive and headless frontends. It
// binds one bounded JSON array; no role/path delimiter language is accepted.
func DecodeProbeFileSpecs(reader io.Reader) ([]ProbeFileSpec, error) {
	encoded, err := io.ReadAll(io.LimitReader(reader, MaxProbeMetadataBytes+1))
	if err != nil {
		return nil, err
	}
	if len(encoded) > MaxProbeMetadataBytes {
		return nil, fmt.Errorf("probe file manifest exceeds size limit")
	}
	encoded = bytes.TrimSpace(encoded)
	if len(encoded) == 0 || encoded[0] != '[' {
		return nil, fmt.Errorf("probe file manifest must be a JSON array")
	}
	var files []ProbeFileSpec
	if err := DecodeProbeJSON(encoded, &files); err != nil {
		return nil, err
	}
	if len(files) > MaxProbeFiles {
		return nil, fmt.Errorf("too many probe files")
	}
	for _, file := range files {
		if strings.TrimSpace(file.Role) == "" || strings.TrimSpace(file.Path) == "" {
			return nil, fmt.Errorf("probe file requires non-empty role and local path")
		}
		if file.MediaType != "" {
			if _, _, err := mime.ParseMediaType(file.MediaType); err != nil {
				return nil, fmt.Errorf("probe file has invalid media type")
			}
		}
	}
	return files, nil
}

type ProbeUploadField struct {
	Field string `json:"field"`
	Role  string `json:"role"`
}
type ProbeUpload struct {
	Request OperationProbeInput `json:"request"`
	Files   []ProbeUploadField  `json:"files"`
}

// CallOperationProbe shares ordinary RPC for JSON-only input. Binary files use
// one bounded multipart request and fresh local file handles, without base64.
func CallOperationProbe(ctx context.Context, path string, input OperationProbeInput, files []ProbeFileSpec) (Response, error) {
	if err := ctx.Err(); err != nil {
		return Response{}, err
	}
	if input.ConnectionID == "" || input.OperationID == "" || input.ModelID == "" || len(input.Payload) == 0 || !json.Valid(input.Payload) {
		return Response{}, fmt.Errorf("probe requires connection, exact operation/model and JSON payload")
	}
	if len(files) == 0 {
		raw, err := json.Marshal(input)
		if err != nil {
			return Response{}, err
		}
		var params map[string]any
		if err := json.Unmarshal(raw, &params); err != nil {
			return Response{}, err
		}
		return Do(ctx, path, Request{Method: ConnectionsTestOperation.Name(), Params: params})
	}
	if len(files) > MaxProbeFiles {
		return Response{}, fmt.Errorf("operation probe accepts at most %d files", MaxProbeFiles)
	}
	opened := make([]*os.File, 0, len(files))
	defer func() {
		for _, file := range opened {
			_ = file.Close()
		}
	}()
	metadata := ProbeUpload{Request: input}
	mediaTypes := make([]string, len(files))
	for index, spec := range files {
		if strings.TrimSpace(spec.Role) == "" || strings.TrimSpace(spec.Path) == "" {
			return Response{}, fmt.Errorf("probe artifact requires role and local path")
		}
		info, err := os.Stat(spec.Path)
		if err != nil {
			return Response{}, err
		}
		if !info.Mode().IsRegular() || info.Size() > MaxMessageBytes {
			return Response{}, fmt.Errorf("probe artifact %q must be a bounded regular file", spec.Role)
		}
		file, err := os.Open(spec.Path)
		if err != nil {
			return Response{}, err
		}
		opened = append(opened, file)
		mediaType := spec.MediaType
		if mediaType == "" {
			mediaType = mime.TypeByExtension(filepath.Ext(spec.Path))
		}
		if mediaType == "" {
			mediaType = "application/octet-stream"
		}
		parsed, _, err := mime.ParseMediaType(mediaType)
		if err != nil {
			return Response{}, fmt.Errorf("probe artifact %q has invalid media type", spec.Role)
		}
		mediaTypes[index] = parsed
		metadata.Files = append(metadata.Files, ProbeUploadField{Field: "file-" + strconv.Itoa(index), Role: spec.Role})
	}
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return Response{}, err
	}
	if len(encoded) > MaxProbeMetadataBytes {
		return Response{}, fmt.Errorf("probe metadata exceeds size limit")
	}
	reader, writer := io.Pipe()
	form := multipart.NewWriter(writer)
	contentType := form.FormDataContentType()
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { _ = reader.CloseWithError(ctx.Err()); _ = writer.CloseWithError(ctx.Err()) })
	defer func() { stop(); _ = reader.Close(); _ = writer.Close(); <-done }()
	go func() {
		defer close(done)
		writeErr := form.WriteField("request", string(encoded))
		for index, file := range opened {
			if writeErr != nil {
				break
			}
			if writeErr = ctx.Err(); writeErr != nil {
				break
			}
			header := make(textproto.MIMEHeader)
			header.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": metadata.Files[index].Field, "filename": filepath.Base(files[index].Path)}))
			header.Set("Content-Type", mediaTypes[index])
			var part io.Writer
			part, writeErr = form.CreatePart(header)
			if writeErr == nil {
				_, writeErr = io.Copy(part, io.LimitReader(file, MaxMessageBytes+1))
			}
		}
		if writeErr == nil {
			writeErr = form.Close()
		}
		_ = writer.CloseWithError(writeErr)
	}()
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://gobroom.local"+OperationProbePath, reader)
	if err != nil {
		return Response{}, err
	}
	httpRequest.Header.Set("Content-Type", contentType)
	return callRequest(ctx, path, httpRequest, ConnectionsTestOperation.Name())
}

func DecodeProbeJSON(encoded []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("one probe metadata envelope is required")
	}
	return nil
}
