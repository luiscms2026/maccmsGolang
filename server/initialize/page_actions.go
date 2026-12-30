package initialize

import (
	"context"
	orderapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/trade/orders"
	payapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/trade/payconfig"
	unlockapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/trade/unlock"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/settings"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/tokens"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagewire"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/order"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/payconfig"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/unlock"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"math"
	"net/http"
	"strconv"
)

type checkout struct {
	db     *gorm.DB
	config *payconfig.Service
}
type optionalMember struct{ memberResolver }

func (resolver optionalMember) ResolveUser(request *gin.Context) *uint {
	id, ok := resolver.memberResolver.ResolveUser(request)
	if !ok {
		return nil
	}
	uid := uint(id)
	return &uid
}
func (service checkout) ShowOrder(ctx context.Context, uid uint, code string) (*order.Order, error) {
	return order.New(order.NewGormStore(service.db), nil, nil, nil).ShowOrder(ctx, uid, code)
}
func (service checkout) CreateOrder(ctx context.Context, uid uint, amount int64, coupon *uint, payType, payment string) (*order.Order, error) {
	public, err := service.config.PublicConfig(ctx, nil)
	if err != nil {
		return nil, err
	}
	if !public.Enabled {
		return nil, order.ErrPayDriverNotSupported
	}
	raw, err := service.config.Get(ctx)
	if err != nil {
		return nil, err
	}
	driver, _ := raw["driver"].(string)
	provider := order.ConfigFunc(func(context.Context) (order.PayConfig, error) {
		return order.PayConfig{Scale: public.Scale, MinCents: int64(math.Round(public.Min * 100)), Driver: driver}, nil
	})
	catalog := order.ChannelCatalogFunc(func(channel string) bool {
		for _, entry := range public.PayTypes {
			if entry.Code == channel {
				return true
			}
		}
		return false
	})
	return order.New(order.NewGormStore(service.db), provider, catalog, nil).CreateOrder(ctx, uid, amount, coupon, payType, payment)
}
func mountPageActions(group *gin.RouterGroup, db *gorm.DB) {
	account := ledger.NewGormStore(db)
	config := payconfig.New(settings.NewConfigStore(db), func(ctx context.Context, id uint64) (int64, error) { return account.Balance(ctx, int64(id)) })
	authService := auth.New(auth.NewGormStore(db), auth.NewTokenStoreAdapter(tokens.NewValkeyStoreFromRedis(global.GVA_REDIS, "")), nil, auth.Deps{})
	members := memberResolver{authSvc: authService}
	mountMemberAuth(group, db, authService)
	passwords := pagewire.PasswordAccess{DB: db, Client: global.GVA_REDIS}
	for route, target := range map[string][2]string{"vods/:id/password": {"vod", "view"}, "vods/:id/play-password": {"vod", "play"}, "vods/:id/down-password": {"vod", "down"}, "arts/:id/password": {"art", "view"}, "mangas/:id/password": {"manga", "view"}} {
		group.POST(route, func(request *gin.Context) {
			request.Header("Cache-Control", "no-store")
			request.Request.Body = http.MaxBytesReader(request.Writer, request.Request.Body, 1024)
			var input map[string]string
			id, err := strconv.ParseInt(request.Param("id"), 10, 32)
			if err != nil || request.ShouldBindJSON(&input) != nil || len(input) != 1 || input["pwd"] == "" {
				request.JSON(422, gin.H{"status": 0, "error": "validation_failed"})
				return
			}
			grant, _ := request.Cookie("cmsai_content_grant")
			grant, status, err := passwords.Verify(request.Request.Context(), target[0], target[1], id, input["pwd"], request.RemoteIP(), grant)
			if err != nil || status != 200 {
				request.JSON(status, gin.H{"status": 0, "error": map[int]string{403: "password_incorrect", 422: "validation_failed", 429: "too_many_requests", 404: "not_found", 503: "dependency_unavailable"}[status]})
				return
			}
			http.SetCookie(request.Writer, &http.Cookie{Name: "cmsai_content_grant", Value: grant, MaxAge: 7200, Path: "/", HttpOnly: true, Secure: request.Request.TLS != nil, SameSite: http.SameSiteLaxMode})
			request.JSON(200, gin.H{"status": 1, "data": gin.H{"unlocked": true}})
		})
	}
	payapi.InitPayConfigRouter(group, payapi.NewPayConfigApi(config, optionalMember{members}))
	orderapi.InitOrdersRouter(group, orderapi.NewOrdersApi(checkout{db: db, config: config}, members))
	unlockapi.InitUnlockRouter(group, unlockapi.NewUnlockApi(unlock.Purchases{DB: db}, members))
}
