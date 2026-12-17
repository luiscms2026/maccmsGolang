package market

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// PluginRow is the minimal view of the `plugin` table row needed by the market
// version-switching slice: identity, lifecycle status, the market version
// pointer and the provenance columns.
type PluginRow struct {
	ID                int64
	Slug              string
	Name              string
	Version           string
	Author            string
	Status            int8
	HooksSnapshot     string
	Source            string // "builtin" | "market"
	MarketVersion     string
	PackageHash       *string
	EntryClass        *string
	SignatureVerified bool
	CatalogItemID     *string
	InstalledAt       *time.Time
	UpdatedAt         *time.Time
}

// VersionManifest is a retained version's manifest (v11 PluginPackageKeys
// manifest JSON): the plugin's own metadata plus the declared migrations.
type VersionManifest struct {
	Slug        string
	Name        string
	Version     string // the plugin's own semantic version (e.g. "1.0")
	Author      string
	EntryClass  string
	Hooks       []string
	Migrations  []string
	PackageHash string
}

// Provenance is a retained version's provenance record (v11 PluginProvenance).
type Provenance struct {
	SignatureVerified bool
	Source            string
	CatalogItemID     *string
}

// SwitchUpdate carries the new pointer state written by VersionStore.Switch.
type SwitchUpdate struct {
	FromVersion       string
	Direction         string // "rollback" | "upgrade"
	Status            int8
	Name              string
	Version           string
	Author            string
	HooksSnapshot     string
	PackageHash       string
	EntryClass        string
	SignatureVerified bool
	CatalogItemID     *string
}

// VersionStore is the persistence boundary for the market version-switching
// slice: the plugin row pointer, the retained versions and their manifests /
// provenance.
type VersionStore interface {
	// Row returns the plugin row for slug, or nil when it does not exist.
	Row(ctx context.Context, slug string) (*PluginRow, error)
	// MarketRows returns all market-source plugin rows (for mergeInstalled).
	MarketRows(ctx context.Context) ([]PluginRow, error)
	// StoredVersions lists the retained version strings for slug, newest first.
	StoredVersions(ctx context.Context, slug string) ([]string, error)
	// Manifest returns the manifest for slug@version, or nil when absent.
	Manifest(ctx context.Context, slug, version string) (*VersionManifest, error)
	// Provenance returns the provenance for slug@version, or nil when absent.
	Provenance(ctx context.Context, slug, version string) (*Provenance, error)
	// Switch atomically moves the version pointer to version and returns the
	// updated row.
	Switch(ctx context.Context, slug, version string, upd SwitchUpdate) (*PluginRow, error)
}

// History records and reads the market switch events (v11
// PluginHistoryRecorder). A failed write must not affect the switch result.
type History interface {
	Record(ctx context.Context, slug string, e Event) error
	Recent(ctx context.Context, slug string, limit int) ([]Event, error)
}

// Event is one market switch history entry (v11 PluginHistoryRecorder).
type Event struct {
	Action      string    `json:"action"` // "rollback" | "upgrade" | "switch_rejected"
	FromVersion string    `json:"from_version"`
	ToVersion   string    `json:"to_version"`
	AdminID     int64     `json:"admin_id"`
	Result      string    `json:"result"` // "ok" | "failed"
	Reason      *string   `json:"reason"`
	CreatedAt   time.Time `json:"created_at"`
}

// SwitchResult is the rollback/switch response (v11
// MarketPluginVersionService::switch return shape).
type SwitchResult struct {
	Slug        string `json:"slug"`
	FromVersion string `json:"from_version"`
	ToVersion   string `json:"to_version"`
	Direction   string `json:"direction"` // "rollback" | "upgrade"
	Status      int8   `json:"status"`
}

// VersionInfo describes one retained version (v11
// MarketPluginVersionService::describeVersion).
type VersionInfo struct {
	Version           string   `json:"version"`
	CreatedAt         *string  `json:"created_at"`
	Name              string   `json:"name"`
	ManifestVersion   string   `json:"manifest_version"`
	Author            string   `json:"author"`
	PackageHash       string   `json:"package_hash"`
	Hooks             []string `json:"hooks"`
	MigrationsCount   int      `json:"migrations_count"`
	SignatureVerified bool     `json:"signature_verified"`
	Source            string   `json:"source"`
	IsCurrent         bool     `json:"is_current"`
	CachedLocally     bool     `json:"cached_locally"`
}

// VersionsResult is the versions response (v11
// MarketPluginVersionService::versions): the retained versions (newest first)
// and the recent switch events (max 50).
type VersionsResult struct {
	Slug           string        `json:"slug"`
	CurrentVersion string        `json:"current_version"`
	Versions       []VersionInfo `json:"versions"`
	Events         []Event       `json:"events"`
}

// maxHistoryEvents is the maximum number of switch events returned (v11
// PluginHistoryRecorder::recent(slug, 50)).
const maxHistoryEvents = 50

// Versions returns the retained versions and the recent switch events for a
// market plugin (v11 MarketPluginVersionService::versions). An invalid slug or
// an absent plugin row is not_found (404).
func (s *Service) Versions(ctx context.Context, slug string) (VersionsResult, error) {
	if !ValidSlug(slug) {
		return VersionsResult{}, ErrNotFound
	}
	row, err := s.versions.Row(ctx, slug)
	if err != nil {
		return VersionsResult{}, err
	}
	// v11 MarketPluginLifecycleService::row filters source='market'; a builtin
	// (or absent) row is not a market plugin and reads as not_found.
	if row == nil || row.Source != "market" {
		return VersionsResult{}, ErrNotFound
	}
	current := row.MarketVersion

	stored, err := s.versions.StoredVersions(ctx, slug)
	if err != nil {
		return VersionsResult{}, err
	}
	infos := make([]VersionInfo, 0, len(stored))
	for _, version := range stored {
		info, ok := s.describeVersion(ctx, slug, version, current)
		if !ok {
			continue
		}
		infos = append(infos, info)
	}
	events, err := s.history.Recent(ctx, slug, maxHistoryEvents)
	if err != nil {
		events = nil
	}
	return VersionsResult{
		Slug:           slug,
		CurrentVersion: current,
		Versions:       infos,
		Events:         events,
	}, nil
}

// describeVersion renders one retained version (v11
// MarketPluginVersionService::describeVersion). A version whose manifest cannot
// be read is skipped (ok=false).
func (s *Service) describeVersion(ctx context.Context, slug, version, current string) (VersionInfo, bool) {
	m, err := s.versions.Manifest(ctx, slug, version)
	if err != nil || m == nil {
		return VersionInfo{}, false
	}
	p, _ := s.versions.Provenance(ctx, slug, version)
	info := VersionInfo{
		Version:         version,
		CreatedAt:       formatVersionTime(version),
		Name:            m.Name,
		ManifestVersion: m.Version,
		Author:          m.Author,
		PackageHash:     m.PackageHash,
		Hooks:           append([]string(nil), m.Hooks...),
		MigrationsCount: len(m.Migrations),
		IsCurrent:       version == current,
	}
	if p != nil {
		info.SignatureVerified = p.SignatureVerified
		info.Source = p.Source
	} else {
		info.Source = "unknown"
	}
	return info, true
}

// Rollback switches a market plugin to one of its retained versions (v11
// MarketPluginVersionService::switch). It rejects an uninstalled plugin
// (plugin_not_installed), the already-current version
// (plugin_version_already_current) and an absent target
// (plugin_version_not_found); it also rejects an unsigned target when
// mayActivateUnsigned is false (forbidden), mirroring the v11 unsigned-upload
// threshold. On success the pointer is moved, the status is reset to 1 when it
// was 2 (enabled), and an "ok" event is recorded.
func (s *Service) Rollback(ctx context.Context, slug, version string, adminID int64, mayActivateUnsigned bool) (SwitchResult, error) {
	if !ValidSlug(slug) || !ValidVersion(version) {
		return SwitchResult{}, ErrValidation
	}
	row, err := s.versions.Row(ctx, slug)
	if err != nil {
		return SwitchResult{}, err
	}
	// v11 MarketPluginLifecycleService::row filters source='market'; a builtin
	// row (or an absent/not-installed row) is not switchable and records no
	// history event (it is rejected before `from` is known).
	if row == nil || row.Status < 1 || row.Source != "market" {
		return SwitchResult{}, ErrPluginNotInstalled
	}
	from := row.MarketVersion

	// From here on every rejection is recorded as a switch_rejected history
	// event, mirroring v11 MarketPluginVersionService::recordFailure.

	// Target must be a retained version (manifest present). A read failure on
	// the manifest surfaces as plugin_package_unavailable, matching v11.
	m, err := s.versions.Manifest(ctx, slug, version)
	if err != nil {
		s.recordFailure(ctx, slug, from, version, adminID, "switch_rejected", CodePluginPackageUnavailable)
		return SwitchResult{}, ErrPluginPackageUnavailable
	}
	if m == nil {
		s.recordFailure(ctx, slug, from, version, adminID, "switch_rejected", CodePluginVersionNotFound)
		return SwitchResult{}, ErrPluginVersionNotFound
	}
	p, _ := s.versions.Provenance(ctx, slug, version)
	if p == nil || !p.SignatureVerified {
		if !mayActivateUnsigned {
			s.recordFailure(ctx, slug, from, version, adminID, "switch_rejected", CodeForbidden)
			return SwitchResult{}, ErrForbidden
		}
	}
	if version == from {
		s.recordFailure(ctx, slug, from, version, adminID, "switch_rejected", CodePluginVersionAlreadyCur)
		return SwitchResult{}, ErrPluginVersionAlreadyCur
	}

	direction := "rollback"
	if version > from {
		direction = "upgrade"
	}
	status := row.Status
	if status == 2 {
		status = 1
	}
	upd := SwitchUpdate{
		FromVersion:       from,
		Direction:         direction,
		Status:            status,
		Name:              m.Name,
		Version:           m.Version,
		Author:            m.Author,
		HooksSnapshot:     encodeHooks(m.Hooks),
		PackageHash:       m.PackageHash,
		EntryClass:        m.EntryClass,
		SignatureVerified: p != nil && p.SignatureVerified,
	}
	if p != nil {
		upd.CatalogItemID = p.CatalogItemID
	}
	if _, err := s.versions.Switch(ctx, slug, version, upd); err != nil {
		return SwitchResult{}, err
	}

	_ = s.history.Record(ctx, slug, Event{
		Action:      direction,
		FromVersion: from,
		ToVersion:   version,
		AdminID:     adminID,
		Result:      "ok",
		Reason:      nil,
	})

	return SwitchResult{
		Slug:        slug,
		FromVersion: from,
		ToVersion:   version,
		Direction:   direction,
		Status:      status,
	}, nil
}

// recordFailure records a failed/rejected switch history event (v11
// MarketPluginVersionService::recordFailure). A history write failure never
// affects the switch result.
func (s *Service) recordFailure(ctx context.Context, slug, from, to string, adminID int64, action, reason string) {
	reasonCopy := reason
	_ = s.history.Record(ctx, slug, Event{
		Action:      action,
		FromVersion: from,
		ToVersion:   to,
		AdminID:     adminID,
		Result:      "failed",
		Reason:      &reasonCopy,
	})
}

// encodeHooks renders a hook list the way v11 stores hooks_snapshot (JSON array,
// never null).
func encodeHooks(hooks []string) string {
	if hooks == nil {
		hooks = []string{}
	}
	b, err := json.Marshal(hooks)
	if err != nil {
		return "[]"
	}
	return string(b)
}

// formatVersionTime renders a 14-digit version as "Y-m-d H:i:s", or nil when
// the version is not a valid date (v11 describeVersion).
func formatVersionTime(version string) *string {
	if len(version) != 14 {
		return nil
	}
	t, err := time.ParseInLocation("20060102150405", version, time.Local)
	if err != nil {
		return nil
	}
	s := t.Format("2006-01-02 15:04:05")
	return &s
}

// ErrStoreUnavailable is returned by VersionStore implementations when the
// backing store cannot be read; it is not a v11 machine code but lets the HTTP
// adapter map to a 5xx. (Kept for the in-memory double's symmetry; the real
// adapter defines its own error wrapping.)
var ErrStoreUnavailable = errors.New("market: store unavailable")
