// Package superadmin implements the D01 "last enabled super-admin protection"
// slice on top of GVA's existing identity model. It does not introduce a second
// role table: a super-admin is exactly a GVA `sys_users` row whose primary role
// is `authority_id == 888` (the role the GVA initializer seeds as the
// super-admin owning every menu/policy) and whose `enable == 1` (GVA semantics:
// 1 = 正常, 2 = 冻结). This mirrors v11's `status=1 且 auth 含 *` predicate.
//
// The invariant matches v11 AdminManageService::assertSurvivesWithLock
// (docs/reference/domains/01-admin.md B/C 节):
//
//   - the decision and the write run inside one transaction;
//   - before the write, all enabled super-admin rows are locked with a single
//     `SELECT ... ORDER BY id FOR UPDATE` (fixed lock order prevents deadlock);
//   - after the write, "at least one enabled super-admin remains" is re-checked;
//     a violation rolls the whole transaction back.
//
// The caller that wants v11's DeadlockRetry::run wrapper may re-run the failing
// operation on a retryable deadlock error; this package only owns the single
// transaction and the protection invariant.
package superadmin

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	// SuperAdminAuthorityID is the GVA role id that owns every menu/policy and
	// is therefore the super-admin marker (v11 auth ["*"] in GVA terms).
	SuperAdminAuthorityID uint = 888

	// EnableNormal / EnableFrozen are the GVA sys_users.enable values.
	EnableNormal int = 1
	EnableFrozen int = 2
)

// Sentinel errors. ErrLastSuperAdmin carries the v11 machine code so the HTTP
// adapter can map it 1:1 to a 422 response.
var (
	ErrLastSuperAdmin = errors.New("admin_last_super_admin_protected")
	ErrUserNotFound   = errors.New("superadmin: user not found")
	ErrEmptyID        = errors.New("superadmin: empty id")
	ErrInvalidEnable  = errors.New("superadmin: invalid enable value")
	ErrInvalidRole    = errors.New("superadmin: invalid authority id")
)

// Service protects the "last enabled super-admin" invariant for GVA identity
// mutations (delete / disable / change role). Construct with New.
type Service struct {
	db *gorm.DB
}

// New builds a Service on the given GVA database handle.
func New(db *gorm.DB) *Service {
	return &Service{db: db}
}

// Count returns the number of currently enabled super-admins (enable == 1 and
// authority_id == SuperAdminAuthorityID, excluding soft-deleted rows).
func (s *Service) Count(ctx context.Context) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).
		Model(&system.SysUser{}).
		Where("enable = ? AND authority_id = ?", EnableNormal, SuperAdminAuthorityID).
		Count(&n).Error
	return n, err
}

// Delete soft-deletes a sys_users row (GVA semantics), refusing to remove the
// last enabled super-admin.
func (s *Service) Delete(ctx context.Context, id uint) error {
	if id == 0 {
		return ErrEmptyID
	}
	return s.guard(ctx, id, func(tx *gorm.DB) error {
		if err := requireExists(tx, id); err != nil {
			return err
		}
		return tx.Where("id = ?", id).Delete(&system.SysUser{}).Error
	})
}

// SetEnable sets a sys_users row's enable value (EnableNormal or EnableFrozen),
// refusing to disable the last enabled super-admin.
func (s *Service) SetEnable(ctx context.Context, id uint, enable int) error {
	if id == 0 {
		return ErrEmptyID
	}
	if enable != EnableNormal && enable != EnableFrozen {
		return ErrInvalidEnable
	}
	return s.guard(ctx, id, func(tx *gorm.DB) error {
		if err := requireExists(tx, id); err != nil {
			return err
		}
		return tx.Model(&system.SysUser{}).Where("id = ?", id).Update("enable", enable).Error
	})
}

// SetAuthority changes a sys_users row's primary role (authority_id), refusing
// to demote the last enabled super-admin.
func (s *Service) SetAuthority(ctx context.Context, id uint, authorityID uint) error {
	if id == 0 {
		return ErrEmptyID
	}
	if authorityID == 0 {
		return ErrInvalidRole
	}
	return s.guard(ctx, id, func(tx *gorm.DB) error {
		if err := requireExists(tx, id); err != nil {
			return err
		}
		return tx.Model(&system.SysUser{}).Where("id = ?", id).Update("authority_id", authorityID).Error
	})
}

// guard is the single transactional primitive shared by delete/disable/demote.
// It locks every enabled super-admin row (ordered by id), runs the write, then
// verifies the survivor invariant before commit.
func (s *Service) guard(ctx context.Context, targetID uint, fn func(tx *gorm.DB) error) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		ids, err := lockEnabledSuperAdmins(tx)
		if err != nil {
			return err
		}
		wasSuper := contains(ids, targetID)
		if err := fn(tx); err != nil {
			return err
		}
		// 目标原本不是启用超管：本次写不影响「最后超管」不变量，放行。
		if !wasSuper {
			return nil
		}
		n, err := countEnabledSuperAdmins(tx)
		if err != nil {
			return err
		}
		// 目标原本是启用超管且操作后仍存在启用超管：放行；否则保护。
		if n == 0 {
			return ErrLastSuperAdmin
		}
		return nil
	})
}

// lockEnabledSuperAdmins locks all enabled super-admin rows in id order. The
// FOR UPDATE is emitted on MySQL; the SQLite dialector strips it (SQLite has no
// row-level locking) while still serializing via its own write lock.
func lockEnabledSuperAdmins(tx *gorm.DB) ([]uint, error) {
	var ids []uint
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Model(&system.SysUser{}).
		Where("enable = ? AND authority_id = ?", EnableNormal, SuperAdminAuthorityID).
		Order("id").
		Pluck("id", &ids).Error
	return ids, err
}

func countEnabledSuperAdmins(tx *gorm.DB) (int64, error) {
	var n int64
	err := tx.Model(&system.SysUser{}).
		Where("enable = ? AND authority_id = ?", EnableNormal, SuperAdminAuthorityID).
		Count(&n).Error
	return n, err
}

// requireExists fails with ErrUserNotFound when the row is absent (or already
// soft-deleted).
func requireExists(tx *gorm.DB, id uint) error {
	var n int64
	if err := tx.Model(&system.SysUser{}).Where("id = ?", id).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return ErrUserNotFound
	}
	return nil
}

func contains(ids []uint, target uint) bool {
	for _, id := range ids {
		if id == target {
			return true
		}
	}
	return false
}
