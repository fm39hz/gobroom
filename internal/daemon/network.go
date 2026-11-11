package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"

	"github.com/fm39hz/gobroom/internal/controlplane"
	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/jsonvalue"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/netpolicy"
	"github.com/fm39hz/gobroom/internal/quota"
	runtimehealth "github.com/fm39hz/gobroom/internal/runtime"
	"github.com/fm39hz/gobroom/internal/store"
	"golang.org/x/oauth2"
)

type networkProfileView struct {
	ID                string         `json:"id"`
	Name              string         `json:"name"`
	Transport         extensions.Ref `json:"transport"`
	Enabled           bool           `json:"enabled"`
	HasPrivateOptions bool           `json:"hasPrivateOptions"`
}

func quotaGroupViewOf(group netpolicy.QuotaGroup) netpolicy.QuotaGroup {
	group.Connections = append([]string(nil), group.Connections...)
	return group
}

func quotaGroupsViewOf(cfg netpolicy.Config) netpolicy.QuotaGroupsView {
	groups := make([]netpolicy.QuotaGroup, 0, len(cfg.QuotaGroups))
	for _, group := range cfg.QuotaGroups {
		groups = append(groups, quotaGroupViewOf(group))
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].ID < groups[j].ID })
	return netpolicy.QuotaGroupsView{Revision: cfg.Revision, Groups: groups}
}

func quotaSubjectIndexForConfig(cfg netpolicy.Config, routes map[string]kernel.Route, connections []store.ConnectionRecord, owner string) (*runtimehealth.QuotaSubjectIndex, error) {
	known := make(map[string]bool, len(connections))
	for _, connection := range connections {
		known[connection.ID] = true
	}
	bindings := make([]runtimehealth.QuotaSubjectBinding, 0)
	admitted := make([]quota.ConstraintRef, 0, len(cfg.QuotaGroups))
	for _, group := range cfg.QuotaGroups {
		subject, err := quota.NewSubject(quota.SubjectNetwork, owner+"/"+group.ID, group.Generation)
		if err != nil {
			return nil, err
		}
		constraint := quota.ConstraintRef{Subject: subject, Group: group.Budget}
		admitted = append(admitted, constraint)
		for _, connectionID := range group.Connections {
			if !known[connectionID] {
				return nil, errors.New("quota group references an unavailable connection")
			}
			for routeID, route := range routes {
				if route.CredentialID == connectionID {
					bindings = append(bindings, runtimehealth.QuotaSubjectBinding{RouteID: routeID, Constraint: constraint})
				}
			}
		}
	}
	return runtimehealth.NewQuotaSubjectIndexWithAdmittedConstraints(routeSlice(routes), bindings, admitted)
}

func routeSlice(routes map[string]kernel.Route) []kernel.Route {
	result := make([]kernel.Route, 0, len(routes))
	for _, route := range routes {
		result = append(result, route)
	}
	return result
}

func networkView(profile netpolicy.Profile) networkProfileView {
	return networkProfileView{profile.ID, profile.Name, profile.Transport, profile.Enabled, len(profile.Options) > 0}
}

func compileNetworkAssignments(cfg netpolicy.Config, connections []store.ConnectionRecord, catalog *extensions.Snapshot) (map[string]netpolicy.Assignment, error) {
	if err := cfg.ValidateShape(); err != nil {
		return nil, err
	}
	if catalog == nil {
		return nil, errors.New("network transport catalogue is unavailable")
	}
	compile := func(ref extensions.Ref, options json.RawMessage) (netpolicy.Plan, string, error) {
		_, value, err := catalog.Bind(ref, options)
		if err != nil {
			return netpolicy.Plan{}, "", errors.New("network profile violates its transport contract")
		}
		plan, ok := value.(netpolicy.Plan)
		if !ok || plan.BorrowBase == (plan.Build != nil) {
			return netpolicy.Plan{}, "", errors.New("network transport returned an invalid plan")
		}
		var compact bytes.Buffer
		if len(options) == 0 {
			options = json.RawMessage(`{}`)
		}
		if json.Compact(&compact, options) != nil {
			return netpolicy.Plan{}, "", errors.New("network profile options are invalid")
		}
		digest := sha256.Sum256(append([]byte(ref.Key()+"\x00"), compact.Bytes()...))
		return plan, hex.EncodeToString(digest[:]), nil
	}
	inherited, key, err := compile(netpolicy.HTTPProxyTransportRef, json.RawMessage(`{"mode":"inherit"}`))
	if err != nil {
		return nil, err
	}
	profiles := make(map[string]netpolicy.Assignment, len(cfg.Profiles))
	for _, profile := range cfg.Profiles {
		plan, key, err := compile(profile.Transport, profile.Options)
		if err != nil {
			return nil, err
		}
		profiles[profile.ID] = netpolicy.Assignment{Key: key, Plan: plan, Enabled: profile.Enabled}
	}
	assignments := make(map[string]netpolicy.Assignment, len(connections))
	knownConnections := make(map[string]bool, len(connections))
	for _, connection := range connections {
		knownConnections[connection.ID] = true
		selected := netpolicy.Assignment{Key: key, Plan: inherited, Enabled: connection.Enabled}
		if profileID, ok := cfg.Assignments[connection.ID]; ok {
			var found bool
			selected, found = profiles[profileID]
			if !found {
				return nil, errors.New("assigned network profile is unavailable")
			}
			selected.Enabled = selected.Enabled && connection.Enabled
		}
		assignments[connection.ID] = selected
	}
	for _, group := range cfg.QuotaGroups {
		for _, connectionID := range group.Connections {
			if !knownConnections[connectionID] {
				return nil, errors.New("quota group references an unavailable connection")
			}
		}
	}
	for id := range cfg.Assignments {
		if _, ok := assignments[id]; !ok {
			return nil, errors.New("assigned network connection is unavailable")
		}
	}
	return assignments, nil
}

func (d *Daemon) reloadNetworks(ctx context.Context) error {
	d.networkMu.Lock()
	defer d.networkMu.Unlock()
	return d.reloadNetworksLocked(ctx)
}

func (d *Daemon) reloadNetworksLocked(ctx context.Context) error {
	if d.store == nil || d.networks == nil {
		return errors.New("network runtime is unavailable")
	}
	cfg, err := d.store.NetworkConfig(ctx)
	if err != nil {
		return err
	}
	connections, err := d.store.Connections("")
	if err != nil {
		return err
	}
	assignments, err := compileNetworkAssignments(cfg, connections, d.setupSchemas)
	if err != nil {
		return err
	}
	return d.networks.Replace(assignments)
}

func (d *Daemon) connectionNetworkContext(ctx context.Context, id string) (context.Context, error) {
	if d.networks == nil {
		return ctx, nil
	} // standalone pre-start fixtures
	return d.networks.Context(ctx, id)
}

func (d *Daemon) authNetworkContext(ctx context.Context, id string) (context.Context, error) {
	selected, err := d.connectionNetworkContext(ctx, id)
	if err != nil {
		return nil, err
	}
	if d.networks == nil {
		return selected, nil
	}
	base, _ := selected.Value(oauth2.HTTPClient).(*http.Client)
	client, err := netpolicy.HTTPClient(selected, base)
	if err != nil {
		return nil, err
	}
	return context.WithValue(selected, oauth2.HTTPClient, client), nil
}

func (d *Daemon) commitNetworkCredential(ctx context.Context, expected store.Credential, secret string, transition store.CredentialTransition) (store.CredentialCommit, error) {
	d.networkMu.RLock()
	defer d.networkMu.RUnlock()
	if err := d.credentialContextError(ctx); err != nil {
		return store.CredentialCommit{}, err
	}
	return d.store.CompareAndSwapConnectionCredential(ctx, expected, secret, transition)
}

func (d *Daemon) updateNetworkConfig(ctx context.Context, mutate func(*netpolicy.Config) error) (netpolicy.Config, error) {
	return d.updateNetworkConfigAt(ctx, nil, mutate)
}

func (d *Daemon) updateNetworkConfigAt(ctx context.Context, expected *uint64, mutate func(*netpolicy.Config) error) (netpolicy.Config, error) {
	d.networkMu.Lock()
	defer d.networkMu.Unlock()
	current, err := d.store.NetworkConfig(ctx)
	if err != nil {
		return netpolicy.Config{}, err
	}
	if expected != nil && current.Revision != *expected {
		return netpolicy.Config{}, store.ErrNetworkConfigConflict
	}
	next := current.Owned()
	if err := mutate(&next); err != nil {
		return netpolicy.Config{}, err
	}
	connections, err := d.store.Connections("")
	if err != nil {
		return netpolicy.Config{}, err
	}
	assignments, err := compileNetworkAssignments(next, connections, d.setupSchemas)
	if err != nil {
		return netpolicy.Config{}, err
	}
	var subjects *runtimehealth.QuotaSubjectIndex
	var retained []quota.Snapshot
	if d.policy != nil && d.kernel != nil {
		subjects, err = quotaSubjectIndexForConfig(next, d.kernel.Snapshots.Load().Routes, connections, "db:"+d.config.DBPath)
		if err != nil {
			return netpolicy.Config{}, err
		}
		// Configuration removal does not reset an upstream budget. Re-admitting
		// the same owner must restore the same accepted evidence as a restart.
		retained, err = d.store.QuotaSnapshots()
		if err != nil {
			return netpolicy.Config{}, err
		}
	}
	committed, err := d.store.CompareAndSwapNetworkConfig(ctx, current.Revision, next)
	if err != nil {
		return netpolicy.Config{}, err
	}
	if err := d.networks.Replace(assignments); err != nil {
		return netpolicy.Config{}, err
	}
	if subjects != nil {
		d.policy.SetQuotaSubjects(subjects)
		for _, snapshot := range retained {
			if snapshot.Constraint != nil {
				d.policy.ReplayQuota(snapshot, nil)
			}
		}
	}
	return committed, nil
}

func (d *Daemon) handleNetworkIPC(ctx context.Context, request IPCRequest) (IPCResponse, bool) {
	switch request.Method {
	case "network_profiles.list", "network_profiles.get", "network_profiles.upsert", "network_profiles.delete", "network_assignments.list", "network_assignments.set", "network_assignments.clear", "network_quota_groups.list", "network_quota_groups.get", "network_quota_groups.upsert", "network_quota_groups.delete":
	default:
		return IPCResponse{}, false
	}
	bad := func(err error) (IPCResponse, bool) { return fail(request, err.Error()), true }
	if d.store == nil || d.networks == nil {
		return bad(errors.New("network runtime is unavailable"))
	}
	if request.Method == "network_quota_groups.list" || request.Method == "network_quota_groups.get" {
		cfg, err := d.store.NetworkConfig(ctx)
		if err != nil {
			return bad(err)
		}
		if request.Method == "network_quota_groups.get" {
			var input struct {
				ID string `json:"id"`
			}
			if err := decodeNetworkParams(request.Params, &input); err != nil || input.ID == "" {
				return bad(errors.New("quota group ID is required"))
			}
			for _, group := range cfg.QuotaGroups {
				if group.ID == input.ID {
					return success(request, netpolicy.QuotaGroupView{Revision: cfg.Revision, Group: quotaGroupViewOf(group)}), true
				}
			}
			return bad(errors.New("quota group is unavailable"))
		}
		if err := decodeNetworkParams(request.Params, &struct{}{}); err != nil {
			return bad(errors.New("invalid quota group list input"))
		}
		return success(request, quotaGroupsViewOf(cfg)), true
	}
	if request.Method == "network_quota_groups.upsert" {
		var input netpolicy.QuotaGroupMutation
		if err := decodeNetworkParams(request.Params, &input); err != nil || input.ExpectedRevision == nil {
			return bad(errors.New("quota group requires expectedRevision"))
		}
		group := input.QuotaGroup
		if err := (netpolicy.Config{QuotaGroups: []netpolicy.QuotaGroup{group}}).ValidateShape(); err != nil {
			return bad(err)
		}
		committed, err := d.updateNetworkConfigAt(ctx, input.ExpectedRevision, func(cfg *netpolicy.Config) error {
			for index := range cfg.QuotaGroups {
				if cfg.QuotaGroups[index].ID != group.ID {
					continue
				}
				if input.ExpectedGeneration == nil {
					return errors.New("quota group update requires expectedGeneration")
				}
				if *input.ExpectedGeneration != cfg.QuotaGroups[index].Generation {
					return errors.New("quota group generation conflict")
				}
				cfg.QuotaGroups[index] = group
				return nil
			}
			if input.ExpectedGeneration != nil {
				return errors.New("expectedGeneration is only valid when updating an existing quota group")
			}
			cfg.QuotaGroups = append(cfg.QuotaGroups, group)
			return nil
		})
		if err != nil {
			return bad(err)
		}
		for _, saved := range committed.QuotaGroups {
			if saved.ID == group.ID {
				return success(request, netpolicy.QuotaGroupView{Revision: committed.Revision, Group: quotaGroupViewOf(saved)}), true
			}
		}
		return bad(errors.New("quota group was not committed"))
	}
	if request.Method == "network_quota_groups.delete" {
		var input netpolicy.QuotaGroupDelete
		if err := decodeNetworkParams(request.Params, &input); err != nil || input.ID == "" || input.ExpectedRevision == nil || input.ExpectedGeneration == nil {
			return bad(errors.New("quota group delete requires id, expectedRevision, and expectedGeneration"))
		}
		committed, err := d.updateNetworkConfigAt(ctx, input.ExpectedRevision, func(cfg *netpolicy.Config) error {
			for index, group := range cfg.QuotaGroups {
				if group.ID != input.ID {
					continue
				}
				if group.Generation != *input.ExpectedGeneration {
					return errors.New("quota group generation conflict")
				}
				cfg.QuotaGroups = append(cfg.QuotaGroups[:index], cfg.QuotaGroups[index+1:]...)
				return nil
			}
			return errors.New("quota group is unavailable")
		})
		if err != nil {
			return bad(err)
		}
		return success(request, quotaGroupsViewOf(committed)), true
	}
	if request.Method == "network_profiles.upsert" {
		var profile netpolicy.Profile
		if err := decodeNetworkParams(request.Params, &profile); err != nil {
			return bad(errors.New("invalid network profile input"))
		}
		_, err := d.updateNetworkConfig(ctx, func(cfg *netpolicy.Config) error {
			for i, p := range cfg.Profiles {
				if p.ID == profile.ID {
					cfg.Profiles[i] = profile
					return nil
				}
			}
			cfg.Profiles = append(cfg.Profiles, profile)
			return nil
		})
		if err != nil {
			return bad(err)
		}
		return success(request, networkView(profile)), true
	}
	var input struct {
		ID             string `json:"id"`
		IncludePrivate bool   `json:"includePrivate"`
		ConnectionID   string `json:"connectionID"`
		ProfileID      string `json:"profileID"`
	}
	if err := decodeNetworkParams(request.Params, &input); err != nil {
		return bad(errors.New("invalid network control input"))
	}
	if request.Method == "network_assignments.set" || request.Method == "network_assignments.clear" || request.Method == "network_profiles.delete" {
		_, err := d.updateNetworkConfig(ctx, func(cfg *netpolicy.Config) error {
			if request.Method == "network_profiles.delete" {
				if input.ID == "" {
					return errors.New("network profile ID is required")
				}
				for _, id := range cfg.Assignments {
					if id == input.ID {
						return errors.New("network profile is still assigned")
					}
				}
				for i, p := range cfg.Profiles {
					if p.ID == input.ID {
						cfg.Profiles = append(cfg.Profiles[:i], cfg.Profiles[i+1:]...)
						return nil
					}
				}
				return errors.New("network profile is unavailable")
			}
			if input.ConnectionID == "" {
				return errors.New("connection ID is required")
			}
			if cfg.Assignments == nil {
				cfg.Assignments = map[string]string{}
			}
			if request.Method == "network_assignments.clear" {
				delete(cfg.Assignments, input.ConnectionID)
				return nil
			}
			if input.ProfileID == "" {
				return errors.New("network profile ID is required")
			}
			cfg.Assignments[input.ConnectionID] = input.ProfileID
			return nil
		})
		if err != nil {
			return bad(err)
		}
		return success(request, map[string]string{"status": "updated"}), true
	}
	cfg, err := d.store.NetworkConfig(ctx)
	if err != nil {
		return bad(err)
	}
	if request.Method == "network_assignments.list" {
		return success(request, cfg.Assignments), true
	}
	if request.Method == "network_profiles.get" {
		for _, p := range cfg.Profiles {
			if p.ID == input.ID {
				if input.IncludePrivate {
					return success(request, p), true
				}
				return success(request, networkView(p)), true
			}
		}
		return bad(errors.New("network profile is unavailable"))
	}
	views := make([]networkProfileView, 0, len(cfg.Profiles))
	for _, p := range cfg.Profiles {
		views = append(views, networkView(p))
	}
	sort.Slice(views, func(i, j int) bool { return views[i].ID < views[j].ID })
	return success(request, views), true
}

func (d *Daemon) networkHTTPControl(w http.ResponseWriter, r *http.Request) {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.UseNumber()
	decoder.DisallowUnknownFields()
	var request IPCRequest
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "invalid network control request", http.StatusBadRequest)
		return
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		http.Error(w, "invalid network control request", http.StatusBadRequest)
		return
	}
	response, handled := d.handleNetworkIPC(r.Context(), request)
	if !handled {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if !response.OK {
		w.WriteHeader(http.StatusBadRequest)
	}
	_ = json.NewEncoder(w).Encode(response)
}

func decodeNetworkParams(params map[string]any, target any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return jsonvalue.UnmarshalStrict(raw, target)
}

func (d *Daemon) networkAssignmentsForBundle(ctx context.Context, bundle controlplane.ConfigBundle, catalog *extensions.Snapshot) (map[string]netpolicy.Assignment, error) {
	cfg, err := d.store.NetworkConfig(ctx)
	if err != nil {
		return nil, err
	}
	profiles := make(map[string]netpolicy.Profile, len(cfg.Profiles))
	for _, profile := range cfg.Profiles {
		profiles[profile.ID] = profile
	}
	cfg.Assignments = map[string]string{}
	if bundle.Network != nil {
		for _, required := range bundle.Network.Profiles {
			installed, ok := profiles[required.ID]
			if !ok || installed.Transport != required.Transport {
				return nil, errors.New("required private network profile is unavailable or has a different transport contract")
			}
		}
		for connection, profile := range bundle.Network.Assignments {
			cfg.Assignments[connection] = profile
		}
	}
	return compileNetworkAssignments(cfg, bundle.Connections, catalog)
}

func (d *Daemon) applyNetworkBundle(ctx context.Context, bundle controlplane.ConfigBundle, strategies *kernel.StrategyCatalog) error {
	d.networkMu.Lock()
	defer d.networkMu.Unlock()
	assignments, err := d.networkAssignmentsForBundle(ctx, bundle, strategies.Extensions())
	if err != nil {
		return err
	}
	if err := controlplane.ApplyBundle(d.store, bundle, strategies); err != nil {
		return err
	}
	if d.networks == nil {
		return nil
	}
	// Once persistence commits, publication is daemon-owned. Frontend
	// cancellation must not leave the old network authority active.
	if err := d.networks.Replace(assignments); err != nil {
		d.networks.Close()
		return err
	}
	return nil
}
