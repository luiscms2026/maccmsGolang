// Package initialize 的默认凭据门控。
//
// 问题：GVA stock 初始化器 server/source/system/user.go 的 initUser 会在 /init
// 路径按请求 adminPassword（缺省回退 "123456"）静默创建 admin/888（含 authority
// 888）与演示账号 a303176530。这违反 F00「受控首管初始化」与「禁默认凭据」。
//
// 门控：本文件注册一个早于 source/system 全部 seed 的初始化器（order=9 <
// api=11 < … < user=15）。它在 InitializeData 阶段最先执行，只做口令强度校验
// （v11 PasswordPolicy：8-72 字节、至少一个 ASCII 字母与一个 ASCII 数字，见
// app/common/util/PasswordPolicy.php）。口令为空、缺省 "123456" 或弱口令时返回
// 错误，InitDB 直接失败（fail-closed），因此 stock initUser 永远不会用默认/空
// 凭据建出 admin/888。合法强口令则放行，stock initUser 用该口令建号——这保留
// GVA 的菜单/API/Casbin/角色/字典 seed 不受影响（避免破坏 GVA）。
//
// 受控建号本身（service/cmsadmin/bootstrap.Initialize 的幂等/并发/审计）由
// server/source/system/user.go 的 stock initUser 门控调用（默认建号路径），其
// 前置 admin_audit 表与 sys_users.username 唯一约束由
// service/schema/adminbootstrap.Migrations() 提供、schemaMigrationGate 在本门控
// 之后应用（见 schema_migration.go）。
package initialize

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
)

// initOrderAdminSeedGate 是默认凭据门控的初始化顺序：system.InitOrderSystem-1
// （=9），早于 source/system 的首个 seed（api=11）与 stock 用户 seed（user=15）。
const initOrderAdminSeedGate = system.InitOrderSystem - 1

// adminSeedGate 是受控首管初始化的第一道门：只校验口令强度，不写任何数据。
type adminSeedGate struct{}

func init() {
	system.RegisterInit(initOrderAdminSeedGate, &adminSeedGate{})
}

// InitializerName 返回唯一初始化器名（不与 source/system 任何 name 冲突）。
func (g *adminSeedGate) InitializerName() string { return "admin_seed_gate" }

// TableCreated 无表可建，恒返回 true 使 MigrateTable 在 createTables 中被跳过。
func (g *adminSeedGate) TableCreated(context.Context) bool { return true }

// DataInserted 恒返回 false：门控每次 InitDB 都必须执行，不能被“已插入”跳过。
func (g *adminSeedGate) DataInserted(context.Context) bool { return false }

// MigrateTable 不建表，仅透传上下文。
func (g *adminSeedGate) MigrateTable(ctx context.Context) (context.Context, error) {
	return ctx, nil
}

// InitializeData 从 InitDB 上下文 "adminPassword" 读取管理员口令并校验强度。
// 口令非法时返回错误，InitDB 中止（fail-closed），stock initUser 不会运行。
func (g *adminSeedGate) InitializeData(ctx context.Context) (context.Context, error) {
	ap, _ := ctx.Value("adminPassword").(string)
	if err := validateAdminPassword(ap); err != nil {
		return ctx, err
	}
	return ctx, nil
}

// validateAdminPassword 拒绝空口令与弱口令，口径对齐 v11 PasswordPolicy
// （8-72 字节、至少一个 ASCII 字母与一个 ASCII 数字）。这使 GVA stock 缺省
// "123456"（6 字节、无字母）与空口令都在 InitDB 阶段被拒，而不是静默建出默认
// 凭据账号。
func validateAdminPassword(password string) error {
	if password == "" {
		return errors.New("initialize: admin password is empty (default credentials forbidden)")
	}
	if len(password) < 8 || len(password) > 72 {
		return errors.New("initialize: admin password must be 8-72 bytes (default/weak credentials forbidden)")
	}
	var hasLetter, hasDigit bool
	for i := 0; i < len(password); i++ {
		switch c := password[i]; {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z':
			hasLetter = true
		case c >= '0' && c <= '9':
			hasDigit = true
		}
	}
	if !hasLetter || !hasDigit {
		return errors.New("initialize: admin password must contain at least one ASCII letter and one digit (weak credentials forbidden)")
	}
	return nil
}
