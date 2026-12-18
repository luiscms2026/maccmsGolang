package meiliadmin

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/meilisync"
)

// ContentSource is the persistence boundary for the full-reindex slice. The
// integrator implements it against the seven content tables (vod/art/manga/
// topic/actor/role/website), pushing the `status=1 AND recycled_at IS NULL`
// predicate down for efficiency (v11 MeiliReindexService::run /
// reindexTable). Tests use an in-memory implementation.
type ContentSource interface {
	// VisibleCount returns the count of visible rows (status=1 and not
	// recycled) for one module (v11 `Db::name($table)->where(...)->count()`).
	VisibleCount(ctx context.Context, mid int) (int, error)
	// VisibleBatch returns up to limit visible rows with id > afterID for one
	// module, ordered by id ascending (v11 reindexTable's key-set pagination).
	VisibleBatch(ctx context.Context, mid int, afterID int, limit int) ([]meilisync.Row, error)
}
