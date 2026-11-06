package netpolicy

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/jsonvalue"
)

const NetworkTransportKind = "network_transport"

var HTTPProxyTransportRef = extensions.Ref{Kind: NetworkTransportKind, ID: "http-proxy", ContractVersion: 1}

const (
	maxNetworkProfiles     = 1024
	maxNetworkAssignments  = 65536
	maxNetworkOptionsBytes = 64 << 10
	maxNetworkConfigBytes  = 1 << 20
)

// Profile is private host configuration. Options may contain credentials and
// must not be included in ordinary control-plane views or portable bundles.
type Profile struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Transport extensions.Ref  `json:"transport"`
	Options   json.RawMessage `json:"options"`
	Enabled   bool            `json:"enabled"`
}

type Config struct {
	Revision    uint64            `json:"revision"`
	Profiles    []Profile         `json:"profiles"`
	Assignments map[string]string `json:"assignments"`
	QuotaGroups []QuotaGroup      `json:"quotaGroups,omitempty"`
}

type ProfileRequirement struct {
	ID        string         `json:"id"`
	Transport extensions.Ref `json:"transport"`
}

// Requirements carries external dependencies without private profile values.
type Requirements struct {
	Profiles    []ProfileRequirement `json:"profiles"`
	Assignments map[string]string    `json:"assignments"`
}

// ValidateShape bounds and validates the private document. The host separately
// binds each exact transport schema and verifies connection/profile references.
// Diagnostics deliberately never include user-controlled strings or JSON errors.
func (c Config) ValidateShape() error {
	if err := validateQuotaGroups(c.QuotaGroups); err != nil {
		return err
	}
	if len(c.Profiles) > maxNetworkProfiles || len(c.Assignments) > maxNetworkAssignments {
		return errors.New("network configuration exceeds its entry limit")
	}
	seen := make(map[string]struct{}, len(c.Profiles))
	total := 0
	for _, p := range c.Profiles {
		if !networkConfigID(p.ID) {
			return errors.New("network profile requires a trimmed ID of at most 128 bytes")
		}
		if _, exists := seen[p.ID]; exists {
			return errors.New("network configuration has duplicate profile IDs")
		}
		seen[p.ID] = struct{}{}
		if p.Transport.Kind != NetworkTransportKind || p.Transport.Validate() != nil || p.Transport.ID != strings.TrimSpace(p.Transport.ID) || !utf8.ValidString(p.Transport.ID) {
			return errors.New("network profile requires an exact network transport reference")
		}
		if len(p.Options) == 0 || len(p.Options) > maxNetworkOptionsBytes {
			return errors.New("network profile options require an object of at most 64 KiB")
		}
		// Match the existing JSON model-source validation: reject duplicate
		// members at every depth and invalid Unicode before object binding.
		if !jsontext.Value(p.Options).IsValid() {
			return errors.New("network profile options require a strict JSON object")
		}
		if _, err := jsonvalue.Object(p.Options); err != nil {
			return errors.New("network profile options require a strict JSON object")
		}
		if !utf8.ValidString(p.Name) {
			return errors.New("network profile name is invalid")
		}
		// Bound allocations before marshaling the complete document.
		for _, size := range []int{len(p.ID), len(p.Name), len(p.Transport.Kind), len(p.Transport.ID), len(p.Options)} {
			if size > maxNetworkConfigBytes-total {
				return errors.New("network configuration exceeds 1 MiB")
			}
			total += size
		}
	}
	for connectionID, profileID := range c.Assignments {
		if !networkConfigID(connectionID) || !networkConfigID(profileID) {
			return errors.New("network assignments require trimmed IDs of at most 128 bytes")
		}
		total += len(connectionID) + len(profileID)
		if total > maxNetworkConfigBytes {
			return errors.New("network configuration exceeds 1 MiB")
		}
	}
	encoded, err := json.Marshal(c)
	if err != nil || len(encoded) > maxNetworkConfigBytes {
		return errors.New("network configuration exceeds 1 MiB or cannot be encoded")
	}
	return nil
}

func networkConfigID(id string) bool {
	return id != "" && len(id) <= 128 && id == strings.TrimSpace(id) && utf8.ValidString(id) && !strings.ContainsAny(id, "\x00\r\n")
}

// Owned returns an independent copy, preserving absent slices and maps.
func (c Config) Owned() Config {
	owned := c
	if c.QuotaGroups != nil {
		owned.QuotaGroups = append([]QuotaGroup{}, c.QuotaGroups...)
		for index := range owned.QuotaGroups {
			owned.QuotaGroups[index].Connections = append([]string{}, c.QuotaGroups[index].Connections...)
		}
	}
	if c.Profiles != nil {
		owned.Profiles = append([]Profile{}, c.Profiles...)
		for i := range owned.Profiles {
			owned.Profiles[i].Options = bytes.Clone(c.Profiles[i].Options)
		}
	}
	if c.Assignments != nil {
		owned.Assignments = make(map[string]string, len(c.Assignments))
		for connectionID, profileID := range c.Assignments {
			owned.Assignments[connectionID] = profileID
		}
	}
	return owned
}

// Requirements must be called on validated configuration. It includes each
// assigned profile exactly once, ordered by ID, and owns its assignments map.
func (c Config) Requirements() Requirements {
	result := Requirements{}
	used := make(map[string]bool, len(c.Assignments))
	if c.Assignments != nil {
		result.Assignments = make(map[string]string, len(c.Assignments))
	}
	for connectionID, profileID := range c.Assignments {
		result.Assignments[connectionID] = profileID
		used[profileID] = true
	}
	for _, p := range c.Profiles {
		if used[p.ID] {
			result.Profiles = append(result.Profiles, ProfileRequirement{ID: p.ID, Transport: p.Transport})
			delete(used, p.ID)
		}
	}
	sort.Slice(result.Profiles, func(i, j int) bool { return result.Profiles[i].ID < result.Profiles[j].ID })
	return result
}
