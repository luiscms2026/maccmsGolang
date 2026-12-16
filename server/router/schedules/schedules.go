package schedules

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	schedulesapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/schedules"
	"github.com/flipped-aurora/gin-vue-admin/server/integration/cmsusers"
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/identity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/schedule"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// SchedulePoints returns the D16 schedule permission points (schedule.read /
// schedule.run / schedule.toggle), mirroring v11 routes.tsv 393-396. The
// action path/method pairs are the exact policies the runtime authorization
// below checks against casbin_rule (and the same pairs the api/v1/schedules
// adapter enforces), so a role is authorized only if it actually holds the
// matching policies — or the super-admin wildcard.
//
// The integrator merges these points into permissions.DefaultCatalog() so
// role grants can reference them by name via cmsgrant. Registering a point is
// only a name→actions declaration, never a grant: no ordinary role is
// authorized by virtue of a point existing. The menu path is left empty (the
// GVA scheduled-task menu is not seeded yet), matching the open_app points.
func SchedulePoints() []permissions.Point {
	return []permissions.Point{
		{
			Name:  "schedule.read",
			Group: "schedule",
			Actions: []permissions.Action{
				{Path: "/admin/schedules", Method: http.MethodGet},
				{Path: "/admin/schedules/:key/runs", Method: http.MethodGet},
			},
		},
		{
			Name:  "schedule.run",
			Group: "schedule",
			Actions: []permissions.Action{
				{Path: "/admin/schedules/:key/run", Method: http.MethodPost},
			},
		},
		{
			Name:  "schedule.toggle",
			Group: "schedule",
			Actions: []permissions.Action{
				{Path: "/admin/schedules/:key/enabled", Method: http.MethodPut},
			},
		},
	}
}

// errNoIdentity is returned by claimsActor.Resolve when the request carries no
// admin identity (the JWTAuth middleware did not run or set claims). The
// adapter maps a Resolve error to 401, so a mis-wired mount fails closed
// (unauthenticated) rather than falling through to a trigger.
var errNoIdentity = errors.New("schedules: no admin identity in request")

// casbinRuleSource reads an authority's permission set from the real GVA Casbin
// storage — the casbin_rule table (v0=role id, v1=path, v2=method). It is the
// single real source for the actor's permission set.
// permissions.FromCasbinInfos preserves the D01 super-admin wildcard ("*","*"),
// so a super-admin's set keeps Set.IsWildcard() == true.
type casbinRuleSource struct{ db *gorm.DB }

// SetOf resolves a role id to its Casbin permission set.
func (s casbinRuleSource) SetOf(ctx context.Context, roleID uint) (*permissions.Set, error) {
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

// claimsActor implements schedulesapi.ActorResolver using the real D01 identity
// chain: the actor id and authority come from the JWT claims set by
// middleware.JWTAuth (utils.GetUserID / utils.GetUserAuthorityId), and the
// permission set is read from the real casbin_rule policies. A request without
// JWTAuth claims resolves to id 0 and is denied fail-closed.
type claimsActor struct{ src casbinRuleSource }

// Resolve implements schedulesapi.ActorResolver.
func (a claimsActor) Resolve(c *gin.Context) (uint, *permissions.Set, error) {
	id := utils.GetUserID(c)
	if id == 0 {
		return 0, nil, errNoIdentity
	}
	set, err := a.src.SetOf(c.Request.Context(), utils.GetUserAuthorityId(c))
	if err != nil {
		return 0, nil, err
	}
	return id, set, nil
}

// ScheduleRouter mounts the /admin/schedules route family with the real D01
// permission chain and the real D16 service (GORM-backed schedule service over
// the schedule_lock / schedule_run tables). The caller passes the gin group
// that already has middleware.JWTAuth() applied (the GVA private group); this
// router wires the real identity + permission resolution (claims + casbin_rule)
// and the real schedule service. Every handler performs its point check before
// the service is reached, so an unauthorized request is denied with 403 and the
// trigger is never executed (no schedule_run row, no queue enqueue).
type ScheduleRouter struct{}

// InitScheduleRouter mounts GET /admin/schedules, POST
// /admin/schedules/:key/run, GET /admin/schedules/:key/runs and PUT
// /admin/schedules/:key/enabled under the given (JWTAuth-protected) group with
// the real D01 permission chain. A per-request identity gate re-reads
// sys_users.enable via cmsusers.Users.CheckEnabled before the permission
// check, so a disabled or deleted admin's still-valid token is refused 401 and
// the trigger is never reached.
func (r *ScheduleRouter) InitScheduleRouter(Router *gin.RouterGroup, db *gorm.DB, enqueue schedule.Enqueuer) {
	group := Router.Group("admin")
	group.Use(buildScheduleIdentityGate(db))
	schedulesapi.InitScheduleRouter(group, buildScheduleApi(db, enqueue))
}

// buildScheduleApi builds the real ScheduleApi over the GORM-backed schedule
// service (schedule.DefaultRegistry + schedule.NewGormStore), the
// casbin_rule-backed actor resolver, and the caller-supplied schedule.run
// enqueuer. The enqueuer is a required dependency: the integrator passes
// schedule.NewValkeyEnqueuerFromRedis(global.GVA_REDIS, prefix) (or an
// equivalent real adapter); a nil enqueuer makes every trigger fail closed with
// a 500 instead of returning a running schedule_run that no worker will ever
// execute (缺依赖绝不返回假成功).
func buildScheduleApi(db *gorm.DB, enqueue schedule.Enqueuer) *schedulesapi.ScheduleApi {
	svc := schedule.NewService(schedule.DefaultRegistry(), schedule.NewGormStore(db), enqueue)
	return schedulesapi.NewScheduleApi(svc, claimsActor{src: casbinRuleSource{db: db}})
}

// buildScheduleIdentityGate returns the per-request identity gate for the
// /admin/schedules routes. It resolves the actor id from the JWT claims set by
// middleware.JWTAuth and re-reads sys_users.enable on every request via
// cmsusers.Users.CheckEnabled. A missing identity (fail-closed), a deleted
// admin (identity.ErrUserNotFound) or a disabled admin
// (identity.ErrAdminDisabled) is refused with 401, matching the cmsadmin
// config identity gate and v11's "disable does not proactively revoke tokens,
// every request re-reads status" semantics. Because this middleware is
// registered before the route handlers, the schedule service is never reached
// for a disabled/deleted admin, so no schedule_run row is written.
func buildScheduleIdentityGate(db *gorm.DB) gin.HandlerFunc {
	users := cmsusers.New(db, identity.NewMapIndex(), identity.NewMapCache())
	return func(c *gin.Context) {
		id := utils.GetUserID(c)
		if id == 0 {
			writeScheduleError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
			return
		}
		if err := users.CheckEnabled(c.Request.Context(), id); err != nil {
			switch {
			case errors.Is(err, identity.ErrAdminDisabled), errors.Is(err, identity.ErrUserNotFound):
				writeScheduleError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
			default:
				writeScheduleError(c, http.StatusInternalServerError, "internal_error", "内部错误")
			}
			return
		}
		c.Next()
	}
}

// writeScheduleError emits the GVA code/data/msg envelope (code=7) with the
// v11 machine code kept in data.error and a correct HTTP status, mirroring
// api/v1/schedules.ScheduleApi.writeError and cmsadmin.writeConfigError.
func writeScheduleError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
