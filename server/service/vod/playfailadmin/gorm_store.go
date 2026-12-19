package playfailadmin

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the real `vod_play_fail` table. It
// owns no schema — the table (with the merged `status` column) is created by
// the DDL in service/schema/vod/vod.go — and performs no cache/index/hook side
// effects. It is the production replacement for MemoryStore.
//
// Datetime comparisons stay string-based (`last_fail_at < ?` with the v11
// 'Y-m-d H:i:s' literal) exactly as v11 PlayFailAdminService does, so the
// semantics are identical across the MySQL dialector and the SQLite test
// dialector (the sibling notify/unreadstore adapter uses the same approach for
// this same column).
//
// Datetime read-back normalization: first_fail_at / last_fail_at are scanned
// into *string, but the production MySQL dialector (parseTime=true) returns
// RFC3339/RFC3339Nano text instead of the v11 'Y-m-d H:i:s' literal (the
// wave-9 S41203 P1). normalizeRowTime re-renders every read value back to the
// canonical TimeLayout literal so the admin list/status responses always match
// v11 PlayFailAdminService::format regardless of the dialector's parseTime
// setting.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

// Compile-time assertion that GormStore satisfies Store.
var _ Store = (*GormStore)(nil)

// List implements Store: filter + order + paginate over vod_play_fail.
func (s *GormStore) List(ctx context.Context, f Filter, o Order, page, perPage int) (Page, error) {
	q := s.db.WithContext(ctx).Model(&VodPlayFail{})
	applyFilter(q, f)

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return Page{}, err
	}

	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		return Page{Items: []Item{}, Total: total, Page: page, PerPage: perPage}, nil
	}

	order := "fail_count DESC, last_fail_at DESC, id DESC"
	if o == OrderTime {
		order = "last_fail_at DESC, id DESC"
	}

	var rows []VodPlayFail
	if err := q.Order(order).
		Offset((page - 1) * perPage).Limit(perPage).
		Find(&rows).Error; err != nil {
		return Page{}, err
	}

	items := make([]Item, 0, len(rows))
	for i := range rows {
		normalizeRowTime(&rows[i])
		items = append(items, toItem(rows[i]))
	}
	return Page{Items: items, Total: total, Page: page, PerPage: perPage}, nil
}

// Find implements Store: one row by id, or nil when absent.
func (s *GormStore) Find(ctx context.Context, id uint32) (*VodPlayFail, error) {
	var row VodPlayFail
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	normalizeRowTime(&row)
	return &row, nil
}

// UpdateStatus implements Store: set the status column of the row with id. The
// service has already confirmed the row exists.
func (s *GormStore) UpdateStatus(ctx context.Context, id uint32, status uint8) error {
	return s.db.WithContext(ctx).
		Model(&VodPlayFail{}).
		Where("id = ?", id).
		Update("status", status).Error
}

// CleanupCandidateIDs implements Store: ids (ascending) with status=1 and
// last_fail_at < before, capped at limit (v11 cleanup's candidate SELECT).
func (s *GormStore) CleanupCandidateIDs(ctx context.Context, before string, limit int) ([]uint32, error) {
	var ids []uint32
	err := s.db.WithContext(ctx).
		Model(&VodPlayFail{}).
		Where("status = ?", StatusHandled).
		Where("last_fail_at < ?", before).
		Order("id ASC").
		Limit(limit).
		Pluck("id", &ids).Error
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// DeleteIfStatus implements Store: DELETE WHERE id=? AND status=? — the v11
// TOCTOU guard. It reports whether a row was actually deleted.
func (s *GormStore) DeleteIfStatus(ctx context.Context, id uint32, status uint8) (bool, error) {
	res := s.db.WithContext(ctx).
		Where("id = ? AND status = ?", id, status).
		Delete(&VodPlayFail{})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// DeleteByIDs implements Store: DELETE WHERE id IN ids (any status), returning
// the number deleted. Unknown ids are ignored.
func (s *GormStore) DeleteByIDs(ctx context.Context, ids []uint32) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).Where("id IN ?", ids).Delete(&VodPlayFail{})
	if res.Error != nil {
		return 0, res.Error
	}
	return int(res.RowsAffected), nil
}

// ClearBatch implements Store: select up to limit ids (ascending), delete them,
// return the count. 0 means the table is empty (v11 clearAll's per-batch loop).
func (s *GormStore) ClearBatch(ctx context.Context, limit int) (int, error) {
	var ids []uint32
	if err := s.db.WithContext(ctx).
		Model(&VodPlayFail{}).
		Order("id ASC").
		Limit(limit).
		Pluck("id", &ids).Error; err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).Where("id IN ?", ids).Delete(&VodPlayFail{})
	if res.Error != nil {
		return 0, res.Error
	}
	return int(res.RowsAffected), nil
}

// applyFilter appends every non-nil Filter predicate to the query, mirroring v11
// PlayFailFilter::applyToQuery.
func applyFilter(q *gorm.DB, f Filter) {
	if f.VodID != nil {
		q.Where("vod_id = ?", *f.VodID)
	}
	if f.SID != nil {
		q.Where("sid = ?", *f.SID)
	}
	if f.Status != nil {
		q.Where("status = ?", *f.Status)
	}
	if f.WD != nil {
		q.Where("vod_name LIKE ?", "%"+escapeLike(*f.WD)+"%")
	}
	if f.FailCountMin != nil {
		q.Where("fail_count >= ?", *f.FailCountMin)
	}
	if f.Flag != nil {
		q.Where("flag = ?", *f.Flag)
	}
	if f.LastFailFrom != nil {
		q.Where("last_fail_at >= ?", *f.LastFailFrom)
	}
	if f.LastFailTo != nil {
		q.Where("last_fail_at <= ?", *f.LastFailTo)
	}
}

// normalizeTimeText re-renders a datetime value read from the store in the
// canonical TimeLayout (UTC). It accepts the v11 'Y-m-d H:i:s' literal (the
// SQLite regression schema and parseTime=false MySQL read) and the
// RFC3339/RFC3339Nano text database/sql produces when the production
// parseTime=true MySQL dialector scans a DATETIME into a string column (the
// wave-9 S41203 P1). A blank or unparseable value is returned unchanged (v11
// returned the raw column for such values).
func normalizeTimeText(s string) string {
	if s == "" {
		return s
	}
	for _, layout := range []string{TimeLayout, time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Format(TimeLayout)
		}
	}
	return s
}

// normalizeRowTime normalizes the two nullable datetime columns of a scanned
// row in place, so every read path (List and Find) returns the v11 TimeLayout
// literal to the caller.
func normalizeRowTime(r *VodPlayFail) {
	if r.FirstFailAt != nil {
		v := normalizeTimeText(*r.FirstFailAt)
		r.FirstFailAt = &v
	}
	if r.LastFailAt != nil {
		v := normalizeTimeText(*r.LastFailAt)
		r.LastFailAt = &v
	}
}

// escapeLike mirrors v11 PlayFailFilter::escapeLike (the `\`/`%`/`_` escapes for
// a LIKE pattern), relying on the MySQL default escape character `\`. It is the
// same helper service/api/v1/live uses for its admin `wd` filter. SQLite has no
// implicit LIKE escape character, so a `wd` containing `\`/`%`/`_` would match
// differently under the test dialector; production (MySQL) matches v11 exactly
// and the admin tests use wildcard-free keywords.
func escapeLike(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `%`, `\%`)
	value = strings.ReplaceAll(value, `_`, `\_`)
	return value
}
