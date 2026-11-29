package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/normalize"
)

type PhysicalSplitPreviewInput struct {
	Source        string   `json:"source"`
	TargetName    string   `json:"targetName"`
	CanonicalName string   `json:"canonicalName,omitempty"`
	RouteIDs      []string `json:"routeIds"`
}

type PhysicalSplitDraft struct {
	Source                 string        `json:"source"`
	ExpectedSourceRevision string        `json:"expectedSourceRevision"`
	Target                 PhysicalModel `json:"target"`
}

type PhysicalSplitResult struct {
	Source PhysicalModel `json:"source"`
	Target PhysicalModel `json:"target"`
}

var ErrPhysicalSplitStale = errors.New("physical split source changed since preview")

func physicalConfigRevision(model PhysicalModel) (string, error) {
	model.Projection = kernel.ProfileProjection{}
	data, err := json.Marshal(model)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func (s *Store) PreviewPhysicalSplit(ctx context.Context, input PhysicalSplitPreviewInput) (PhysicalSplitDraft, error) {
	if err := ctx.Err(); err != nil {
		return PhysicalSplitDraft{}, err
	}
	if input.Source == "" || input.TargetName == "" {
		return PhysicalSplitDraft{}, errors.New("source and target name are required")
	}
	if input.Source == input.TargetName {
		return PhysicalSplitDraft{}, errors.New("source and target names must differ")
	}
	if len(input.RouteIDs) == 0 {
		return PhysicalSplitDraft{}, errors.New("at least one source route must be selected")
	}
	var collision int
	err := s.DB.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM physical_models WHERE name=?) + (SELECT count(*) FROM combo_models WHERE name=?)`, input.TargetName, input.TargetName).Scan(&collision)
	if err != nil {
		return PhysicalSplitDraft{}, err
	}
	if collision != 0 {
		return PhysicalSplitDraft{}, fmt.Errorf("destination model %q already exists", input.TargetName)
	}
	source, err := readPhysicalModel(s.DB, input.Source)
	if err != nil {
		return PhysicalSplitDraft{}, err
	}
	selected := make(map[string]bool, len(input.RouteIDs))
	for _, id := range input.RouteIDs {
		if id == "" {
			return PhysicalSplitDraft{}, errors.New("selected route ID is empty")
		}
		if selected[id] {
			return PhysicalSplitDraft{}, fmt.Errorf("route %q selected more than once", id)
		}
		selected[id] = true
	}
	target := source
	target.Name, target.Discoverable, target.Enabled = input.TargetName, false, source.Enabled
	// A split creates a distinct Physical identity even when it copies the
	// source's policy and metadata.
	target.ID = ""
	target.Sources = nil
	remaining := make([]RouteReference, 0, len(source.Sources))
	for _, edge := range source.Sources {
		if selected[edge.RouteID] {
			target.Sources = append(target.Sources, edge)
		} else {
			remaining = append(remaining, edge)
		}
	}
	if len(target.Sources) != len(selected) {
		return PhysicalSplitDraft{}, errors.New("selection contains an unknown or foreign source route")
	}
	if len(remaining) == 0 {
		return PhysicalSplitDraft{}, errors.New("split must leave at least one source on the original model")
	}
	if input.CanonicalName != "" && input.CanonicalName != source.Identity.CanonicalName {
		target.Identity = kernel.PhysicalIdentity{CanonicalName: input.CanonicalName}
		target.Profile, target.Limits, target.Reasoning = nil, kernel.TokenLimits{}, normalize.ThinkingIntent{}
		for i := range target.Sources {
			if target.Sources[i].Fidelity == kernel.FidelityExact || target.Sources[i].Fidelity == kernel.FidelityAlias {
				target.Sources[i].Fidelity = kernel.FidelityAlias
				target.Sources[i].Evidence = []kernel.Evidence{{Source: "user_assertion", Note: "Identity asserted during Physical split"}}
			}
		}
	}
	revision, err := physicalConfigRevision(source)
	if err != nil {
		return PhysicalSplitDraft{}, err
	}
	return PhysicalSplitDraft{Source: input.Source, ExpectedSourceRevision: revision, Target: target}, nil
}

func (s *Store) SplitPhysicalModel(ctx context.Context, draft PhysicalSplitDraft) (PhysicalSplitResult, error) {
	if err := ctx.Err(); err != nil {
		return PhysicalSplitResult{}, err
	}
	if draft.Source == "" || draft.Target.Name == "" || draft.ExpectedSourceRevision == "" {
		return PhysicalSplitResult{}, errors.New("source, target name, and expected source revision are required")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return PhysicalSplitResult{}, err
	}
	defer tx.Rollback()
	source, err := readPhysicalModel(tx, draft.Source)
	if err != nil {
		return PhysicalSplitResult{}, err
	}
	revision, err := physicalConfigRevision(source)
	if err != nil {
		return PhysicalSplitResult{}, err
	}
	if revision != draft.ExpectedSourceRevision {
		return PhysicalSplitResult{}, ErrPhysicalSplitStale
	}
	if draft.Target.Name == draft.Source {
		return PhysicalSplitResult{}, errors.New("source and target names must differ")
	}
	selected := make(map[string]bool, len(draft.Target.Sources))
	for _, edge := range draft.Target.Sources {
		if edge.RouteID == "" || selected[edge.RouteID] {
			return PhysicalSplitResult{}, fmt.Errorf("invalid or duplicate target route %q", edge.RouteID)
		}
		selected[edge.RouteID] = true
	}
	if len(selected) == 0 || len(selected) >= len(source.Sources) {
		return PhysicalSplitResult{}, errors.New("split must move a non-empty proper subset of source routes")
	}
	remaining := make([]RouteReference, 0, len(source.Sources)-len(selected))
	for _, edge := range source.Sources {
		if !selected[edge.RouteID] {
			remaining = append(remaining, edge)
		} else {
			delete(selected, edge.RouteID)
		}
	}
	if len(selected) != 0 {
		return PhysicalSplitResult{}, errors.New("target contains a foreign source route")
	}
	var collision int
	if err := tx.QueryRow(`SELECT (SELECT count(*) FROM physical_models WHERE name=?) + (SELECT count(*) FROM combo_models WHERE name=?)`, draft.Target.Name, draft.Target.Name).Scan(&collision); err != nil {
		return PhysicalSplitResult{}, err
	}
	if collision != 0 {
		return PhysicalSplitResult{}, fmt.Errorf("destination model %q already exists", draft.Target.Name)
	}
	source.Sources = remaining
	if err := upsertPhysicalModelTx(tx, source); err != nil {
		return PhysicalSplitResult{}, err
	}
	if err := upsertPhysicalModelTx(tx, draft.Target); err != nil {
		return PhysicalSplitResult{}, err
	}
	updatedSource, err := readPhysicalModel(tx, draft.Source)
	if err != nil {
		return PhysicalSplitResult{}, err
	}
	createdTarget, err := readPhysicalModel(tx, draft.Target.Name)
	if err != nil {
		return PhysicalSplitResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return PhysicalSplitResult{}, err
	}
	return PhysicalSplitResult{Source: updatedSource, Target: createdTarget}, nil
}

var _ physicalModelExecutor = (*sql.Tx)(nil)
