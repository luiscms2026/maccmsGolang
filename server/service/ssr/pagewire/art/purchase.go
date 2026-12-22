package art

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/artpage"
	"gorm.io/gorm"
)

// purchaseCheck is the production artpage.PurchaseCheck: it reads the
// content_unlock rows for the article (v11 ContentUnlockService::isUnlocked,
// mid=art, dimension=view). A whole-content purchase (sid=0) unlocks every
// page; a per-page purchase (sid=page) unlocks that page.
type purchaseCheck struct {
	db *gorm.DB
}

// NewPurchaseCheck returns a production PurchaseCheck over db, or nil when db
// is nil (the service then stays fail-closed: chargeable articles unpurchased).
func NewPurchaseCheck(db *gorm.DB) artpage.PurchaseCheck {
	if db == nil {
		return nil
	}
	return &purchaseCheck{db: db}
}

// IsPurchased implements artpage.PurchaseCheck.
func (p *purchaseCheck) IsPurchased(ctx context.Context, identity artpage.Identity, artID int32, page int) (bool, error) {
	if identity.UserID <= 0 {
		return false, nil
	}
	var count int64
	err := p.db.WithContext(ctx).Table("content_unlock").
		Where("user_id = ? AND mid = ? AND dimension = ? AND target_id = ? AND (sid = ? OR sid = 0)",
			identity.UserID, "art", "view", artID, page).
		Count(&count).Error
	if err != nil {
		return false, err
	}
	return count > 0, nil
}
