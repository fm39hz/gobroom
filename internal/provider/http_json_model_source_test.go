package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/kernel"
)

var (
	_ ModelSource                              = (*HTTPJSONModelSource)(nil)
	_ ConnectionTestModelSource                = (*HTTPJSONModelSource)(nil)
	_ ConnectionTestModelCatalogSnapshotSource = (*HTTPJSONModelSource)(nil)
)

func httpJSONTestPath(path string) *string { return &path }

func httpJSONTestRef(id string) extensions.Ref {
	return extensions.Ref{Kind: extensions.ModelExecutionKind, ID: id, ContractVersion: 1}
}

func httpJSONTestSource(t *testing.T, options HTTPJSONModelSourceOptions) *HTTPJSONModelSource {
	t.Helper()
	source, err := NewHTTPJSONModelSource(options)
	if err != nil {
		t.Fatalf("construct HTTP JSON source: %v", err)
	}
	return source
}

func TestHTTPJSONModelSourceRootNestedAndEscapedPointers(t *testing.T) {
	for _, tc := range []struct {
		name    string
		options HTTPJSONModelSourceOptions
		body    string
		want    []ModelDescriptor
	}{
		{
			name: "root strings and root ID",
			body: `["alpha","beta"]`,
			want: []ModelDescriptor{{ID: "alpha", DisplayName: "alpha"}, {ID: "beta", DisplayName: "beta"}},
		},
		{
			name:    "nested array and missing display fallback",
			options: HTTPJSONModelSourceOptions{ItemsPath: "/payload/0/models", IDPath: "/id", DisplayNamePath: httpJSONTestPath("/label")},
			body:    `{"payload":[{"models":[{"id":"alpha","label":"Alpha"},{"id":"beta"}]}]}`,
			want:    []ModelDescriptor{{ID: "alpha", DisplayName: "Alpha"}, {ID: "beta", DisplayName: "beta"}},
		},
		{
			name:    "escaped keys nested arrays and empty key",
			options: HTTPJSONModelSourceOptions{ItemsPath: "/a~1b/~0models", IDPath: "/variants/1/", DisplayNamePath: httpJSONTestPath("/labels/0")},
			body:    `{"a/b":{"~models":[{"variants":[{}, {"":"alpha"}],"labels":["Alpha"]}]}}`,
			want:    []ModelDescriptor{{ID: "alpha", DisplayName: "Alpha"}},
		},
		{
			name:    "empty list",
			options: HTTPJSONModelSourceOptions{ItemsPath: "/items", IDPath: "/id"},
			body:    `{"items":[]}`,
			want:    []ModelDescriptor{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := httpJSONTestSource(t, tc.options)
			if source.ID() != "http-json-models" {
				t.Fatalf("source ID = %q", source.ID())
			}
			snapshot, err := source.DecodeSnapshot([]byte(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			if snapshot.Complete || snapshot.Evidence != ModelCatalogConnectionObserved || len(snapshot.Models) != len(tc.want) {
				t.Fatalf("snapshot = %#v", snapshot)
			}
			for i, want := range tc.want {
				got := snapshot.Models[i]
				if got.ID != want.ID || got.DisplayName != want.DisplayName || len(got.Metadata) != 0 || len(got.ExecutionData) != 0 {
					t.Fatalf("model %d = %#v, want ID/display %#v and no implicit private data", i, got, want)
				}
			}
		})
	}
}

func TestHTTPJSONModelSourceQoderShapeKeepsDisabledWholeRowsPrivate(t *testing.T) {
	ref := httpJSONTestRef("test.qoder.config")
	source := httpJSONTestSource(t, HTTPJSONModelSourceOptions{
		ItemsPath: "/chat", IDPath: "/key", DisplayNamePath: httpJSONTestPath("/display_name"),
		ExecutionData: []HTTPJSONModelExecutionBinding{{TypeRef: ref, ValuePath: ""}},
	})
	body := []byte(`{"chat":[{"key":"visible","display_name":"Visible","enable":true,"config":{"private":"private-row-marker"}},{"key":"hidden","display_name":"Hidden","enable":false,"config":{"quota":9007199254740993,"scale":1.2300e+42}}]}`)
	snapshot, err := source.DecodeSnapshot(body)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Complete || len(snapshot.Models) != 2 {
		t.Fatalf("disabled entries must remain discoverable: %#v", snapshot)
	}
	for i, want := range []struct{ id, display, raw string }{
		{"visible", "Visible", `{"key":"visible","display_name":"Visible","enable":true,"config":{"private":"private-row-marker"}}`},
		{"hidden", "Hidden", `{"key":"hidden","display_name":"Hidden","enable":false,"config":{"quota":9007199254740993,"scale":1.2300e+42}}`},
	} {
		model := snapshot.Models[i]
		if model.ID != want.id || model.DisplayName != want.display || len(model.Metadata) != 0 || len(model.ExecutionData) != 1 {
			t.Fatalf("model %d lost identity, privacy, or native value: %#v", i, model)
		}
		if model.ExecutionData[0].TypeRef != ref {
			t.Fatalf("wrong native contract: %#v", model.ExecutionData[0].TypeRef)
		}
		// Decode with UseNumber on both sides: maps may be reordered, number tokens may not.
		if !reflect.DeepEqual(httpJSONTestValue(t, model.ExecutionData[0].Value), httpJSONTestValue(t, []byte(want.raw))) {
			t.Fatalf("whole row changed: %s", model.ExecutionData[0].Value)
		}
	}
	for i := range body {
		body[i] = ' '
	}
	if !strings.Contains(string(snapshot.Models[0].ExecutionData[0].Value), "private-row-marker") {
		t.Fatal("native value aliases caller response buffer")
	}
}

func httpJSONTestValue(t *testing.T, raw []byte) any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestHTTPJSONModelSourceExplicitMetadataAndNativeNumbers(t *testing.T) {
	source := httpJSONTestSource(t, HTTPJSONModelSourceOptions{
		IDPath:        "/id",
		MetadataPaths: map[string]string{"budget": "/limits/0", "scale": "/scale", "label": "/a~1b"},
		ExecutionData: []HTTPJSONModelExecutionBinding{
			{TypeRef: httpJSONTestRef("test.large"), ValuePath: "/limits/0"},
			{TypeRef: httpJSONTestRef("test.exponent"), ValuePath: "/scale"},
		},
	})
	snapshot, err := source.DecodeSnapshot([]byte(`[{"id":"alpha","limits":[9007199254740993],"scale":1.2300e+42,"a/b":"public","secret":"private-row-marker"}]`))
	if err != nil || len(snapshot.Models) != 1 {
		t.Fatalf("snapshot = %#v, err = %v", snapshot, err)
	}
	model := snapshot.Models[0]
	want := map[string]any{"budget": json.Number("9007199254740993"), "scale": json.Number("1.2300e+42"), "label": "public"}
	if !reflect.DeepEqual(model.Metadata, want) {
		t.Fatalf("metadata = %#v, want %#v", model.Metadata, want)
	}
	if len(model.ExecutionData) != 2 || string(model.ExecutionData[0].Value) != "9007199254740993" || string(model.ExecutionData[1].Value) != "1.2300e+42" {
		t.Fatalf("native numeric tokens changed: %#v", model.ExecutionData)
	}
}

func TestHTTPJSONModelSourceExecutionMissingOptionalAndNull(t *testing.T) {
	for _, tc := range []struct {
		name     string
		optional bool
		body     string
		wantRaw  string
		wantErr  bool
	}{
		{name: "required missing", body: `[{"id":"alpha"}]`, wantErr: true},
		{name: "optional missing", optional: true, body: `[{"id":"alpha"}]`},
		{name: "required explicit null", body: `[{"id":"alpha","native":null}]`, wantRaw: "null"},
		{name: "optional explicit null", optional: true, body: `[{"id":"alpha","native":null}]`, wantRaw: "null"},
		{name: "false is present", optional: true, body: `[{"id":"alpha","native":false}]`, wantRaw: "false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := httpJSONTestSource(t, HTTPJSONModelSourceOptions{IDPath: "/id", ExecutionData: []HTTPJSONModelExecutionBinding{{TypeRef: httpJSONTestRef("test.native"), ValuePath: "/native", Optional: tc.optional}}})
			snapshot, err := source.DecodeSnapshot([]byte(tc.body))
			if tc.wantErr {
				if err == nil || len(snapshot.Models) != 0 || snapshot.Complete {
					t.Fatalf("required missing must reject atomically: %#v, %v", snapshot, err)
				}
				return
			}
			if err != nil || len(snapshot.Models) != 1 {
				t.Fatalf("snapshot = %#v, err = %v", snapshot, err)
			}
			values := snapshot.Models[0].ExecutionData
			if tc.wantRaw == "" {
				if len(values) != 0 {
					t.Fatalf("missing optional value emitted: %#v", values)
				}
			} else if len(values) != 1 || string(values[0].Value) != tc.wantRaw {
				t.Fatalf("present native value lost: %#v, want %s", values, tc.wantRaw)
			}
		})
	}
}

func TestHTTPJSONModelSourceCompletenessRequiresExplicitPolicy(t *testing.T) {
	for _, tc := range []struct {
		name     string
		policy   HTTPJSONModelCompleteness
		body     string
		complete bool
		wantErr  bool
	}{
		{name: "default stays partial", body: `{"items":[],"has_more":false}`},
		{name: "explicit partial", policy: HTTPJSONModelCompleteness{Mode: "partial"}, body: `{"items":[]}`},
		{name: "explicit single page", policy: HTTPJSONModelCompleteness{Mode: "single-page"}, body: `{"items":[]}`, complete: true},
		{name: "has more false", policy: HTTPJSONModelCompleteness{Mode: "has-more", HasMorePath: httpJSONTestPath("/pages/0/more")}, body: `{"items":[],"pages":[{"more":false}]}`, complete: true},
		{name: "has more true", policy: HTTPJSONModelCompleteness{Mode: "has-more", HasMorePath: httpJSONTestPath("/more")}, body: `{"items":[],"more":true}`},
		{name: "has more absent", policy: HTTPJSONModelCompleteness{Mode: "has-more", HasMorePath: httpJSONTestPath("/more")}, body: `{"items":[]}`},
		{name: "null is not boolean", policy: HTTPJSONModelCompleteness{Mode: "has-more", HasMorePath: httpJSONTestPath("/more")}, body: `{"items":[],"more":null}`, wantErr: true},
		{name: "string is not boolean", policy: HTTPJSONModelCompleteness{Mode: "has-more", HasMorePath: httpJSONTestPath("/more")}, body: `{"items":[],"more":"false"}`, wantErr: true},
		{name: "number is not boolean", policy: HTTPJSONModelCompleteness{Mode: "has-more", HasMorePath: httpJSONTestPath("/more")}, body: `{"items":[],"more":0}`, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := httpJSONTestSource(t, HTTPJSONModelSourceOptions{ItemsPath: "/items", IDPath: "/id", Completeness: tc.policy})
			snapshot, err := source.DecodeSnapshot([]byte(tc.body))
			if (err != nil) != tc.wantErr || snapshot.Complete != tc.complete {
				t.Fatalf("complete = %v, err = %v; want complete %v, error %v", snapshot.Complete, err, tc.complete, tc.wantErr)
			}
		})
	}
}

func TestHTTPJSONModelSourceRejectsInvalidCatalogAtomically(t *testing.T) {
	source := httpJSONTestSource(t, HTTPJSONModelSourceOptions{ItemsPath: "/items", IDPath: "/id", Completeness: HTTPJSONModelCompleteness{Mode: "single-page"}})
	for _, body := range []string{
		`{`,
		`{"items":[]} {"items":[]}`,
		`{"items":[]} trailing`,
		`{}`,
		`{"items":null}`,
		`{"items":{}}`,
		`{"items":"alpha"}`,
		`{"items":[{"id":"alpha"},{}]}`,
		`{"items":[{"id":"alpha"},{"id":""}]}`,
		`{"items":[{"id":17}]}`,
		`{"items":[{"id":null}]}`,
		`{"items":[{"id":true}]}`,
		`{"items":[{"id":{}}]}`,
		`{"items":[{"id":"alpha"},{"id":"alpha"}]}`,
		`{"items":[{"id":"alpha","id":"beta"}]}`,
		`{"items":[],"items":[{"id":"alpha"}]}`,
		`{"items":[{"id":"alpha","native":{"x":1,"x":2}}]}`,
		`{"items":[{"id":"` + strings.Repeat("x", 4097) + `"}]}`,
		`{"items":[{"id":"` + strings.Repeat("é", 2049) + `"}]}`,
	} {
		snapshot, err := source.DecodeSnapshot([]byte(body))
		if err == nil || len(snapshot.Models) != 0 || snapshot.Complete {
			t.Fatalf("invalid catalog accepted or partially returned (%.100s): %#v, %v", body, snapshot, err)
		}
	}
	for _, id := range []string{"x", strings.Repeat("x", 4096), strings.Repeat("é", 2048)} {
		body, err := json.Marshal(map[string]any{"items": []any{map[string]any{"id": id}}})
		if err != nil {
			t.Fatal(err)
		}
		snapshot, err := source.DecodeSnapshot(body)
		if err != nil || len(snapshot.Models) != 1 || snapshot.Models[0].ID != id {
			t.Fatalf("valid ID byte boundary rejected: len=%d, err=%v", len(id), err)
		}
	}
	if _, err := source.DecodeSnapshot([]byte("{\"items\":[]} \n\t")); err != nil {
		t.Fatalf("trailing whitespace rejected: %v", err)
	}
}

func TestHTTPJSONModelSourceModelCountAndResponseBounds(t *testing.T) {
	for _, tc := range []struct {
		configured, count int
		wantErr           bool
	}{
		{configured: 0, count: 2048},
		{configured: 0, count: 2049, wantErr: true},
		{configured: 1, count: 1},
		{configured: 1, count: 2, wantErr: true},
		{configured: 65536, count: 65536},
		{configured: 65536, count: 65537, wantErr: true},
	} {
		t.Run(fmt.Sprintf("limit_%d_count_%d", tc.configured, tc.count), func(t *testing.T) {
			ids := make([]string, tc.count)
			for i := range ids {
				ids[i] = "model-" + strconv.Itoa(i)
			}
			body, err := json.Marshal(ids)
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := httpJSONTestSource(t, HTTPJSONModelSourceOptions{MaxModels: tc.configured}).DecodeSnapshot(body)
			if (err != nil) != tc.wantErr || (tc.wantErr && len(snapshot.Models) != 0) || (!tc.wantErr && len(snapshot.Models) != tc.count) {
				t.Fatalf("models = %d, err = %v", len(snapshot.Models), err)
			}
		})
	}
	source := httpJSONTestSource(t, HTTPJSONModelSourceOptions{})
	for _, extra := range []int{0, 1} {
		// Trailing whitespace counts toward the response budget too.
		body := []byte(`["alpha"]` + strings.Repeat(" ", (8<<20)-len(`["alpha"]`)+extra))
		snapshot, err := source.DecodeSnapshot(body)
		if (err != nil) != (extra != 0) || (extra != 0 && len(snapshot.Models) != 0) {
			t.Fatalf("body bytes = %d, models = %d, err = %v", len(body), len(snapshot.Models), err)
		}
	}
}

func TestHTTPJSONModelSourceExecutionStructuralBudgets(t *testing.T) {
	for _, tc := range []struct {
		name         string
		count, bytes int
	}{
		{name: "single envelope", count: 1, bytes: 64 << 10},
		{name: "aggregate envelopes", count: 7, bytes: 40 << 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := HTTPJSONModelSourceOptions{IDPath: "/id"}
			row := map[string]any{"id": "alpha"}
			for i := 0; i < tc.count; i++ {
				key := "value" + strconv.Itoa(i)
				row[key] = strings.Repeat("x", tc.bytes)
				options.ExecutionData = append(options.ExecutionData, HTTPJSONModelExecutionBinding{TypeRef: httpJSONTestRef("test." + key), ValuePath: "/" + key})
			}
			body, err := json.Marshal([]any{row})
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := httpJSONTestSource(t, options).DecodeSnapshot(body)
			if err == nil || len(snapshot.Models) != 0 {
				t.Fatalf("oversized execution data accepted: models=%d, err=%v", len(snapshot.Models), err)
			}
		})
	}
}

func TestHTTPJSONModelSourceOptionsValidatePathsRefsAndBounds(t *testing.T) {
	for _, path := range []string{"items", "#/items", "/bad~", "/bad~2", "/bad~01~3"} {
		for _, field := range []string{"items", "id", "display", "metadata", "execution", "completeness"} {
			t.Run(field+"_"+path, func(t *testing.T) {
				options := HTTPJSONModelSourceOptions{}
				switch field {
				case "items":
					options.ItemsPath = path
				case "id":
					options.IDPath = path
				case "display":
					options.DisplayNamePath = &path
				case "metadata":
					options.MetadataPaths = map[string]string{"public": path}
				case "execution":
					options.ExecutionData = []HTTPJSONModelExecutionBinding{{TypeRef: httpJSONTestRef("test.native"), ValuePath: path}}
				case "completeness":
					options.Completeness = HTTPJSONModelCompleteness{Mode: "has-more", HasMorePath: &path}
				}
				httpJSONTestInvalidOptions(t, options)
			})
		}
	}
	for _, limit := range []int{-1, 65537} {
		httpJSONTestInvalidOptions(t, HTTPJSONModelSourceOptions{MaxModels: limit})
	}
	for _, policy := range []HTTPJSONModelCompleteness{{Mode: "guess"}, {Mode: "has-more"}} {
		httpJSONTestInvalidOptions(t, HTTPJSONModelSourceOptions{Completeness: policy})
	}
	for _, ref := range []extensions.Ref{
		{},
		{Kind: extensions.ModelExecutionKind, ID: "test.native"},
		{Kind: "schema", ID: "test.native", ContractVersion: 1},
	} {
		httpJSONTestInvalidOptions(t, HTTPJSONModelSourceOptions{ExecutionData: []HTTPJSONModelExecutionBinding{{TypeRef: ref}}})
	}
	ref := httpJSONTestRef("test.native")
	httpJSONTestInvalidOptions(t, HTTPJSONModelSourceOptions{ExecutionData: []HTTPJSONModelExecutionBinding{{TypeRef: ref}, {TypeRef: ref, Optional: true}}})
	options := HTTPJSONModelSourceOptions{MetadataPaths: map[string]string{}}
	for i := 0; i < 128; i++ {
		options.MetadataPaths[strconv.Itoa(i)] = ""
	}
	if err := options.Validate(); err != nil {
		t.Fatalf("128 metadata selectors rejected: %v", err)
	}
	options.MetadataPaths["overflow"] = ""
	httpJSONTestInvalidOptions(t, options)
	options = HTTPJSONModelSourceOptions{}
	for i := 0; i < 8; i++ {
		options.ExecutionData = append(options.ExecutionData, HTTPJSONModelExecutionBinding{TypeRef: httpJSONTestRef("test.native" + strconv.Itoa(i))})
	}
	if err := options.Validate(); err != nil {
		t.Fatalf("8 distinct refs rejected: %v", err)
	}
	options.ExecutionData = append(options.ExecutionData, HTTPJSONModelExecutionBinding{TypeRef: httpJSONTestRef("test.ninth")})
	httpJSONTestInvalidOptions(t, options)
	for _, options := range []HTTPJSONModelSourceOptions{
		{}, // Go zero paths select root; schema required fields are tested by the schema worker.
		{ItemsPath: "/", IDPath: "/~0~1", DisplayNamePath: httpJSONTestPath("")},
		{MaxModels: 65536},
		{Completeness: HTTPJSONModelCompleteness{Mode: "has-more", HasMorePath: httpJSONTestPath("")}},
	} {
		if err := options.Validate(); err != nil {
			t.Fatalf("valid options rejected: %#v: %v", options, err)
		}
	}
}

func httpJSONTestInvalidOptions(t *testing.T, options HTTPJSONModelSourceOptions) {
	t.Helper()
	if err := options.Validate(); err == nil {
		t.Fatalf("invalid options validated: %#v", options)
	}
	if source, err := NewHTTPJSONModelSource(options); err == nil || source != nil {
		t.Fatalf("invalid options constructed: source=%#v err=%v", source, err)
	}
}

func TestHTTPJSONModelSourceOptionsLowerCamelJSON(t *testing.T) {
	raw := []byte(`{"itemsPath":"/chat","idPath":"/key","displayNamePath":"/display_name","metadataPaths":{"label":"/display_name"},"executionData":[{"typeRef":{"kind":"model-execution-data","id":"test.native","contractVersion":1},"valuePath":"","optional":true}],"completeness":{"mode":"has-more","hasMorePath":"/more"},"maxModels":12}`)
	var options HTTPJSONModelSourceOptions
	if err := json.Unmarshal(raw, &options); err != nil {
		t.Fatal(err)
	}
	want := HTTPJSONModelSourceOptions{
		ItemsPath: "/chat", IDPath: "/key", DisplayNamePath: httpJSONTestPath("/display_name"),
		MetadataPaths: map[string]string{"label": "/display_name"},
		ExecutionData: []HTTPJSONModelExecutionBinding{{TypeRef: httpJSONTestRef("test.native"), ValuePath: "", Optional: true}},
		Completeness:  HTTPJSONModelCompleteness{Mode: "has-more", HasMorePath: httpJSONTestPath("/more")}, MaxModels: 12,
	}
	if !reflect.DeepEqual(options, want) {
		t.Fatalf("decoded options = %#v, want %#v", options, want)
	}
	encoded, err := json.Marshal(options)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(httpJSONTestValue(t, encoded), httpJSONTestValue(t, raw)) {
		t.Fatalf("lower-camel JSON contract changed: %s", encoded)
	}
}

func TestHTTPJSONModelSourceDeclaredRefsAndOptionsAreOwned(t *testing.T) {
	ref := httpJSONTestRef("test.native")
	display, more := "/display", "/more"
	options := HTTPJSONModelSourceOptions{
		ItemsPath: "/items", IDPath: "/id", DisplayNamePath: &display,
		MetadataPaths: map[string]string{"label": "/display"},
		ExecutionData: []HTTPJSONModelExecutionBinding{{TypeRef: ref, ValuePath: "/native", Optional: true}},
		Completeness:  HTTPJSONModelCompleteness{Mode: "has-more", HasMorePath: &more},
	}
	source := httpJSONTestSource(t, options)
	display, more = "/wrong", "/wrong"
	options.MetadataPaths["label"] = "/wrong"
	options.ExecutionData[0].TypeRef = httpJSONTestRef("test.changed")
	options.ExecutionData[0].ValuePath = "/wrong"
	refs := source.ModelDataRefs()
	if !reflect.DeepEqual(refs, []extensions.Ref{ref}) {
		t.Fatalf("declared refs = %#v", refs)
	}
	refs[0] = httpJSONTestRef("test.changed-again")
	if !reflect.DeepEqual(source.ModelDataRefs(), []extensions.Ref{ref}) {
		t.Fatal("caller mutated declared refs")
	}
	snapshot, err := source.DecodeSnapshot([]byte(`{"items":[{"id":"alpha","display":"Alpha","native":false}],"more":false}`))
	if err != nil || !snapshot.Complete || len(snapshot.Models) != 1 {
		t.Fatalf("owned options lost: %#v, %v", snapshot, err)
	}
	model := snapshot.Models[0]
	if model.DisplayName != "Alpha" || model.Metadata["label"] != "Alpha" || len(model.ExecutionData) != 1 || model.ExecutionData[0].TypeRef != ref || string(model.ExecutionData[0].Value) != "false" {
		t.Fatalf("caller mutation changed source: %#v", model)
	}
	version2 := ref
	version2.ContractVersion = 2
	source = httpJSONTestSource(t, HTTPJSONModelSourceOptions{ExecutionData: []HTTPJSONModelExecutionBinding{{TypeRef: ref}, {TypeRef: version2, Optional: true}}})
	if !reflect.DeepEqual(source.ModelDataRefs(), []extensions.Ref{ref, version2}) {
		t.Fatal("distinct exact versions or optional declared ref lost")
	}
}

type httpJSONTestTransport func(*http.Request) (*http.Response, error)

func (f httpJSONTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

type httpJSONTestBody struct {
	io.Reader
	closed bool
}

func (b *httpJSONTestBody) Close() error { b.closed = true; return nil }

func TestHTTPJSONModelSourceHTTPMethodsUseConfiguredClientAuthAndCloseBody(t *testing.T) {
	source := httpJSONTestSource(t, HTTPJSONModelSourceOptions{ItemsPath: "/chat", IDPath: "/key", Completeness: HTTPJSONModelCompleteness{Mode: "single-page"}})
	for _, method := range []string{"List", "ListSnapshot", "Test", "TestSnapshot"} {
		t.Run(method, func(t *testing.T) {
			body := &httpJSONTestBody{Reader: strings.NewReader(`{"chat":[{"key":"alpha"}]}`)}
			calls := 0
			input := ModelSourceInput{
				URL:          "https://catalog.example.test/models?account=a",
				Credential:   kernel.Credential{Secret: "test-secret"},
				Presentation: kernel.CredentialPresentation{Header: "x-api-key"},
				Headers:      http.Header{"X-Catalog-Version": []string{"1"}},
				Client: &http.Client{Transport: httpJSONTestTransport(func(r *http.Request) (*http.Response, error) {
					calls++
					if r.Method != http.MethodGet || r.URL.String() != "https://catalog.example.test/models?account=a" || r.Header.Get("Accept") != "application/json" || r.Header.Get("x-api-key") != "test-secret" || r.Header.Get("X-Catalog-Version") != "1" {
						t.Errorf("wrong HTTP request: method=%s url=%s headers=%#v", r.Method, r.URL, r.Header)
					}
					return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: body, Header: make(http.Header), Request: r}, nil
				})},
			}
			var models []ModelDescriptor
			var snapshot ModelCatalogSnapshot
			var err error
			switch method {
			case "List":
				models, err = source.List(t.Context(), input)
			case "Test":
				models, err = source.Test(t.Context(), input)
			case "ListSnapshot":
				snapshot, err = source.ListSnapshot(t.Context(), input)
				models = snapshot.Models
			case "TestSnapshot":
				snapshot, err = source.TestSnapshot(t.Context(), input)
				models = snapshot.Models
			}
			if err != nil || len(models) != 1 || models[0].ID != "alpha" || calls != 1 || !body.closed {
				t.Fatalf("models=%#v calls=%d closed=%v err=%v", models, calls, body.closed, err)
			}
			if strings.HasSuffix(method, "Snapshot") && (!snapshot.Complete || snapshot.Evidence != ModelCatalogConnectionObserved) {
				t.Fatalf("HTTP snapshot evidence/completeness lost: %#v", snapshot)
			}
			if input.Headers.Get("Accept") != "" || input.Headers.Get("x-api-key") != "" {
				t.Fatal("request mutated caller headers")
			}
		})
	}
}

func TestHTTPJSONModelSourceHTTPRejectsStatusMalformedAndOversizedBodies(t *testing.T) {
	source := httpJSONTestSource(t, HTTPJSONModelSourceOptions{})
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{name: "status", status: http.StatusUnauthorized, body: `["alpha"]`},
		{name: "malformed", status: http.StatusOK, body: `[`},
		{name: "unknown length oversized", status: http.StatusOK, body: `["alpha"]` + strings.Repeat(" ", 8<<20)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &httpJSONTestBody{Reader: strings.NewReader(tc.body)}
			client := &http.Client{Transport: httpJSONTestTransport(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: tc.status, Status: fmt.Sprintf("%d test", tc.status), Body: body, ContentLength: -1, Header: make(http.Header), Request: r}, nil
			})}
			snapshot, err := source.ListSnapshot(t.Context(), ModelSourceInput{URL: "https://catalog.example.test/models", Client: client})
			if err == nil || len(snapshot.Models) != 0 || snapshot.Complete || !body.closed {
				t.Fatalf("HTTP failure returned data or leaked body: models=%d complete=%v closed=%v err=%v", len(snapshot.Models), snapshot.Complete, body.closed, err)
			}
		})
	}
}

func TestHTTPJSONModelSourceHTTPRejectsInvalidRuntimeContextBeforeTransport(t *testing.T) {
	source := httpJSONTestSource(t, HTTPJSONModelSourceOptions{})
	calls := 0
	client := &http.Client{Transport: httpJSONTestTransport(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("unexpected transport")
	})}
	for _, input := range []ModelSourceInput{
		{Client: client},
		{URL: "https://catalog.example.test/models", Client: client, Credential: kernel.Credential{AuthContext: kernel.AuthContext{"userId": "bad\r\nheader"}}},
	} {
		if _, err := source.ListSnapshot(t.Context(), input); err == nil {
			t.Fatal("invalid request context accepted")
		}
	}
	if calls != 0 {
		t.Fatalf("invalid context reached network %d times", calls)
	}
}

func TestHTTPJSONModelSourceHTTPPropagatesCancellationAndReadErrors(t *testing.T) {
	source := httpJSONTestSource(t, HTTPJSONModelSourceOptions{})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	client := &http.Client{Transport: httpJSONTestTransport(func(r *http.Request) (*http.Response, error) {
		return nil, r.Context().Err()
	})}
	if _, err := source.ListSnapshot(ctx, ModelSourceInput{URL: "https://catalog.example.test/models", Client: client}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation not propagated: %v", err)
	}
	readErr := errors.New("test interrupted response")
	body := &httpJSONTestBody{Reader: httpJSONTestErrorReader{err: readErr}}
	client = &http.Client{Transport: httpJSONTestTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: body, Header: make(http.Header), Request: r}, nil
	})}
	if snapshot, err := source.ListSnapshot(t.Context(), ModelSourceInput{URL: "https://catalog.example.test/models", Client: client}); !errors.Is(err, readErr) || len(snapshot.Models) != 0 || !body.closed {
		t.Fatalf("read failure lost or body unclosed: snapshot=%#v closed=%v err=%v", snapshot, body.closed, err)
	}
}

type httpJSONTestErrorReader struct{ err error }

func (r httpJSONTestErrorReader) Read([]byte) (int, error) { return 0, r.err }

func TestHTTPJSONModelSourceDecodeErrorsDoNotExposePrivateRows(t *testing.T) {
	source := httpJSONTestSource(t, HTTPJSONModelSourceOptions{IDPath: "/id", ExecutionData: []HTTPJSONModelExecutionBinding{{TypeRef: httpJSONTestRef("test.native"), ValuePath: "/required"}}})
	for _, body := range []string{
		`[{"id":{"private":"private-row-marker"}}]`,
		`[{"id":"alpha","secret":"private-row-marker"}]`,
		`[{"id":"alpha","required":"private-row-marker"},{"id":"alpha","required":null}]`,
	} {
		if snapshot, err := source.DecodeSnapshot([]byte(body)); err == nil || len(snapshot.Models) != 0 || strings.Contains(err.Error(), "private-row-marker") {
			t.Fatalf("invalid private row accepted or exposed: models=%d err=%v", len(snapshot.Models), err)
		}
	}
}
