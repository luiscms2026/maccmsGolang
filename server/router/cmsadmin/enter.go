// Package cmsadmin wires the D01 管理员 (admin-account) and 设置 (configuration)
// routes onto the gin-vue-admin router with the real D01 permission chain.
//
// The identity half of the chain is GVA's middleware.JWTAuth: the caller mounts
// these routers under the already-protected private group, so an unauthenticated
// request is rejected with 401 before any handler runs. The permission half is
// the D01 point model (admin.read/admin.update/admin.delete and
// config.read/config.update/config_scope.<scope>): each handler resolves the
// actor's permission set from the real GVA Casbin storage (the casbin_rule
// table) and checks the required point before reading the target row/scope. A
// request without the required point is therefore denied with 403 and the
// target is never read.
//
// This point-based check is the D01-faithful permission (docs/reference/domains/
// 01-admin.md §A6/A8, v11 AdminPermission.php): GVA's path-based
// middleware.CasbinHandler uses keyMatch2 without expanding the D01 super-admin
// wildcard ("*","*") and does not express the coarse point->route mapping for
// POST /admin/admins and /password /status, so the /admin routes must be gated
// by this resolver chain rather than by CasbinHandler. The permission set is
// still read from the same casbin_rule rows CasbinHandler would enforce.
package cmsadmin

// RouterGroup is the D01 router group. The integrator registers it into
// router.RouterGroupApp (alongside System/Example) and mounts it from
// initialize.initBizRouter under the JWTAuth-protected private group.
type RouterGroup struct {
	AdminRouter
	ConfigRouter
}
