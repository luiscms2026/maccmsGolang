// Package unreadstore provides the production GORM adapter for the D12
// admin-unread slice's persistence boundary. It implements adminunread.Store
// against the v11 `admin_unread_cursor` table plus the three data sources
// (`comment`, `gbook` with the rid split, `vod_play_fail`), mirroring
// AdminUnreadService (app/common/service/admin/AdminUnreadService.php) and the
// `admin_unread_cursor` migration
// (20261101163901_create_admin_unread_cursor_table.php).
//
// The adapter is deliberately self-contained: it depends only on *gorm.DB
// (already a server dependency) and the adminunread interface types, so the
// integrator wires it without editing the adminunread package. It does NOT own
// any schema — `admin_unread_cursor`, `comment`, `gbook` and `vod_play_fail`
// are created by migrations owned by their respective domains; the data-source
// tables are only read (SELECT), never written, and the `comment`/`gbook`
// tables belong to the D11 social domain while `vod_play_fail` belongs to the
// D02 vod domain.
//
// Cursor-write semantics reproduced from v11:
//
//   - InsertCursor is INSERT IGNORE (a first-touch that loses silently to a
//     concurrent insert of the same (admin_id, kind)); MySQL uses
//     INSERT IGNORE, SQLite (the test/offline dialector) uses the equivalent
//     INSERT OR IGNORE.
//   - MarkPrimaryRead/MarkPlayFailRead are the v11
//     `ON DUPLICATE KEY UPDATE last_id = GREATEST(...)` upsert — a single
//     atomic INSERT ... ON DUPLICATE KEY UPDATE, never a read-then-write — so
//     the cursor is monotonic and a late/replayed request never rolls it
//     backwards. MySQL uses GREATEST; SQLite (which has no GREATEST builtin)
//     uses the equivalent scalar MAX on the `excluded.*` conflict row.
//
// Datetime handling: columns are written as the v11 naive literal
// date('Y-m-d H:i:s') rendered in UTC (the canonical location already adopted
// by the notify/msgstore adapters), and read back by accepting both that
// literal and the RFC3339/RFC3339Nano text database/sql produces when the
// production parseTime=true MySQL dialector scans a DATETIME into a string
// column (the wave-9 S41203 P1), normalized back to the TimeLayout literal so
// a cursor read in one dialector mode still compares correctly when passed
// back into `last_fail_at > ?` SQL.
package unreadstore

import (
	"context"
	"database/sql"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/adminunread"
	"gorm.io/gorm"
)

// GormStore adapts adminunread.Store to a *gorm.DB. It reads the three data
// sources (comment / gbook / vod_play_fail) and reads+writes the
// `admin_unread_cursor` table. The schema is owned by migrations, not here.
type GormStore struct {
	db  *gorm.DB
	now func() time.Time
}

// NewGormStore returns a GormStore backed by db. db must reach the v11
// `admin_unread_cursor`, `comment`, `gbook` and `vod_play_fail` tables in the
// same database; the migration layer owns creating them.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db, now: time.Now}
}

// Compile-time assertion that GormStore satisfies the full Store contract
// (all 8 methods: ReadCursors, InsertCursor, CountSincePrimaryID,
// CountSincePlayFailAt, InitialPrimaryID, MaxPrimaryID, MarkPrimaryRead,
// MarkPlayFailRead).
var _ adminunread.Store = (*GormStore)(nil)

// isSQLite reports whether the backing dialector is SQLite (the test/offline
// adapter), which lacks MySQL's INSERT IGNORE and GREATEST syntax.
func (s *GormStore) isSQLite() bool {
	return s.db.Dialector.Name() == "sqlite"
}

// nowText renders the adapter's current time as the v11 datetime literal in
// UTC, for stamping updated_at.
func (s *GormStore) nowText() string {
	return s.now().UTC().Format(adminunread.TimeLayout)
}

// nullableText maps an empty string to SQL NULL (a nil driver value), so the
// nullable `last_read_at` datetime column never receives an invalid ” literal.
func nullableText(v string) any {
	if v == "" {
		return nil
	}
	return v
}

// normalizeTimeText re-renders a datetime value read from the store in the
// canonical adminunread.TimeLayout (UTC). It accepts the v11 'Y-m-d H:i:s'
// literal (SQLite regression schema and parseTime=false MySQL) and the
// RFC3339/RFC3339Nano text database/sql produces when the production
// parseTime=true MySQL dialector scans a DATETIME into a string column. A blank
// or unparseable value is returned unchanged (the service then applies its own
// 7-day fallback for an empty last_read_at).
func normalizeTimeText(s string) string {
	if s == "" {
		return ""
	}
	for _, layout := range []string{adminunread.TimeLayout, time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Format(adminunread.TimeLayout)
		}
	}
	return s
}

// primarySource resolves the primary-key data source for kind, exactly as v11
// AdminUnreadService::query(): comment → `comment`, gbook → `gbook` where
// rid=0 (普通留言), report → `gbook` where rid>0 (视频报错). An unknown kind
// (including playfail, which is judged by time not id) yields an empty table
// name, which every primary-key method treats as "no rows".
func primarySource(kind string) (table, where string) {
	switch kind {
	case adminunread.KindComment:
		return "comment", ""
	case adminunread.KindGbook:
		return "gbook", "rid = 0"
	case adminunread.KindReport:
		return "gbook", "rid > 0"
	default:
		return "", ""
	}
}

// scopedPrimary returns a query over the primary-key source for kind, applying
// the rid split where clause when present. A nil result means the kind is not a
// primary-key source.
func (s *GormStore) scopedPrimary(ctx context.Context, kind string) *gorm.DB {
	table, where := primarySource(kind)
	if table == "" {
		return nil
	}
	q := s.db.WithContext(ctx).Table(table)
	if where != "" {
		q = q.Where(where)
	}
	return q
}

// ReadCursors implements adminunread.Store: return the existing cursor row for
// each requested kind, keyed by kind. A kind with no row is absent from the
// returned map (the service then creates it). last_read_at is normalized to the
// canonical literal on read; a NULL/blank value decodes to "".
func (s *GormStore) ReadCursors(ctx context.Context, adminID int64, kinds []string) (map[string]adminunread.Cursor, error) {
	if len(kinds) == 0 {
		return map[string]adminunread.Cursor{}, nil
	}

	type cursorRow struct {
		Kind       string         `gorm:"column:kind"`
		LastID     int64          `gorm:"column:last_id"`
		LastReadAt sql.NullString `gorm:"column:last_read_at"`
	}
	var rows []cursorRow
	err := s.db.WithContext(ctx).
		Table("admin_unread_cursor").
		Select("kind", "last_id", "last_read_at").
		Where("admin_id = ? AND kind IN ?", adminID, kinds).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	out := make(map[string]adminunread.Cursor, len(rows))
	for _, r := range rows {
		lastReadAt := ""
		if r.LastReadAt.Valid {
			lastReadAt = normalizeTimeText(r.LastReadAt.String)
		}
		out[r.Kind] = adminunread.Cursor{
			AdminID:    adminID,
			Kind:       r.Kind,
			LastID:     r.LastID,
			LastReadAt: lastReadAt,
		}
	}
	return out, nil
}

// InsertCursor implements adminunread.Store with v11 INSERT IGNORE semantics:
// a duplicate (admin_id, kind) is silently ignored, never an error, and never
// overwrites the existing row — so a concurrent first-touch of the same kind
// that won the race is left untouched. MySQL uses INSERT IGNORE; SQLite uses
// INSERT OR IGNORE.
func (s *GormStore) InsertCursor(ctx context.Context, c adminunread.Cursor) error {
	stmt := "INSERT IGNORE INTO admin_unread_cursor (admin_id, kind, last_id, last_read_at, updated_at) VALUES (?, ?, ?, ?, ?)"
	if s.isSQLite() {
		stmt = "INSERT OR IGNORE INTO admin_unread_cursor (admin_id, kind, last_id, last_read_at, updated_at) VALUES (?, ?, ?, ?, ?)"
	}
	return s.db.WithContext(ctx).Exec(stmt,
		c.AdminID, c.Kind, c.LastID, nullableText(c.LastReadAt), s.nowText(),
	).Error
}

// CountSincePrimaryID implements adminunread.Store: count the primary-key data
// source rows with id > lastID, scoped to the source for kind (comment /
// gbook rid=0 / report rid>0). The count is `id > ?` so NULL-free; the rid
// split keeps a report row's id from ever inflating the gbook cursor (or vice
// versa) when the two sources are interleaved.
func (s *GormStore) CountSincePrimaryID(ctx context.Context, kind string, lastID int64) (int, error) {
	q := s.scopedPrimary(ctx, kind)
	if q == nil {
		return 0, nil
	}
	var n int64
	if err := q.Where("id > ?", lastID).Count(&n).Error; err != nil {
		return 0, err
	}
	return int(n), nil
}

// CountSincePlayFailAt implements adminunread.Store: count `vod_play_fail` rows
// with last_fail_at > lastReadAt. The comparison is `last_fail_at > ?` so a
// NULL last_fail_at row is excluded by the SQL three-valued logic, matching
// v11's `where('last_fail_at', '>', ...)`.
func (s *GormStore) CountSincePlayFailAt(ctx context.Context, lastReadAt string) (int, error) {
	var n int64
	err := s.db.WithContext(ctx).
		Table("vod_play_fail").
		Where("last_fail_at > ?", lastReadAt).
		Count(&n).Error
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

// InitialPrimaryID implements adminunread.Store: return max(id) of the
// primary-key data source rows whose created_at < since (the first-touch seed,
// scoped to the source for kind). No matching row yields 0.
func (s *GormStore) InitialPrimaryID(ctx context.Context, kind string, since string) (int64, error) {
	q := s.scopedPrimary(ctx, kind)
	if q == nil {
		return 0, nil
	}
	var max sql.NullInt64
	if err := q.Select("MAX(id)").Where("created_at < ?", since).Scan(&max).Error; err != nil {
		return 0, err
	}
	if !max.Valid {
		return 0, nil
	}
	return max.Int64, nil
}

// MaxPrimaryID implements adminunread.Store: return the current max(id) of the
// primary-key data source rows, scoped to the source for kind (the mark-read
// advance target, unbounded by the first-touch window). No row yields 0.
func (s *GormStore) MaxPrimaryID(ctx context.Context, kind string) (int64, error) {
	q := s.scopedPrimary(ctx, kind)
	if q == nil {
		return 0, nil
	}
	var max sql.NullInt64
	if err := q.Select("MAX(id)").Scan(&max).Error; err != nil {
		return 0, err
	}
	if !max.Valid {
		return 0, nil
	}
	return max.Int64, nil
}

// MarkPrimaryRead implements adminunread.Store with the v11
// `ON DUPLICATE KEY UPDATE last_id = GREATEST(last_id, incoming)` upsert: one
// atomic INSERT ... ON DUPLICATE KEY UPDATE that advances last_id to the larger
// of the stored and incoming values (monotonic, never rolls backwards), with
// updated_at stamped by the adapter. MySQL uses GREATEST; SQLite uses the
// equivalent scalar MAX over the excluded.* conflict row.
func (s *GormStore) MarkPrimaryRead(ctx context.Context, adminID int64, kind string, lastID int64) error {
	now := s.nowText()
	if s.isSQLite() {
		return s.db.WithContext(ctx).Exec(
			`INSERT INTO admin_unread_cursor (admin_id, kind, last_id, last_read_at, updated_at)
			 VALUES (?, ?, ?, NULL, ?)
			 ON CONFLICT(admin_id, kind) DO UPDATE SET
			   last_id = MAX(admin_unread_cursor.last_id, excluded.last_id),
			   updated_at = excluded.updated_at`,
			adminID, kind, lastID, now,
		).Error
	}
	return s.db.WithContext(ctx).Exec(
		`INSERT INTO admin_unread_cursor (admin_id, kind, last_id, last_read_at, updated_at)
		 VALUES (?, ?, ?, NULL, ?) AS incoming
		 ON DUPLICATE KEY UPDATE
		   last_id = GREATEST(admin_unread_cursor.last_id, incoming.last_id),
		   updated_at = incoming.updated_at`,
		adminID, kind, lastID, now,
	).Error
}

// MarkPlayFailRead implements adminunread.Store with the v11
// `ON DUPLICATE KEY UPDATE last_read_at = GREATEST(COALESCE(last_read_at,
// incoming), incoming)` upsert: one atomic INSERT ... ON DUPLICATE KEY UPDATE
// that advances last_read_at to the larger of the stored (COALESCE'd against
// the incoming value so a NULL row is treated as unset) and incoming values
// (monotonic, never rolls backwards), with updated_at stamped by the adapter.
// MySQL uses GREATEST; SQLite uses the equivalent scalar MAX over the
// excluded.* conflict row.
func (s *GormStore) MarkPlayFailRead(ctx context.Context, adminID int64, kind string, lastReadAt string) error {
	now := s.nowText()
	if s.isSQLite() {
		return s.db.WithContext(ctx).Exec(
			`INSERT INTO admin_unread_cursor (admin_id, kind, last_id, last_read_at, updated_at)
			 VALUES (?, ?, 0, ?, ?)
			 ON CONFLICT(admin_id, kind) DO UPDATE SET
			   last_read_at = MAX(COALESCE(admin_unread_cursor.last_read_at, excluded.last_read_at), excluded.last_read_at),
			   updated_at = excluded.updated_at`,
			adminID, kind, lastReadAt, now,
		).Error
	}
	return s.db.WithContext(ctx).Exec(
		`INSERT INTO admin_unread_cursor (admin_id, kind, last_id, last_read_at, updated_at)
		 VALUES (?, ?, 0, ?, ?) AS incoming
		 ON DUPLICATE KEY UPDATE
		   last_read_at = GREATEST(COALESCE(admin_unread_cursor.last_read_at, incoming.last_read_at), incoming.last_read_at),
		   updated_at = incoming.updated_at`,
		adminID, kind, lastReadAt, now,
	).Error
}
