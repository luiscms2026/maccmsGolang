package typebatch

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/i18n"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/taxonomy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/tree"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/typeextend"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"time"
)

type TreeStore struct{ DB *gorm.DB }
type BatchStore struct{ DB *gorm.DB }
type ExtendStore struct{ DB *gorm.DB }
type TranslationStore struct{ DB *gorm.DB }

func (store TreeStore) List(ctx context.Context) ([]tree.Type, error) {
	var rows []tree.Type
	err := store.DB.WithContext(ctx).Table("type").Order("sort,id").Find(&rows).Error
	return rows, err
}
func (store TreeStore) Find(ctx context.Context, id int32) (*tree.Type, bool, error) {
	var row tree.Type
	result := store.DB.WithContext(ctx).Table("type").Where("id=?", id).Limit(1).Find(&row)
	return &row, result.RowsAffected == 1, result.Error
}
func (store TreeStore) ContentCounts(ctx context.Context) ([]tree.ContentCount, error) {
	var counts []tree.ContentCount
	for _, table := range taxonomy.ContentTables() {
		var group []tree.ContentCount
		if err := store.DB.WithContext(ctx).Table(table).Select("type_id,type_id_1,COUNT(*) AS count").Where("recycled_at IS NULL").Group("type_id,type_id_1").Scan(&group).Error; err != nil {
			return nil, err
		}
		counts = append(counts, group...)
	}
	return counts, nil
}
func (store TreeStore) ListContent(ctx context.Context, mid int8, id int32, page, perPage int) ([]tree.ContentItem, int64, error) {
	table := taxonomy.ContentTables()[mid]
	if table == "" {
		return nil, 0, tree.ErrValidationFailed
	}
	query := store.DB.WithContext(ctx).Table(table).Where("(type_id=? OR type_id_1=?) AND recycled_at IS NULL", id, id)
	var total int64
	var rows []tree.ContentItem
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	err := query.Order("id DESC").Limit(perPage).Offset((page - 1) * perPage).Find(&rows).Error
	return rows, total, err
}
func (store BatchStore) find(ctx context.Context, filter string, value any) (*Type, error) {
	var row Type
	err := store.DB.WithContext(ctx).Table("type").Where(filter, value).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &row, err
}
func (store BatchStore) Find(ctx context.Context, id int32) (*Type, error) {
	return store.find(ctx, "id=?", id)
}
func (store BatchStore) FindByEn(ctx context.Context, en string) (*Type, error) {
	return store.find(ctx, "en=?", en)
}
func (store BatchStore) ChildrenOf(ctx context.Context, ids []int32) ([]Type, error) {
	var rows []Type
	err := store.DB.WithContext(ctx).Table("type").Where("pid IN ?", ids).Find(&rows).Error
	return rows, err
}
func (store BatchStore) BatchUpdate(ctx context.Context, updates []BatchUpdate) error {
	return store.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rows []Type
		if err := tx.Table("type").Clauses(clause.Locking{Strength: "UPDATE"}).Order("id").Find(&rows).Error; err != nil {
			return err
		}
		for _, update := range updates {
			found := false
			for _, row := range rows {
				if row.ID == update.ID {
					found = true
				} else if row.En == update.En && update.En != "" {
					return ErrEnDuplicate
				}
			}
			if !found {
				return ErrNotFound
			}
			if err := tx.Table("type").Where("id=?", update.ID).Omit("id").Updates(update).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
func (store BatchStore) BatchStatus(ctx context.Context, ids []int32, status int8) error {
	return store.DB.WithContext(ctx).Table("type").Where("id IN ?", ids).Update("status", status).Error
}
func (store ExtendStore) Find(ctx context.Context, id int32) (*typeextend.TypeRow, bool, error) {
	row, found, err := (TreeStore{store.DB}).Find(ctx, id)
	if !found || err != nil {
		return nil, false, err
	}
	return &typeextend.TypeRow{ID: id, Mid: row.Mid, Pid: row.Pid, Extend: row.Extend}, true, nil
}
func (store ExtendStore) TranslationExtend(ctx context.Context, id int32, lang string) (map[string]any, bool, error) {
	var row struct {
		Extend map[string]any `gorm:"serializer:json"`
	}
	result := store.DB.WithContext(ctx).Table("type_i18n").Select("extend").Where("type_id=? AND lang=?", id, lang).Find(&row)
	return row.Extend, result.RowsAffected == 1, result.Error
}
func (store ExtendStore) Option(ctx context.Context, key string) ([]string, error) {
	var raw []string
	if err := store.DB.WithContext(ctx).Table("config").Where("scope=? AND name=?", "options", key).Pluck("value", &raw).Error; err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}
	var options []string
	err := json.Unmarshal([]byte(raw[0]), &options)
	return options, err
}
func (store TranslationStore) DefaultName(ctx context.Context, kind i18n.Kind, id int32) (string, bool, error) {
	if kind != i18n.KindType {
		return "", false, i18n.ErrNotFound
	}
	var name string
	result := store.DB.WithContext(ctx).Table("type").Select("name").Where("id=?", id).Scan(&name)
	return name, result.RowsAffected == 1, result.Error
}
func (store TranslationStore) Translations(ctx context.Context, kind i18n.Kind, id int32) (map[string]*i18n.Translation, error) {
	if kind != i18n.KindType {
		return nil, i18n.ErrNotFound
	}
	var rows []*i18n.Translation
	if err := store.DB.WithContext(ctx).Table("type_i18n").Select("type_id AS entity_id,lang,name,status,source,updated_at").Where("type_id=?", id).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := map[string]*i18n.Translation{}
	for _, row := range rows {
		out[row.Lang] = row
	}
	return out, nil
}
func (store TranslationStore) Translation(ctx context.Context, kind i18n.Kind, id int32, lang string) (*i18n.Translation, error) {
	rows, err := store.Translations(ctx, kind, id)
	return rows[lang], err
}
func (store TranslationStore) Upsert(ctx context.Context, kind i18n.Kind, id int32, lang, name string) (*i18n.Translation, error) {
	if kind != i18n.KindType {
		return nil, i18n.ErrNotFound
	}
	values := map[string]any{"type_id": id, "lang": lang, "name": name, "status": 1, "source": "manual", "updated_at": time.Now()}
	if err := store.DB.WithContext(ctx).Table("type_i18n").Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "type_id"}, {Name: "lang"}}, DoUpdates: clause.AssignmentColumns([]string{"name", "source", "status", "updated_at"})}).Create(values).Error; err != nil {
		return nil, err
	}
	return store.Translation(ctx, kind, id, lang)
}
