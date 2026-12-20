// GORM 持久化适配器：把 Store 接口接到 v11 `annex` 台账表上。表由 annex
// 包（server/service/jobs/annex）的版本化迁移显式建出，绝不经 AutoMigrate；
// 本适配器只读写它的 disk/path/mid/rid 四列。mid/rid 可空（NULL=未引用），
// 与本包 MemoryStore 的 0 值哨兵在边界处互转。
//
// 引用位的 SQL 表示与 v11 完全一致：未引用行是 `mid IS NULL AND rid IS NULL`；
// 主题呈现被认领后写成 `mid=36, rid=0`（v11 claimReference 的
// `update(['mid'=>36, 'rid'=>0])`，rid 是字面 0 而非 NULL）；释放写回
// `mid=NULL, rid=NULL`。因此 release 的精确匹配用 `rid = ?`（字面值），与
// v11 releaseReference 的 `(int)($annex['rid'] ?? -1) === $rid` 等价。
package themedisplaysyncannex

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
	"gorm.io/gorm"
)

// annexRow is the GORM scan/write shape of the `annex` table columns this
// command touches. The table is created by the annex package's versioned
// migration; this adapter only reads and writes it. The nullable mid/rid columns
// are nullable here too, so SQL NULL folds back to 0 (the annex package's
// unreferenced sentinel) and vice versa.
type annexRow struct {
	ID   int64  `gorm:"column:id;primaryKey"`
	Disk string `gorm:"column:disk"`
	Path string `gorm:"column:path"`
	MID  *int32 `gorm:"column:mid"`
	RID  *int64 `gorm:"column:rid"`
}

// TableName pins the model to v11's annex table name.
func (annexRow) TableName() string { return "annex" }

// GormStore adapts Store to a *gorm.DB over the `annex` table.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

// Compile-time proof that GormStore satisfies the Store interface.
var _ Store = (*GormStore)(nil)

// FindByDiskPath implements Store: the row with the given disk and path, or nil
// when none (v11 `where('disk',...)->where('path',...)->find()`).
func (s *GormStore) FindByDiskPath(ctx context.Context, disk, path string) (*annex.Record, error) {
	var row annexRow
	err := s.db.WithContext(ctx).Where("disk = ? AND path = ?", disk, path).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec := row.toRecord()
	return &rec, nil
}

// ListByMID implements Store: at most MaxReferences+1 rows with the given mid,
// ordered by id ascending (v11 `where('mid',...)->order('id')->limit(MAX+1)`),
// so a runaway ledger is bounded and the caller's safety-cap check detects it.
func (s *GormStore) ListByMID(ctx context.Context, mid int32) ([]annex.Record, error) {
	var rows []annexRow
	err := s.db.WithContext(ctx).
		Where("mid = ?", mid).
		Order("id ASC").
		Limit(MaxReferences + 1).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]annex.Record, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toRecord())
	}
	return out, nil
}

// ClaimReference implements Store as a single conditional UPDATE
// (`WHERE id = ? AND mid IS NULL AND rid IS NULL`), so the claim is atomic and
// never steals a reference another domain already holds. rid is written as the
// literal value — v11 writes mid=36, rid=0 for ThemeDisplay.
func (s *GormStore) ClaimReference(ctx context.Context, id int64, mid int32, rid int64) (bool, error) {
	res := s.db.WithContext(ctx).Exec(
		"UPDATE annex SET mid = ?, rid = ? WHERE id = ? AND mid IS NULL AND rid IS NULL",
		mid, rid, id,
	)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// ReleaseReference implements Store as a single conditional UPDATE with an
// exact (id, mid, rid) predicate, mirroring v11 releaseReference's
// `(int)($annex['mid'] ?? -1) === $mid && (int)($annex['rid'] ?? -1) === $rid`.
// The rid comparison is literal (v11 compares the stored int against the rid
// argument), so a mid=36 row whose rid is NULL is not released — exactly as v11
// would refuse it; a theme-display row claimed by this package always holds the
// literal rid=0 the claim wrote.
func (s *GormStore) ReleaseReference(ctx context.Context, id int64, mid int32, rid int64) (bool, error) {
	res := s.db.WithContext(ctx).Exec(
		"UPDATE annex SET mid = NULL, rid = NULL WHERE id = ? AND mid = ? AND rid = ?",
		id, mid, rid,
	)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// WithinTx implements Store: runs fn inside a database transaction over this
// store, so a fn error rolls the whole claim/release pass back (v11
// Db::transaction). fn receives a Store bound to the transaction session.
func (s *GormStore) WithinTx(ctx context.Context, fn func(Store) error) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(&GormStore{db: tx})
	})
}

// toRecord projects a stored annexRow into the domain annex.Record, folding SQL
// NULL (mid/rid) back to the zero values (annex.MidNone / 0).
func (r annexRow) toRecord() annex.Record {
	rec := annex.Record{ID: r.ID, Disk: r.Disk, Path: r.Path}
	if r.MID != nil {
		rec.MID = *r.MID
	}
	if r.RID != nil {
		rec.RID = *r.RID
	}
	return rec
}
