// Package t16 is the D08 「邀请关系合法性」 cross-package integration slice.
// It wires the read-only invite service (service/member/invite) to real GORM
// persistence over a synthetic `user` table, exercising exactly the
// integrator wiring the wave5 slice left as 待联调:
//
//   - a GORM Repository adapter maps `user` rows onto invite.User (id,
//     invite_code, status, pid, pid_2) and resolves invite codes with a
//     case-insensitive equality that approximates utf8mb4_0900_ai_ci for the
//     ASCII invite-code alphabet;
//   - the pure service then applies the final byte-level gate (CodeMatches)
//     and the status===1 inviter rule on top of that lookup, and its
//     BuildPidChain output feeds the pid/pid_2/pid_3 columns a registration
//     owner would write.
//
// No invite rule is re-modeled here: the invariants stay in
// service/member/invite; this package only proves the GORM wiring round-trips
// them against a real database handle. The slice is read-only — the service
// performs no writes, and the only INSERTs in this package are test fixtures
// simulating the registration owner's row write.
package t16

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/invite"
	"gorm.io/gorm"
)

// memberRow is the minimal `user`-table projection this slice reads (and the
// registration side writes). It models only the columns the invite
// relationship touches; the full user table (password, points, login stats,
// etc.) is out of scope. The pk/pid/pid_2/pid_3 columns are integer unsigned
// in v11; invite_count and the rest of the table belong to other slices.
type memberRow struct {
	ID         uint32 `gorm:"column:id;primaryKey"`
	InviteCode string `gorm:"column:invite_code"`
	Status     uint8  `gorm:"column:status"`
	PID        uint32 `gorm:"column:pid"`
	PID2       uint32 `gorm:"column:pid_2"`
	PID3       uint32 `gorm:"column:pid_3"`
}

// TableName pins the table to v11's member table name.
func (memberRow) TableName() string { return "user" }

// GormRepo is the GORM persistence adapter for the invite slice. It is
// read-only (two SELECT methods), mirroring what the production adapter will
// do over the real `user` table (invite_code non-unique index idx_invite_code,
// primary key id).
type GormRepo struct {
	db *gorm.DB
}

// NewGormRepo builds a GormRepo on the given database handle.
func NewGormRepo(db *gorm.DB) *GormRepo { return &GormRepo{db: db} }

// FindByInviteCode implements invite.Repository. The service passes the
// already-normalized (uppercased, trimmed) code; the adapter matches it
// case-insensitively with COLLATE NOCASE (ASCII fold), approximating the
// member table's utf8mb4_0900_ai_ci for the ASCII alphabet the codes are
// generated from. It returns the stored row verbatim so the service's
// CodeMatches can perform the exact byte gate; accent folding and ignorable
// characters belong to the production MySQL adapter, not this SQLite fixture.
func (r *GormRepo) FindByInviteCode(ctx context.Context, code string) (*invite.User, error) {
	var row memberRow
	err := r.db.WithContext(ctx).
		Where("invite_code COLLATE NOCASE = ?", code).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return toInviteUser(row), nil
}

// FindByID implements invite.Repository over the primary key.
func (r *GormRepo) FindByID(ctx context.Context, id uint32) (*invite.User, error) {
	var row memberRow
	err := r.db.WithContext(ctx).
		Where("id = ?", id).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return toInviteUser(row), nil
}

// toInviteUser maps a stored member row onto the slice's minimal User view.
// PID3 is intentionally dropped: the invite slice only consumes id, code,
// status, pid and pid_2 (the chain builder derives pid_3 from pid_2).
func toInviteUser(row memberRow) *invite.User {
	return &invite.User{
		ID:         row.ID,
		InviteCode: row.InviteCode,
		Status:     row.Status,
		PID:        row.PID,
		PID2:       row.PID2,
	}
}
