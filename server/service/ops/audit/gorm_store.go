package audit

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the v11 `admin_audit` table. The
// schema itself is created by migrations, not here. Insert uses raw SQL so the
// request_summary JSON text is written exactly (MySQL parses the string into a
// JSON object when plain, or a JSON string when "MACENC1:…"), matching the v11
// storedSummary/formatRow round-trip.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

var _ Store = (*GormStore)(nil)

const insertSQL = `INSERT INTO admin_audit (admin_id, admin_username, action, target_mid, target_rid, target_resource, target_id, request_summary, success, error_code, ip_truncated, ua_category, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

// Insert implements Store: create the row with the request_summary JSON text
// written verbatim. GORM reads back the generated primary key only through the
// caller's own FindByID (the DB is the source of the id).
func (s *GormStore) Insert(ctx context.Context, row *Row) error {
	return s.db.WithContext(ctx).Exec(insertSQL,
		row.AdminID,
		row.AdminUsername,
		row.Action,
		row.TargetMID,
		row.TargetRID,
		row.TargetResource,
		row.TargetID,
		row.RequestSummary,
		row.Success,
		row.ErrorCode,
		row.IPTruncated,
		row.UACategory,
		row.CreatedAt,
	).Error
}

// FindByID implements Store.
func (s *GormStore) FindByID(ctx context.Context, id int64) (*Row, error) {
	var row Row
	err := s.db.WithContext(ctx).Table("admin_audit").Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// List implements Store: apply filters, count before pagination, then order id
// desc and page. The keyword filter is a case-insensitive literal substring
// match over action/admin_username with `ESCAPE '!'` so the v11 `%`/`_` literal
// semantics hold identically on MySQL and SQLite.
func (s *GormStore) List(ctx context.Context, f ListFilter, page, perPage int) ([]Row, int64, error) {
	q := s.db.WithContext(ctx).Table("admin_audit")

	if f.AdminID != nil {
		q = q.Where("admin_id = ?", *f.AdminID)
	}
	if f.Action != nil && *f.Action != "" {
		q = q.Where("action = ?", *f.Action)
	}
	if f.Success != nil {
		q = q.Where("success = ?", boolToInt8(*f.Success))
	}
	if f.TargetResource != nil && *f.TargetResource != "" {
		q = q.Where("target_resource = ?", *f.TargetResource)
	}
	if f.Keyword != nil && *f.Keyword != "" {
		kw := "%" + escapeLike(strings.ToLower(*f.Keyword)) + "%"
		q = q.Where("LOWER(action) LIKE ? ESCAPE '!' OR LOWER(admin_username) LIKE ? ESCAPE '!'", kw, kw)
	}
	if f.From != nil && *f.From != "" {
		q = q.Where("created_at >= ?", *f.From)
	}
	if f.To != nil && *f.To != "" {
		q = q.Where("created_at <= ?", *f.To)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 1
	}
	var rows []Row
	err := q.Order("id DESC").Offset((page - 1) * perPage).Limit(perPage).Scan(&rows).Error
	if err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// escapeLike escapes the LIKE wildcards % and _ plus the escape character ! so
// a keyword is matched literally (the v11 AdminAuditService escapes %/_/\ to
// literal; with `!` as the explicit escape, backslash needs no escaping).
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `!`, `!!`)
	s = strings.ReplaceAll(s, `%`, `!%`)
	s = strings.ReplaceAll(s, `_`, `!_`)
	return s
}
