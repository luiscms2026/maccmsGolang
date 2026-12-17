package accesslog

import (
	"context"

	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the v11 `access_log`,
// `user_access_log` and `visit` tables using raw SQL (the tables are created
// by migrations, not here). List queries order by id DESC and paginate with
// LIMIT/OFFSET; the created_at range comparison uses the raw date/datetime
// strings exactly as v11's whereBetween does, so the string comparison matches
// MySQL's cast-to-midnight semantics for date-only bounds. The all-delete path
// deletes in batches of DeleteBatchSize rows (v11 issue #272) so one statement
// never locks the whole table.
//
// LIKE filters carry the already-escaped needle and are issued with an
// explicit `ESCAPE '!'` so `!%`/`!_` match literally (v11 relies on MySQL's
// default backslash escape; using `!` as the explicit escape makes the same
// literal semantics portable and testable on SQLite without the `ESCAPE '\'`
// string-literal ambiguity that breaks under MySQL 8.4's default sql_mode).
type GormStore struct {
	db        *gorm.DB
	batchSize int
}

// NewGormStore returns a GormStore backed by db with the v11 batch size.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db, batchSize: DeleteBatchSize}
}

var _ Store = (*GormStore)(nil)

// accessLogRow is one access_log row as stored (created_at is nullable).
type accessLogRow struct {
	ID         int64
	Method     string
	Path       string
	StatusCode int
	IP         string
	IsAdmin    bool
	CreatedAt  *string
}

// userAccessLogRow is one user_access_log row as stored.
type userAccessLogRow struct {
	ID         int64
	UserID     int64
	UserName   string
	Action     string
	Mid        int
	Rid        int
	IP         string
	UA         string
	Anonymized int
	CreatedAt  *string
}

// visitRow is one visit row as stored.
type visitRow struct {
	ID        int64
	UserID    int64
	IP        string
	Referer   string
	CreatedAt *string
}

// ListAccessLogs implements Store.
func (s *GormStore) ListAccessLogs(ctx context.Context, f AccessLogFilter) (Page[AccessLogRow], error) {
	q := s.db.WithContext(ctx).Table("access_log")
	if f.Method != "" {
		q = q.Where("method = ?", f.Method)
	}
	if f.StatusCode != nil {
		q = q.Where("status_code = ?", *f.StatusCode)
	}
	if f.IsAdmin != nil {
		q = q.Where("is_admin = ?", *f.IsAdmin)
	}
	if f.From != "" {
		q = q.Where("created_at >= ?", f.From)
	}
	if f.To != "" {
		q = q.Where("created_at <= ?", f.To)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return Page[AccessLogRow]{}, err
	}

	var rows []accessLogRow
	if err := q.Select("id", "method", "path", "status_code", "ip", "is_admin", "created_at").
		Order("id DESC").
		Offset((f.Page - 1) * f.PerPage).Limit(f.PerPage).
		Scan(&rows).Error; err != nil {
		return Page[AccessLogRow]{}, err
	}

	items := make([]AccessLogRow, 0, len(rows))
	for _, r := range rows {
		items = append(items, r.toRow())
	}
	return Page[AccessLogRow]{Items: items, Total: int(total), Page: f.Page, PerPage: f.PerPage}, nil
}

func (r accessLogRow) toRow() AccessLogRow {
	row := AccessLogRow{ID: r.ID, Method: r.Method, Path: r.Path, StatusCode: r.StatusCode, IP: r.IP, IsAdmin: r.IsAdmin}
	if r.CreatedAt != nil {
		row.CreatedAt = *r.CreatedAt
	}
	return row
}

// ListUserAccessLogs implements Store.
func (s *GormStore) ListUserAccessLogs(ctx context.Context, f UserAccessLogFilter) (Page[UserAccessLogRow], error) {
	q := s.db.WithContext(ctx).Table("user_access_log")
	if f.UserID != nil {
		q = q.Where("user_id = ?", *f.UserID)
	}
	if f.Action != "" {
		q = q.Where("action = ?", f.Action)
	}
	if f.IPLike != "" {
		q = q.Where("ip LIKE ? ESCAPE '!'", "%"+f.IPLike+"%")
	}
	if f.UserNameLike != "" {
		q = q.Where("user_name LIKE ? ESCAPE '!'", "%"+f.UserNameLike+"%")
	}
	if f.Anonymized != nil {
		q = q.Where("anonymized = ?", *f.Anonymized)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return Page[UserAccessLogRow]{}, err
	}

	var rows []userAccessLogRow
	if err := q.Select("id", "user_id", "user_name", "action", "mid", "rid", "ip", "ua", "anonymized", "created_at").
		Order("id DESC").
		Offset((f.Page - 1) * f.PerPage).Limit(f.PerPage).
		Scan(&rows).Error; err != nil {
		return Page[UserAccessLogRow]{}, err
	}

	items := make([]UserAccessLogRow, 0, len(rows))
	for _, r := range rows {
		items = append(items, r.toRow())
	}
	return Page[UserAccessLogRow]{Items: items, Total: int(total), Page: f.Page, PerPage: f.PerPage}, nil
}

func (r userAccessLogRow) toRow() UserAccessLogRow {
	return UserAccessLogRow{
		ID:         r.ID,
		UserID:     r.UserID,
		UserName:   r.UserName,
		Action:     r.Action,
		Mid:        r.Mid,
		Rid:        r.Rid,
		IP:         r.IP,
		UA:         r.UA,
		Anonymized: r.Anonymized,
		CreatedAt:  r.CreatedAt,
	}
}

// DeleteUserAccessLogs implements Store.
func (s *GormStore) DeleteUserAccessLogs(ctx context.Context, target DeleteTarget) (int, error) {
	return s.deleteRows(ctx, "user_access_log", target)
}

// ListVisits implements Store.
func (s *GormStore) ListVisits(ctx context.Context, f VisitFilter) (Page[VisitRow], error) {
	q := s.db.WithContext(ctx).Table("visit")
	if f.UserID != nil {
		q = q.Where("user_id = ?", *f.UserID)
	}
	if f.Since != "" {
		q = q.Where("created_at >= ?", f.Since)
	}
	if f.RefererSet {
		q = q.Where("(referer LIKE ? ESCAPE '!' OR referer LIKE ? ESCAPE '!')",
			"http://"+f.RefererBare+"%", "https://"+f.RefererBare+"%")
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return Page[VisitRow]{}, err
	}

	var rows []visitRow
	if err := q.Select("id", "user_id", "ip", "referer", "created_at").
		Order("id DESC").
		Offset((f.Page - 1) * f.PerPage).Limit(f.PerPage).
		Scan(&rows).Error; err != nil {
		return Page[VisitRow]{}, err
	}

	items := make([]VisitRow, 0, len(rows))
	for _, r := range rows {
		items = append(items, r.toRow())
	}
	return Page[VisitRow]{Items: items, Total: int(total), Page: f.Page, PerPage: f.PerPage}, nil
}

func (r visitRow) toRow() VisitRow {
	row := VisitRow{ID: r.ID, UserID: r.UserID, IP: r.IP, Referer: r.Referer}
	if r.CreatedAt != nil {
		row.CreatedAt = *r.CreatedAt
	}
	return row
}

// DeleteVisits implements Store.
func (s *GormStore) DeleteVisits(ctx context.Context, target DeleteTarget) (int, error) {
	return s.deleteRows(ctx, "visit", target)
}

// deleteRows physically deletes rows by IDs, or every row in batches when
// target.All is set, and returns the number of rows deleted (v11
// BatchDeleteTarget::delete + UserAccessLogAdminService::delete).
//
// The all-delete loop selects the next batch of ids ordered by id ASC and
// deletes them, continuing until a select returns fewer than batchSize ids
// (the tail). It deliberately does NOT stop on "RowsAffected < batchSize":
// under concurrent deletes some selected ids may already be gone while more
// rows remain beyond the batch, so stopping on the affected count could leave
// residual rows (v11 loops on the deleted batch size for the same reason).
func (s *GormStore) deleteRows(ctx context.Context, table string, target DeleteTarget) (int, error) {
	if !target.All {
		res := s.db.WithContext(ctx).Exec("DELETE FROM "+table+" WHERE id IN ?", target.IDs)
		if res.Error != nil {
			return 0, res.Error
		}
		return int(res.RowsAffected), nil
	}

	deleted := 0
	for {
		var ids []int64
		if err := s.db.WithContext(ctx).Table(table).
			Select("id").Where("id > 0").Order("id ASC").Limit(s.batchSize).
			Pluck("id", &ids).Error; err != nil {
			return deleted, err
		}
		if len(ids) == 0 {
			break
		}
		res := s.db.WithContext(ctx).Exec("DELETE FROM "+table+" WHERE id IN ?", ids)
		if res.Error != nil {
			return deleted, res.Error
		}
		deleted += int(res.RowsAffected)
		if len(ids) < s.batchSize {
			break
		}
	}
	return deleted, nil
}
