package unlock

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Purchases struct{ DB *gorm.DB }
type transactionStore struct{ tx *gorm.DB }

func Pricing(ctx context.Context, db *gorm.DB, module string) (bool, error) {
	whole := DefaultPointsType(module)
	var config struct{ Value string }
	if err := db.WithContext(ctx).Table("config").Select("value").Where("scope='user' AND name=?", module+"_points_type").Limit(1).Find(&config).Error; err != nil {
		return false, err
	}
	if config.Value != "" {
		if err := json.Unmarshal([]byte(config.Value), &whole); err != nil {
			return false, err
		}
	}
	return whole, nil
}

func (service Purchases) Unlock(ctx context.Context, uid int64, mid, dimension string, id uint32, sid, nid int) (*UnlockResult, error) {
	if !ValidDimension(mid, dimension) {
		return nil, ErrUnknownTarget
	}
	if uid <= 0 || id == 0 {
		return nil, ErrNotFound
	}
	var result *UnlockResult
	err := service.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user struct{ ID int64 }
		if err := tx.Table("user").Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id=? AND status=1", uid).Take(&user).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return err
		}
		whole, err := Pricing(ctx, tx, mid)
		if err != nil {
			return err
		}
		scope := New(func(string) bool { return whole }, func(ctx context.Context, target uint32) (*ArtContent, error) {
			var art ArtContent
			err := tx.Table("art").Select("title,note,content").Where("id=?", target).Take(&art).Error
			return &art, err
		}, func(ctx context.Context, target uint32, source, number int) (bool, error) {
			table, column := "vod_play_url", "vod_id"
			if mid == MidManga {
				table, column = "manga_chapter", "manga_id"
			} else if dimension == DimensionDown {
				table = "vod_down_url"
			}
			var count int64
			err := tx.Table(table).Where(column+"=? AND sid=? AND nid=?", target, source, number).Count(&count).Error
			return count > 0, err
		})
		lookup := func(ctx context.Context, module string, target uint32) (*PriceRow, error) {
			fields := "points,points_detail"
			if module == MidVod {
				fields = "points,points_play,points_down"
			}
			var row PriceRow
			err := tx.Table(module).Clauses(clause.Locking{Strength: "SHARE"}).Select(fields).Where("id=? AND status=1 AND recycled_at IS NULL AND group_id=0", target).Take(&row).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, nil
			}
			return &row, err
		}
		store := transactionStore{tx: tx}
		result, err = NewUnlockService(scope, lookup, store, store).Unlock(ctx, uid, mid, dimension, id, sid, nid)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (store transactionStore) IsUnlocked(ctx context.Context, uid int64, mid, dimension string, id uint32, sid, nid int) (bool, error) {
	var count int64
	err := store.tx.WithContext(ctx).Table("content_unlock").Where("user_id=? AND mid=? AND dimension=? AND target_id=? AND sid=? AND nid=?", uid, mid, dimension, id, sid, nid).Count(&count).Error
	return count > 0, err
}

func (store transactionStore) Record(ctx context.Context, uid int64, bizType, key string, delta int64, bizID, remark string) (LedgerRecord, error) {
	full := ledger.BuildIdempotencyKey(bizType, uid, key)
	account := ledger.NewGormStore(store.tx)
	prior, err := account.FindByIdempotencyKey(ctx, full)
	if err != nil {
		return LedgerRecord{}, err
	}
	if prior != nil {
		return LedgerRecord{ID: prior.ID, Replayed: true}, nil
	}
	applied, err := account.ApplyDeltaInTx(ctx, store.tx, ledger.DeltaOp{UID: uid, BizType: bizType, IdempotencyKey: full, Delta: delta, BizID: bizID, Remark: remark})
	return LedgerRecord{ID: applied.Entry.ID, Replayed: applied.Replay}, err
}

func (store transactionStore) Unlock(ctx context.Context, request UnlockRequest, account Ledger) (UnlockOutcome, error) {
	entry, err := account.Record(ctx, request.UserID, BizContentUnlock, request.IdempotencyKey, -request.Points, request.IdempotencyKey, UnlockRemark)
	if err != nil {
		return UnlockOutcome{}, err
	}
	if entry.Replayed {
		return UnlockOutcome{Replayed: true, LedgerID: entry.ID}, nil
	}
	err = store.tx.WithContext(ctx).Exec("INSERT INTO content_unlock(user_id,mid,dimension,target_id,sid,nid,points,created_at) VALUES(?,?,?,?,?,?,?,CURRENT_TIMESTAMP)", request.UserID, request.Mid, request.Dimension, request.TargetID, request.Sid, request.Nid, request.Points).Error
	return UnlockOutcome{LedgerID: entry.ID, Points: request.Points}, err
}
