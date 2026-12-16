package system

import (
	"context"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	sysModel "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/bootstrap"
	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/google/uuid"
	"github.com/pkg/errors"
	"gorm.io/gorm"
)

const initOrderUser = initOrderAuthority + 1

type initUser struct{}

// auto run
func init() {
	system.RegisterInit(initOrderUser, &initUser{})
}

func (i *initUser) MigrateTable(ctx context.Context) (context.Context, error) {
	db, ok := ctx.Value("db").(*gorm.DB)
	if !ok {
		return ctx, system.ErrMissingDBContext
	}
	return ctx, db.AutoMigrate(&sysModel.SysUser{})
}

func (i *initUser) TableCreated(ctx context.Context) bool {
	db, ok := ctx.Value("db").(*gorm.DB)
	if !ok {
		return false
	}
	return db.Migrator().HasTable(&sysModel.SysUser{})
}

func (i *initUser) InitializerName() string {
	return sysModel.SysUser{}.TableName()
}

// InitializeData 是「默认建号路径」门控后的用户 seed：
//
//   - 超管（authority 888）不再由 stock db.Create 静默建号，改走受控首管
//     bootstrap.Initialize（幂等/并发 backstop/审计），其前置 admin_audit 表与
//     sys_users.username 唯一约束已由 initialize/schema_migration.go 的
//     schemaMigrationGate（order=10）在本 seed 之前应用。
//   - 演示账号 a303176530（authority 9528，非超管）保留 GVA 原行为。
//   - 菜单/API/Casbin/角色/字典 seed 由同包其它 initializer 提供，不受影响。
//
// 口令为空时 fail-closed（initialize/admin_seed_gate.go 的 order=9 门控已先校验
// 强度，此处防御性拒绝），绝不回退到 GVA stock 默认 "123456"。
func (i *initUser) InitializeData(ctx context.Context) (next context.Context, err error) {
	db, ok := ctx.Value("db").(*gorm.DB)
	if !ok {
		return ctx, system.ErrMissingDBContext
	}

	ap := ctx.Value("adminPassword")
	apStr, ok := ap.(string)
	if !ok || apStr == "" {
		return ctx, errors.New("initialize: admin password missing (default credentials forbidden)")
	}

	// 受控首管建号。
	adminPasswordHash := utils.BcryptHash(apStr)
	bsvc := bootstrap.New(db)
	res, err := bsvc.Initialize(ctx, bootstrap.Input{
		Username:     "admin",
		PasswordHash: adminPasswordHash,
		NickName:     "Mr.奇淼",
		HeaderImg:    "https://qmplusimg.henrongyi.top/gva_header.jpg",
		Phone:        "17611111111",
		Email:        "333333333@qq.com",
	})
	if err != nil {
		return ctx, errors.Wrap(err, "受控首管初始化失败")
	}

	// bootstrap 的受控 INSERT 对 GVA 字段集无依赖，不写 uuid（v11 admin 表无该
	// 列）；GVA 的 /user/getUserInfo 按 uuid 查询，因此补写一个 uuid 保持既有
	// 行为。幂等：仅当 uuid 为空时回填（重复初始化时 Created=false 且 uuid 已在
	// 首次回填，此处 no-op）。
	if err = db.Model(&sysModel.SysUser{}).
		Where("id = ? AND uuid IS NULL", res.AdminID).
		Update("uuid", uuid.New()).Error; err != nil {
		return ctx, errors.Wrap(err, "补写受控首管 uuid 失败")
	}

	// 超管角色（authority 888）授 v11 auth ["*"] 通配（casbin_rule "*","*"）：
	// D01 点级权限链（permissions.Set.IsWildcard）据此识别受控首管，否则超管的
	// 权限集合不含任何业务 action，三组管理口会被 403 拒绝。幂等（只插一次）。
	if err = grantSuperAdminWildcard(db); err != nil {
		return ctx, errors.Wrap(err, "授受控首管超管通配失败")
	}

	// 演示账号（非超管）保留 GVA 原行为。幂等：已存在则跳过（避免重放重复建号），
	// 首次才建号并关联首个角色。
	demoUser := sysModel.SysUser{
		UUID:        uuid.New(),
		Username:    "a303176530",
		Password:    utils.BcryptHash(apStr),
		NickName:    "用户1",
		HeaderImg:   "https://qmplusimg.henrongyi.top/1572075907logo.png",
		AuthorityId: 9528,
		Phone:       "17611111111",
		Email:       "333333333@qq.com",
	}
	var demoCount int64
	if err = db.Model(&sysModel.SysUser{}).Where("username = ?", "a303176530").Count(&demoCount).Error; err != nil {
		return ctx, errors.Wrap(err, "查询演示账号失败")
	}
	if demoCount == 0 {
		if err = db.Create(&demoUser).Error; err != nil {
			return ctx, errors.Wrap(err, sysModel.SysUser{}.TableName()+"表数据初始化失败!")
		}
	}

	// 权限关联：超管关联全部角色，演示账号关联首个角色（保留 GVA 原行为）。
	// Replace 幂等（同集合重放无净变化）；演示账号仅在首次建号时关联。
	authorityEntities, ok := ctx.Value(new(initAuthority).InitializerName()).([]sysModel.SysAuthority)
	if !ok {
		return ctx, errors.Wrap(system.ErrMissingDependentContext, "创建 [用户-权限] 关联失败, 未找到权限表初始化数据")
	}
	if err = db.Model(&sysModel.SysUser{GVA_MODEL: global.GVA_MODEL{ID: res.AdminID}}).Association("Authorities").Replace(authorityEntities); err != nil {
		return ctx, err
	}
	if demoCount == 0 {
		if err = db.Model(&demoUser).Association("Authorities").Replace(authorityEntities[:1]); err != nil {
			return ctx, err
		}
	}

	entities := []sysModel.SysUser{demoUser}
	next = context.WithValue(ctx, i.InitializerName(), entities)
	return next, nil
}

func (i *initUser) DataInserted(ctx context.Context) bool {
	db, ok := ctx.Value("db").(*gorm.DB)
	if !ok {
		return false
	}
	var record sysModel.SysUser
	if errors.Is(db.Where("username = ?", "a303176530").
		Preload("Authorities").First(&record).Error, gorm.ErrRecordNotFound) { // 判断是否存在数据
		return false
	}
	return len(record.Authorities) > 0 && record.Authorities[0].AuthorityId == 888
}

// grantSuperAdminWildcard ensures the super-admin role (authority 888) holds the
// v11 auth ["*"] marker as the casbin_rule wildcard ("*","*"). The D01 point
// chain (permissions.Set.IsWildcard) reads this row to recognize the controlled
// first super-admin; without it the super-admin's permission set contains no
// business action and every /admin route is refused 403. Idempotent: it inserts
// exactly once and is a no-op on replay.
func grantSuperAdminWildcard(db *gorm.DB) error {
	const ptype = "p"
	sub := strconv.FormatUint(uint64(bootstrap.SuperAdminAuthorityID), 10)
	const obj, act = "*", "*"

	var n int64
	if err := db.Table("casbin_rule").
		Where("ptype = ? AND v0 = ? AND v1 = ? AND v2 = ?", ptype, sub, obj, act).
		Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	return db.Exec(
		`INSERT INTO casbin_rule (ptype, v0, v1, v2) VALUES (?, ?, ?, ?)`,
		ptype, sub, obj, act,
	).Error
}
