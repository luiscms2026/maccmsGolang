// Package extsync implements the D14 站外目录同步 (external catalog sync)
// runner: v11 ExternalSyncRunner (app/common/service/aichat/external/
// ExternalSyncRunner.php:32-91), the service behind POST /admin/ai-search/sync
// (V29082). For every enabled external data source it snapshots the provider
// row and creates/updates a federation sync job, then executes the due jobs:
// fetch recent items (limit 20), write them to ext_source_item, record an
// ext_sync_log and advance the next run.
//
// The slice is side-effect free. Persistence is expressed through the
// Repository port and enabled-provider resolution through the Registry port,
// so a GORM adapter binds the ext_provider / ext_sync_job / ext_source_item /
// ext_sync_log tables and a config-backed registry builds the tmdb/douban/imdb
// providers without editing this package. Tests run against the in-memory
// implementations (memory.go). No database, network or real content is touched.
//
// The v11 tables are shared with the 8E resource-station slice (D10
// collect/extstore): federation rows use type "federation" on ext_provider and
// type "federation_recent" on ext_sync_job so the 8E collector never picks
// them up (issue #409). A code already taken by an 8E station (ext_provider
// type != federation) is not overwritten; a due federation job under such a
// code logs "provider code in use" and retry+1 without outbound or item
// writes.
package extsync

import "context"

// FederationJobType is the ext_sync_job.type written for federation sync jobs
// (v11 ExternalSourceRepository::FEDERATION_JOB_TYPE). The 8E collector only
// dispatches feed_recent jobs, so this type is invisible to it.
const FederationJobType = "federation_recent"

// FederationType is the ext_provider.type written for a federation snapshot
// row (v11 ExternalSourceRepository::saveProviderSnapshot). It distinguishes a
// federation source from an 8E resource station (type "api").
const FederationType = "federation"

// RecentFetchLimit is the number of recent items each due job fetches
// (v11 ExternalSyncRunner fetchRecent(['limit' => 20])).
const RecentFetchLimit = 20

// MinIntervalSec is the lower bound for the federation sync interval
// (v11 max(300, ext_sync_interval)).
const MinIntervalSec = 300

// MaxRetry is the ext_sync_job.retry upper clamp (v11 max(0, min(255, retry))).
const MaxRetry = 255

// Item is one normalized external catalog item (v11 ExternalSourceProvider's
// item_* normalized row). SaveItems validates Key/URL the same way v11
// ExternalSourceRepository::saveItems does: rows without an item_key or whose
// item_url is not http(s) are skipped.
type Item struct {
	Key         string
	URL         string
	Mid         int64
	Title       string
	Subtitle    string
	Snippet     string
	Cover       string
	Score       float64
	ReleaseDate string
	Payload     *string
}

// FetchOptions is the parameter bundle handed to Provider.FetchRecent.
type FetchOptions struct {
	// Limit is the maximum number of items to return.
	Limit int
}

// Provider is one enabled external catalog data source (v11
// ExternalSourceProvider: tmdb/douban/imdb). Code must be the lower-case
// provider code (the runner lower-cases job codes before lookup).
type Provider interface {
	Code() string
	Label() string
	// FetchRecent returns the recent items for the source. A soft failure
	// (unreachable, invalid response) returns an empty slice with a nil error
	// (v11 returns [] and the run records a "sync ok, 0 rows" success); a hard
	// failure returns a non-nil error, which the runner records as a failure
	// log and retry+1 without interrupting the remaining jobs.
	FetchRecent(ctx context.Context, opts FetchOptions) ([]Item, error)
}

// Registry resolves the enabled providers from config (v11
// ExternalSourceRegistry). It is a port: the integrator builds it from
// ai_search.ext_* config; tests use MemoryRegistry.
type Registry interface {
	// Enabled returns the enabled providers keyed by lower-case code, in the
	// fixed v11 order (tmdb, douban, imdb).
	Enabled() map[string]Provider
	// SnapshotConf returns the non-sensitive configuration for code (keys
	// without the _api_key suffix), written into ext_provider.conf.
	SnapshotConf(code string) map[string]any
}

// Job is the due ext_sync_job row view the runner processes (v11
// ExternalSourceRepository::getDueSyncJobs). Only the fields the state machine
// reads are exposed; the remaining columns stay in the persistence adapter.
type Job struct {
	ID           int64
	ProviderCode string
	IntervalSec  int
	Retry        int
}

// Result is the run summary (v11 ExternalSyncRunner::runDueJobs literal
// shape): total due jobs processed, successful syncs, and a status message
// ("no due jobs" when nothing was due, otherwise "ok").
type Result struct {
	Total   int
	Success int
	Msg     string
}

// Repository is the persistence boundary for the federation sync tables
// (ext_provider / ext_sync_job / ext_source_item / ext_sync_log). The
// integrator implements it over those tables; tests use MemoryRepository.
// The conditional semantics are the contract a real adapter must reproduce:
//
//   - SaveProviderSnapshot must not overwrite an existing row whose type is
//     not "federation" (an 8E resource station), and must return false in that
//     case (issue #409);
//   - UpsertSyncJob must not reset next_run_at on an existing job (only
//     status / interval_sec / updated_at), so a replay does not re-due an
//     already-advanced job;
//   - GetDueSyncJobs must filter type=federation_recent AND status=1 AND
//     next_run_at <= now (optionally by provider_code), ordered next_run_at
//     asc, id asc;
//   - UpdateJobSchedule must clamp retry to [0,255] and advance next_run_at by
//     max(300, interval).
type Repository interface {
	SaveProviderSnapshot(ctx context.Context, code, name string, enabled bool, conf map[string]any) (bool, error)
	UpsertSyncJob(ctx context.Context, code string, interval int) error
	GetDueSyncJobs(ctx context.Context, providerCode string) ([]Job, error)
	SaveItems(ctx context.Context, code string, items []Item) (int, error)
	AddSyncLog(ctx context.Context, jobID int64, code string, ok bool, msg string, total, success int) error
	UpdateJobSchedule(ctx context.Context, jobID int64, interval, retry int) error
}
