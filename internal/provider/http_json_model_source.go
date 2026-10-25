package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"io"

	"github.com/go-openapi/jsonpointer"

	"github.com/fm39hz/gobroom/internal/extensions"
)

const (
	httpJSONModelSourceMaxBytes      = 8 << 20
	httpJSONModelSourceDefaultModels = 2048
	httpJSONModelSourceMaxModels     = 65536
)

// HTTPJSONModelSourceOptions selects catalog fields using RFC 6901 pointers.
// Empty paths select the complete document or row, including scalar rows.
type HTTPJSONModelSourceOptions struct {
	ItemsPath       string                          `json:"itemsPath"`
	IDPath          string                          `json:"idPath"`
	DisplayNamePath *string                         `json:"displayNamePath,omitempty"`
	MetadataPaths   map[string]string               `json:"metadataPaths,omitempty"`
	ExecutionData   []HTTPJSONModelExecutionBinding `json:"executionData,omitempty"`
	Completeness    HTTPJSONModelCompleteness       `json:"completeness,omitzero"`
	MaxModels       int                             `json:"maxModels,omitempty"`
}

// HTTPJSONModelExecutionBinding extracts a private value for an exact contract.
// Optional skips missing values; an explicit JSON null is still a value.
type HTTPJSONModelExecutionBinding struct {
	TypeRef   extensions.Ref `json:"typeRef"`
	ValuePath string         `json:"valuePath"`
	Optional  bool           `json:"optional,omitempty"`
}

// HTTPJSONModelCompleteness controls whether omission is authoritative.
type HTTPJSONModelCompleteness struct {
	Mode        string  `json:"mode,omitempty"`
	HasMorePath *string `json:"hasMorePath,omitempty"`
}

func (o HTTPJSONModelSourceOptions) Validate() error {
	if !jsontext.Pointer(o.ItemsPath).IsValid() || !jsontext.Pointer(o.IDPath).IsValid() {
		return fmt.Errorf("HTTP JSON model source requires valid itemsPath and idPath JSON pointers")
	}
	if o.DisplayNamePath != nil && !jsontext.Pointer(*o.DisplayNamePath).IsValid() {
		return fmt.Errorf("HTTP JSON model source displayNamePath must be a valid JSON pointer")
	}
	if len(o.MetadataPaths) > 128 {
		return fmt.Errorf("HTTP JSON model source metadataPaths exceeds 128 entries")
	}
	for _, path := range o.MetadataPaths {
		if !jsontext.Pointer(path).IsValid() {
			return fmt.Errorf("HTTP JSON model source metadataPaths requires valid JSON pointers")
		}
	}
	if o.MaxModels < 0 || o.MaxModels > httpJSONModelSourceMaxModels {
		return fmt.Errorf("HTTP JSON model source maxModels must be zero (default) or between 1 and 65536")
	}
	switch o.Completeness.Mode {
	case "", "partial", "single-page":
		if o.Completeness.HasMorePath != nil {
			return fmt.Errorf("HTTP JSON model source hasMorePath requires has-more mode")
		}
	case "has-more":
		if o.Completeness.HasMorePath == nil || !jsontext.Pointer(*o.Completeness.HasMorePath).IsValid() {
			return fmt.Errorf("HTTP JSON model source has-more requires a valid hasMorePath JSON pointer")
		}
	default:
		return fmt.Errorf("HTTP JSON model source completeness mode must be partial, single-page, or has-more")
	}
	if len(o.ExecutionData) > 8 {
		return fmt.Errorf("HTTP JSON model source executionData exceeds 8 bindings")
	}
	refs := make([]extensions.ModelExecutionValue, 0, len(o.ExecutionData))
	for _, binding := range o.ExecutionData {
		if !jsontext.Pointer(binding.ValuePath).IsValid() {
			return fmt.Errorf("HTTP JSON model source executionData requires valid valuePath JSON pointers")
		}
		refs = append(refs, extensions.ModelExecutionValue{TypeRef: binding.TypeRef, Value: json.RawMessage("null")})
	}
	// Reuse the envelope contract for exact kind, distinct refs, and ref bounds.
	// Actual values are structurally owned at decode time; schemas bind in the host.
	if _, err := extensions.OwnModelExecutionValues(refs); err != nil {
		return fmt.Errorf("HTTP JSON model source executionData: %w", err)
	}
	return nil
}

type httpJSONModelExecutionSelector struct {
	typeRef  extensions.Ref
	path     jsonpointer.Pointer
	optional bool
}

// HTTPJSONModelSource fetches bounded JSON catalogs and extracts declared data.
// Selectors are compiled and owned at construction, so callers may reuse options.
type HTTPJSONModelSource struct {
	items     jsonpointer.Pointer
	id        jsonpointer.Pointer
	display   *jsonpointer.Pointer
	metadata  map[string]jsonpointer.Pointer
	execution []httpJSONModelExecutionSelector
	mode      string
	hasMore   *jsonpointer.Pointer
	maxModels int
}

func NewHTTPJSONModelSource(options HTTPJSONModelSourceOptions) (*HTTPJSONModelSource, error) {
	if err := options.Validate(); err != nil {
		return nil, err
	}
	source := &HTTPJSONModelSource{
		items:     httpJSONModelPointer(options.ItemsPath),
		id:        httpJSONModelPointer(options.IDPath),
		metadata:  make(map[string]jsonpointer.Pointer, len(options.MetadataPaths)),
		mode:      options.Completeness.Mode,
		maxModels: options.MaxModels,
	}
	if source.maxModels == 0 {
		source.maxModels = httpJSONModelSourceDefaultModels
	}
	if options.DisplayNamePath != nil {
		pointer := httpJSONModelPointer(*options.DisplayNamePath)
		source.display = &pointer
	}
	if options.Completeness.HasMorePath != nil {
		pointer := httpJSONModelPointer(*options.Completeness.HasMorePath)
		source.hasMore = &pointer
	}
	for key, path := range options.MetadataPaths {
		source.metadata[key] = httpJSONModelPointer(path)
	}
	for _, binding := range options.ExecutionData {
		source.execution = append(source.execution, httpJSONModelExecutionSelector{
			typeRef:  binding.TypeRef,
			path:     httpJSONModelPointer(binding.ValuePath),
			optional: binding.Optional,
		})
	}
	return source, nil
}

// Called only with paths checked by jsontext.Pointer.IsValid in Validate.
func httpJSONModelPointer(path string) jsonpointer.Pointer {
	pointer, _ := jsonpointer.New(path)
	return pointer
}

func (*HTTPJSONModelSource) ID() string { return "http-json-models" }

func (s *HTTPJSONModelSource) ModelDataRefs() []extensions.Ref {
	if s == nil {
		return nil
	}
	refs := make([]extensions.Ref, 0, len(s.execution))
	for _, binding := range s.execution {
		refs = append(refs, binding.typeRef)
	}
	return refs
}

func (s *HTTPJSONModelSource) List(ctx context.Context, input ModelSourceInput) ([]ModelDescriptor, error) {
	snapshot, err := s.ListSnapshot(ctx, input)
	return snapshot.Models, err
}

func (s *HTTPJSONModelSource) Test(ctx context.Context, input ModelSourceInput) ([]ModelDescriptor, error) {
	return s.List(ctx, input)
}

func (s *HTTPJSONModelSource) TestSnapshot(ctx context.Context, input ModelSourceInput) (ModelCatalogSnapshot, error) {
	return s.ListSnapshot(ctx, input)
}

func (s *HTTPJSONModelSource) ListSnapshot(ctx context.Context, input ModelSourceInput) (ModelCatalogSnapshot, error) {
	if s == nil || s.maxModels == 0 {
		return ModelCatalogSnapshot{}, fmt.Errorf("HTTP JSON model source must be constructed with valid options")
	}
	body, err := fetchModelSourceJSON(ctx, input, httpJSONModelSourceMaxBytes)
	if err != nil {
		return ModelCatalogSnapshot{}, err
	}
	return s.DecodeSnapshot(body)
}

func (s *HTTPJSONModelSource) DecodeSnapshot(data []byte) (ModelCatalogSnapshot, error) {
	if s == nil || s.maxModels == 0 {
		return ModelCatalogSnapshot{}, fmt.Errorf("HTTP JSON model source must be constructed with valid options")
	}
	if len(data) > httpJSONModelSourceMaxBytes {
		return ModelCatalogSnapshot{}, fmt.Errorf("HTTP JSON model catalog exceeds 8 MiB")
	}
	// Validate strictly before binding: duplicate keys, invalid Unicode, and
	// additional top-level values must not silently change extracted identity.
	if !jsontext.Value(data).IsValid() {
		return ModelCatalogSnapshot{}, fmt.Errorf("HTTP JSON model catalog must contain one valid JSON value with unique object keys")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var document any
	if err := decoder.Decode(&document); err != nil {
		return ModelCatalogSnapshot{}, fmt.Errorf("HTTP JSON model catalog cannot be decoded")
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ModelCatalogSnapshot{}, fmt.Errorf("HTTP JSON model catalog must contain exactly one JSON value")
	}
	selected, err := lookupModelJSON(s.items, document)
	if err != nil {
		return ModelCatalogSnapshot{}, fmt.Errorf("HTTP JSON model catalog itemsPath cannot be resolved")
	}
	rows, ok := selected.([]any)
	if !ok {
		return ModelCatalogSnapshot{}, fmt.Errorf("HTTP JSON model catalog itemsPath must select an array")
	}
	if len(rows) > s.maxModels {
		return ModelCatalogSnapshot{}, fmt.Errorf("HTTP JSON model catalog exceeds maxModels")
	}
	complete, err := s.complete(document)
	if err != nil {
		return ModelCatalogSnapshot{}, err
	}
	models := make([]ModelDescriptor, 0, len(rows))
	seen := make(map[string]struct{}, len(rows))
	for index, row := range rows {
		model, err := s.decodeModel(row, index)
		if err != nil {
			return ModelCatalogSnapshot{}, err
		}
		if _, duplicate := seen[model.ID]; duplicate {
			return ModelCatalogSnapshot{}, fmt.Errorf("HTTP JSON model catalog contains a duplicate ID at row %d", index)
		}
		seen[model.ID] = struct{}{}
		models = append(models, model)
	}
	return ModelCatalogSnapshot{Models: models, Complete: complete, Evidence: ModelCatalogConnectionObserved}, nil
}

func (s *HTTPJSONModelSource) complete(document any) (bool, error) {
	switch s.mode {
	case "single-page":
		return true, nil
	case "has-more":
		value, err := lookupModelJSON(*s.hasMore, document)
		if err != nil {
			return false, nil
		}
		hasMore, ok := value.(bool)
		if !ok {
			return false, fmt.Errorf("HTTP JSON model catalog hasMorePath must select a boolean")
		}
		return !hasMore, nil
	default:
		return false, nil
	}
}

func (s *HTTPJSONModelSource) decodeModel(row any, index int) (ModelDescriptor, error) {
	value, err := lookupModelJSON(s.id, row)
	if err != nil {
		return ModelDescriptor{}, fmt.Errorf("HTTP JSON model catalog row %d idPath cannot be resolved", index)
	}
	id, ok := value.(string)
	if !ok || len(id) == 0 || len(id) > 4096 {
		return ModelDescriptor{}, fmt.Errorf("HTTP JSON model catalog row %d ID must be a string of 1 to 4096 bytes", index)
	}
	model := ModelDescriptor{ID: id, DisplayName: id}
	if s.display != nil {
		value, err := lookupModelJSON(*s.display, row)
		if err == nil {
			name, ok := value.(string)
			if !ok {
				return ModelDescriptor{}, fmt.Errorf("HTTP JSON model catalog row %d displayNamePath must select a string", index)
			}
			model.DisplayName = name
		}
	}
	for key, pointer := range s.metadata {
		value, err := lookupModelJSON(pointer, row)
		if err != nil {
			continue
		}
		if model.Metadata == nil {
			model.Metadata = make(map[string]any, len(s.metadata))
		}
		model.Metadata[key] = value
	}
	values := make([]extensions.ModelExecutionValue, 0, len(s.execution))
	for bindingIndex, binding := range s.execution {
		value, err := lookupModelJSON(binding.path, row)
		if err != nil {
			if binding.optional {
				continue
			}
			return ModelDescriptor{}, fmt.Errorf("HTTP JSON model catalog row %d required execution binding %d cannot be resolved", index, bindingIndex)
		}
		raw, err := json.Marshal(value)
		if err != nil {
			return ModelDescriptor{}, fmt.Errorf("HTTP JSON model catalog row %d execution binding %d cannot be encoded", index, bindingIndex)
		}
		values = append(values, extensions.ModelExecutionValue{TypeRef: binding.typeRef, Value: raw})
	}
	owned, err := extensions.OwnModelExecutionValues(values)
	if err != nil {
		return ModelDescriptor{}, fmt.Errorf("HTTP JSON model catalog row %d execution data exceeds structural bounds", index)
	}
	model.ExecutionData = owned
	return model, nil
}
