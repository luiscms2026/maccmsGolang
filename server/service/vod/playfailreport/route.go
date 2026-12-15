package playfailreport

import (
	"context"

	"gorm.io/gorm"
)

// DBRouter is the production playback-route existence check used by the
// Router port (v11 PlayFailReportService::routeExists). It queries the
// v11 `vod_play_source` row first and only checks `vod_play_url` when nid != 0:
// nid == 0 denotes the whole play line, so requiring a (vod_id,sid,0) URL row
// would reject valid whole-line reports.
//
// Wiring layers may wrap DBRouter with a 300s cache (the v11 cacheKey TTL);
// this slice owns the predicate itself and leaves cache infrastructure out.
type DBRouter struct {
	db *gorm.DB
}

// NewDBRouter returns a DBRouter over db. The tables are the v11
// `vod_play_source` and `vod_play_url` tables (no Go GORM model for the vod
// domain exists in this slice).
func NewDBRouter(db *gorm.DB) *DBRouter { return &DBRouter{db: db} }

// RouteExists implements Router.
func (r *DBRouter) RouteExists(ctx context.Context, vodID, sid, nid int) (bool, error) {
	var count int64
	if err := r.db.WithContext(ctx).Table("vod_play_source").
		Where("vod_id = ? AND sid = ?", vodID, sid).
		Count(&count).Error; err != nil {
		return false, err
	}
	if count == 0 {
		return false, nil
	}
	if nid == 0 {
		return true, nil
	}
	if err := r.db.WithContext(ctx).Table("vod_play_url").
		Where("vod_id = ? AND sid = ? AND nid = ?", vodID, sid, nid).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}
