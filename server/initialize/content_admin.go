package initialize

import (
	"context"
	"slices"

	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/actors"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/arts"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/cards"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/contentbatch"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/mall"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/mangas"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/moderation"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/orders"
	catalogapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/roles"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/tags"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/topics"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/user-groups"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/user-records"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/users"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/websites"
	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/live"
	couponapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/points/couponadmin"
	signapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/points/milestone"
	"github.com/flipped-aurora/gin-vue-admin/server/router/cmsadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/i18n"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/taxonomy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/imageurl"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/category"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/channelwrite"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/gorm"
	memberadmin "github.com/flipped-aurora/gin-vue-admin/server/service/member/admin"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/invitecode"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/tokens"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/couponadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/milestone"
	cardservice "github.com/flipped-aurora/gin-vue-admin/server/service/trade/cards"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/malladmin"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/orderadmin"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func mountContentAdmin(group *gin.RouterGroup, db *gorm.DB, inv actorWriteInvalidator) {
	actor := bizClaimsActor{src: bizCasbinSource{db: db}}
	group = registerFilterTasks(group, db, actor)
	mountClassification(group, db, actor, inv)
	moderation.Mount(group, actor, db, inv.valkey)
	mountPublishing(group, db, actor, inv, RustFSObjectStore())
	mountSearchAndNotify(group, db, actor, inv.valkey)
	mountActivityAdmin(group, db, actor)
	mountContentBatches(group, db, actor, inv)
	catalogapi.InitCatalogRouter(group, catalogapi.NewCatalogApi(cmsadmin.AdminCatalog(), actor, nil))
	actors.InitActorsRouter(group, actors.NewProductionActorsApi(db, actor, inv))
	articles := arts.NewProductionArtsApi(db, actor, inv)
	arts.InitArtsRouter(group, articles)
	contentbatch.RegisterSheet(group, "art", db, actor, articles.CreateFromSheet)
	roles.InitRolesRouter(group, roles.NewProductionRolesApi(db, actor, inv))
	topics.InitTopicsRouter(group, topics.NewProductionTopicsApi(db, actor, inv))
	websites.InitWebsitesRouter(group, websites.NewProductionWebsitesApi(db, actor, inv))
	comics := mangas.NewProductionMangasApi(db, actor, inv)
	mangas.InitMangasRouter(group, comics)
	contentbatch.RegisterSheet(group, "manga", db, actor, comics.CreateFromSheet)
	tags.InitTagsRouter(group.Group("", inv.afterWrite("tag")), tags.NewProductionTagsApi(db, actor))
	mountVodAdmin(group, db, actor, inv)

	langs := i18n.SupportedLangs()
	channels := channelwrite.New(livegorm.NewChannelWriteStore(db), taxonomy.DefaultPinyin, imageurl.Purify, func(lang string) bool { return slices.Contains(langs, lang) })
	categories := category.New(livegorm.NewCategoryStore(db), taxonomy.DefaultPinyin)
	liveAPI := live.NewAdminApi(channels, categories, live.NewGormChannelReader(db), live.NewGormCategoryReader(db), actor)
	liveGroup := group.Group("", inv.afterWrite("live"))
	live.InitAdminLiveRouter(liveGroup, liveAPI)
	live.InitAdminLiveCategoryRouter(liveGroup, liveAPI)

	deps := users.ProductionDeps{Invite: memberInvites{invitecode.New(invitecode.NewGormStore(db), invitecode.Deps{})}}
	if inv.valkey != nil {
		deps.Tokens = memberTokenRevoker{tokens.NewValkeyStoreFromRedis(inv.valkey, ""), tokens.NewValkeyStoreFromRedis(inv.valkey, "cmsai:")}
	}
	users.InitUsersRouter(group, users.NewProductionUsersApi(db, actor, deps))
	users.MountMembership(group, db, actor, deps.Invite)
	usergroups.InitUserGroupsRouter(group, usergroups.NewUserGroupsApi(memberadmin.NewGroupService(memberadmin.NewGormStore(db)), actor))
	userrecords.InitUserRecordsRouter(group, userrecords.NewUserRecordsApi(userrecords.New(userrecords.NewGormStore(db)), actor))
	signapi.InitMilestoneAdminRouter(group, signapi.NewMilestoneAdminApi(milestone.NewAdminService(milestone.NewGormAdminStore(db)), actor))
	couponapi.InitCouponAdminRouter(group, couponapi.NewCouponAdminApi(couponadmin.NewService(couponadmin.NewGormStore(db)), actor))
	cards.InitCardsRouter(group, cards.NewCardsApi(cardservice.NewAdminService(db), actor))
	orders.InitOrdersRouter(group, orders.NewOrdersApi(orderadmin.New(orderadmin.NewGormStore(db)), actor, orderUserNames{db}))
	store := malladmin.NewGormStore(db)
	mall.InitMallRouter(group, mall.NewMallApi(malladmin.NewGoodsService(store), malladmin.NewOrderService(store), actor))
}

type memberInvites struct{ service *invitecode.Service }

func (invites memberInvites) AssignCode(ctx context.Context, userID uint32) error {
	_, err := invites.service.AssignCode(ctx, userID)
	return err
}

type memberTokenRevoker []*tokens.ValkeyStore

func (stores memberTokenRevoker) InvalidateAllTokens(ctx context.Context, userID uint32) error {
	for _, store := range stores {
		if _, err := store.InvalidateAllTokens(ctx, userID); err != nil {
			return err
		}
	}
	return nil
}

type orderUserNames struct{ db *gorm.DB }

func (resolver orderUserNames) ResolveNames(ctx context.Context, ids []int64) (map[int64]string, error) {
	var rows []struct {
		ID   int64
		Name string
	}
	if err := resolver.db.WithContext(ctx).Table("user").Select("id, name").Where("id IN ?", ids).Scan(&rows).Error; err != nil {
		return nil, err
	}
	names := make(map[int64]string, len(rows))
	for _, row := range rows {
		names[row.ID] = row.Name
	}
	return names, nil
}
