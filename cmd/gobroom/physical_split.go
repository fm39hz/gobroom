package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/fm39hz/gobroom/internal/jsonvalue"
	"github.com/fm39hz/gobroom/internal/store"
	"github.com/spf13/cobra"
)

func physicalSplitCommands() []*cobra.Command {
	var source, target, canonicalName string
	var routeIDs []string
	preview := &cobra.Command{
		Use:   "split-preview",
		Short: "preview a physical source split",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if source == "" || target == "" || len(routeIDs) == 0 {
				return fmt.Errorf("--source, --target and at least one --route-id are required")
			}
			seen := make(map[string]struct{}, len(routeIDs))
			for _, routeID := range routeIDs {
				if strings.TrimSpace(routeID) == "" {
					return fmt.Errorf("--route-id cannot be empty")
				}
				if _, exists := seen[routeID]; exists {
					return fmt.Errorf("duplicate --route-id %q", routeID)
				}
				seen[routeID] = struct{}{}
			}
			input := store.PhysicalSplitPreviewInput{Source: source, TargetName: target, CanonicalName: canonicalName, RouteIDs: routeIDs}
			return invokeSetup("physical_models.split_preview", input)
		},
	}
	preview.Flags().StringVar(&source, "source", "", "existing Physical model name")
	preview.Flags().StringVar(&target, "target", "", "new Physical model name")
	preview.Flags().StringVar(&canonicalName, "canonical-name", "", "reviewed canonical identity name")
	preview.Flags().StringArrayVar(&routeIDs, "route-id", nil, "source route ID to move (repeatable)")

	var draftPath string
	commit := &cobra.Command{
		Use:   "split",
		Short: "commit a reviewed physical source split draft",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if draftPath == "" {
				return fmt.Errorf("--file is required")
			}
			var reader io.Reader = cmd.InOrStdin()
			if draftPath != "-" {
				file, err := os.Open(draftPath)
				if err != nil {
					return fmt.Errorf("cannot read physical split draft: %w", err)
				}
				defer file.Close()
				reader = file
			}
			data, err := io.ReadAll(io.LimitReader(reader, maxJSONInputBytes+1))
			if err != nil {
				return fmt.Errorf("cannot read physical split draft: %w", err)
			}
			if len(data) > maxJSONInputBytes {
				return fmt.Errorf("physical split draft exceeds %d byte limit", maxJSONInputBytes)
			}
			var draft store.PhysicalSplitDraft
			if err := jsonvalue.UnmarshalStrict(data, &draft); err != nil {
				return fmt.Errorf("invalid physical split draft: %w", err)
			}
			// Bind again with UseNumber after the strict pass so arbitrary strategy
			// config values retain their original numeric tokens through IPC.
			decoder := json.NewDecoder(bytes.NewReader(data))
			decoder.UseNumber()
			if err := decoder.Decode(&draft); err != nil {
				return fmt.Errorf("invalid physical split draft: %w", err)
			}
			if strings.TrimSpace(draft.Source) == "" || strings.TrimSpace(draft.ExpectedSourceRevision) == "" {
				return fmt.Errorf("physical split draft requires source and expectedSourceRevision")
			}
			if strings.TrimSpace(draft.Target.Name) == "" || len(draft.Target.Sources) == 0 {
				return fmt.Errorf("physical split draft target requires a name and at least one source")
			}
			return invokeSetup("physical_models.split", draft)
		},
	}
	commit.Flags().StringVar(&draftPath, "file", "", "reviewed split draft JSON file")
	return []*cobra.Command{preview, commit}
}
