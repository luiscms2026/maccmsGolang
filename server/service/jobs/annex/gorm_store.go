// Package annex 的 GORM 持久化适配器：把 Store 接口接到 v11 `annex` 台账表上。
// 表由版本化迁移（migrations.go）显式建出，绝不经 AutoMigrate；本适配器只读写它。
package annex

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// createdLayout is the annex.created_at datetime format (v11 date('Y-m-d H:i:s')).
const createdLayout = "2006-01-02 15:04:05"

// annexRow is the GORM scan/write shape of the `annex` table, mirroring the
// versioned migration (migrations.go). The nullable v11 columns (hash / mid /
// rid / created_at) are nullable here too and mapped onto the Go Record's
// zero-value conventions at the boundary:
//
//   - MID==MidNone (0, "unreferenced") and RID==0 are persisted as SQL NULL and
//     folded back to 0 on read — v11 stores NULL for unreferenced rows, and
//     ListUnreferenced mirrors v11 prune's `whereNull('mid')`.
//   - Hash=="" is persisted as SQL NULL and folded back to "" on read, so
//     repeated back-fill of hash-less rows (annextool init/scan) does not
//     collide on the uk_hash unique index (MySQL permits multiple NULLs) —
//     the mapping annextool/doc.go requires of the GORM adapter.
//   - a zero CreatedAt is persisted as NULL and read back as the zero time.
type annexRow struct {
	ID           int64   `gorm:"column:id;primaryKey;autoIncrement"`
	Disk         string  `gorm:"column:disk"`
	Path         string  `gorm:"column:path"`
	Hash         *string `gorm:"column:hash"`
	Size         int64   `gorm:"column:size"`
	MIME         string  `gorm:"column:mime"`
	Ext          string  `gorm:"column:ext"`
	OriginalName string  `gorm:"column:original_name"`
	MID          *int32  `gorm:"column:mid"`
	RID          *int64  `gorm:"column:rid"`
	CreatedAt    *string `gorm:"column:created_at"`
}

// TableName pins the model to v11's annex table name.
func (annexRow) TableName() string { return "annex" }

// GormStore adapts Store to a *gorm.DB over the `annex` table. The table is
// created by the versioned migration (migrations.go); this adapter only reads
// and writes it. UpdateObject is a single conditional UPDATE (`WHERE id = ?`)
// followed by a read-back to materialize the return value — never
// read-then-write, so no TOCTOU race on the object switch.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

// Compile-time proof that GormStore satisfies the Store interface.
var _ Store = (*GormStore)(nil)

// FindByID implements Store: the row for id, or nil when it does not exist
// (v11 AnnexService::find returning null for the dangling-reference path).
func (s *GormStore) FindByID(ctx context.Context, id int64) (*Record, error) {
	var row annexRow
	err := s.db.WithContext(ctx).Where("id = ?", id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec := row.toRecord()
	return &rec, nil
}

// Create implements Store: inserts a brand-new row and returns it with its
// assigned ID (back-filled from the auto-increment primary key). Like
// MemoryStore, it ignores rec.ID (0 is the unassigned sentinel) and lets the
// database assign the id.
func (s *GormStore) Create(ctx context.Context, rec *Record) (*Record, error) {
	row := toAnnexRow(*rec)
	row.ID = 0
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return nil, err
	}
	out := row.toRecord()
	return &out, nil
}

// UpdateObject implements Store as a single conditional UPDATE (`WHERE id = ?`),
// then a read-back to materialize the persisted row. A missing row reports
// ErrNotFound. Existence is decided by the read-back, not RowsAffected, because
// a no-op UPDATE (same values) also reports 0 affected rows on MySQL — the
// "条件更新单 SQL 不读后写" contract is about the write path, not a
// RowsAffected existence probe.
func (s *GormStore) UpdateObject(ctx context.Context, id int64, path, hash string, size int64, mime, ext string) (*Record, error) {
	res := s.db.WithContext(ctx).Exec(
		"UPDATE annex SET path = ?, hash = ?, size = ?, mime = ?, ext = ? WHERE id = ?",
		path, nullableString(hash), size, mime, ext, id,
	)
	if res.Error != nil {
		return nil, res.Error
	}

	rec, err := s.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, ErrNotFound
	}
	return rec, nil
}

// Delete implements Store: removes the row by id. Deleting a missing row is a
// no-op (no error), matching MemoryStore.
func (s *GormStore) Delete(ctx context.Context, id int64) error {
	return s.db.WithContext(ctx).Where("id = ?", id).Delete(&annexRow{}).Error
}

// ListUnreferenced implements Store: rows with MID == MidNone (persisted as
// SQL NULL) whose CreatedAt is strictly before `before`, ordered by id
// ascending. It mirrors v11 prune's `whereNull('mid')->where('created_at',
// '<', threshold)`.
func (s *GormStore) ListUnreferenced(ctx context.Context, before time.Time) ([]Record, error) {
	var rows []annexRow
	err := s.db.WithContext(ctx).
		Where("mid IS NULL AND created_at < ?", before.Format(createdLayout)).
		Order("id ASC").
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]Record, 0, len(rows))
	for i := range rows {
		out = append(out, rows[i].toRecord())
	}
	return out, nil
}

// toAnnexRow projects a domain Record into the stored annexRow shape, mapping
// the Go zero-value sentinels (empty hash, mid 0, rid 0, zero time) to SQL
// NULL so the persisted row matches v11's nullable columns.
func toAnnexRow(r Record) annexRow {
	row := annexRow{
		ID:           r.ID,
		Disk:         r.Disk,
		Path:         r.Path,
		Size:         r.Size,
		MIME:         r.MIME,
		Ext:          r.Ext,
		OriginalName: r.OriginalName,
	}
	if r.Hash != "" {
		row.Hash = &r.Hash
	}
	if r.MID != MidNone {
		row.MID = &r.MID
	}
	if r.RID != 0 {
		row.RID = &r.RID
	}
	if !r.CreatedAt.IsZero() {
		s := r.CreatedAt.Format(createdLayout)
		row.CreatedAt = &s
	}
	return row
}

// toRecord projects a stored annexRow into the domain Record, folding SQL NULL
// (hash/mid/rid/created_at) back to the Go zero values.
func (r annexRow) toRecord() Record {
	rec := Record{
		ID:           r.ID,
		Disk:         r.Disk,
		Path:         r.Path,
		Size:         r.Size,
		MIME:         r.MIME,
		Ext:          r.Ext,
		OriginalName: r.OriginalName,
	}
	if r.Hash != nil {
		rec.Hash = *r.Hash
	}
	if r.MID != nil {
		rec.MID = *r.MID
	}
	if r.RID != nil {
		rec.RID = *r.RID
	}
	if r.CreatedAt != nil {
		rec.CreatedAt = parseAnnexTime(*r.CreatedAt)
	}
	return rec
}

// nullableString maps an empty string to SQL NULL (nil) so hash-less back-fill
// rows do not collide on uk_hash, matching v11 storing NULL for them.
func nullableString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// parseAnnexTime parses one annex.created_at value read from the store. It
// accepts the v11 'Y-m-d H:i:s' literal (the SQLite regression schema returns
// that bare string) and the RFC3339/RFC3339Nano text database/sql produces when
// a parseTime=true MySQL dialector scans a DATETIME into a string column. An
// empty or unparseable value returns the zero time.
func parseAnnexTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{createdLayout, time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}
