package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/quota"
)

func sharedQuotaID(snapshot quota.Snapshot) string {
	key := struct {
		Window     string
		Operation  any
		Constraint quota.ConstraintRef
	}{snapshot.WindowName, snapshot.OperationRef, *snapshot.Constraint}
	b, _ := json.Marshal(key)
	d := sha256.Sum256(b)
	return "shared_" + hex.EncodeToString(d[:])
}

func (s *Store) saveSharedQuotaSnapshot(snapshot quota.Snapshot, metadata []byte) error {
	if snapshot.Constraint == nil {
		return fmt.Errorf("shared quota constraint is required")
	}
	if snapshot.ProviderNodeID == "" || snapshot.WindowName == "" {
		return fmt.Errorf("shared quota requires provider and window identity")
	}
	_, err := s.DB.Exec(`INSERT INTO quota_subject_snapshots(id,provider_node_id,connection_id,model_ref,origin_route_id,subject_kind,subject_id,subject_generation,group_name,constraint_operation_id,constraint_operation_version,operation_id,operation_version,window_name,generation,authority,observed_at_ns,used,limit_value,remaining,reset_at,source,metadata_json) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET provider_node_id=excluded.provider_node_id,connection_id=excluded.connection_id,model_ref=excluded.model_ref,origin_route_id=excluded.origin_route_id,generation=excluded.generation,authority=excluded.authority,observed_at_ns=excluded.observed_at_ns,used=excluded.used,limit_value=COALESCE(excluded.limit_value,quota_subject_snapshots.limit_value),remaining=COALESCE(excluded.remaining,quota_subject_snapshots.remaining),reset_at=CASE WHEN excluded.reset_at IS NOT NULL THEN excluded.reset_at WHEN excluded.remaining IS NULL THEN quota_subject_snapshots.reset_at WHEN quota_subject_snapshots.reset_at IS NOT NULL AND julianday(quota_subject_snapshots.reset_at)>julianday(excluded.observed_at_ns/1000000000,'unixepoch') THEN quota_subject_snapshots.reset_at ELSE NULL END,source=excluded.source,metadata_json=CASE WHEN excluded.remaining IS NULL AND excluded.reset_at IS NULL AND json_type(excluded.metadata_json,'$.localRetryAt') IS NULL AND json_type(quota_subject_snapshots.metadata_json,'$.localRetryAt') IS NOT NULL THEN json_set(excluded.metadata_json,'$.localRetryAt',json_extract(quota_subject_snapshots.metadata_json,'$.localRetryAt')) ELSE excluded.metadata_json END WHERE excluded.observed_at_ns>quota_subject_snapshots.observed_at_ns OR (excluded.observed_at_ns=quota_subject_snapshots.observed_at_ns AND (excluded.authority>quota_subject_snapshots.authority OR (excluded.authority=quota_subject_snapshots.authority AND excluded.source>=quota_subject_snapshots.source)))`, sharedQuotaID(snapshot), snapshot.ProviderNodeID, snapshot.ConnectionID, snapshot.ModelRef, snapshot.OriginRouteID, snapshot.Constraint.Subject.Kind, snapshot.Constraint.Subject.ID, snapshot.Constraint.Subject.Generation, snapshot.Constraint.Group, snapshot.Constraint.Operation.ID, snapshot.Constraint.Operation.ContractVersion, snapshot.OperationRef.ID, snapshot.OperationRef.ContractVersion, snapshot.WindowName, snapshot.Generation, int(snapshot.Authority), snapshot.ObservedAt.UTC().UnixNano(), snapshot.Used, snapshot.Limit, snapshot.Remaining, timeString(snapshot.ResetAt), snapshot.Source, string(metadata))
	return err
}

type sharedQuotaRow struct {
	Provider, Connection, Model, Origin, SubjectKind, SubjectID, SubjectGeneration, Group, ConstraintOperationID, OperationID, Window, Generation, Source, Metadata string
	ConstraintOperationVersion, OperationVersion, Authority                                                                                                         int
	ObservedAt                                                                                                                                                      int64
	Used                                                                                                                                                            float64
	Limit, Remaining                                                                                                                                                *float64
	Reset                                                                                                                                                           string
}

func scanSharedQuotaRows(s *Store) ([]quota.Snapshot, error) {
	rows, err := s.DB.Query(`SELECT provider_node_id,COALESCE(connection_id,''),COALESCE(model_ref,''),origin_route_id,subject_kind,subject_id,subject_generation,group_name,constraint_operation_id,constraint_operation_version,operation_id,operation_version,window_name,generation,authority,observed_at_ns,used,limit_value,remaining,COALESCE(reset_at,''),source,metadata_json FROM quota_subject_snapshots`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []quota.Snapshot
	for rows.Next() {
		var r sharedQuotaRow
		if err := rows.Scan(&r.Provider, &r.Connection, &r.Model, &r.Origin, &r.SubjectKind, &r.SubjectID, &r.SubjectGeneration, &r.Group, &r.ConstraintOperationID, &r.ConstraintOperationVersion, &r.OperationID, &r.OperationVersion, &r.Window, &r.Generation, &r.Authority, &r.ObservedAt, &r.Used, &r.Limit, &r.Remaining, &r.Reset, &r.Source, &r.Metadata); err != nil {
			return nil, err
		}
		c := quota.ConstraintRef{Subject: quota.SubjectRef{Kind: quota.SubjectKind(r.SubjectKind), ID: r.SubjectID, Generation: r.SubjectGeneration}, Group: r.Group}
		if r.ConstraintOperationID != "" {
			c.Operation = extensions.Ref{Kind: "operation", ID: r.ConstraintOperationID, ContractVersion: uint64(r.ConstraintOperationVersion)}
		}
		p := quota.Snapshot{ProviderNodeID: r.Provider, ConnectionID: r.Connection, ModelRef: r.Model, OriginRouteID: r.Origin, WindowName: r.Window, Generation: r.Generation, Authority: quota.EvidenceAuthority(r.Authority), ObservedAt: time.Unix(0, r.ObservedAt).UTC(), Used: r.Used, Limit: r.Limit, Remaining: r.Remaining, Source: r.Source, Constraint: &c}
		if r.Reset != "" {
			if reset, e := time.Parse(time.RFC3339, r.Reset); e == nil {
				p.ResetAt = &reset
			}
		}
		if r.OperationID != "" {
			p.OperationRef.Kind = "operation"
			p.OperationRef.ID = r.OperationID
			p.OperationRef.ContractVersion = uint64(r.OperationVersion)
		}
		var policy struct {
			RoutingEffect quota.RoutingEffect `json:"routingEffect,omitempty"`
			LocalRetryAt  *time.Time          `json:"localRetryAt,omitempty"`
		}
		if err := decodeJSON(r.Metadata, &policy); err != nil {
			return nil, err
		}
		p.RoutingEffect = policy.RoutingEffect
		p.LocalRetryAt = policy.LocalRetryAt
		result = append(result, p)
	}
	return result, rows.Err()
}
