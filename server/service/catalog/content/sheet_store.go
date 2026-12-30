package content

import (
	"context"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"strings"
	"time"
	"unicode"
)

func UpdateSheetRow(ctx context.Context, db *gorm.DB, inv WriteInvalidator, resource string, row SheetRow) error {
	entity, ok := batchResources[resource]
	if !ok || row.Name == "" || strings.IndexFunc(row.Name, func(char rune) bool { return unicode.IsControl(char) || unicode.Is(unicode.Cf, char) }) >= 0 {
		return ErrSheet
	}
	var previous struct{ TypeID int32 }
	var category struct{ Pid int32 }
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Table("type").Clauses(clause.Locking{Strength: "SHARE"}).Select("pid").Where("id=? AND mid=?", row.TypeID, entity.Mid).Take(&category).Error; err != nil {
			return err
		}
		if err := tx.Table(resource).Clauses(clause.Locking{Strength: "UPDATE"}).Select("type_id").Where("id=? AND recycled_at IS NULL", row.ID).Take(&previous).Error; err != nil {
			return err
		}
		return tx.Table(resource).Where("id=?", row.ID).Updates(map[string]any{"name": row.Name, "type_id": row.TypeID, "type_id_1": category.Pid, "updated_at": time.Now()}).Error
	})
	if err != nil {
		return err
	}
	_ = inv.BumpDomain(ctx, resource)
	_ = inv.InvalidateContent(ctx, resource, row.ID, &previous.TypeID)
	if row.TypeID != previous.TypeID {
		_ = inv.InvalidateContent(ctx, resource, row.ID, &row.TypeID)
	}
	inv.SyncMeili(ctx, int(entity.Mid), []int32{row.ID})
	return nil
}
