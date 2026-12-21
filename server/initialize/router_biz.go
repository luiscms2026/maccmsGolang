// Package initialize 的业务路由接线。
//
// initBizRouter 负责把第九轮已合入的 D01/D16/D17 真实 HTTP 适配器装配到
// gin-vue-admin 的 JWTAuth-only 业务路由组（由本文件从 engine 派生，同
// privateGroup 前缀但**不挂** CasbinHandler）上。业务适配器自带点级权限链
// （每请求现查 casbin_rule + D01 超管 wildcard "*","*"），不能再用 GVA 的
// CasbinHandler（path+method 精确匹配，不识别超管通配），否则真实启动后超管
// 访问三组管理口会被全部拒绝。
//
//   - 管理员账号 CRUD：router/cmsadmin.AdminRouter（真实 identity+permission
//     链：JWT claims + casbin_rule + cmsgrant.Manage + cmsusers.Users）；
//   - 受保护定时任务：router/schedules.ScheduleRouter（真实 D01 权限链 +
//     GORM 版 schedule 服务，每请求现查 sys_users.enable）；
//   - 开放应用凭据：api/v1/openapp.OpenAppApi（真实 credentials 服务 +
//     GORM Store + AES-GCM 受保护存储 + casbin 权限链）。
//
// 内部页面端点（POST /internal/v1/pages/resolve 与 /internal/v1/pages/cache）
// **绝不**在此注册：它们属于独立监听器（core/server.go + router/internalpage），
// 不在公共/后台 Gin 引擎上暴露（见 internal-page-contract.md 与
// core/internal_page_test.go）。本文件也不注册 /admin/config（设置）路由：
// 它依赖 config 表 Store 适配器（wave10 T19，未派发），缺前置不把
// MemoryStore 占位冒充生产。
package initialize

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"

	actorsapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/actors"
	artsapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/arts"
	openappapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/openapp"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/integration/cmsusers"
	"github.com/flipped-aurora/gin-vue-admin/server/middleware"
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	"github.com/flipped-aurora/gin-vue-admin/server/router"
	routercmsadmin "github.com/flipped-aurora/gin-vue-admin/server/router/cmsadmin"
	routerschedule "github.com/flipped-aurora/gin-vue-admin/server/router/schedules"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/identity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/schedule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapp/credentials"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachegate"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachestore"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// holder 保留 router.RouterGroupApp 引用，供 GVA 自动代码生成的 AST 注入
// （utils/ast PackageInitializeRouter，读写本文件的 initBizRouter）使用；请勿删除。
func holder(routers ...*gin.RouterGroup) {
	_ = routers
	_ = router.RouterGroupApp
}

// OpenAppAESKeyEnv 是 open_app 凭据受保护存储（AES-256-GCM）密钥的环境变量名。
// 值为 16/24/32 字节的十六进制编码（32 字节 = 64 个 hex 字符）。密钥属于
// deployment-managed 受保护材料（ai-development-spec §4），不硬编码、不提交。
// 未配置时 open-app 管理面 fail-closed（不挂载）；配置了但非法则 fail-closed 并
// 记 error 日志（缺依赖安全失败，不用占位密钥冒充生产）。
const OpenAppAESKeyEnv = "OPENAPP_AES_KEY"

// errNoBizIdentity 表示请求未携带管理员身份（JWTAuth 未运行或未写入 claims）。
// openapp 适配器把 Resolve 错误映射为 401，因此误装配会 fail-closed 而不是落到
// 目标读取。
var errNoBizIdentity = errors.New("initialize: no admin identity in request")

// bizCasbinSource 从真实 GVA Casbin 存储（casbin_rule 表，v0=角色 id、v1=path、
// v2=method）读取角色权限集合。permissions.FromCasbinInfos 保留 D01 超管通配
// ("*","*")，因此超管的集合 IsWildcard()==true。
type bizCasbinSource struct{ db *gorm.DB }

// SetOf 把角色 id 解析为 Casbin 权限集合。
func (s bizCasbinSource) SetOf(ctx context.Context, roleID uint) (*permissions.Set, error) {
	type row struct {
		V1 string
		V2 string
	}
	var rows []row
	if err := s.db.WithContext(ctx).Table("casbin_rule").
		Select("v1, v2").
		Where("ptype = ? AND v0 = ?", "p", strconv.FormatUint(uint64(roleID), 10)).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	infos := make([]request.CasbinInfo, 0, len(rows))
	for _, r := range rows {
		infos = append(infos, request.CasbinInfo{Path: r.V1, Method: r.V2})
	}
	return permissions.FromCasbinInfos(infos), nil
}

// bizClaimsActor 实现 openappapi.ActorResolver，使用真实 D01 身份链：actor id 与
// 角色来自 middleware.JWTAuth 写入的 JWT claims（utils.GetUserID /
// utils.GetUserAuthorityId），权限集合从真实 casbin_rule 读取。无 claims 的请求
// 解析为 id 0，fail-closed 拒绝。
type bizClaimsActor struct{ src bizCasbinSource }

// Resolve 实现 openappapi.ActorResolver。
func (a bizClaimsActor) Resolve(c *gin.Context) (uint, *permissions.Set, error) {
	id := utils.GetUserID(c)
	if id == 0 {
		return 0, nil, errNoBizIdentity
	}
	set, err := a.src.SetOf(c.Request.Context(), utils.GetUserAuthorityId(c))
	if err != nil {
		return 0, nil, err
	}
	return id, set, nil
}

// initBizRouter 装配真实业务路由。签名保留 privateGroup/publicGroup 两个
// *gin.RouterGroup 形参（GVA 自动代码生成 AST 注入依赖这两个标识符），并额外
// 接收 engine 用于数据库就绪后回同步全局路由表。
func initBizRouter(privateGroup, publicGroup *gin.RouterGroup, engine *gin.Engine) {
	holder(publicGroup, privateGroup)

	mount := func() {
		// 业务路由组：与 privateGroup 同前缀但只挂 JWTAuth，不挂 CasbinHandler。
		// cmsadmin/schedule/openapp 适配器自带点级权限链（每个 handler 的
		// authorized() 现查 casbin_rule，并把 D01 超管 wildcard "*","*" 视为
		// 全权），不能用 GVA 的 CasbinHandler（r.sub==p.sub && keyMatch2(obj)
		// && act 精确匹配；keyMatch2 对 "*" 的通配不覆盖方法维，且超管通配的
		// act="*" 也不匹配真实 HTTP 方法）——否则真实启动后超管访问三组管理口
		// 会被 CasbinHandler 全部拒绝（权限不足）。privateGroup（JWTAuth+
		// CasbinHandler）保留给 GVA 自动代码生成注入的 CRUD 路由（utils/ast）。
		bizGroup := bizPrivateGroup(engine, privateGroup)
		mountBizRouter(bizGroup, global.GVA_DB)
		mountSignRouter(publicGroup, global.GVA_DB)
		mountMailRouter(publicGroup, global.GVA_DB)
		mountCaptchaRouter(publicGroup)
		mountArtPasswordRouter(publicGroup, global.GVA_DB)
		if engine != nil {
			global.GVA_ROUTERS = engine.Routes()
		}
	}

	if global.GVA_DB == nil {
		// 数据库尚未初始化（首次启动走 /init/initdb）：订阅数据库就绪事件，
		// 待建库完成后再挂载（与插件注册 InstallPlugin 同一机制）。
		GetDBReadyNotifier().Subscribe(mount)
		return
	}
	mount()
}

// bizPrivateGroup 派生业务路由组：与 privateGroup 同前缀，但只挂 JWTAuth、
// 不挂 CasbinHandler（业务适配器自带点级权限链）。生产 router.go 总是传非 nil
// engine；engine 为 nil 时防御性退回 privateGroup（此时调用方必须保证该组未挂
// CasbinHandler，否则会误拒业务路由）。
func bizPrivateGroup(engine *gin.Engine, privateGroup *gin.RouterGroup) *gin.RouterGroup {
	if engine == nil {
		return privateGroup
	}
	return engine.Group(privateGroup.BasePath(), middleware.JWTAuth())
}

// mountBizRouter 在 JWTAuth-only 业务组上挂载真实管理员 / 受保护 schedule /
// openapp 路由。db 为 nil 时 fail-closed：没有数据库就没有真实身份与权限来源，
// 管理面一律不挂载。
func mountBizRouter(bizGroup *gin.RouterGroup, db *gorm.DB) {
	if db == nil {
		global.GVA_LOG.Error("biz router: database not ready, admin/schedule/open-app routes not mounted")
		return
	}

	// D01 管理员账号 CRUD（/admin/admins）。
	(&routercmsadmin.AdminRouter{}).InitAdminRouter(bizGroup, db)

	// D16 受保护定时任务（/admin/schedules）。触发入队走真实 Valkey
	// schedule.run 队列（v11 {queues:schedule.run} 列表），缺失 Valkey 依赖时
	// fail-closed：enqueuer 在入队时返回错误，Trigger 走 run/lock 失败恢复并
	// 返回 500，绝不假成功（不返回一个永无 worker 消费的 201）。
	(&routerschedule.ScheduleRouter{}).InitScheduleRouter(bizGroup, db,
		schedule.NewValkeyEnqueuerFromRedis(global.GVA_REDIS, ""))

	// D17 开放应用凭据（/admin/open-apps）。缺 AES 密钥或密钥非法时
	// fail-closed，不挂载（缺依赖安全失败）。
	if err := mountOpenAppRouter(bizGroup, db); err != nil {
		global.GVA_LOG.Error("biz router: open-app routes not mounted", zap.Error(err))
	}

	// MOD01 演员管理（/admin/actors 七操作）：真实 GORM actor CRUD + 回收/恢复/
	// 删除走共享 content.GormStore；权限链复用 bizClaimsActor（JWT + casbin_rule）。
	// invalidator 是 Valkey bumpDomain + page-cache 标签失效（Meili mid=8 仍为
	// 跨域 no-op，见 actorWriteInvalidator）。
	inv := actorWriteInvalidator{}
	if global.GVA_REDIS != nil {
		inv = actorWriteInvalidator{
			cache:  cachegate.NewInvalidator(cachestore.NewRedis(global.GVA_REDIS, cachestore.Config{Enabled: true})),
			valkey: global.GVA_REDIS,
			meili:  newMeiliSyncer(db),
		}
	}
	actorsAPI := actorsapi.NewProductionActorsApi(db, bizClaimsActor{src: bizCasbinSource{db: db}}, inv)
	actorsGroup := bizGroup.Group("admin")
	actorsGroup.Use(buildBizIdentityGate(db))
	actorsapi.InitActorsRouter(actorsGroup, actorsAPI)

	// ART01 文章管理（/admin/arts 七操作）：真实 GORM art CRUD + 回收/恢复/删除
	// 走共享 content.GormStore。invalidator 复用同一 Valkey bumpDomain + 页缓存
	// 标签失效（Meili mid=2 由调用方传入，见 art write invalidator）。
	artsAPI := artsapi.NewProductionArtsApi(db, bizClaimsActor{src: bizCasbinSource{db: db}}, inv)
	artsapi.InitArtsRouter(actorsGroup, artsAPI)
}

// mountOpenAppRouter 用真实 credentials 服务（GORM Store + AES-GCM 受保护存储 +
// casbin 权限链）挂载 /admin/open-apps。返回 error 表示缺依赖（密钥未配置/非法）
// 而未挂载。
func mountOpenAppRouter(bizGroup *gin.RouterGroup, db *gorm.DB) error {
	prot, err := openAppProtector()
	if err != nil {
		return err
	}
	svc := credentials.New(credentials.NewGormStore(db), nil, nil, prot)
	api := openappapi.NewOpenAppApi(svc, bizClaimsActor{src: bizCasbinSource{db: db}})
	group := bizGroup.Group("admin")
	// 与 cmsadmin/schedule 一致的每请求身份门：禁用/删除的管理员旧 token 现查
	// sys_users.enable，401 拒在权限判断之前（01-admin.md C）。
	group.Use(buildBizIdentityGate(db))
	openappapi.InitOpenAppRouter(group, api)
	return nil
}

// openAppProtector 从环境变量构造 open_app 凭据的 AES-GCM SecretProtector。
// 未配置或配置非法都返回 error（调用方 fail-closed）。
func openAppProtector() (*credentials.AESProtector, error) {
	keyHex := os.Getenv(OpenAppAESKeyEnv)
	if keyHex == "" {
		return nil, fmt.Errorf("open-app credential protection not configured: %s is unset (fail-closed, no placeholder key)", OpenAppAESKeyEnv)
	}
	key, err := hex.DecodeString(keyHex)
	if err != nil {
		return nil, fmt.Errorf("open-app credential protection invalid: %s is not valid hex: %w", OpenAppAESKeyEnv, err)
	}
	if len(key) != 16 && len(key) != 24 && len(key) != 32 {
		return nil, fmt.Errorf("open-app credential protection invalid: %s must be 16/24/32 bytes (got %d)", OpenAppAESKeyEnv, len(key))
	}
	prot, err := credentials.NewAESProtector(key)
	if err != nil {
		return nil, fmt.Errorf("open-app credential protection invalid: %w", err)
	}
	return prot, nil
}

// buildBizIdentityGate 返回每请求身份门：解析 JWT claims 里的管理员 id，经
// cmsusers.Users.CheckEnabled 现查 sys_users.enable；缺失身份、已删除或已禁用
// 的管理员返回 401，其他错误返回 500。与 router/cmsadmin 的 config 身份门、
// router/schedules 的 schedule 身份门同构。
func buildBizIdentityGate(db *gorm.DB) gin.HandlerFunc {
	users := cmsusers.New(db, identity.NewMapIndex(), identity.NewMapCache())
	return func(c *gin.Context) {
		id := utils.GetUserID(c)
		if id == 0 {
			writeBizError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
			return
		}
		if err := users.CheckEnabled(c.Request.Context(), id); err != nil {
			switch {
			case errors.Is(err, identity.ErrAdminDisabled), errors.Is(err, identity.ErrUserNotFound):
				writeBizError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
			default:
				writeBizError(c, http.StatusInternalServerError, "internal_error", "内部错误")
			}
			return
		}
		c.Next()
	}
}

// writeBizError 输出 GVA code/data/msg 信封（code=7），机器码在 data.error，
// 与 api/v1/openapp 的 writeError 一致。
func writeBizError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// actorWriteInvalidator implements the actor/content WriteInvalidator contract
// (the structural method set NewProductionActorsApi accepts): a Valkey
// cache-version bump + page-cache tag invalidation. Meili sync is a best-effort
// no-op until the D15 search adapter is wired.
type actorWriteInvalidator struct {
	cache  *cachegate.Invalidator
	valkey redis.UniversalClient
	meili  *meiliSyncAdapter
}

func (a actorWriteInvalidator) BumpDomain(ctx context.Context, domain string) error {
	if a.valkey == nil {
		return nil
	}
	// The Go actor browse reads the DB directly (no data cache), so the only
	// version the page-cache CAS consumes is cachever:page (pagewire's
	// contentVersionKey). Bump it (SETNX 1 + INCR) so that after the tag
	// invalidation deletes an actor page, the next render carries a HIGHER
	// version and the write-back is not rejected by the retained :v marker.
	key := "cachever:page"
	if err := a.valkey.SetNX(ctx, key, "1", 0).Err(); err != nil {
		return err
	}
	return a.valkey.Incr(ctx, key).Err()
}

func (a actorWriteInvalidator) InvalidateContent(ctx context.Context, domain string, id int32, categoryID *int32) error {
	if a.cache == nil {
		return nil
	}
	var catID *int
	if categoryID != nil {
		v := int(*categoryID)
		catID = &v
	}
	return a.cache.InvalidateContent(ctx, domain, int(id), catID)
}

// SyncMeili delegates to the production MeiliSyncService (best-effort, no
// request when meili.enabled is false).
func (a actorWriteInvalidator) SyncMeili(ctx context.Context, mid int, ids []int32) {
	if a.meili != nil {
		a.meili.SyncMeili(ctx, mid, ids)
	}
}
