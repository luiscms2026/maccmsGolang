// GORM adapter for the checkin/info persistence boundary (Store). It wires the
// v11 sign_log / sign_milestone / sign_milestone_log tables to the sign package
// without the service depending on any ORM: the models below carry the §B
// schema (18-points.md, migration 20260910000009) and TableName, and GormStore
// runs the exact v11 query shapes.
//
//   - Checkin is one INSERT into sign_log; a (user_id, sign_date) primary-key
//     conflict surfaces as ErrAlreadySigned (sign_already_signed, 422) with no
//     other side effect — v11 SignInService::checkin's DuplicateException branch.
//   - SerialDays / SignedDates / Milestones / ClaimedMilestoneIDs are read-only
//     and return the same shapes as v11 info()'s queries (ascending signed
//     dates, status=1 milestones ordered sort asc then days asc, milestone ids).
//
// The points column of sign_log is owned by the separate reward slice and is
// written as its v11 default 0 here; this slice persists the row and reads the
// status shape only. The icon / description columns exist on the model (§B
// completeness) but are not exposed by the Store interface: the info()
// response fields that would surface them are the separate S11805 ⑥ wiring
// item, not part of this adapter.
package sign

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
)

// createdLayout is the created_at format for sign_log / sign_milestone_log
// (PHP date('Y-m-d H:i:s')), matching the ledger package's convention.
const createdLayout = "2006-01-02 15:04:05"

// SignLog is the GORM model for the v11 sign_log table (18-points.md §B,
// migration 20260910000009): composite primary key (user_id, sign_date).
type SignLog struct {
	UserID     int64  `gorm:"column:user_id;primaryKey;not null;comment:会员 ID -> user.id"`
	SignDate   string `gorm:"column:sign_date;type:date;primaryKey;not null;comment:签到日期"`
	Points     int64  `gorm:"column:points;not null;default:0;comment:本次获得积分"`
	SerialDays int    `gorm:"column:serial_days;not null;default:0;comment:连续签到天数"`
	CreatedAt  string `gorm:"column:created_at;type:datetime;comment:签到时间"`
}

// TableName returns the sign_log table name.
func (SignLog) TableName() string { return "sign_log" }

// SignMilestone is the GORM model for the v11 sign_milestone table
// (18-points.md §B, migration 20260910000009): primary key id, status
// 0=禁用 1=启用.
type SignMilestone struct {
	ID          int64  `gorm:"column:id;primaryKey;autoIncrement;not null;comment:里程碑 ID"`
	Name        string `gorm:"column:name;type:varchar(100);not null;default:'';comment:里程碑名称"`
	Days        int    `gorm:"column:days;not null;default:0;comment:所需连续签到天数"`
	Points      int64  `gorm:"column:points;not null;default:0;comment:奖励积分"`
	Icon        string `gorm:"column:icon;type:varchar(255);not null;default:'';comment:图标 URL"`
	Description string `gorm:"column:description;type:varchar(255);not null;default:'';comment:里程碑说明"`
	Sort        int    `gorm:"column:sort;not null;default:0;comment:排序值，越小越靠前"`
	Status      int    `gorm:"column:status;not null;default:1;comment:状态 0=禁用 1=启用"`
	CreatedAt   string `gorm:"column:created_at;type:datetime;comment:创建时间"`
	UpdatedAt   string `gorm:"column:updated_at;type:datetime;comment:更新时间"`
}

// TableName returns the sign_milestone table name.
func (SignMilestone) TableName() string { return "sign_milestone" }

// SignMilestoneLog is the GORM model for the v11 sign_milestone_log table
// (18-points.md §B, migration 20260910000009): composite primary key
// (user_id, milestone_id).
type SignMilestoneLog struct {
	UserID      int64  `gorm:"column:user_id;primaryKey;not null;comment:会员 ID -> user.id"`
	MilestoneID int64  `gorm:"column:milestone_id;primaryKey;not null;comment:里程碑 ID -> sign_milestone.id"`
	Days        int    `gorm:"column:days;not null;default:0;comment:领取时的里程碑天数快照"`
	Points      int64  `gorm:"column:points;not null;default:0;comment:实际发放积分"`
	CreatedAt   string `gorm:"column:created_at;type:datetime;comment:领取时间"`
}

// TableName returns the sign_milestone_log table name.
func (SignMilestoneLog) TableName() string { return "sign_milestone_log" }

// GormStore adapts Store to a *gorm.DB over the v11 sign_log / sign_milestone
// / sign_milestone_log tables. Checkin is the only write and is a single
// INSERT (the composite primary key is the whole unit of work); the read
// methods run v11 info()'s queries without any transaction.
type GormStore struct {
	db  *gorm.DB
	now func() time.Time
}

// NewGormStore returns a GormStore backed by db. The clock (now) is injectable
// for tests and defaults to time.Now, matching v11's date('Y-m-d H:i:s') in the
// server's local time.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db, now: time.Now}
}

// compile-time assertion that GormStore implements Store.
var _ Store = (*GormStore)(nil)

// Checkin implements Store: one INSERT into sign_log. On a (user_id,
// sign_date) primary-key conflict it returns ErrAlreadySigned without any other
// side effect (v11 DuplicateException -> sign_already_signed). The points
// column is written as the v11 default 0 — the reward slice owns the real
// value.
func (s *GormStore) Checkin(ctx context.Context, userID int64, signDate string, serialDays int) error {
	res := s.db.WithContext(ctx).Exec(
		"INSERT INTO sign_log (user_id, sign_date, points, serial_days, created_at) VALUES (?, ?, ?, ?, ?)",
		userID, signDate, 0, serialDays, s.now().Format(createdLayout),
	)
	if isUniqueViolation(res.Error) {
		return ErrAlreadySigned
	}
	return res.Error
}

// SerialDays implements Store: the stored serial_days of the user's sign_log
// row on signDate, mirroring v11's `SELECT serial_days FROM sign_log WHERE
// user_id=? AND sign_date=?`. ok is false when no such row exists.
func (s *GormStore) SerialDays(ctx context.Context, userID int64, signDate string) (int, bool, error) {
	var row SignLog
	err := s.db.WithContext(ctx).
		Model(&SignLog{}).
		Select("serial_days").
		Where("user_id = ? AND sign_date = ?", userID, signDate).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return row.SerialDays, true, nil
}

// SignedDates implements Store: the signed sign_date values for userID in
// [from, to] ascending, mirroring v11 info()'s
// `WHERE user_id=? AND sign_date BETWEEN ? AND ? ORDER BY sign_date ASC`.
// Each scanned value is normalized back to the canonical Y-m-d literal
// (normalizeSignDate): the production parseTime=true MySQL dialector scans a
// DATE column into a string as RFC3339/RFC3339Nano text, and the v11 contract
// (and the calendar consumers) require Y-m-d. It returns an empty slice (not
// nil) when nothing is signed in the window.
func (s *GormStore) SignedDates(ctx context.Context, userID int64, from, to string) ([]string, error) {
	var raw []string
	err := s.db.WithContext(ctx).
		Model(&SignLog{}).
		Where("user_id = ? AND sign_date BETWEEN ? AND ?", userID, from, to).
		Order("sign_date ASC").
		Pluck("sign_date", &raw).Error
	if err != nil {
		return nil, err
	}
	dates := make([]string, 0, len(raw))
	for _, d := range raw {
		dates = append(dates, normalizeSignDate(d))
	}
	// Re-sort the normalized values so the ascending contract holds even when
	// the driver returns a mix of Y-m-d and RFC3339 shapes whose raw
	// lexicographic order could differ from the canonical order.
	sort.Strings(dates)
	return dates, nil
}

// Milestones implements Store: the enabled milestones (status=1) in display
// order, mirroring v11 milestoneStatuses()'s
// `WHERE status=1 ORDER BY sort ASC, days ASC`. It returns an empty slice (not
// nil) when none exist.
func (s *GormStore) Milestones(ctx context.Context) ([]Milestone, error) {
	var rows []Milestone
	err := s.db.WithContext(ctx).
		Model(&SignMilestone{}).
		Select("id", "name", "days", "points").
		Where("status = ?", 1).
		Order("sort ASC, days ASC").
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []Milestone{}
	}
	return rows, nil
}

// ClaimedMilestoneIDs implements Store: the milestone ids the user has already
// claimed (their sign_milestone_log rows), ascending, mirroring v11 info()'s
// `WHERE user_id=?` column('milestone_id') read. It returns an empty slice
// (not nil) when none exist.
func (s *GormStore) ClaimedMilestoneIDs(ctx context.Context, userID int64) ([]int64, error) {
	var ids []int64
	err := s.db.WithContext(ctx).
		Model(&SignMilestoneLog{}).
		Where("user_id = ?", userID).
		Order("milestone_id ASC").
		Pluck("milestone_id", &ids).Error
	if err != nil {
		return nil, err
	}
	if ids == nil {
		ids = []int64{}
	}
	return ids, nil
}

// normalizeSignDate converts one scanned sign_log.sign_date value to the v11
// `date('Y-m-d')` literal the SignedDates contract documents. The SQLite /
// parseTime=false read returns that literal already; the production
// parseTime=true MySQL dialector scans a DATE column into a string as
// RFC3339/RFC3339Nano text (carrying the DSN loc), which is rendered back in
// its own location so the original calendar day round-trips losslessly. A
// blank or otherwise unparseable value is returned unchanged.
func normalizeSignDate(s string) string {
	if s == "" {
		return s
	}
	if _, err := time.Parse(dateLayout, s); err == nil {
		return s
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format(dateLayout)
		}
	}
	return s
}

// isUniqueViolation reports whether err is a primary-key / unique-index
// conflict. glebarez/sqlite translates SQLITE_CONSTRAINT_* to
// gorm.ErrDuplicatedKey when TranslateError is on; the string check covers the
// raw driver error and the MySQL 1062 "Duplicate entry" text.
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	s := err.Error()
	return strings.Contains(s, "UNIQUE constraint failed") ||
		strings.Contains(s, "PRIMARY KEY constraint failed") ||
		strings.Contains(s, "Duplicate entry")
}
