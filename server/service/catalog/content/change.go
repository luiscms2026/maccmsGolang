package content

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"slices"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrBatchInvalid = errors.New("content: invalid batch")
	ErrBatchType    = errors.New("content: invalid batch category")
	ErrBatchStore   = errors.New("content: missing batch store")
)

type batchChange struct {
	columns map[string]any
	hits    func() uint32
}

func parseChange(entity Entity, set map[string]any) (batchChange, error) {
	change := batchChange{columns: make(map[string]any)}
	limits := map[string]uint32{"level": 9, "status": 1}
	switch entity {
	case Actor, Art, Manga, Website:
		limits["type_id"] = math.MaxUint16
		limits["is_locked"] = 1
	case Role:
		limits["is_locked"] = 1
	case Topic:
	default:
		return batchChange{}, ErrBatchInvalid
	}
	for key, raw := range set {
		if key == "hits_random" {
			bounds, _ := raw.(map[string]any)
			low, lowOK := BatchUint(bounds["min"], math.MaxUint32)
			high, highOK := BatchUint(bounds["max"], math.MaxUint32)
			if len(bounds) != 2 || !lowOK || !highOK || low > high {
				return batchChange{}, ErrBatchInvalid
			}
			change.hits = func() uint32 { return low + uint32(rand.Uint64N(uint64(high-low)+1)) }
			continue
		}
		limit, allowed := limits[key]
		value, valid := BatchUint(raw, limit)
		if !allowed || !valid || (key == "type_id" && value == 0) {
			return batchChange{}, ErrBatchInvalid
		}
		change.columns[key] = value
	}
	return change, nil
}

func ApplyBatch(ctx context.Context, db *gorm.DB, invalidator WriteInvalidator, entity Entity, ids []int32, set map[string]any) (BatchResult, error) {
	var empty BatchResult
	if len(ids) == 0 || len(ids) > 1000 || slices.Min(ids) <= 0 || len(set) == 0 {
		return empty, ErrBatchInvalid
	}
	change, err := parseChange(entity, set)
	if err != nil {
		return empty, err
	}
	if db == nil {
		return empty, ErrBatchStore
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	result := BatchResult{Matched: len(ids), SkippedIDs: []int32{}}
	updated := make([]int32, 0, len(ids))
	oldTypes := make(map[int32]int32, len(ids))
	var category struct{ ID, Pid int32 }
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if typeID, move := change.columns["type_id"]; move {
			err := tx.Table("type").Clauses(clause.Locking{Strength: "SHARE"}).Where("id = ? AND mid = ?", typeID, entity.Mid).Take(&category).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrBatchType
			}
			if err != nil {
				return err
			}
			change.columns["type_id_1"] = category.Pid
		}
		var rows []struct{ ID, TypeID int32 }
		fields := []string{"id"}
		categorized := entity != Role && entity != Topic
		if categorized {
			fields = append(fields, "type_id")
		}
		if err := tx.Table(entity.Name).Clauses(clause.Locking{Strength: "UPDATE"}).Select(fields).Where("id IN ?", ids).Order("id").Find(&rows).Error; err != nil {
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
			write := tx.Table(entity.Name).Where("id = ?", id).UpdateColumns(change.columns)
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
	if invalidator != nil && len(updated) > 0 {
		_ = invalidator.BumpDomain(ctx, entity.Name)
		for _, id := range updated {
			previous := oldTypes[id]
			var prior *int32
			if entity != Role && entity != Topic {
				prior = &previous
			}
			_ = invalidator.InvalidateContent(ctx, entity.Name, id, prior)
			if category.ID != 0 && category.ID != previous {
				_ = invalidator.InvalidateContent(ctx, entity.Name, id, &category.ID)
			}
		}
		invalidator.SyncMeili(ctx, int(entity.Mid), updated)
	}
	return result, nil
}
