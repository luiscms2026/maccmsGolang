// Package schedules wires the D16 scheduled-task manual-trigger slice
// (16-jobs.md A 核心功能; reference/raw/routes.tsv 393-396) onto the
// gin-vue-admin router with the real D01 permission chain, exactly as
// router/cmsadmin wires the admin/config routes.
//
// The identity half of the chain is GVA's middleware.JWTAuth (applied by the
// caller's private group) plus a per-request identity gate that re-reads
// sys_users.enable via cmsusers.Users.CheckEnabled (01-admin.md C「禁用不需
// 主动失效 token，每次现查」). The permission half is the D16 point model
// (schedule.read / schedule.run / schedule.toggle): each handler resolves the
// actor's permission set from the real GVA Casbin storage (the casbin_rule
// table) and checks the required point before touching the schedule service,
// so an unauthorized request is denied with 403 and the trigger is never
// executed — no schedule_run row is written and no schedule.run job is
// enqueued (错误角色无副作用).
//
// GVA's path-based middleware.CasbinHandler uses keyMatch2 without expanding
// the D01 super-admin wildcard ("*","*") and does not express the coarse
// point→route mapping for POST /admin/schedules/:key/run, so the schedule
// routes are gated by this resolver chain rather than by CasbinHandler. The
// permission set is still read from the same casbin_rule rows CasbinHandler
// would enforce, so the authorization judgment never diverges from the real
// enforcer.
package schedules

// RouterGroup is the D16 schedule router group. The integrator registers it
// into router.RouterGroupApp (alongside System/Example/cmsadmin) and mounts it
// from initialize.initBizRouter under the JWTAuth-protected private group.
type RouterGroup struct {
	ScheduleRouter
}
