package actor

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"slices"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type batchChange struct {
	columns map[string]any
	hits    func() uint32
}

func parseChange(set map[string]any) (batchChange, error) {
	change := batchChange{columns: make(map[string]any)}
	limits := map[string]uint32{"level": LevelMax, "status": StatusMax, "is_locked": IsLockedMax, "type_id": math.MaxUint16}
	for key, raw := range set {
		if key == "hits_random" {
			bounds, _ := raw.(map[string]any)
			low, lowOK := content.BatchUint(bounds["min"], math.MaxUint32)
			high, highOK := content.BatchUint(bounds["max"], math.MaxUint32)
			if len(bounds) != 2 || !lowOK || !highOK || low > high {
				return batchChange{}, ErrValidationFailed
			}
			change.hits = func() uint32 { return low + uint32(rand.Uint64N(uint64(high-low)+1)) }
			continue
		}
		limit, allowed := limits[key]
		value, valid := content.BatchUint(raw, limit)
		if !allowed || !valid || (key == "type_id" && value == 0) {
			return batchChange{}, ErrValidationFailed
		}
		change.columns[key] = value
	}
	return change, nil
}

func (manager *Manager) Batch(ctx context.Context, ids []int32, set map[string]any) (content.BatchResult, error) {
	var empty content.BatchResult
	if len(ids) == 0 || len(ids) > 1000 || slices.Min(ids) <= 0 || len(set) == 0 {
		return empty, ErrValidationFailed
	}
	change, err := parseChange(set)
	if err != nil {
		return empty, err
	}
	if manager.txDB == nil {
		return empty, errMissingDependency
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	result := content.BatchResult{Matched: len(ids), SkippedIDs: []int32{}}
	updated := make([]int32, 0, len(ids))
	oldTypes := make(map[int32]int32, len(ids))
	var category typeRow
	err = manager.txDB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if typeID, move := change.columns["type_id"]; move {
			err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Where("id = ? AND mid = ?", typeID, MID).Take(&category).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTypeInvalid
			}
			if err != nil {
				return err
			}
			change.columns["type_id_1"] = category.Pid
		}
		var rows []actorRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "type_id").Where("id IN ?", ids).Order("id").Find(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			oldTypes[row.ID] = row.TypeID
		}
		for _, id := range ids {
			if _, found := oldTypes[id]; !found {
				result.SkippedIDs = append(result.SkippedIDs, id)
				continue
			}
			if change.hits != nil {
				change.columns["hits"] = change.hits()
			}
			write := tx.Model(&actorRow{}).Where("id = ?", id).UpdateColumns(change.columns)
			if write.Error != nil {
				return write.Error
			}
			if write.RowsAffected == 0 {
				result.SkippedIDs = append(result.SkippedIDs, id)
				continue
			}
			updated = append(updated, id)
		}
		return nil
	})
	if err != nil {
		return empty, err
	}
	result.Updated, result.Skipped = len(updated), len(result.SkippedIDs)
	if manager.invalidator != nil && len(updated) > 0 {
		_ = manager.invalidator.BumpDomain(ctx, CacheDomain)
		for _, id := range updated {
			previous := oldTypes[id]
			_ = manager.invalidator.InvalidateContent(ctx, CacheDomain, id, &previous)
			if category.ID != 0 && category.ID != previous {
				_ = manager.invalidator.InvalidateContent(ctx, CacheDomain, id, &category.ID)
			}
		}
		manager.invalidator.SyncMeili(ctx, int(MID), updated)
	}
	return result, nil
}
