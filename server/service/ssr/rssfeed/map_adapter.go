package rssfeed

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/rss"
)

// MapSiteAdapter adapts the sibling *rss.Service (which models site ids as
// int32, the MySQL INT width) to this slice's MapSiteResolver (int64, matching
// seo/sites). It only bridges the id width; every map→site rule stays in the
// rss package.
type MapSiteAdapter struct {
	svc *rss.Service
}

// NewMapSiteAdapter returns a MapSiteAdapter over svc.
func NewMapSiteAdapter(svc *rss.Service) MapSiteAdapter {
	return MapSiteAdapter{svc: svc}
}

// ResolveSite implements MapSiteResolver by delegating to rss.Service and
// widening the resolved int32 site id to int64.
func (a MapSiteAdapter) ResolveSite(ctx context.Context, mapDir string, currentSiteID *int64) (int64, error) {
	var cur *int32
	if currentSiteID != nil {
		v := int32(*currentSiteID)
		cur = &v
	}
	id, err := a.svc.ResolveSite(ctx, mapDir, cur)
	if err != nil {
		return 0, err
	}
	return int64(id), nil
}
