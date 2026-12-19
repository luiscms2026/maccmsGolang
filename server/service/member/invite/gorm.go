package invite

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

// GormRepo adapts Repository to a *gorm.DB over the v11 `user` table. It maps
// exactly the columns this slice reads — id, invite_code, status, pid, pid_2 —
// and performs no writes. The schema (including the non-unique idx_invite_code
// index and the empty-string default on invite_code) is owned by the migration
// layer; this adapter only reads it.
type GormRepo struct {
	db *gorm.DB
}

// NewGormRepo returns a GormRepo backed by db.
func NewGormRepo(db *gorm.DB) *GormRepo { return &GormRepo{db: db} }

// Compile-time assertion that GormRepo satisfies Repository.
var _ Repository = (*GormRepo)(nil)

// userRow is the read shape for the v11 `user` table columns this slice
// consumes (v11 user.id/invite_code/status/pid/pid_2). It deliberately omits
// every other column (name, email, phone, points, …) — the adapter cannot
// expose a login name or contact even by accident.
type userRow struct {
	ID         uint32 `gorm:"column:id;primaryKey"`
	InviteCode string `gorm:"column:invite_code"`
	Status     uint8  `gorm:"column:status"`
	PID        uint32 `gorm:"column:pid"`
	PID2       uint32 `gorm:"column:pid_2"`
}

// TableName pins the v11 table name.
func (userRow) TableName() string { return "user" }

// toUser projects the stored row onto the slice's minimal User view.
func (r userRow) toUser() *User {
	return &User{
		ID:         r.ID,
		InviteCode: r.InviteCode,
		Status:     r.Status,
		PID:        r.PID,
		PID2:       r.PID2,
	}
}

// FindByInviteCode implements Repository. It approximates the member table's
// utf8mb4_0900_ai_ci collation for the ASCII invite-code alphabet by comparing
// LOWER(invite_code) = LOWER(?) — case-insensitive for A-Z, which is what the
// generated code alphabet needs. Accent folding and ignorable-character
// equivalences are deliberately not reproduced here: the service re-checks the
// returned row byte-for-byte via CodeMatches, which is the security gate for
// those edges (issue #1100). invite_code has no unique constraint, so the
// lookup takes a single row; members whose codes fold equal under the
// collation resolve to whichever row the database returns first, matching
// v11's User::where(...)->find().
func (g *GormRepo) FindByInviteCode(ctx context.Context, code string) (*User, error) {
	var row userRow
	err := g.db.WithContext(ctx).
		Where("LOWER(invite_code) = LOWER(?)", code).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return row.toUser(), nil
}

// FindByID implements Repository by primary key.
func (g *GormRepo) FindByID(ctx context.Context, id uint32) (*User, error) {
	var row userRow
	err := g.db.WithContext(ctx).
		Where("id = ?", id).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return row.toUser(), nil
}
