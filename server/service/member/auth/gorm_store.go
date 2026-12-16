package auth

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the v11 `user` table. It maps the
// columns this slice reads and writes — id/name/password/status/email for the
// lookups and the password rewrite, plus the login_ip/last_login_ip/
// login_count/login_at/last_login_at statistics columns for the login-stat
// write-back — without owning the schema. The migration layer creates the
// `user` table (uk_name unique index, idx_email, the three-state status column
// and the login-stat columns); this adapter only maps those columns.
//
// FindByName reproduces the `utf8mb4_0900_ai_ci` collation's case-insensitive
// name lookup with LOWER(name)=LOWER(?) so it behaves identically on MySQL and
// SQLite (ASCII case folding, which covers the login-name charset). The same
// LOWER()=LOWER() form is applied to the email lookup for its `_ci` collation.
// WriteMemberLoginStats is a single UPDATE whose SET assignments are written
// left-to-right (MySQL's single-table UPDATE evaluation order, and SQLite's
// simultaneous RHS evaluation agree here because the last_login_* columns only
// reference the login_* columns that are assigned later): login_count
// increments atomically in SQL so concurrent logins never lose a count, and
// last_login_* always receive the pre-update login_* values.
type GormStore struct {
	db  *gorm.DB
	now func() time.Time
}

// NewGormStore returns a GormStore backed by db. db must reach the v11 `user`
// table; the migration layer owns creating it.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db, now: time.Now}
}

var _ Store = (*GormStore)(nil)

// userRow maps the v11 `user` table columns this adapter touches
// (database/migrations/20260910000008_create_user_tables.php). status is
// tinyint unsigned (0 pending / 1 active / 2 banned); id is the unsigned
// integer primary key.
type userRow struct {
	ID       uint32 `gorm:"column:id;primaryKey"`
	Name     string `gorm:"column:name"`
	Password string `gorm:"column:password"`
	Status   uint8  `gorm:"column:status"`
	Email    string `gorm:"column:email"`
}

// TableName pins the v11 table name.
func (userRow) TableName() string { return "user" }

// toUser converts a scanned row to the auth User view.
func (r userRow) toUser() *User {
	return &User{
		ID:       r.ID,
		Name:     r.Name,
		Password: r.Password,
		Status:   r.Status,
		Email:    r.Email,
	}
}

// FindByName implements Store: the member whose name matches the
// case-insensitive `utf8mb4_0900_ai_ci` collation (LOWER(name)=LOWER(?)). A
// missing row returns (nil, nil).
func (s *GormStore) FindByName(ctx context.Context, name string) (*User, error) {
	var row userRow
	err := s.db.WithContext(ctx).Table("user").
		Where("LOWER(name) = LOWER(?)", name).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return row.toUser(), nil
}

// FindByEmail implements Store: the active member with the given email
// (matchEmail). email is not unique in v11, so the lookup filters status===1
// inside the query and picks the smallest id — the same resolution as
// UserAuthService::loginReturningUser (where('email', ...)->where('status', 1)
// ->order('id')->find()). A missing/absent match returns (nil, nil).
func (s *GormStore) FindByEmail(ctx context.Context, email string) (*User, error) {
	var row userRow
	err := s.db.WithContext(ctx).Table("user").
		Where("LOWER(email) = LOWER(?) AND status = ?", email, StatusActive).
		Order("id").
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return row.toUser(), nil
}

// FindByID implements Store: the member with the given id, unfiltered by
// status so ResolveUser can re-apply the three-state rule (a banned or pending
// member is still returned with its status). A missing row returns (nil, nil).
func (s *GormStore) FindByID(ctx context.Context, id uint32) (*User, error) {
	var row userRow
	err := s.db.WithContext(ctx).Table("user").
		Where("id = ?", id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return row.toUser(), nil
}

// RewritePassword implements Store: replace the member's password column
// (legacy v10 md5 -> bcrypt after a successful legacy login).
func (s *GormStore) RewritePassword(ctx context.Context, id uint32, hash string) error {
	return s.db.WithContext(ctx).Table("user").
		Where("id = ?", id).
		Update("password", hash).Error
}

// WriteMemberLoginStats implements Store: one atomic UPDATE that shifts the
// login statistics (v11 writeMemberLoginStats, UserAuthService.php:1217):
//
//	last_login_at  <- login_at      (the previous login)
//	last_login_ip  <- login_ip      (the previous ip)
//	login_count    <- login_count + 1
//	login_at       <- now
//	login_ip       <- ip
//
// The raw SQL preserves the left-to-right SET order the v11 single-table UPDATE
// relies on: the last_login_* columns read the pre-update login_* values, and
// login_count + 1 increments in SQL (never a read-then-write loop) so
// concurrent logins cannot lose a count. The timestamp is the v11
// date('Y-m-d H:i:s') second-precision string.
func (s *GormStore) WriteMemberLoginStats(ctx context.Context, id uint32, ip string) error {
	loginAt := s.now().Format("2006-01-02 15:04:05")
	return s.db.WithContext(ctx).Exec(
		"UPDATE user SET last_login_at = login_at, last_login_ip = login_ip, login_count = login_count + 1, login_at = ?, login_ip = ? WHERE id = ?",
		loginAt, ip, id,
	).Error
}
