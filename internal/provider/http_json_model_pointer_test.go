package provider

import (
	"encoding/json"
	"testing"

	"github.com/fm39hz/gobroom/internal/extensions"
)

func TestHTTPJSONModelSourceCanonicalArrayCompletenessPreservesObjectKeys(t *testing.T) {
	for _, token := range []string{"0", "00", "+0", "-0"} {
		t.Run(token, func(t *testing.T) {
			path := "/pages/" + token + "/more"
			source := httpJSONTestSource(t, HTTPJSONModelSourceOptions{ItemsPath: "/items", IDPath: "/id", Completeness: HTTPJSONModelCompleteness{Mode: "has-more", HasMorePath: &path}})
			array, err := source.DecodeSnapshot([]byte(`{"items":[],"pages":[{"more":false}]}`))
			if err != nil {
				t.Fatal(err)
			}
			if array.Complete != (token == "0") {
				t.Fatal("noncanonical array reference authorized catalog completeness")
			}
			objectJSON, err := json.Marshal(map[string]any{"items": []any{}, "pages": map[string]any{token: map[string]any{"more": false}}})
			if err != nil {
				t.Fatal(err)
			}
			object, err := source.DecodeSnapshot(objectJSON)
			if err != nil || !object.Complete {
				t.Fatal("ordinary object key was rejected as an array index")
			}
		})
	}
}

func TestHTTPJSONModelSourceCanonicalIndexesApplyToEverySelector(t *testing.T) {
	for _, token := range []string{"00", "+0", "-0"} {
		for _, selector := range []string{"items", "id", "display", "metadata", "execution"} {
			t.Run(selector+token, func(t *testing.T) {
				path := "/path/" + token
				options := HTTPJSONModelSourceOptions{ItemsPath: "/items", IDPath: "/id"}
				row := map[string]any{"id": "alpha", "path": []any{map[string]any{"id": "alpha", "name": "Alpha", "native": map[string]any{"flag": true}}}}
				payload := map[string]any{"items": []any{row}}
				switch selector {
				case "items":
					options.ItemsPath = path
					payload = map[string]any{"path": []any{[]any{row}}}
				case "id":
					options.IDPath = path + "/id"
				case "display":
					p := path + "/name"
					options.DisplayNamePath = &p
				case "metadata":
					options.MetadataPaths = map[string]string{"label": path + "/name"}
				case "execution":
					options.ExecutionData = []HTTPJSONModelExecutionBinding{{TypeRef: extensions.Ref{Kind: extensions.ModelExecutionKind, ID: "strict.native", ContractVersion: 1}, ValuePath: path + "/native"}}
				}
				encoded, err := json.Marshal(payload)
				if err != nil {
					t.Fatal(err)
				}
				snapshot, err := httpJSONTestSource(t, options).DecodeSnapshot(encoded)
				switch selector {
				case "display":
					if err != nil || snapshot.Models[0].DisplayName != "alpha" {
						t.Fatal("invalid display index selected an array element")
					}
				case "metadata":
					if err != nil || len(snapshot.Models[0].Metadata) != 0 {
						t.Fatal("invalid metadata index selected an array element")
					}
				default:
					if err == nil {
						t.Fatal("invalid required array index was accepted")
					}
				}
			})
		}
	}
}
