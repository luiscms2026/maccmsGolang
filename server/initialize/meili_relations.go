package initialize

import (
	"context"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/meilisync"
)

func (reader gormRowReader) TagNames(ctx context.Context, mid, rid int) ([]string, error) {
	var names []string
	err := reader.db.WithContext(ctx).Table("content_tag AS link").Joins("JOIN tag ON tag.id=link.tag_id").Where("link.mid=? AND link.rid=?", mid, rid).Order("link.sort,link.tag_id").Pluck("tag.name", &names).Error
	return names, err
}
func (reader gormRowReader) ClassNames(ctx context.Context, mid, rid int) ([]string, error) {
	var names []string
	err := reader.db.WithContext(ctx).Table("content_class AS link").Joins("JOIN class ON class.id=link.class_id").Where("link.mid=? AND link.rid=?", mid, rid).Order("link.sort,link.class_id").Pluck("class.name", &names).Error
	return names, err
}
func (reader gormRowReader) Persons(ctx context.Context, id int) ([]meilisync.Person, error) {
	var rows []meilisync.Person
	err := reader.db.WithContext(ctx).Table("vod_person").Select("role,name").Where("vod_id=?", id).Order("sort,id").Find(&rows).Error
	return rows, err
}
