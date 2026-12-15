// Package cmsusers is the D01 integration slice for the admin-account
// "disable" (停用) flow and the "last enabled super-admin" (末位超管) guard. It
// composes the two already-implemented service primitives —
//
//   - service/cmsadmin/superadmin: the last-enabled-super-admin protection
//     (delete / disable / demote all run inside one transaction and refuse to
//     remove the last enabled super-admin, 01-admin.md A6 硬要求 1 / G3);
//   - service/cmsadmin/identity: the disable-identity gate — CheckEnabled
//     re-reads sys_users.enable on every request so a disabled admin's old
//     token is refused immediately without proactively revoking it
//     (01-admin.md C「禁用不需主动失效 token」).
//
// into a single reusable user-management entry point a v11 admin-CRUD handler
// (or the wiring phase) can call. No rule is re-modeled here: the invariants
// stay in those two packages; this slice only owns the composition. The
// permission-subset / target-subset authorization order that precedes the
// guard belongs to the cmsgrant slice and is intentionally not duplicated
// here.
//
// 待联调 (pending wiring):
//
//   - real JWT login issuance must call RecordIssuedToken, and the admin-auth
//     middleware must call CheckEnabled per request — the wiring phase's job;
//   - the reverse index / revocation cache are the in-memory single-process
//     stand-ins (identity.MapIndex / MapCache); production should use a Redis
//     Set auth:admin:idx:<id> (v11);
//   - the HTTP/controller mapping of superadmin.ErrLastSuperAdmin to
//     422 admin_last_super_admin_protected is also pending.
package cmsusers

import (
	"context"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/identity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/superadmin"
	"gorm.io/gorm"
)

// Users is the D01 admin-account orchestration slice: it composes the
// last-super-admin guard (superadmin.Service) and the disable-identity gate
// (identity.Service) behind the operations a user-management handler performs.
type Users struct {
	super *superadmin.Service
	ident *identity.Service
}

// New builds a Users slice on the GVA database handle. index and cache are the
// token reverse-index and revocation-cache the identity gate uses (production
// wiring supplies Redis-backed implementations; tests supply the in-memory
// stand-ins).
func New(db *gorm.DB, index identity.TokenIndex, cache identity.RevocationCache) *Users {
	return &Users{
		super: superadmin.New(db),
		ident: identity.New(db, index, cache),
	}
}

// Disable freezes an admin account (sys_users.enable = 2), refusing to disable
// the last enabled super-admin (01-admin A6 硬要求 1).
func (u *Users) Disable(ctx context.Context, id uint) error {
	return u.super.SetEnable(ctx, id, superadmin.EnableFrozen)
}

// Delete soft-deletes an admin account, refusing to remove the last enabled
// super-admin (01-admin A6 硬要求 1).
func (u *Users) Delete(ctx context.Context, id uint) error {
	return u.super.Delete(ctx, id)
}

// Demote reassigns an admin's primary role (authority_id), refusing to demote
// the last enabled super-admin (01-admin A6 硬要求 1, the "改 auth 导致降级"
// path).
func (u *Users) Demote(ctx context.Context, id uint, authorityID uint) error {
	return u.super.SetAuthority(ctx, id, authorityID)
}

// CheckEnabled is the identity gate the admin-auth middleware runs on every
// request: it re-reads sys_users.enable and refuses a disabled admin
// (identity.ErrAdminDisabled) without proactively revoking their tokens
// (01-admin C).
func (u *Users) CheckEnabled(ctx context.Context, id uint) error {
	return u.ident.CheckEnabled(ctx, id)
}

// RecordIssuedToken registers a freshly issued token after a successful login,
// so a later password change can invalidate it (01-admin D reverse index).
func (u *Users) RecordIssuedToken(ctx context.Context, userID uint, token string, ttl time.Duration) error {
	return u.ident.RecordIssuedToken(ctx, userID, token, ttl)
}

// IsTokenRevoked reports whether a token has been revoked (cache then DB).
func (u *Users) IsTokenRevoked(ctx context.Context, token string) (bool, error) {
	return u.ident.IsTokenRevoked(ctx, token)
}

// ChangePassword verifies the old password, stores the new one, and invalidates
// every token the admin currently has issued (01-admin A4/D
// invalidateAllTokens). The old-token blacklist write and the password update
// happen in the same transaction inside identity.Service, so a failure cannot
// leave "password changed but old token still valid" half-states.
func (u *Users) ChangePassword(ctx context.Context, id uint, oldPwd, newPwd string) error {
	return u.ident.ChangePassword(ctx, id, oldPwd, newPwd)
}

// CountEnabledSuperAdmins returns the number of currently enabled super-admins
// (enable == 1 and authority_id == superadmin.SuperAdminAuthorityID).
func (u *Users) CountEnabledSuperAdmins(ctx context.Context) (int64, error) {
	return u.super.Count(ctx)
}
