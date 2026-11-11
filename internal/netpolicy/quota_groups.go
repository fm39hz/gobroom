package netpolicy

import (
	"errors"

	"github.com/fm39hz/gobroom/internal/quota"
)

// QuotaGroup is an operator assertion of shared quota, not detected network
// identity. It is private configuration and must not enter portable profiles.
type QuotaGroup struct {
	ID          string   `json:"id"`
	Generation  string   `json:"generation"`
	Budget      string   `json:"budget"`
	Connections []string `json:"connections"`
}

// QuotaGroupsView and QuotaGroupView are versioned private control snapshots.
// Revision belongs to configuration; Generation belongs to budget ownership.
type QuotaGroupsView struct {
	Revision uint64       `json:"revision"`
	Groups   []QuotaGroup `json:"groups"`
}

type QuotaGroupView struct {
	Revision uint64     `json:"revision"`
	Group    QuotaGroup `json:"group"`
}

type QuotaGroupMutation struct {
	QuotaGroup
	ExpectedRevision   *uint64 `json:"expectedRevision"`
	ExpectedGeneration *string `json:"expectedGeneration,omitempty"`
}

type QuotaGroupDelete struct {
	ID                 string  `json:"id"`
	ExpectedRevision   *uint64 `json:"expectedRevision"`
	ExpectedGeneration *string `json:"expectedGeneration"`
}

func validateQuotaGroups(groups []QuotaGroup) error {
	if len(groups) > 1024 {
		return errors.New("quota groups exceed entry limit")
	}
	seen := make(map[string]bool, len(groups))
	total := 0
	for _, group := range groups {
		if !networkConfigID(group.ID) || seen[group.ID] {
			return errors.New("quota groups require unique bounded IDs")
		}
		seen[group.ID] = true
		subject, err := quota.NewSubject(quota.SubjectNetwork, group.ID, group.Generation)
		if err != nil {
			return err
		}
		if err := (quota.ConstraintRef{Subject: subject, Group: group.Budget}).Validate(); err != nil {
			return err
		}
		if len(group.Connections) == 0 || len(group.Connections) > maxNetworkAssignments-total {
			return errors.New("quota group membership exceeds bounds or is empty")
		}
		total += len(group.Connections)
		members := map[string]bool{}
		for _, connection := range group.Connections {
			if !networkConfigID(connection) || members[connection] {
				return errors.New("quota group requires unique bounded connection IDs")
			}
			members[connection] = true
		}
	}
	return nil
}
