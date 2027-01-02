package daemon

import (
	"context"
	"sort"

	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/netpolicy"
)

var errNetworkUnavailable = control.Fail(control.CodeUnavailable, "network runtime is unavailable")

func (d *Daemon) controlNetworkConfig(ctx context.Context) (netpolicy.Config, error) {
	if d.store == nil || d.networks == nil {
		return netpolicy.Config{}, errNetworkUnavailable
	}
	return d.store.NetworkConfig(ctx)
}

func (d *Daemon) changeNetworkConfig(ctx context.Context, expected *uint64, mutate func(*netpolicy.Config) error) (netpolicy.Config, error) {
	if d.store == nil || d.networks == nil {
		return netpolicy.Config{}, errNetworkUnavailable
	}
	return d.updateNetworkConfigAt(ctx, expected, mutate)
}

func (d *Daemon) controlNetworkQuotaGroupsList(ctx context.Context, _ control.None) (control.QuotaGroupsView, error) {
	cfg, err := d.controlNetworkConfig(ctx)
	if err != nil {
		return control.QuotaGroupsView{}, err
	}
	return quotaGroupsViewOf(cfg), nil
}

func (d *Daemon) controlNetworkQuotaGroupsGet(ctx context.Context, input control.IDParams) (control.QuotaGroupView, error) {
	if input.ID == "" {
		return control.QuotaGroupView{}, control.Fail(control.CodeInvalidParams, "quota group ID is required")
	}
	cfg, err := d.controlNetworkConfig(ctx)
	if err != nil {
		return control.QuotaGroupView{}, err
	}
	return quotaGroupIn(cfg, input.ID, control.CodeNotFound, "quota group is unavailable")
}

func quotaGroupIn(cfg netpolicy.Config, id string, code control.ErrorCode, missing string) (control.QuotaGroupView, error) {
	for _, group := range cfg.QuotaGroups {
		if group.ID == id {
			return control.QuotaGroupView{Revision: cfg.Revision, Group: quotaGroupViewOf(group)}, nil
		}
	}
	return control.QuotaGroupView{}, control.Fail(code, missing)
}

func (d *Daemon) controlNetworkQuotaGroupsUpsert(ctx context.Context, input control.QuotaGroupMutation) (control.QuotaGroupView, error) {
	if input.ExpectedRevision == nil {
		return control.QuotaGroupView{}, control.Fail(control.CodeInvalidParams, "quota group requires expectedRevision")
	}
	group := input.QuotaGroup
	if err := (netpolicy.Config{QuotaGroups: []netpolicy.QuotaGroup{group}}).ValidateShape(); err != nil {
		return control.QuotaGroupView{}, control.Fail(control.CodeInvalidParams, err.Error())
	}
	committed, err := d.changeNetworkConfig(ctx, input.ExpectedRevision, func(cfg *netpolicy.Config) error {
		for index := range cfg.QuotaGroups {
			if cfg.QuotaGroups[index].ID != group.ID {
				continue
			}
			if input.ExpectedGeneration == nil {
				return control.Fail(control.CodeInvalidParams, "quota group update requires expectedGeneration")
			}
			if *input.ExpectedGeneration != cfg.QuotaGroups[index].Generation {
				return control.Fail(control.CodeConflict, "quota group generation conflict")
			}
			cfg.QuotaGroups[index] = group
			return nil
		}
		if input.ExpectedGeneration != nil {
			return control.Fail(control.CodeInvalidParams, "expectedGeneration is only valid when updating an existing quota group")
		}
		cfg.QuotaGroups = append(cfg.QuotaGroups, group)
		return nil
	})
	if err != nil {
		return control.QuotaGroupView{}, err
	}
	return quotaGroupIn(committed, group.ID, control.CodeFailed, "quota group was not committed")
}

func (d *Daemon) controlNetworkQuotaGroupsDelete(ctx context.Context, input control.QuotaGroupDelete) (control.QuotaGroupsView, error) {
	if input.ID == "" || input.ExpectedRevision == nil || input.ExpectedGeneration == nil {
		return control.QuotaGroupsView{}, control.Fail(control.CodeInvalidParams, "quota group delete requires id, expectedRevision, and expectedGeneration")
	}
	committed, err := d.changeNetworkConfig(ctx, input.ExpectedRevision, func(cfg *netpolicy.Config) error {
		for index, group := range cfg.QuotaGroups {
			if group.ID != input.ID {
				continue
			}
			if group.Generation != *input.ExpectedGeneration {
				return control.Fail(control.CodeConflict, "quota group generation conflict")
			}
			cfg.QuotaGroups = append(cfg.QuotaGroups[:index], cfg.QuotaGroups[index+1:]...)
			return nil
		}
		return control.Fail(control.CodeNotFound, "quota group is unavailable")
	})
	if err != nil {
		return control.QuotaGroupsView{}, err
	}
	return quotaGroupsViewOf(committed), nil
}

func (d *Daemon) controlNetworkProfilesList(ctx context.Context, _ control.None) ([]control.NetworkProfileView, error) {
	cfg, err := d.controlNetworkConfig(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]control.NetworkProfileView, 0, len(cfg.Profiles))
	for _, profile := range cfg.Profiles {
		views = append(views, networkView(profile))
	}
	sort.Slice(views, func(i, j int) bool { return views[i].ID < views[j].ID })
	return views, nil
}

func (d *Daemon) controlNetworkProfilesGet(ctx context.Context, input control.NetworkProfileQuery) (any, error) {
	cfg, err := d.controlNetworkConfig(ctx)
	if err != nil {
		return nil, err
	}
	for _, profile := range cfg.Profiles {
		if profile.ID != input.ID {
			continue
		}
		if input.IncludePrivate {
			return profile, nil
		}
		return networkView(profile), nil
	}
	return nil, control.Fail(control.CodeNotFound, "network profile is unavailable")
}

func (d *Daemon) controlNetworkProfilesUpsert(ctx context.Context, profile control.NetworkProfile) (control.NetworkProfileView, error) {
	_, err := d.changeNetworkConfig(ctx, nil, func(cfg *netpolicy.Config) error {
		for index := range cfg.Profiles {
			if cfg.Profiles[index].ID == profile.ID {
				cfg.Profiles[index] = profile
				return nil
			}
		}
		cfg.Profiles = append(cfg.Profiles, profile)
		return nil
	})
	if err != nil {
		return control.NetworkProfileView{}, err
	}
	return networkView(profile), nil
}

func (d *Daemon) controlNetworkProfilesDelete(ctx context.Context, input control.IDParams) (control.Updated, error) {
	if input.ID == "" {
		return control.Updated{}, control.Fail(control.CodeInvalidParams, "network profile ID is required")
	}
	return d.networkUpdated(ctx, func(cfg *netpolicy.Config) error {
		for _, id := range cfg.Assignments {
			if id == input.ID {
				return control.Fail(control.CodeConflict, "network profile is still assigned")
			}
		}
		for index, profile := range cfg.Profiles {
			if profile.ID == input.ID {
				cfg.Profiles = append(cfg.Profiles[:index], cfg.Profiles[index+1:]...)
				return nil
			}
		}
		return control.Fail(control.CodeNotFound, "network profile is unavailable")
	})
}

func (d *Daemon) controlNetworkAssignmentsList(ctx context.Context, _ control.None) (map[string]string, error) {
	cfg, err := d.controlNetworkConfig(ctx)
	if err != nil {
		return nil, err
	}
	return cfg.Assignments, nil
}

func (d *Daemon) controlNetworkAssignmentsSet(ctx context.Context, input control.NetworkAssignment) (control.Updated, error) {
	if input.ConnectionID == "" {
		return control.Updated{}, control.Fail(control.CodeInvalidParams, "connection ID is required")
	}
	if input.ProfileID == "" {
		return control.Updated{}, control.Fail(control.CodeInvalidParams, "network profile ID is required")
	}
	return d.networkUpdated(ctx, func(cfg *netpolicy.Config) error {
		if cfg.Assignments == nil {
			cfg.Assignments = map[string]string{}
		}
		cfg.Assignments[input.ConnectionID] = input.ProfileID
		return nil
	})
}

func (d *Daemon) controlNetworkAssignmentsClear(ctx context.Context, input control.NetworkAssignment) (control.Updated, error) {
	if input.ConnectionID == "" {
		return control.Updated{}, control.Fail(control.CodeInvalidParams, "connection ID is required")
	}
	return d.networkUpdated(ctx, func(cfg *netpolicy.Config) error {
		delete(cfg.Assignments, input.ConnectionID)
		return nil
	})
}

func (d *Daemon) networkUpdated(ctx context.Context, mutate func(*netpolicy.Config) error) (control.Updated, error) {
	if _, err := d.changeNetworkConfig(ctx, nil, mutate); err != nil {
		return control.Updated{}, err
	}
	return control.Updated{Status: "updated"}, nil
}
