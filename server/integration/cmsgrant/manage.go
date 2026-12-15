// Package cmsgrant is the D01 integration slice that composes the two
// protection primitives already implemented in the service layer — the
// permission-grant subset rules (service/cmsadmin/permissions) and the
// last-enabled-super-admin guard (service/cmsadmin/superadmin) — into the
// single mutation flow a v11 admin-CRUD handler performs (01-admin.md A6/G3/G4
// 硬要求 1/3/4/5). It owns only the orchestration: the v11 check order and the
// permission-source resolution. No rule is re-modeled here; the invariants
// themselves stay in those two packages.
//
// GVA mapping (per 01-admin.md H, the accepted decision): a super-admin is a
// sys_users row with enable == 1 and authority_id == 888; a role's permission
// set is its Casbin `(path, method)` policies; the v11 `*` marker is the
// permissions.Wildcard action. The resolver below bridges a role id to that
// role's permission set.
//
// Scope / 待联调 (pending wiring):
//
//   - This slice is service-level only. The HTTP routes, JWT admin-auth
//     middleware and the admin-CRUD handler that would call it are not mounted
//     yet, so no HTTP-level TestD01 acceptance runs here — only isolated
//     synthetic SQLite integration tests.
//   - ChangeAuth enforces the three authorization rejections (target-subset →
//     self-change → grant-subset) but does not persist a successful grant nor
//     apply the demotion guard: both need role resolution / Casbin writes that
//     belong to the wiring phase. The demotion guard itself is available today
//     as SetAuthority (a thin composition over superadmin.SetAuthority).
//   - v11's delete-self rule (admin_delete_self_forbidden) is a separate
//     concern from the grant-subset and last-super-admin protections and is
//     intentionally out of scope for this slice.
package cmsgrant

import (
	"context"
	"errors"
	"fmt"

	"github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/superadmin"
	"gorm.io/gorm"
)

// Resolver maps a role id (sys_users.authority_id) to that role's Casbin
// permission set. Production wiring implements it over
// system.CasbinServiceApp.GetPolicyPathByAuthorityId; the integration tests
// back it with the real casbin_rule table.
type Resolver interface {
	SetOf(ctx context.Context, roleID uint) (*permissions.Set, error)
}

// Manage is the D01 admin-CRUD orchestration slice.
type Manage struct {
	db      *gorm.DB
	cat     *permissions.Catalog
	resolve Resolver
	super   *superadmin.Service
	perms   permissions.Service
}

// New builds a Manage on the GVA database handle. catalog is the permission
// point registry used to expand point names into Casbin actions
// (permissions.DefaultCatalog in production); resolve maps role ids to their
// permission sets.
func New(db *gorm.DB, catalog *permissions.Catalog, resolve Resolver) *Manage {
	return &Manage{
		db:      db,
		cat:     catalog,
		resolve: resolve,
		super:   superadmin.New(db),
	}
}

// CountEnabledSuperAdmins returns the number of currently enabled super-admins
// (enable == 1 and authority_id == superadmin.SuperAdminAuthorityID).
func (m *Manage) CountEnabledSuperAdmins(ctx context.Context) (int64, error) {
	return m.super.Count(ctx)
}

// Create enforces v11 硬要求 4 on the POST /admin/admins path: the granted
// points must be a subset of the actor's own points
// (admin_auth_grant_exceeds_self). There is no target and no last-super-admin
// concern on creation.
func (m *Manage) Create(ctx context.Context, actorID uint, points []string) error {
	granted, err := m.resolveGrant(points)
	if err != nil {
		return err
	}
	actorSet, err := m.actorSet(ctx, actorID)
	if err != nil {
		return err
	}
	return m.perms.ValidateGrant(actorSet, granted)
}

// ChangeAuth enforces the v11 PUT /admin/admins/{id} auth path in order:
// 硬要求 5 (admin_target_exceeds_self) → 硬要求 3 (admin_self_auth_forbidden)
// → 硬要求 4 (admin_auth_grant_exceeds_self). The demotion guard and the
// persistence of a successful grant are out of scope here (待联调); the guard
// is available through SetAuthority once a granted point set has been resolved
// to a role id.
func (m *Manage) ChangeAuth(ctx context.Context, actorID, targetID uint, points []string) error {
	if err := m.targetWithinSelf(ctx, actorID, targetID); err != nil {
		return err
	}
	if err := m.perms.ValidateSelfChange(actorID, targetID); err != nil {
		return err
	}
	granted, err := m.resolveGrant(points)
	if err != nil {
		return err
	}
	actorSet, err := m.actorSet(ctx, actorID)
	if err != nil {
		return err
	}
	return m.perms.ValidateGrant(actorSet, granted)
}

// Delete enforces v11 DELETE /admin/admins/{id}: 硬要求 5
// (admin_target_exceeds_self) then the last-enabled-super-admin guard
// (硬要求 1, admin_last_super_admin_protected) inside one transaction.
func (m *Manage) Delete(ctx context.Context, actorID, targetID uint) error {
	if err := m.targetWithinSelf(ctx, actorID, targetID); err != nil {
		return err
	}
	return m.super.Delete(ctx, targetID)
}

// SetEnable enforces v11 PUT /admin/admins/{id}/status: 硬要求 5
// (admin_target_exceeds_self) then the last-enabled-super-admin guard
// (硬要求 1).
func (m *Manage) SetEnable(ctx context.Context, actorID, targetID uint, enable int) error {
	if err := m.targetWithinSelf(ctx, actorID, targetID); err != nil {
		return err
	}
	return m.super.SetEnable(ctx, targetID, enable)
}

// SetAuthority enforces the v11 "改 auth 导致降级" guard path in GVA terms:
// reassigning the target's primary role (sys_users.authority_id). It composes
// 硬要求 5 (admin_target_exceeds_self) with superadmin's last-super guard. A
// wiring layer that has resolved a granted point set to a role id calls this
// for the demotion write; the point-level grant rules are ChangeAuth's job.
func (m *Manage) SetAuthority(ctx context.Context, actorID, targetID uint, authorityID uint) error {
	if err := m.targetWithinSelf(ctx, actorID, targetID); err != nil {
		return err
	}
	return m.super.SetAuthority(ctx, targetID, authorityID)
}

// resolveGrant expands v11-style auth entries (point names) into a permission
// set. The literal "*" is the super-admin marker and expands to the Wildcard
// action; any other entry must be a known catalog point (unknown points are
// rejected, mirroring v11 assertAuth + decodeAuth).
func (m *Manage) resolveGrant(points []string) (*permissions.Set, error) {
	set := permissions.NewSet()
	for _, p := range points {
		if p == "*" {
			set.Add(permissions.Wildcard)
			continue
		}
		pt, ok := m.cat.Point(p)
		if !ok {
			return nil, fmt.Errorf("%w: %q", permissions.ErrUnknownPoint, p)
		}
		for _, a := range pt.Actions {
			set.Add(a)
		}
	}
	return set, nil
}

// user loads the identity columns the orchestration needs (id, enable,
// authority_id), mapping a missing row to superadmin.ErrUserNotFound.
func (m *Manage) user(ctx context.Context, id uint) (*system.SysUser, error) {
	var u system.SysUser
	if err := m.db.WithContext(ctx).Select("id", "enable", "authority_id").
		Where("id = ?", id).First(&u).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, superadmin.ErrUserNotFound
		}
		return nil, err
	}
	return &u, nil
}

// actorSet resolves the actor's permission set from their primary role.
func (m *Manage) actorSet(ctx context.Context, actorID uint) (*permissions.Set, error) {
	actor, err := m.user(ctx, actorID)
	if err != nil {
		return nil, err
	}
	return m.resolve.SetOf(ctx, actor.AuthorityId)
}

// targetWithinSelf enforces v11 硬要求 5 (admin_target_exceeds_self): the
// target's current permission set must not exceed the actor's. Matching v11
// assertTargetWithinSelf, a target that is the actor themselves is skipped; an
// actor holding the wildcard authorizes any target.
func (m *Manage) targetWithinSelf(ctx context.Context, actorID, targetID uint) error {
	if actorID == targetID {
		return nil
	}
	actor, err := m.user(ctx, actorID)
	if err != nil {
		return err
	}
	target, err := m.user(ctx, targetID)
	if err != nil {
		return err
	}
	actorSet, err := m.resolve.SetOf(ctx, actor.AuthorityId)
	if err != nil {
		return err
	}
	targetSet, err := m.resolve.SetOf(ctx, target.AuthorityId)
	if err != nil {
		return err
	}
	return m.perms.ValidateTarget(actorSet, targetSet)
}
