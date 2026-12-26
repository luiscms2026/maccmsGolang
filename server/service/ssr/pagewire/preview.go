package pagewire

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/themepreview"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/config"
	"gorm.io/gorm"
)

// Read on verification, not from the boot snapshot: rotated tokens stop working
// immediately. The Page API never creates a secret or issues a preview link.
type previewSecret struct{ db *gorm.DB }

func (p previewSecret) Get(ctx context.Context) (string, error) {
	var row config.Row
	if err := p.db.WithContext(ctx).Select("value").Where("scope=? AND name=?", "template", "design_preview_secret").Limit(1).Find(&row).Error; err != nil || row.Value == "" {
		return "", err
	}
	var secret string
	if err := json.Unmarshal([]byte(row.Value), &secret); err != nil {
		return "", err
	}
	return secret, nil
}

func (previewSecret) Put(context.Context, string) error {
	return errors.New("read-only preview verifier")
}

func previewVerifier(db *gorm.DB) func(context.Context, string, string) bool {
	service := themepreview.New(previewSecret{db})
	return func(ctx context.Context, token, theme string) bool {
		return (theme == "default" || theme == "kanju" || theme == "lulu") && service.Verify(ctx, token, theme)
	}
}
