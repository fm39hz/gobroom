package netpolicy

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/fm39hz/gobroom/internal/extensions"
)

func networkConfigFixture() Config {
	return Config{
		Revision:    7,
		Profiles:    []Profile{{ID: "proxy", Name: "Private proxy", Transport: HTTPProxyTransportRef, Options: json.RawMessage(`{"credential":"private-option-marker"}`), Enabled: true}},
		Assignments: map[string]string{"connection-a": "proxy"},
	}
}

func TestNetworkConfigJSONContract(t *testing.T) {
	cfg := networkConfigFixture()
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		t.Fatal(err)
	}
	if len(object) != 3 || object["revision"] == nil || object["profiles"] == nil || object["assignments"] == nil {
		t.Fatal("config JSON does not use revision/profiles/assignments")
	}
	var profiles []map[string]json.RawMessage
	if err := json.Unmarshal(object["profiles"], &profiles); err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 1 || len(profiles[0]) != 5 {
		t.Fatal("profile JSON does not contain exactly five contract fields")
	}
	for _, key := range []string{"id", "name", "transport", "options", "enabled"} {
		if profiles[0][key] == nil {
			t.Fatalf("missing profile field %s", key)
		}
	}
	var decoded Config
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decoded, cfg) {
		t.Fatal("private configuration did not round trip")
	}
	if cfg.Profiles[0].Transport != (extensions.Ref{Kind: "network_transport", ID: "http-proxy", ContractVersion: 1}) {
		t.Fatal("builtin transport does not pin network_transport/http-proxy@1")
	}
}

func TestNetworkConfigValidateShapeAcceptsGenericTransportAndDisabledProfile(t *testing.T) {
	cfg := networkConfigFixture()
	cfg.Profiles[0].Transport = extensions.Ref{Kind: NetworkTransportKind, ID: "module-relay", ContractVersion: 3}
	cfg.Profiles[0].Enabled = false
	if err := cfg.ValidateShape(); err != nil {
		t.Fatalf("shape validation bound runtime schema or rejected disabled profile: %v", err)
	}
	if err := (Config{}).ValidateShape(); err != nil {
		t.Fatalf("empty inherited configuration rejected: %v", err)
	}
}

func TestNetworkConfigValidateShapeRejectsInvalidIdentityAndTransport(t *testing.T) {
	cases := []struct {
		name string
		edit func(*Config)
	}{
		{"empty profile ID", func(c *Config) { c.Profiles[0].ID = "" }},
		{"untrimmed profile ID", func(c *Config) { c.Profiles[0].ID = " proxy" }},
		{"long profile ID", func(c *Config) { c.Profiles[0].ID = strings.Repeat("x", 129) }},
		{"profile ID byte limit", func(c *Config) { c.Profiles[0].ID = strings.Repeat("é", 65) }},
		{"duplicate profile ID", func(c *Config) { c.Profiles = append(c.Profiles, c.Profiles[0]) }},
		{"wrong transport kind", func(c *Config) { c.Profiles[0].Transport.Kind = "operation" }},
		{"empty transport ID", func(c *Config) { c.Profiles[0].Transport.ID = "" }},
		{"unversioned transport", func(c *Config) { c.Profiles[0].Transport.ContractVersion = 0 }},
		{"empty connection ID", func(c *Config) { c.Assignments = map[string]string{"": "proxy"} }},
		{"untrimmed connection ID", func(c *Config) { c.Assignments = map[string]string{" connection": "proxy"} }},
		{"long connection ID", func(c *Config) { c.Assignments = map[string]string{strings.Repeat("x", 129): "proxy"} }},
		{"empty assigned profile", func(c *Config) { c.Assignments["connection-a"] = "" }},
		{"untrimmed assigned profile", func(c *Config) { c.Assignments["connection-a"] = "proxy " }},
		{"long assigned profile", func(c *Config) { c.Assignments["connection-a"] = strings.Repeat("x", 129) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := networkConfigFixture()
			tc.edit(&cfg)
			if err := cfg.ValidateShape(); err == nil {
				t.Fatal("invalid configuration shape accepted")
			}
		})
	}
}

func TestNetworkConfigOptionsRequireStrictObjectWithoutPrivateErrors(t *testing.T) {
	for _, raw := range []string{
		`null`, `[]`, `"private-option-marker"`, `true`, `1`,
		`{"token":"private-option-marker",}`, `{} {}`,
		`{"token":"private-option-marker","token":"other"}`,
		`{"nested":{"token":"private-option-marker","token":"other"}}`,
		`{"items":[{"token":"private-option-marker","token":"other"}]}`,
		`{"token":"private-option-marker","\u0074oken":"other"}`,
	} {
		cfg := networkConfigFixture()
		cfg.Profiles[0].Options = json.RawMessage(raw)
		err := cfg.ValidateShape()
		if err == nil {
			t.Fatal("non-object, malformed or duplicate-member options accepted")
		}
		if strings.Contains(err.Error(), "private-option-marker") || strings.Contains(err.Error(), raw) {
			t.Fatal("shape error disclosed private options")
		}
	}
	for _, raw := range []string{`{}`, ` {"nested":{"value":1},"items":[{},{}]} `} {
		cfg := networkConfigFixture()
		cfg.Profiles[0].Options = json.RawMessage(raw)
		if err := cfg.ValidateShape(); err != nil {
			t.Fatalf("valid object rejected: %v", err)
		}
	}
}

func TestNetworkConfigShapeBounds(t *testing.T) {
	t.Run("profile count", func(t *testing.T) {
		cfg := Config{}
		for i := 0; i < 1024; i++ {
			cfg.Profiles = append(cfg.Profiles, Profile{ID: fmt.Sprintf("p%d", i), Transport: HTTPProxyTransportRef, Options: json.RawMessage(`{}`)})
		}
		if err := cfg.ValidateShape(); err != nil {
			t.Fatalf("1024 profiles rejected: %v", err)
		}
		cfg.Profiles = append(cfg.Profiles, Profile{ID: "overflow", Transport: HTTPProxyTransportRef, Options: json.RawMessage(`{}`)})
		if err := cfg.ValidateShape(); err == nil {
			t.Fatal("1025 profiles accepted")
		}
	})
	t.Run("assignment count", func(t *testing.T) {
		cfg := networkConfigFixture()
		cfg.Profiles[0].ID = "p"
		cfg.Assignments = make(map[string]string, 65537)
		for i := 0; i < 65536; i++ {
			cfg.Assignments[strconv.FormatInt(int64(i), 36)] = "p"
		}
		if err := cfg.ValidateShape(); err != nil {
			t.Fatalf("65536 assignments rejected: %v", err)
		}
		cfg.Assignments["overflow"] = "p"
		if err := cfg.ValidateShape(); err == nil {
			t.Fatal("65537 assignments accepted")
		}
	})
	t.Run("options bytes", func(t *testing.T) {
		cfg := networkConfigFixture()
		cfg.Profiles[0].Options = json.RawMessage(`{"x":"` + strings.Repeat("a", (64<<10)-8) + `"}`)
		if err := cfg.ValidateShape(); err != nil {
			t.Fatalf("64KiB object rejected: %v", err)
		}
		cfg.Profiles[0].Options = append(cfg.Profiles[0].Options, ' ')
		if err := cfg.ValidateShape(); err == nil {
			t.Fatal("options exceeding 64KiB accepted")
		}
	})
	t.Run("total serialized bytes", func(t *testing.T) {
		cfg := Config{}
		for i := 0; i < 17; i++ {
			cfg.Profiles = append(cfg.Profiles, Profile{ID: fmt.Sprintf("p%d", i), Transport: HTTPProxyTransportRef, Options: json.RawMessage(`{"x":"` + strings.Repeat("a", 63<<10) + `"}`)})
		}
		if err := cfg.ValidateShape(); err == nil {
			t.Fatal("configuration exceeding 1MiB accepted")
		}
	})
	t.Run("128 byte ID", func(t *testing.T) {
		cfg := networkConfigFixture()
		cfg.Profiles[0].ID = strings.Repeat("x", 128)
		cfg.Assignments = map[string]string{strings.Repeat("c", 128): cfg.Profiles[0].ID}
		if err := cfg.ValidateShape(); err != nil {
			t.Fatalf("128 byte IDs rejected: %v", err)
		}
	})
}

func TestNetworkConfigOwnedClonesAllMutableFields(t *testing.T) {
	original := networkConfigFixture()
	owned := original.Owned()
	if !reflect.DeepEqual(original, owned) {
		t.Fatal("owned copy changed configuration")
	}
	owned.Profiles[0].Options[0] = '['
	owned.Profiles[0].Name = "changed"
	owned.Assignments["connection-a"] = "changed"
	owned.Assignments["connection-b"] = "proxy"
	if !reflect.DeepEqual(original, networkConfigFixture()) {
		t.Fatal("owned copy aliases source profiles, option bytes or assignments")
	}
}

func TestNetworkConfigRequirementsSortedReferencedAndPrivate(t *testing.T) {
	cfg := networkConfigFixture()
	cfg.Profiles = append(cfg.Profiles,
		Profile{ID: "a", Name: "private-name-marker", Transport: extensions.Ref{Kind: NetworkTransportKind, ID: "relay", ContractVersion: 2}, Options: json.RawMessage(`{"secret":"unused-private-marker"}`)},
		Profile{ID: "unused", Transport: HTTPProxyTransportRef, Options: json.RawMessage(`{}`)},
	)
	cfg.Assignments["connection-b"] = "a"
	cfg.Assignments["connection-c"] = "proxy"
	want := Requirements{
		Profiles: []ProfileRequirement{
			{ID: "a", Transport: extensions.Ref{Kind: NetworkTransportKind, ID: "relay", ContractVersion: 2}},
			{ID: "proxy", Transport: HTTPProxyTransportRef},
		},
		Assignments: map[string]string{"connection-a": "proxy", "connection-b": "a", "connection-c": "proxy"},
	}
	got := cfg.Requirements()
	if !reflect.DeepEqual(got, want) {
		t.Fatal("requirements must contain each referenced profile once in ID order")
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"private-option-marker", "unused-private-marker", "private-name-marker", `"options"`, `"enabled"`, `"name"`, `"revision"`} {
		if strings.Contains(string(data), forbidden) {
			t.Fatal("requirements disclosed private profile data")
		}
	}
	got.Assignments["connection-a"] = "a"
	got.Profiles[0].ID = "changed"
	if cfg.Assignments["connection-a"] != "proxy" || cfg.Profiles[1].ID != "a" {
		t.Fatal("requirements alias private configuration")
	}
}
