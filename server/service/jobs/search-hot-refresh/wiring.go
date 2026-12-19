package searchhotrefresh

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/bufferflush"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/querylog"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

// Compile-time assertion that the production invalidation adapter satisfies the
// querylog.HotCache boundary it is wired into.
var _ querylog.HotCache = (*SearchHotCache)(nil)

// NewCommand assembles the production search:hot-refresh command:
//
//   - a dedicated bufferflush.Service over the search_query_log buffer only
//     (querylog.Registry), so the command flushes ONLY the search-word buffer —
//     never vod_hits / vod_hits_total / live_hits — which is the v11
//     distinction from buffer:flush-all;
//   - a SearchHotCache that bumps the search_hot cache domain, so the admin
//     sees fresh hot words immediately after a refresh.
//
// The resulting command's Run is a real handler that fails closed when db/rdb
// are nil (the bufferflush.Service and RedisCache surface those as errors) or
// when the flush genuinely fails. db is the business-table connection
// (search_query_log + buffer_flush_log); rdb is the Valkey command surface
// (buffer counters + cache version); prefix is the global Valkey key prefix
// (may be empty). This is the constructor the integrator calls from
// initialize/schedule_worker.go's scheduleCommandRunner.
func NewCommand(db *gorm.DB, rdb redis.Cmdable, prefix string) *Command {
	flush := bufferflush.New(querylog.Registry(), db, rdb, prefix)
	hot := NewSearchHotCache(NewRedisCache(rdb), prefix)
	return New(querylog.NewRefresher(flush, hot))
}
