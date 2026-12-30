package initialize

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin/notify"
	searchapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/search/admin"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/bufferflush"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/search-hot-refresh"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/message"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/notifystore"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/adminlog"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/querylog"
	"github.com/flipped-aurora/gin-vue-admin/server/service/social/ratelimit"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

func mountSearchAndNotify(group *gin.RouterGroup, db *gorm.DB, actor bizClaimsActor, client redis.UniversalClient) {
	var refresh searchapi.HotRefresher
	cache := notifyCache{client: client}
	if client != nil {
		flush := bufferflush.New(querylog.Registry(), db, client, "")
		refresh = querylog.NewRefresher(flush, searchhotrefresh.NewSearchHotCache(searchhotrefresh.NewRedisCache(client), ""))
		cache.limit = ratelimit.NewFromRedis(client, "")
	}
	logs := adminlog.New(adminlog.NewGormRepository(db))
	searchapi.InitSearchLogRouter(group, searchapi.NewSearchLogApi(logs, refresh, actor))
	store := notifystore.NewGormStore(db)
	notify.InitNotifyRouter(group, notify.NewApi(message.New(store, cache), store, cache, actor))
}

type notifyCache struct {
	client redis.UniversalClient
	limit  *ratelimit.SocialRateLimiter
}

func (cache notifyCache) Assert(_ context.Context, domain, identity string, max, seconds int) error {
	if cache.limit == nil || cache.limit.Assert(domain, identity, max, seconds) != nil {
		return message.ErrTooManyRequests
	}
	return nil
}

func (cache notifyCache) Delete(ctx context.Context, key string) error {
	if cache.client == nil {
		return redis.ErrClosed
	}
	return cache.client.Del(ctx, key).Err()
}
