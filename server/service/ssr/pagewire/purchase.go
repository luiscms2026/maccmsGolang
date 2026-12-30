package pagewire

import (
	"context"
	"encoding/json"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/artpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/mangapage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/unlock"
)

func (resolver *contentResolver) purchased(ctx context.Context, uid int64, module, dimension string, id int64, sid, nid int) (bool, error) {
	if uid <= 0 || id <= 0 {
		return false, nil
	}
	whole := unlock.DefaultPointsType(module)
	var config struct{ Value string }
	if err := resolver.db.WithContext(ctx).Table("config").Select("value").Where("scope='user' AND name=?", module+"_points_type").Limit(1).Find(&config).Error; err != nil {
		return false, err
	}
	if config.Value != "" {
		if err := json.Unmarshal([]byte(config.Value), &whole); err != nil {
			return false, err
		}
	}
	policy := unlock.New(func(string) bool { return whole }, nil, nil)
	sid, nid = policy.Coordinates(module, dimension, sid, nid)
	var count int64
	err := resolver.db.WithContext(ctx).Table("content_unlock").Where("user_id=? AND mid=? AND dimension=? AND target_id=? AND sid=? AND nid=?", uid, module, dimension, id, sid, nid).Count(&count).Error
	return count > 0, err
}

type artPurchase struct{ *contentResolver }

func (provider artPurchase) IsPurchased(ctx context.Context, identity artpage.Identity, id int32, number int) (bool, error) {
	return provider.purchased(ctx, identity.UserID, unlock.MidArt, unlock.DimensionView, int64(id), number, 0)
}

type mangaPurchase struct{ *contentResolver }

func (provider mangaPurchase) IsPurchased(ctx context.Context, identity mangapage.Identity, id int32, sid, nid int) (bool, error) {
	return provider.purchased(ctx, identity.UserID, unlock.MidManga, unlock.DimensionView, int64(id), sid, nid)
}
