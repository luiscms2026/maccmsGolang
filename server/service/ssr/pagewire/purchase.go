package pagewire

import (
	"context"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/artpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/mangapage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/unlock"
)

func (resolver *contentResolver) purchased(ctx context.Context, uid int64, module, dimension string, id int64, sid, nid int) (bool, error) {
	if uid <= 0 || id <= 0 {
		return false, nil
	}
	whole, err := unlock.Pricing(ctx, resolver.db, module)
	if err != nil {
		return false, err
	}
	policy := unlock.New(func(string) bool { return whole }, nil, nil)
	sid, nid = policy.Coordinates(module, dimension, sid, nid)
	return resolver.purchasedAt(ctx, uid, module, dimension, id, sid, nid)
}

func (resolver *contentResolver) purchasedAt(ctx context.Context, uid int64, module, dimension string, id int64, sid, nid int) (bool, error) {
	if uid <= 0 || id <= 0 {
		return false, nil
	}
	var count int64
	err := resolver.db.WithContext(ctx).Table("content_unlock").Where("user_id=? AND mid=? AND dimension=? AND target_id=? AND sid=? AND nid=?", uid, module, dimension, id, sid, nid).Count(&count).Error
	return count > 0, err
}

type artPurchase struct{ *contentResolver }

func (provider artPurchase) IsPurchased(ctx context.Context, identity artpage.Identity, id int32, number int) (bool, error) {
	return provider.purchasedAt(ctx, identity.UserID, unlock.MidArt, unlock.DimensionView, int64(id), number, 0)
}

type mangaPurchase struct{ *contentResolver }

func (provider mangaPurchase) IsPurchased(ctx context.Context, identity mangapage.Identity, id int32, sid, nid int) (bool, error) {
	return provider.purchased(ctx, identity.UserID, unlock.MidManga, unlock.DimensionView, int64(id), sid, nid)
}
