package registration

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the v11 `user` table. It maps the
// columns this slice reads and writes — id/name/password/status/phone/email/
// reg_ip/created_at/updated_at — without owning the schema. The migration
// layer creates the `user` table (uk_name unique index, idx_email, idx_phone,
// the three-state status column and the reg_ip column); this adapter only maps
// those columns.
//
// Create delegates the concurrent-duplicate defence to the uk_name unique
// index: two racing registrations may both pass the "name not taken" checks
// and both attempt the insert, and the second one is rejected by the database
// (MySQL 1062 → v11 user_name_duplicate). CountRegistrationsSince backs the
// reg_num per-IP daily cap with a reg_ip + created_at >= since count.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db. db must reach the v11 `user`
// table; the migration layer owns creating it.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

var _ Store = (*GormStore)(nil)

// userRow maps the v11 `user` table columns this adapter touches
// (database/migrations/20260910000008_create_user_tables.php). status is
// tinyint unsigned (0 pending / 1 active / 2 banned); id is the unsigned
// integer primary key. created_at/updated_at are datetime columns stored as
// the second-precision "2006-01-02 15:04:05" strings this slice writes (v11
// date('Y-m-d H:i:s')).
type userRow struct {
	ID        uint32 `gorm:"column:id;primaryKey"`
	Name      string `gorm:"column:name"`
	Password  string `gorm:"column:password"`
	Status    uint8  `gorm:"column:status"`
	Phone     string `gorm:"column:phone"`
	Email     string `gorm:"column:email"`
	RegIP     string `gorm:"column:reg_ip"`
	CreatedAt string `gorm:"column:created_at"`
	UpdatedAt string `gorm:"column:updated_at"`
}

// TableName pins the v11 table name.
func (userRow) TableName() string { return "user" }

// toUser converts a scanned/inserted row to the registration User view.
func (r userRow) toUser() *User {
	return &User{
		ID:        r.ID,
		Name:      r.Name,
		Password:  r.Password,
		Status:    r.Status,
		Phone:     r.Phone,
		Email:     r.Email,
		RegIP:     r.RegIP,
		CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt,
	}
}

// Create implements Store: a single INSERT of the member row, returning it
// with its assigned id. A name collision on uk_name is mapped to
// ErrUserNameDuplicate (v11 maps the MySQL 1062 to user_name_duplicate inside
// the insert transaction). The id is omitted from the INSERT so the database
// assigns the auto-increment value, which GORM reads back.
func (s *GormStore) Create(ctx context.Context, u *User) (*User, error) {
	row := userRow{
		Name:      u.Name,
		Password:  u.Password,
		Status:    u.Status,
		Phone:     u.Phone,
		Email:     u.Email,
		RegIP:     u.RegIP,
		CreatedAt: u.CreatedAt,
		UpdatedAt: u.UpdatedAt,
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		if isUniqueNameViolation(err) {
			return nil, ErrUserNameDuplicate
		}
		return nil, err
	}
	return row.toUser(), nil
}

// CountRegistrationsSince implements Store: the number of members registered
// from ip at or after since (created_at >= since). since is compared as the
// same second-precision "2006-01-02 15:04:05" string this slice writes, which
// is lexicographically ordered and mirrors v11 date('Y-m-d 00:00:00') for the
// reg_num daily window (inclusive lower bound).
func (s *GormStore) CountRegistrationsSince(ctx context.Context, ip string, since time.Time) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Table("user").
		Where("reg_ip = ? AND created_at >= ?", ip, since.Format("2006-01-02 15:04:05")).
		Count(&n).Error
	return n, err
}

// PhoneExists implements Store: whether any member already holds phone (the
// pre-insert duplicate check; user.phone has only a non-unique index in v11).
func (s *GormStore) PhoneExists(ctx context.Context, phone string) (bool, error) {
	return s.exists(ctx, "phone = ?", phone)
}

// EmailExists implements Store: whether any member already holds email (the
// pre-insert duplicate check; user.email has only a non-unique index in v11).
func (s *GormStore) EmailExists(ctx context.Context, email string) (bool, error) {
	return s.exists(ctx, "email = ?", email)
}

// exists reports whether any `user` row satisfies the given single-column
// equality. LIMIT 1 keeps the probe cheap on large tables.
func (s *GormStore) exists(ctx context.Context, cond, v string) (bool, error) {
	var n int64
	err := s.db.WithContext(ctx).Table("user").Where(cond, v).Limit(1).Count(&n).Error
	return n > 0, err
}

// isUniqueNameViolation reports whether err is a uk_name unique-index
// violation. GORM only applies its dialector ErrDuplicatedKey translation when
// TranslateError is enabled, so both the canonical sentinel and the wire-level
// messages of the two drivers this adapter runs against are matched:
// the glebarez/modernc SQLite test driver surfaces "UNIQUE constraint failed"
// (SQLITE_CONSTRAINT_UNIQUE, 2067) and MySQL surfaces "Duplicate entry"
// (error 1062).
func isUniqueNameViolation(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "UNIQUE constraint failed") || // SQLite (glebarez/modernc)
		strings.Contains(msg, "Duplicate entry") // MySQL 1062
}
