package pluginpruneversions

import (
	"context"
	"time"
)

// Retention bounds for the object-storage history, mirroring v11
// PluginVersionPruner::DEFAULT_KEEP / MIN_KEEP / MAX_KEEP.
const (
	// DefaultKeep is the fallback retention count when storage_keep_versions is
	// missing, not an integer, or cannot be read.
	DefaultKeep = 10
	// MinKeep is the lower clamp bound.
	MinKeep = 3
	// MaxKeep is the upper clamp bound.
	MaxKeep = 100
	// OrphanGraceSeconds is the grace window for files/{version}/ directories
	// without a manifest (in-flight uploads write files before manifest).
	OrphanGraceSeconds = 3600
)

// farFuture is the timestamp returned for an unparseable version: it is far
// enough in the future that the version is never treated as an expired orphan
// (mirroring v11's PHP_INT_MAX sentinel).
const farFuture int64 = 1 << 62

// ObjectEntry is one immediate child of a listed prefix (v11
// Filesystem::listContents(prefix, false) item). Key is the full object key;
// IsDir reports whether the child is a directory prefix rather than a file.
type ObjectEntry struct {
	Key   string
	IsDir bool
}

// ObjectStore is the isolated object-bucket boundary for the prune slice. All
// listing and deletion go through this interface only. The integrator
// implements it against the RustFS/S3 bucket (v11 Filesystem::disk('s3'));
// MemoryObjectStore backs tests and local development.
type ObjectStore interface {
	// List returns the immediate children of prefix (non-recursive, v11
	// listContents(prefix, false)).
	List(ctx context.Context, prefix string) ([]ObjectEntry, error)
	// DeleteFile removes a single object (manifest/provenance), v11 disk->delete.
	DeleteFile(ctx context.Context, key string) error
	// DeleteDirectory removes a whole key prefix (files/{version}/), v11
	// disk->deleteDirectory.
	DeleteDirectory(ctx context.Context, prefix string) error
}

// VersionSource reads the plugin table's current market version pointer. It
// mirrors v11 PluginVersionPruner::currentVersion's `where slug=? AND
// source='market' → market_version` lookup.
type VersionSource interface {
	// CurrentVersion returns the raw market_version pointer for slug, or ""
	// when there is no market-source row. The value is returned unvalidated:
	// the Pruner applies market.ValidVersion, mirroring the split in v11 where
	// currentVersion() reads the column and then validates it. A non-nil error
	// means the plugin table could not be read; the service treats that as a
	// failure and skips the slug (fail-closed, see package doc).
	CurrentVersion(ctx context.Context, slug string) (string, error)
}

// KeepSource supplies the raw plugin_market.storage_keep_versions value. ok is
// false when the value is missing, not an integer, or the read failed — the
// service then falls back to DefaultKeep (v11 storageKeepVersions).
type KeepSource func() (value int, ok bool)

// Keep returns the raw value and its validity.
func (f KeepSource) Keep() (int, bool) {
	if f == nil {
		return 0, false
	}
	return f()
}

// Summary is the pruneAll result (v11 pruneAll return shape): one slug count
// plus the aggregate reclaimed counts and the failure count. The command layer
// maps Failures > 0 to a non-zero exit code.
type Summary struct {
	Slugs           int
	DeletedVersions int
	DeletedOrphans  int
	Failures        int
}

// HasFailures reports whether any per-slug or per-version failure was counted.
func (s Summary) HasFailures() bool { return s.Failures > 0 }

// SlugResult is the pruneSlug result (v11 pruneSlug return shape).
type SlugResult struct {
	DeletedVersions int
	DeletedOrphans  int
	Failures        int
}

// versionTimestamp parses a 14-digit YmdHis version into its Unix timestamp in
// the local timezone (matching v11 DateTimeImmutable::createFromFormat with the
// server default timezone). An invalid or impossible date returns farFuture so
// the version is never swept as an orphan.
func versionTimestamp(version string) int64 {
	t, err := time.ParseInLocation("20060102150405", version, time.Local)
	if err != nil {
		return farFuture
	}
	return t.Unix()
}
