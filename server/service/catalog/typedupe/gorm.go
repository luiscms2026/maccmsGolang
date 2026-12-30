package typedupe

import (
	"context"
	"encoding/json"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"time"
)

type GormStore struct{ DB *gorm.DB }

func (store GormStore) DuplicateKeys(ctx context.Context) ([]DupKey, error) {
	var rows []DupKey
	err := store.DB.WithContext(ctx).Table("type").Select("name,pid,mid").Group("name,pid,mid").Having("COUNT(*)>1").Order("mid,pid,name").Scan(&rows).Error
	return rows, err
}
func (store GormStore) FindGroup(ctx context.Context, name string, pid int32, mid int8) ([]*Type, error) {
	var rows []*Type
	err := store.DB.WithContext(ctx).Table("type").Where("name=? AND pid=? AND mid=?", name, pid, mid).Order("id").Find(&rows).Error
	return rows, err
}
func (store GormStore) ContentCount(ctx context.Context, mid int8, id int32) (int, error) {
	table := contentTableByMid[mid]
	if table == "" {
		return 0, nil
	}
	var count int64
	err := store.DB.WithContext(ctx).Table(table).Where("type_id=?", id).Count(&count).Error
	return int(count), err
}
func (store GormStore) ChildCount(ctx context.Context, id int32) (int, error) {
	var count int64
	err := store.DB.WithContext(ctx).Table("type").Where("pid=?", id).Count(&count).Error
	return int(count), err
}
func (store GormStore) Clean(ctx context.Context, actions []CleanAction, adminID int32) (CleanOutcome, error) {
	var outcome CleanOutcome
	err := store.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rows []*Type
		if err := tx.Table("type").Clauses(clause.Locking{Strength: "UPDATE"}).Order("id").Find(&rows).Error; err != nil {
			return err
		}
		byID := map[int32]*Type{}
		for _, row := range rows {
			byID[row.ID] = row
		}
		backup := BackupPayload{Actions: actions}
		for _, action := range actions {
			keep := byID[action.KeepID]
			if keep == nil {
				return ErrNotFound
			}
			for _, id := range dedupe(action.DeleteIDs) {
				row := byID[id]
				if row == nil {
					return ErrNotFound
				}
				if id == keep.ID || row.Mid != keep.Mid || row.Name != keep.Name || row.Pid != keep.Pid {
					return ErrValidationFailed
				}
				backup.Types = append(backup.Types, *row)
				if table := contentTableByMid[row.Mid]; table != "" {
					result := tx.Table(table).Where("type_id=?", id).Updates(map[string]any{"type_id": keep.ID, "type_id_1": keep.Pid})
					if result.Error != nil {
						return result.Error
					}
					outcome.RepointedContent += int(result.RowsAffected)
					if err := tx.Table(table).Where("type_id_1=?", id).Update("type_id_1", keep.ID).Error; err != nil {
						return err
					}
				}
				delete(byID, id)
				outcome.DeletedIDs = append(outcome.DeletedIDs, id)
				for _, other := range byID {
					if other.Pid == id {
						other.Pid = keep.ID
						outcome.RepointedChildren++
						if err := tx.Table("type").Where("id=?", other.ID).Update("pid", keep.ID).Error; err != nil {
							return err
						}
					}
					if contains(other.UnionIDs, id) {
						other.UnionIDs = repointUnionIDs(other.UnionIDs, id, keep.ID)
						encoded, err := json.Marshal(other.UnionIDs)
						if err != nil {
							return err
						}
						if err := tx.Table("type").Where("id=?", other.ID).Update("union_ids", string(encoded)).Error; err != nil {
							return err
						}
						backup.Repointed.UnionIDs++
					}
				}
			}
		}
		outcome.Deleted = len(outcome.DeletedIDs)
		backup.Repointed.Content = outcome.RepointedContent
		backup.Repointed.Children = outcome.RepointedChildren
		if err := tx.Table("type_i18n").Clauses(clause.Locking{Strength: "UPDATE"}).Where("type_id IN ?", outcome.DeletedIDs).Find(&backup.I18n).Error; err != nil {
			return err
		}
		payload, err := MarshalPayload(backup)
		if err != nil {
			return err
		}
		record := struct {
			ID, AdminID  int32
			DeletedCount int
			Payload      string
			CreatedAt    time.Time
		}{AdminID: adminID, DeletedCount: outcome.Deleted, Payload: string(payload), CreatedAt: time.Now()}
		if err := tx.Table("type_clean_backup").Create(&record).Error; err != nil {
			return err
		}
		outcome.BackupID = record.ID
		if err := tx.Exec("DELETE FROM type_i18n WHERE type_id IN ?", outcome.DeletedIDs).Error; err != nil {
			return err
		}
		return tx.Exec("DELETE FROM `type` WHERE id IN ?", outcome.DeletedIDs).Error
	})
	if err != nil {
		return CleanOutcome{}, err
	}
	return outcome, nil
}
