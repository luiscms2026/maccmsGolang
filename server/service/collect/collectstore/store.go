package collectstore

import (
	"encoding/json"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/binding"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/collectcfg"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/progress"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/run"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/sitecheck"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// timeLayout is the v11 date('Y-m-d H:i:s') literal used for the string-shaped
// datetime columns (collect.*, resource_site_check.*). The parseTime=true MySQL
// dialector scans a DATETIME column into a string as RFC3339/RFC3339Nano text,
// so the read-back normalization (normalizeDateTime) converts both shapes back
// to this fixed-width literal, matching the ledger/sign package convention.
const timeLayout = "2006-01-02 15:04:05"

// Store is the single GORM adapter for the D10 collect/collect_run/
// resource_site_check persistence boundaries. It implements all five Store /
// Repository interfaces the pure slices define, so the slices stay ORM-free.
//
// Timestamps: collect / resource_site_check use the v11 string literal
// (nowString); collect_run uses time.Time (run.Run / progress.Run shapes). The
// clock is injectable for tests (the `now` field is settable within this
// package) and defaults to time.Now.
type Store struct {
	db  *gorm.DB
	now func() time.Time
}

// New returns a Store backed by db. The returned adapter implements
// collectcfg.Store, binding.Store, run.Repository, progress.Repository and
// sitecheck.Store against the caller's *gorm.DB.
func New(db *gorm.DB) *Store {
	return &Store{db: db, now: time.Now}
}

// compile-time contract checks: Store implements all five boundaries.
var (
	_ collectcfg.Store    = (*Store)(nil)
	_ binding.Store       = (*Store)(nil)
	_ run.Repository      = (*Store)(nil)
	_ progress.Repository = (*Store)(nil)
	_ sitecheck.Store     = (*Store)(nil)
)

// nowString returns the v11 date('Y-m-d H:i:s') literal for the current clock.
func (s *Store) nowString() string {
	return s.now().Format(timeLayout)
}

// --- JSON column helpers (gorm.io/datatypes.JSON) ---

// marshalJSON encodes v to a JSON column value. Every value this adapter
// marshals ([]string, []int, map[string]int64, run.Params) is always
// JSON-encodable, so an encode error is impossible; it is still surfaced as an
// empty JSON value rather than panicking.
func marshalJSON(v any) datatypes.JSON {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return datatypes.JSON(b)
}

// decodeJSONSlice decodes a nullable JSON array column into a []T, returning an
// empty (non-nil) slice for NULL / empty / malformed values so callers never
// observe a nil slice from a stored column (mirroring the memory stores).
func decodeJSONSlice[T any](raw datatypes.JSON) []T {
	if len(raw) == 0 {
		return []T{}
	}
	out := make([]T, 0)
	if err := json.Unmarshal(raw, &out); err != nil {
		return []T{}
	}
	return out
}

// decodeJSONMap decodes a nullable JSON object column (collect.binding:
// map[string]int64), returning an empty (non-nil) map for NULL / empty /
// malformed values.
func decodeJSONMap(raw datatypes.JSON) map[string]int64 {
	if len(raw) == 0 {
		return map[string]int64{}
	}
	out := make(map[string]int64)
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]int64{}
	}
	return out
}

// --- datetime normalization (parseTime=true MySQL read-back) ---

// normalizeDateTime converts one scanned string datetime to the fixed-width v11
// literal. The SQLite / parseTime=false read returns the literal already; the
// production parseTime=true MySQL dialector returns RFC3339/RFC3339Nano text
// which is rendered back in the same location so the original wall-clock
// round-trips. A blank or otherwise unparseable value is returned unchanged.
func normalizeDateTime(s string) string {
	if s == "" {
		return s
	}
	if _, err := time.Parse(timeLayout, s); err == nil {
		return s
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format(timeLayout)
		}
	}
	return s
}

func normalizeStrPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := normalizeDateTime(*p)
	return &v
}

func strPtrOrEmpty(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func cloneIntPtr(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// --- collect model <-> collectcfg.Row conversions ---

func (s *Store) collectToRow(m Collect) collectcfg.Row {
	return collectcfg.Row{
		ID:             m.ID,
		Name:           m.Name,
		URL:            m.URL,
		Type:           m.Type,
		Mid:            m.Mid,
		AppID:          m.AppID,
		AppKey:         m.AppKey,
		Param:          m.Param,
		Filter:         m.Filter,
		FilterFrom:     decodeJSONSlice[string](m.FilterFrom),
		FilterYear:     decodeJSONSlice[int](m.FilterYear),
		Opt:            m.Opt,
		SyncPicOpt:     m.SyncPicOpt,
		Binding:        decodeJSONMap(m.Binding),
		InRule:         decodeJSONSlice[string](m.InRule),
		UpRule:         decodeJSONSlice[string](m.UpRule),
		URLRole:        m.URLRole,
		CheckStatus:    m.CheckStatus,
		CheckedAt:      normalizeStrPtr(m.CheckedAt),
		CheckLatencyMs: cloneIntPtr(m.CheckLatencyMs),
		CheckError:     m.CheckError,
		CreatedAt:      normalizeDateTime(m.CreatedAt),
		UpdatedAt:      normalizeDateTime(m.UpdatedAt),
	}
}

func (s *Store) rowToCollect(row collectcfg.Row) Collect {
	return Collect{
		Name:           row.Name,
		URL:            row.URL,
		Type:           row.Type,
		Mid:            row.Mid,
		AppID:          row.AppID,
		AppKey:         row.AppKey,
		Param:          row.Param,
		Filter:         row.Filter,
		FilterFrom:     marshalJSON(row.FilterFrom),
		FilterYear:     marshalJSON(row.FilterYear),
		Opt:            row.Opt,
		SyncPicOpt:     row.SyncPicOpt,
		Binding:        marshalJSON(row.Binding),
		InRule:         marshalJSON(row.InRule),
		UpRule:         marshalJSON(row.UpRule),
		URLRole:        row.URLRole,
		CheckStatus:    row.CheckStatus,
		CheckedAt:      row.CheckedAt,
		CheckLatencyMs: row.CheckLatencyMs,
		CheckError:     row.CheckError,
		CreatedAt:      s.nowString(),
		UpdatedAt:      s.nowString(),
	}
}

// --- collect_run model <-> run.Run / progress.Run conversions ---

func (s *Store) collectRunToRun(m CollectRun) run.Run {
	return run.Run{
		ID:           m.ID,
		CollectID:    m.CollectID,
		Status:       progress.Status(m.Status),
		Param:        parseParams(m.Param),
		CurrentPage:  m.CurrentPage,
		TotalPages:   m.TotalPages,
		SuccessCount: m.SuccessCount,
		SkippedCount: m.SkippedCount,
		FailedCount:  m.FailedCount,
		LastError:    strPtrOrEmpty(m.LastError),
		CreatedAt:    m.CreatedAt,
		UpdatedAt:    m.UpdatedAt,
	}
}

// marshalParams encodes run.Params as the collect_run.param JSON snapshot.
func marshalParams(p run.Params) datatypes.JSON { return marshalJSON(p) }

// parseParams decodes the collect_run.param JSON snapshot back to run.Params.
// A NULL / empty / malformed snapshot yields the zero Params.
func parseParams(raw datatypes.JSON) run.Params {
	if len(raw) == 0 {
		return run.Params{}
	}
	var p run.Params
	if err := json.Unmarshal(raw, &p); err != nil {
		return run.Params{}
	}
	return p
}

// --- resource_site_check model <-> sitecheck.Row conversions ---

func (s *Store) siteToRow(m ResourceSiteCheck) sitecheck.Row {
	return sitecheck.Row{
		ID:             m.ID,
		URLHash:        m.URLHash,
		URL:            m.URL,
		Status:         sitecheck.Status(m.Status),
		CheckedAt:      normalizeStrPtr(m.CheckedAt),
		CheckLatencyMs: cloneIntPtr(m.CheckLatencyMs),
		CheckError:     m.CheckError,
		CreatedAt:      normalizeDateTime(m.CreatedAt),
		UpdatedAt:      normalizeDateTime(m.UpdatedAt),
	}
}
