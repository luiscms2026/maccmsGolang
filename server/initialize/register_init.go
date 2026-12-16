// register_init.go 负责把 GVA 的初始化数据源注册进 InitDB 流程。
//
// 保留 source/system 的 blank import 是「避免破坏 GVA」分支：它注册 sys_* 的
// 菜单/API/Casbin/角色/字典建表与 seed（initApi/initCasbin/initAuthority/
// initMenu/initMenuAuthority/initDict/initDictDetail/initExcelTemplate），
// GVA 后台（角色、菜单、Casbin 策略、字典）依赖这些数据，移除会令 /init 后
// 后台不可用。
//
// 受控首管初始化（F00「首管初始化边界」，T21）：stock initUser
// （server/source/system/user.go）已被门控，不再直接 db.Create 出 admin/888，
// 而是调用 service/cmsadmin/bootstrap.Initialize（幂等/并发 backstop/审计）。
// 该路径的前置由本包补齐：
//
//   - admin_seed_gate.go（order=9）：禁默认凭据门控，口令为空/"123456"/弱口令时
//     InitDB fail-closed 中止，stock initUser 不再能用默认凭据静默建 admin/888。
//   - schema_migration.go（order=10）：应用版本化迁移，在 initUser（order=15）
//     之前建好 admin_audit 表与 sys_users.username 唯一约束（
//     service/schema/adminbootstrap.Migrations()），否则 bootstrap.Initialize
//     事务回滚。
//   - stock initUser 本体（server/source/system/user.go）门控默认建号路径：超管
//     走 bootstrap.Initialize，保留演示账号与菜单/API/Casbin/角色/字典 seed。
package initialize

import (
	_ "github.com/flipped-aurora/gin-vue-admin/server/source/example"
	_ "github.com/flipped-aurora/gin-vue-admin/server/source/system"
)

func init() {
	// do nothing,only import source package so that inits can be registered
}
