// Package livegorm provides the GORM models and Store adapters for the D13
// live domain: the four tables live / live_category / live_url / live_i18n,
// and production GORM adapters for the category.Store, channelwrite.Store,
// public.Store, visibility.Store and hits.Store interfaces defined by the
// sibling live/* packages.
//
// It owns the persistence mechanics only — table/column mapping, the
// (live_id,sort) unique key, the delete-then-insert url replacement, the
// physical cascade delete of live_url/live_i18n, the category-delete channel
// migration (cate_id -> 0, plus updated_at touch) and the read shapes — and
// nothing else. The sibling slices own validation, visibility, ordering and
// counter arithmetic; the integrator owns wiring these adapters into the
// service constructors and registering the migration (Migrate) into the
// ensure_tables path.
//
// The adapters are dialect-portable: every statement goes through GORM's
// portable API (models, clauses.OnConflict, IN lists, order strings) rather
// than raw SQL, so the same code runs against MySQL 8.4 and the SQLite test
// driver without leaking a SQLite-specific idiom.
package livegorm

import (
	"time"

	"gorm.io/gorm"
)

// timeLayout is the v11 DATETIME string shape ("Y-m-d H:i:s") used when the
// public read slice surfaces updated_at as a raw string (LivePublicService
// passes the column through unchanged).
const timeLayout = "2006-01-02 15:04:05"

// The timestamp fields are deliberately named Created/Updated (not GORM's
// conventional CreatedAt/UpdatedAt) so GORM's auto-timestamp callbacks never
// override the value each adapter writes. v11 persists one `$now` string per
// operation across the live row and its dependent rows; the adapters reproduce
// that single-now semantics by writing the same time.Time everywhere.

// LiveCategory is the GORM model for the v11 live_category table
// (migration 20260910000007:244). No soft delete: the domain is physical
// delete only.
type LiveCategory struct {
	ID      uint32     `gorm:"column:id;primaryKey;autoIncrement"`
	Name    string     `gorm:"column:name;type:varchar(100);not null;default:''"`
	En      string     `gorm:"column:en;type:varchar(100);not null;default:''"`
	Pic     string     `gorm:"column:pic;type:varchar(1024);not null;default:''"`
	Sort    uint16     `gorm:"column:sort;not null;default:0"`
	Status  uint8      `gorm:"column:status;not null;default:1"`
	Created *time.Time `gorm:"column:created_at"`
	Updated *time.Time `gorm:"column:updated_at"`
}

// TableName implements gorm.Tabler.
func (LiveCategory) TableName() string { return "live_category" }

// Live is the GORM model for the v11 live table
// (migration 20260910000007:256). hits_at is NULL until the first hit;
// content is a nullable TEXT.
type Live struct {
	ID        uint32     `gorm:"column:id;primaryKey;autoIncrement"`
	CateID    uint32     `gorm:"column:cate_id;not null;default:0"`
	Name      string     `gorm:"column:name;type:varchar(255);not null;default:''"`
	Sub       string     `gorm:"column:sub;type:varchar(255);not null;default:''"`
	En        string     `gorm:"column:en;type:varchar(255);not null;default:''"`
	Pic       string     `gorm:"column:pic;type:varchar(1024);not null;default:''"`
	Status    uint8      `gorm:"column:status;not null;default:1"`
	IsLocked  uint8      `gorm:"column:is_locked;not null;default:0"`
	Sort      uint16     `gorm:"column:sort;not null;default:0"`
	Level     uint8      `gorm:"column:level;not null;default:0"`
	Hits      uint32     `gorm:"column:hits;not null;default:0"`
	HitsDay   uint32     `gorm:"column:hits_day;not null;default:0"`
	HitsWeek  uint32     `gorm:"column:hits_week;not null;default:0"`
	HitsMonth uint32     `gorm:"column:hits_month;not null;default:0"`
	Blurb     string     `gorm:"column:blurb;type:varchar(255);not null;default:''"`
	Content   *string    `gorm:"column:content;type:text"`
	HitsAt    *time.Time `gorm:"column:hits_at"`
	Created   *time.Time `gorm:"column:created_at"`
	Updated   *time.Time `gorm:"column:updated_at"`
}

// TableName implements gorm.Tabler.
func (Live) TableName() string { return "live" }

// LiveURL is the GORM model for the v11 live_url table
// (migration 20260910000007:282). The (live_id, sort) pair is the unique key
// uk_live_sort that backs the 保号 semantics (sort values are kept verbatim,
// gaps are not compressed and duplicates are rejected at the row level).
type LiveURL struct {
	ID       uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	LiveID   uint32 `gorm:"column:live_id;not null;uniqueIndex:uk_live_sort,priority:1"`
	Sort     uint16 `gorm:"column:sort;not null;default:0;uniqueIndex:uk_live_sort,priority:2"`
	Quality  string `gorm:"column:quality;type:varchar(60);not null;default:''"`
	Protocol string `gorm:"column:protocol;type:varchar(10);not null;default:'hls'"`
	URL      string `gorm:"column:url;type:varchar(1024);not null;default:''"`
}

// TableName implements gorm.Tabler.
func (LiveURL) TableName() string { return "live_url" }

// LiveI18n is the GORM model for the v11 live_i18n table
// (migration 20260910000007:292). The (live_id, lang) pair is the composite
// primary key.
type LiveI18n struct {
	LiveID  uint32     `gorm:"column:live_id;primaryKey"`
	Lang    string     `gorm:"column:lang;type:varchar(12);primaryKey"`
	Name    string     `gorm:"column:name;type:varchar(255);not null;default:''"`
	Sub     string     `gorm:"column:sub;type:varchar(255);not null;default:''"`
	Blurb   string     `gorm:"column:blurb;type:varchar(255);not null;default:''"`
	Content *string    `gorm:"column:content;type:text"`
	Status  uint8      `gorm:"column:status;not null;default:0"`
	Source  string     `gorm:"column:source;type:varchar(10);not null;default:'manual'"`
	Updated *time.Time `gorm:"column:updated_at"`
}

// TableName implements gorm.Tabler.
func (LiveI18n) TableName() string { return "live_i18n" }

// Models returns the four live-domain models in AutoMigrate order: the two
// referenced tables first (live_category, live), then the dependent rows
// (live_url, live_i18n). The integrator feeds this slice into the ensure_tables
// / RegisterTables path; Migrate is the convenience wrapper for tests.
func Models() []any {
	return []any{&LiveCategory{}, &Live{}, &LiveURL{}, &LiveI18n{}}
}

// Migrate runs AutoMigrate for the four live-domain models. Production
// migration registration is the integrator's responsibility (this package only
// exports the models + adapters); Migrate exists so tests and the integrator's
// ensure_tables path share one model list.
func Migrate(db *gorm.DB) error {
	return db.AutoMigrate(Models()...)
}

// strPtr returns a pointer to s (used for the nullable content columns so a
// present-but-empty value is written as ” rather than NULL, matching v11's
// ” default).
func strPtr(s string) *string { return &s }

// derefStr returns the string behind a nullable column pointer, mapping NULL to
// "" (v11's ” default when the column is read back).
func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// formatTime renders a nullable DATETIME as the v11 "Y-m-d H:i:s" string,
// mapping NULL to "".
func formatTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(timeLayout)
}

// unixOrZero converts an optional DATETIME to a unix timestamp in seconds; nil
// (hits_at NULL) maps to 0, mirroring v11 HitsRoller::unixTs.
func unixOrZero(t *time.Time) int64 {
	if t == nil {
		return 0
	}
	return t.Unix()
}
