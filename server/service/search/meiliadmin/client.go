package meiliadmin

import "context"

// Client is the Meilisearch transport boundary for the admin operations,
// mirroring the v11 MeiliClient methods the admin/reindex/orphan services call.
// The production adapter performs the underlying HTTP requests; any failure
// (unreachable, timeout, non-2xx, undecodable body) must return a non-nil
// error. The client is transport-only: it never decides whether an operation is
// allowed, never retries, and never swallows failures — the service translates
// them (reindex/clear/orphan reads/writes → 503 meili_unreachable; status/
// selfcheck/setup → in-band diagnostic fields).
type Client interface {
	// Version probes `GET /version` for the status/selfcheck connectivity check.
	// Only success/failure matters to the caller; the error message may carry
	// the configured host/port (diagnostics only).
	Version(ctx context.Context) error
	// Stats returns `GET /indexes/{uid}/stats` document count and indexing flag.
	Stats(ctx context.Context, uid string) (Stats, error)
	// GetSettings returns `GET /indexes/{uid}/settings` limited to the
	// searchable/filterable attribute lists the settings check needs.
	GetSettings(ctx context.Context, uid string) (Settings, error)
	// IndexExists reports whether uid exists (`GET /indexes/{uid}`).
	IndexExists(ctx context.Context, uid string) (bool, error)
	// EnsureIndex creates uid with primaryKey, idempotent on the
	// index_already_exists 409 (v11 MeiliClient::ensureIndex).
	EnsureIndex(ctx context.Context, uid, primaryKey string) error
	// UpdateSettings pushes settings (`PATCH /indexes/{uid}/settings`) and
	// returns the enqueued task uid (0 when absent).
	UpdateSettings(ctx context.Context, uid string, settings map[string]any) (int, error)
	// GetTask returns the status of taskUID (`GET /tasks/{taskUID}`).
	GetTask(ctx context.Context, taskUID int) (string, error)
	// DeleteAllDocuments clears the index (`DELETE /indexes/{uid}/documents`).
	DeleteAllDocuments(ctx context.Context, uid string) error
	// ListIndexes enumerates the instance's indexes (`GET /indexes?limit=...`).
	ListIndexes(ctx context.Context, limit int) ([]Index, error)
	// DeleteIndex drops uid, idempotent on a 404 (v11 MeiliClient::deleteIndex).
	DeleteIndex(ctx context.Context, uid string) error
	// Search performs `POST /indexes/{uid}/search` and returns the hits
	// (mid/rid/name) plus estimatedTotalHits (selfcheck/setup试跑).
	Search(ctx context.Context, uid string, params SearchParams) (SearchResult, error)
	// AddOrUpdateDocuments upserts docs (`POST /indexes/{uid}/documents?
	// primaryKey=id`) for the reindex pipeline. Empty docs is a no-op.
	AddOrUpdateDocuments(ctx context.Context, uid string, docs []map[string]any) error
	// KeyInfo returns the API-key provenance for the status/selfcheck panel:
	// source (env/config/none) and the last 6 chars ("" when none). It never
	// returns the full key.
	KeyInfo() KeyInfo
}

// Stats is the `GET /indexes/{uid}/stats` projection (v11 MeiliClient::stats).
type Stats struct {
	NumberOfDocuments int
	IsIndexing        bool
}

// Settings is the `GET /indexes/{uid}/settings` projection the settings check
// needs (searchable/filterable attribute lists).
type Settings struct {
	SearchableAttributes []string
	FilterableAttributes []string
}

// Index is one index enumerated by ListIndexes (v11 MeiliClient::listIndexes
// projection for orphan detection).
type Index struct {
	UID        string
	PrimaryKey string
	CreatedAt  string
	UpdatedAt  string
}

// SearchParams is the selfcheck/setup search request body subset.
type SearchParams struct {
	Q      string
	Filter string
	Limit  int
}

// SearchHit is one selfcheck hit: mid/rid/name (v11 MeiliAdminService::trySearch).
type SearchHit struct {
	Mid  int
	Rid  int
	Name string
}

// SearchResult is the decoded search response the selfcheck/setup consume.
type SearchResult struct {
	EstimatedTotalHits int
	Hits               []SearchHit
}

// KeyInfo is the API-key provenance (v11 MeiliClient::keyInfo): source is
// "env"/"config"/"none" and Tail is the last 6 chars of the key ("" when none).
type KeyInfo struct {
	Source string
	Tail   string
}
