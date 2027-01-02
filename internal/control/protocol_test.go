package control

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/fm39hz/gobroom/internal/store"
)

// A client encodes typed values and the daemon decodes them strictly, so every
// input must survive its own round trip; results must decode as declared.
func TestEveryMethodRoundTripsItsTypes(t *testing.T) {
	for _, method := range Methods() {
		params, err := EncodeParams(reflect.New(method.Params).Interface())
		if err == nil {
			err = DecodeParams(params, reflect.New(method.Params).Interface())
		}
		if err != nil {
			t.Errorf("%s input: %v", method.Name, err)
		}
		raw, err := json.Marshal(reflect.New(method.Result).Interface())
		if err == nil {
			err = json.Unmarshal(raw, reflect.New(method.Result).Interface())
		}
		if err != nil {
			t.Errorf("%s result: %v", method.Name, err)
		}
	}
}

func TestQuotaListKeysDecode(t *testing.T) {
	identity := QuotaIdentity{Provider: "p", Connection: "c", Model: "m", Window: "w"}
	sent := map[QuotaIdentity]QuotaSnapshot{identity: {ModelRef: "m"}}
	raw, err := json.Marshal(sent)
	if err != nil {
		t.Fatal(err)
	}
	var result any
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	got, err := DecodeResult(QuotaList, Response{Result: result})
	if err != nil || got[identity].ModelRef != "m" {
		t.Fatalf("quota list=%v err=%v", got, err)
	}
}

func TestDecodeParams(t *testing.T) {
	for _, tc := range []struct {
		name   string
		params map[string]any
		want   string
	}{
		{"any case", map[string]any{"CONNECTIONID": "c", "modelID": "m"}, ""},
		{"unknown name", map[string]any{"conection": "c"}, "unknown parameter /conection"},
		{"one field spelled twice", map[string]any{"modelId": "a", "modelID": "b"}, "invalid parameter /model"},
		{"wrong type keeps the value private", map[string]any{"modelId": []string{"sk-private"}}, "invalid parameter /modelId"},
	} {
		var input InferenceTestInput
		err := DecodeParams(tc.params, &input)
		if tc.want == "" {
			if err != nil || input.ConnectionID != "c" || input.ModelID != "m" {
				t.Errorf("%s: input=%+v err=%v", tc.name, input, err)
			}
			continue
		}
		if err == nil || CodeOf(err) != CodeInvalidParams || !strings.HasPrefix(err.Error(), tc.want) || strings.Contains(err.Error(), "sk-private") {
			t.Errorf("%s: err=%v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestNullParametersAreAbsent(t *testing.T) {
	var input CreateConnectionInput
	if err := DecodeParams(map[string]any{"name": "a", "priority": nil, "secret": nil}, &input); err != nil || input.Name != "a" || input.Priority != nil {
		t.Fatalf("input=%+v err=%v", input, err)
	}
}

func TestCodeOf(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want ErrorCode
	}{
		{Fail(CodeDenied, "no"), CodeDenied},
		{errors.Join(errors.New("context"), store.ErrNotFound), CodeNotFound},
		{store.ErrPhysicalSplitStale, CodeConflict},
		{context.DeadlineExceeded, CodeCancelled},
		{errors.New("other"), CodeFailed},
	} {
		if got := CodeOf(tc.err); got != tc.want || got.HTTPStatus() < 400 {
			t.Errorf("CodeOf(%v)=%q status=%d, want %q", tc.err, got, got.HTTPStatus(), tc.want)
		}
	}
}

func TestEmptyModelSelectionIsNotEverything(t *testing.T) {
	for _, tc := range []struct {
		selected []string
		sent     bool
	}{{nil, false}, {[]string{}, true}} {
		params, err := EncodeParams(RefreshModelsInput{NodeID: "n", ModelIDs: tc.selected})
		if _, sent := params["modelIds"]; err != nil || sent != tc.sent {
			t.Errorf("selection %#v sent=%v err=%v", tc.selected, sent, err)
		}
		var input RefreshModelsInput
		if err := DecodeParams(params, &input); err != nil || (input.ModelIDs != nil) != tc.sent {
			t.Errorf("selection %#v arrived as %#v err=%v", tc.selected, input.ModelIDs, err)
		}
	}
}
