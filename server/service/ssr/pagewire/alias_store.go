package pagewire

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"gorm.io/gorm"
)

// gormAliasStore adapts the content tables to the urlrule.AliasStore boundary
// (EnByID / IDByEn / VisibleEnByID), mirroring v11 UrlRuleService's alias
// reads. tableFor maps a url_rule kind to its master table; only the kinds the
// actor page resolves (actor / vod / role) are wired, others fail with
// urlrule.ErrNotFound.
type gormAliasStore struct{ db *gorm.DB }

func newGormAliasStore(db *gorm.DB) urlrule.AliasStore {
	return &gormAliasStore{db: db}
}

func (s *gormAliasStore) table(kind urlrule.Kind) (string, bool) {
	switch kind {
	case urlrule.KindActor, urlrule.KindRole, urlrule.KindVod, urlrule.KindArt, urlrule.KindManga, urlrule.KindTopic, urlrule.KindWebsite, urlrule.KindType, urlrule.KindLive:
		return string(kind), true
	default:
		return "", false
	}
}

func (s *gormAliasStore) EnByID(ctx context.Context, kind urlrule.Kind, id int64) (string, error) {
	table, ok := s.table(kind)
	if !ok {
		return "", urlrule.ErrNotFound
	}
	var en string
	err := s.db.WithContext(ctx).Table(table).Select("en").Where("id = ?", id).Scan(&en).Error
	if err != nil {
		return "", err
	}
	if en == "" {
		return "", urlrule.ErrNotFound
	}
	return en, nil
}

func (s *gormAliasStore) IDByEn(ctx context.Context, kind urlrule.Kind, en string) (int64, error) {
	table, ok := s.table(kind)
	if !ok {
		return 0, urlrule.ErrNotFound
	}
	var id int64
	err := s.db.WithContext(ctx).Table(table).Select("id").Where("en = ?", en).Order("id ASC").Scan(&id).Error
	if err != nil {
		return 0, err
	}
	if id == 0 {
		return 0, urlrule.ErrNotFound
	}
	return id, nil
}

func (s *gormAliasStore) VisibleEnByID(ctx context.Context, kind urlrule.Kind, id int64) (string, error) {
	table, ok := s.table(kind)
	if !ok {
		return "", urlrule.ErrNotFound
	}
	var en string
	err := s.db.WithContext(ctx).Table(table).Select("en").Where("id = ? AND status = 1", id).Scan(&en).Error
	if err != nil {
		return "", err
	}
	if en == "" {
		return "", urlrule.ErrNotFound
	}
	return en, nil
}
