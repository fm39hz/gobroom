package store

import (
	"fmt"

	"github.com/fm39hz/gobroom/internal/quota"
)

func (s *Store) saveOperationQuotaSnapshot(snapshot quota.Snapshot, metadata []byte) error {
	if snapshot.ProviderNodeID == "" || snapshot.WindowName == "" {
		return fmt.Errorf("operation quota requires provider and window identity")
	}
	_, err := s.DB.Exec(`INSERT INTO operation_quota_snapshots(provider_node_id,connection_id,model_ref,operation_id,operation_version,window_name,generation,authority,observed_at_ns,used,limit_value,remaining,reset_at,source,metadata_json) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(provider_node_id,connection_id,model_ref,operation_id,operation_version,window_name) DO UPDATE SET generation=excluded.generation,authority=excluded.authority,observed_at_ns=excluded.observed_at_ns,used=excluded.used,limit_value=COALESCE(excluded.limit_value,operation_quota_snapshots.limit_value),remaining=COALESCE(excluded.remaining,operation_quota_snapshots.remaining),reset_at=CASE WHEN excluded.reset_at IS NOT NULL THEN excluded.reset_at WHEN excluded.remaining IS NULL THEN operation_quota_snapshots.reset_at WHEN operation_quota_snapshots.reset_at IS NOT NULL AND julianday(operation_quota_snapshots.reset_at)>julianday(excluded.observed_at_ns/1000000000,'unixepoch') THEN operation_quota_snapshots.reset_at ELSE NULL END,source=excluded.source,metadata_json=CASE WHEN excluded.remaining IS NULL AND excluded.reset_at IS NULL AND json_type(excluded.metadata_json,'$.localRetryAt') IS NULL AND json_type(operation_quota_snapshots.metadata_json,'$.localRetryAt') IS NOT NULL THEN json_set(excluded.metadata_json,'$.localRetryAt',json_extract(operation_quota_snapshots.metadata_json,'$.localRetryAt')) ELSE excluded.metadata_json END
WHERE excluded.observed_at_ns>operation_quota_snapshots.observed_at_ns OR (excluded.observed_at_ns=operation_quota_snapshots.observed_at_ns AND (excluded.authority>operation_quota_snapshots.authority OR (excluded.authority=operation_quota_snapshots.authority AND excluded.source>=operation_quota_snapshots.source)))`, snapshot.ProviderNodeID, snapshot.ConnectionID, snapshot.ModelRef, snapshot.OperationRef.ID, snapshot.OperationRef.ContractVersion, snapshot.WindowName, snapshot.Generation, int(snapshot.Authority), snapshot.ObservedAt.UTC().UnixNano(), snapshot.Used, snapshot.Limit, snapshot.Remaining, timeString(snapshot.ResetAt), snapshot.Source, string(metadata))
	return err
}
