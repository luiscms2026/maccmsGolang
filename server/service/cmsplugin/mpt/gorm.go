package mpt

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/lifecycle"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/store"
	"gorm.io/gorm"
)

type gormRules struct{ db *gorm.DB }

func NewGormGate(db *gorm.DB) *Gate {
	return &Gate{repo: gormRules{db: db}}
}

func (rules gormRules) IsEnabled(ctx context.Context) (bool, error) {
	var count int64
	err := rules.db.WithContext(ctx).Model(&store.PluginModel{}).
		Where("slug = ? AND status = ?", "mpt", lifecycle.StatusEnabled).Count(&count).Error
	return count > 0, err
}

func (rules gormRules) TypeRule(ctx context.Context, typeID int64) (*Rule, error) {
	var rule Rule
	result := rules.db.WithContext(ctx).Model(&store.MptRuleModel{}).
		Where("scope_type = ? AND scope_id = ? AND status = ?", ScopeType, typeID, RuleEnabled).Limit(1).Find(&rule)
	if result.Error != nil || result.RowsAffected == 0 {
		return nil, result.Error
	}
	return &rule, nil
}

func (rules gormRules) TopicRules(ctx context.Context, vodID int64) ([]Rule, error) {
	db := rules.db.WithContext(ctx)
	topics := db.Table("content_relation").Select("src_id").
		Where("src_mid = ? AND dst_mid = ? AND dst_id = ?", RelationMidTopic, RelationMidVod, vodID)
	var matches []Rule
	err := db.Model(&store.MptRuleModel{}).
		Where("scope_type = ? AND status = ? AND scope_id IN (?)", ScopeTopic, RuleEnabled, topics).Find(&matches).Error
	return matches, err
}

func (rules gormRules) IsUnlocked(ctx context.Context, userID int64, scopeType string, scopeID int64) (bool, error) {
	var count int64
	err := rules.db.WithContext(ctx).Model(&store.MptUnlockModel{}).
		Where("user_id = ? AND scope_type = ? AND scope_id = ?", userID, scopeType, scopeID).Count(&count).Error
	return count > 0, err
}
