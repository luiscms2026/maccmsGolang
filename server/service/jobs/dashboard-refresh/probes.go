package dashboardrefresh

import "context"

// BacklogProbe is the queue-backlog seam (v11 QueueBacklogProbe::collect,
// delivered by 12B): connection name → queue name → backlog count. The method
// signature is intentionally identical to
// ops/metricquery.BacklogProbe.Collect, so the production adapter satisfies
// both without a shim. A nil probe (not yet wired) reports the queue_backlog
// block unavailable, never a fabricated empty map.
type BacklogProbe interface {
	Collect(ctx context.Context) (map[string]map[string]int, error)
}

// MeiliProbe is the Meilisearch self-check seam (v11 MeiliAdminService::status,
// 04-search): it returns the status fields (enabled/index_uid/health/stats/
// orphan_index_count/reindexing) that get merged under available=true. A nil
// probe or an error marks the meili block unavailable.
type MeiliProbe interface {
	Status(ctx context.Context) (map[string]any, error)
}

// ObjectStorageUsage is the object-storage usage read (v11
// ObjectStorageUsageProbe::collect): object count, total bytes and whether the
// scan hit a stop limit (approximate).
type ObjectStorageUsage struct {
	ObjectCount int64
	Bytes       int64
	Approximate bool
}

// ObjectStorageProbe is the object-storage usage seam (v11
// ObjectStorageUsageProbeInterface, S3/RustFS). A nil probe or an error marks
// the object_storage block unavailable.
type ObjectStorageProbe interface {
	Collect(ctx context.Context) (ObjectStorageUsage, error)
}
