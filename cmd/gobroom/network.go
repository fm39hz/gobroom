package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/fm39hz/gobroom/internal/netpolicy"
	"github.com/spf13/cobra"
)

// newNetworkCommand exposes daemon-owned network profile and assignment
// management over the same IPC methods used by other control commands.
func newNetworkCommand() *cobra.Command {
	command := &cobra.Command{Use: "network", Short: "manage connection network profiles and assignments"}
	command.AddCommand(networkProfileCommands(), networkAssignmentCommands())
	return command
}

func networkProfileCommands() *cobra.Command {
	profiles := &cobra.Command{Use: "profiles", Short: "manage private network profiles"}
	profiles.AddCommand(&cobra.Command{
		Use: "list", Short: "list network profiles", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error { return invoke("network_profiles.list", nil) },
	})

	var id string
	var includePrivate bool
	get := &cobra.Command{
		Use: "get", Short: "get a network profile", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if err := requireNetworkID("profile ID", id); err != nil {
				return err
			}
			return invoke("network_profiles.get", map[string]any{"id": id, "includePrivate": includePrivate})
		},
	}
	get.Flags().StringVar(&id, "id", "", "network profile ID")
	get.Flags().BoolVar(&includePrivate, "include-private", false, "include private profile options")
	_ = get.MarkFlagRequired("id")
	profiles.AddCommand(get)

	var inputFile string
	upsert := &cobra.Command{
		Use: "upsert", Short: "create or update a network profile from typed JSON", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			profile, err := readNetworkProfile(cmd.InOrStdin(), inputFile)
			if err != nil {
				return err
			}
			params, err := networkProfileParams(profile)
			if err != nil {
				return err
			}
			return invoke("network_profiles.upsert", params)
		},
	}
	upsert.Flags().StringVarP(&inputFile, "file", "f", "", "typed profile JSON file or - for stdin")
	_ = upsert.MarkFlagRequired("file")
	profiles.AddCommand(upsert)

	var deleteID string
	remove := &cobra.Command{
		Use: "delete", Short: "delete a network profile", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if err := requireNetworkID("profile ID", deleteID); err != nil {
				return err
			}
			return invoke("network_profiles.delete", map[string]any{"id": deleteID})
		},
	}
	remove.Flags().StringVar(&deleteID, "id", "", "network profile ID")
	_ = remove.MarkFlagRequired("id")
	profiles.AddCommand(remove)
	return profiles
}

func networkAssignmentCommands() *cobra.Command {
	assignments := &cobra.Command{Use: "assignments", Short: "manage connection profile assignments"}
	assignments.AddCommand(&cobra.Command{
		Use: "list", Short: "list network assignments", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error { return invoke("network_assignments.list", nil) },
	})

	var connectionID, profileID string
	set := &cobra.Command{
		Use: "set", Short: "assign a network profile to a connection", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if err := requireNetworkID("connection ID", connectionID); err != nil {
				return err
			}
			if err := requireNetworkID("profile ID", profileID); err != nil {
				return err
			}
			return invoke("network_assignments.set", map[string]any{"connectionID": connectionID, "profileID": profileID})
		},
	}
	set.Flags().StringVar(&connectionID, "connection-id", "", "connection ID")
	set.Flags().StringVar(&profileID, "profile-id", "", "network profile ID")
	_ = set.MarkFlagRequired("connection-id")
	_ = set.MarkFlagRequired("profile-id")
	assignments.AddCommand(set)

	var clearConnectionID string
	clear := &cobra.Command{
		Use: "clear", Short: "remove a connection's network profile assignment", Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if err := requireNetworkID("connection ID", clearConnectionID); err != nil {
				return err
			}
			return invoke("network_assignments.clear", map[string]any{"connectionID": clearConnectionID})
		},
	}
	clear.Flags().StringVar(&clearConnectionID, "connection-id", "", "connection ID")
	_ = clear.MarkFlagRequired("connection-id")
	assignments.AddCommand(clear)
	return assignments
}

func readNetworkProfile(stdin io.Reader, path string) (netpolicy.Profile, error) {
	var profile netpolicy.Profile
	reader := stdin
	var file *os.File
	if path != "-" {
		var err error
		file, err = os.Open(path)
		if err != nil {
			return profile, errors.New("cannot read network profile file")
		}
		defer file.Close()
		reader = file
	}
	fields, err := decodeJSONInput(reader)
	if err != nil {
		return profile, errors.New("network profile must be a strict JSON object")
	}
	allowed := map[string]struct{}{"id": {}, "name": {}, "transport": {}, "options": {}, "enabled": {}}
	for key := range fields {
		if _, ok := allowed[key]; !ok {
			return profile, errors.New("network profile contains an unknown field")
		}
	}
	for key := range allowed {
		if _, ok := fields[key]; !ok {
			return profile, fmt.Errorf("network profile requires field %q", key)
		}
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		return profile, errors.New("network profile must be valid typed JSON")
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&profile); err != nil {
		return netpolicy.Profile{}, errors.New("network profile must be valid typed JSON")
	}
	if profile.Transport.Kind != netpolicy.NetworkTransportKind {
		return netpolicy.Profile{}, errors.New("network profile requires an exact network transport reference")
	}
	if err := (netpolicy.Config{Profiles: []netpolicy.Profile{profile}}).ValidateShape(); err != nil {
		return netpolicy.Profile{}, err
	}
	return profile, nil
}

func networkProfileParams(profile netpolicy.Profile) (map[string]any, error) {
	encoded, err := json.Marshal(profile)
	if err != nil {
		return nil, errors.New("cannot encode network profile request")
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	var params map[string]any
	if err := decoder.Decode(&params); err != nil {
		return nil, errors.New("cannot encode network profile request")
	}
	return params, nil
}

func requireNetworkID(label, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s is required", label)
	}
	if value != strings.TrimSpace(value) {
		return fmt.Errorf("%s must not have surrounding whitespace", label)
	}
	return nil
}
