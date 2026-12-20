package staticbuild

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"gorm.io/gorm"
)

// errMissingDB marks a GormStore built over a nil *gorm.DB: it fails closed
// instead of panicking on the first query.
var errMissingDB = errors.New("static:build: gorm store: nil database (missing dependency)")

// GormStore adapts the package's ContentStore and Config boundaries to a
// *gorm.DB over the v11 `type` / `vod` / `config` tables. It never AutoMigrates
// — the schema is owned by the v11 migrations (database/migrations/
// 20260910000003_create_taxonomy_tables.php, 20260910000004_create_vod_tables.php,
// 20260910000001_create_config_tables.php); the model structs below only map the
// columns this slice reads.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

// Compile-time assertions that GormStore satisfies both persistence boundaries,
// so a mis-wiring fails at build time rather than at the first run.
var (
	_ ContentStore = (*GormStore)(nil)
	_ Config       = (*GormStore)(nil)
)

// typeRow maps the `type` table columns the disabled-category computation and
// the status=1 cursor walk read.
type typeRow struct {
	ID     int64  `gorm:"column:id"`
	PID    int64  `gorm:"column:pid"`
	Status int64  `gorm:"column:status"`
	EN     string `gorm:"column:en"`
}

// TableName returns the v11 type table name.
func (typeRow) TableName() string { return "type" }

// vodRow maps the `vod` table columns the status=1, recycled_at IS NULL cursor
// walk reads. recycled_at is filtered by a raw WHERE fragment (nullable
// datetime), not mapped here.
type vodRow struct {
	ID     int64  `gorm:"column:id"`
	Status int64  `gorm:"column:status"`
	TypeID int64  `gorm:"column:type_id"`
	EN     string `gorm:"column:en"`
}

// TableName returns the v11 vod table name.
func (vodRow) TableName() string { return "vod" }

// FetchTypes implements ContentStore: status=1 type rows with id > afterID,
// ascending by id, at most limit rows (v11 fetchBatch for scope=type).
func (s *GormStore) FetchTypes(ctx context.Context, afterID int64, limit int) ([]TypeRow, error) {
	if s.db == nil {
		return nil, errMissingDB
	}
	var rows []struct {
		ID int64  `gorm:"column:id"`
		EN string `gorm:"column:en"`
	}
	err := s.db.WithContext(ctx).
		Table("type").
		Select("id", "en").
		Where("status = ? AND id > ?", 1, afterID).
		Order("id ASC").
		Limit(limit).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]TypeRow, len(rows))
	for i, r := range rows {
		out[i] = TypeRow{ID: r.ID, EN: r.EN}
	}
	return out, nil
}

// FetchVods implements ContentStore: status=1, recycled_at IS NULL vod rows
// whose type_id is not in the disabled-category set, with id > afterID,
// ascending by id, at most limit rows (v11 fetchBatch for scope=vod). The
// status/recycled_at/disabled-category filters are the content-visibility red
// line — a pending/off-shelf/recycled video must never be pre-generated into
// publicly readable object storage.
func (s *GormStore) FetchVods(ctx context.Context, afterID int64, limit int) ([]VodRow, error) {
	if s.db == nil {
		return nil, errMissingDB
	}
	disabled, err := s.disabledTypeIDs(ctx)
	if err != nil {
		return nil, err
	}

	q := s.db.WithContext(ctx).
		Table("vod").
		Select("id", "en").
		Where("status = ? AND recycled_at IS NULL AND id > ?", 1, afterID)
	if len(disabled) > 0 {
		q = q.Where("type_id NOT IN ?", disabled)
	}

	var rows []struct {
		ID int64  `gorm:"column:id"`
		EN string `gorm:"column:en"`
	}
	if err := q.Order("id ASC").Limit(limit).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]VodRow, len(rows))
	for i, r := range rows {
		out[i] = VodRow{ID: r.ID, EN: r.EN}
	}
	return out, nil
}

// disabledTypeIDs mirrors v11 TypeVisibilityService::disabledTypeIds(): the set
// of type ids that must be excluded from content queries — every type whose
// status != 1, plus every type whose direct parent is in that set (issue #1707:
// a disabled parent hides its children too). The set is empty when no type is
// disabled, in which case the caller adds no NOT IN clause. The computation is
// a single whole-table read of id/pid/status, matching v11 (which caches it;
// this adapter recomputes per call — the production cache wiring is the
// integrator's concern).
func (s *GormStore) disabledTypeIDs(ctx context.Context) ([]int64, error) {
	var rows []struct {
		ID     int64 `gorm:"column:id"`
		PID    int64 `gorm:"column:pid"`
		Status int64 `gorm:"column:status"`
	}
	if err := s.db.WithContext(ctx).Table("type").Select("id", "pid", "status").Find(&rows).Error; err != nil {
		return nil, err
	}

	disabled := make(map[int64]bool, len(rows))
	for _, r := range rows {
		if r.Status != 1 {
			disabled[r.ID] = true
		}
	}
	for _, r := range rows {
		if disabled[r.PID] {
			disabled[r.ID] = true
		}
	}

	ids := make([]int64, 0, len(disabled))
	for id := range disabled {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids, nil
}

// StaticConfig implements Config: it reads the config.static scope keys from
// the `config` table (scope/name/value, value being the JSON-encoded value),
// falling back to the v11 factory defaults for absent rows. A mistyped value
// falls back to the default rather than failing (the loader must not invent a
// value for a mistyped row), mirroring server/service/ssr/config's stringValue/
// boolValue/intValue helpers.
func (s *GormStore) StaticConfig(ctx context.Context) (StaticConfig, error) {
	if s.db == nil {
		return StaticConfig{}, errMissingDB
	}
	var rows []struct {
		Name  string `gorm:"column:name"`
		Value string `gorm:"column:value"`
	}
	err := s.db.WithContext(ctx).
		Table("config").
		Select("name", "value").
		Where("scope = ? AND name IN ?", "static",
			[]string{"enabled", "object_prefix", "default_limit_type", "default_limit_vod"}).
		Find(&rows).Error
	if err != nil {
		return StaticConfig{}, fmt.Errorf("static:build: read static config: %w", err)
	}

	values := make(map[string]string, len(rows))
	for _, r := range rows {
		values[r.Name] = r.Value
	}

	return StaticConfig{
		Enabled:          boolValue(values, "enabled", false),
		ObjectPrefix:     stringValue(values, "object_prefix", DefaultPrefix),
		DefaultLimitType: intValue(values, "default_limit_type", 500),
		DefaultLimitVod:  intValue(values, "default_limit_vod", 500),
	}, nil
}

// value fetches the raw JSON value for a config name; ok is false when absent
// or a stored NULL/empty.
func value(values map[string]string, name string) (string, bool) {
	raw, ok := values[name]
	if !ok || raw == "" || raw == "null" {
		return "", false
	}
	return raw, true
}

func stringValue(values map[string]string, name, def string) string {
	raw, ok := value(values, name)
	if !ok {
		return def
	}
	var s string
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return def
	}
	return s
}

func boolValue(values map[string]string, name string, def bool) bool {
	raw, ok := value(values, name)
	if !ok {
		return def
	}
	var b bool
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		return def
	}
	return b
}

func intValue(values map[string]string, name string, def int) int {
	raw, ok := value(values, name)
	if !ok {
		return def
	}
	var n int
	if err := json.Unmarshal([]byte(raw), &n); err != nil {
		return def
	}
	return n
}
