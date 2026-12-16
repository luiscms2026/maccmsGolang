package livegorm

import (
	"context"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/channels"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/channelwrite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ChannelWriteStore adapts channelwrite.Store to a *gorm.DB over the live,
// live_category, live_url and live_i18n tables. Save and Delete each run in one
// transaction (v11 DeadlockRetry + Db::transaction): Save replaces the url rows
// delete-then-insert under the (live_id,sort) UK and upserts/deletes only the
// listed i18n languages; Delete physically cascades live_url and live_i18n
// before the live rows.
type ChannelWriteStore struct {
	db  *gorm.DB
	now func() time.Time
}

// NewChannelWriteStore returns a ChannelWriteStore backed by db.
func NewChannelWriteStore(db *gorm.DB) *ChannelWriteStore {
	return &ChannelWriteStore{db: db, now: time.Now}
}

var _ channelwrite.Store = (*ChannelWriteStore)(nil)

// FindLive implements channelwrite.Store.
func (s *ChannelWriteStore) FindLive(ctx context.Context, id uint32) (*channelwrite.Channel, error) {
	var m Live
	err := s.db.WithContext(ctx).Where("id = ?", id).Take(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ch := modelToChannel(&m)
	return &ch, nil
}

// CategoryExists implements channelwrite.Store.
func (s *ChannelWriteStore) CategoryExists(ctx context.Context, id uint32) (bool, error) {
	var cnt int64
	if err := s.db.WithContext(ctx).Model(&LiveCategory{}).Where("id = ?", id).Count(&cnt).Error; err != nil {
		return false, err
	}
	return cnt > 0, nil
}

// Save implements channelwrite.Store. It creates (ch.ID==0) or updates the
// live row, replaces its live_url rows (delete-then-insert) and applies its
// live_i18n changes (upsert/delete only the listed languages, keep the rest),
// then re-reads the dependent rows to assemble the persisted detail (urls sort
// ASC, i18n lang ASC).
func (s *ChannelWriteStore) Save(ctx context.Context, ch *channelwrite.Channel, urls []channels.URL, i18n []channelwrite.I18nEntry) (*channelwrite.Detail, error) {
	now := s.now()
	var detail *channelwrite.Detail
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		id := ch.ID
		if id == 0 {
			m := Live{
				CateID: ch.CateID, Name: ch.Name, Sub: ch.Sub, En: ch.En,
				Pic: ch.Pic, Status: ch.Status, IsLocked: ch.IsLocked,
				Sort: uint16(ch.Sort), Level: ch.Level,
				Blurb: ch.Blurb, Content: strPtr(ch.Content),
				Created: &now, Updated: &now,
			}
			if err := tx.Create(&m).Error; err != nil {
				return err
			}
			id = m.ID
		} else {
			if err := tx.Model(&Live{}).Where("id = ?", id).Updates(map[string]any{
				"cate_id": ch.CateID, "name": ch.Name, "sub": ch.Sub, "en": ch.En,
				"pic": ch.Pic, "status": ch.Status, "is_locked": ch.IsLocked,
				"sort": uint16(ch.Sort), "level": ch.Level,
				"blurb": ch.Blurb, "content": strPtr(ch.Content),
				"updated_at": now,
			}).Error; err != nil {
				return err
			}
		}

		// urls — full replace under the (live_id, sort) UK.
		if err := tx.Where("live_id = ?", id).Delete(&LiveURL{}).Error; err != nil {
			return err
		}
		for _, u := range urls {
			if err := tx.Create(&LiveURL{
				LiveID: id, Sort: uint16(u.Sort),
				Quality: u.Quality, Protocol: u.Protocol, URL: u.URL,
			}).Error; err != nil {
				return err
			}
		}

		// i18n — keep-if-absent: upsert/delete only the listed languages.
		for _, e := range i18n {
			if e.Delete {
				if err := tx.Where("live_id = ? AND lang = ?", id, e.Lang).Delete(&LiveI18n{}).Error; err != nil {
					return err
				}
				continue
			}
			m := LiveI18n{
				LiveID: id, Lang: e.Lang,
				Name: e.Name, Sub: e.Sub, Blurb: e.Blurb,
				Content: strPtr(e.Content),
				Status:  1, Source: "manual",
				Updated: &now,
			}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "live_id"}, {Name: "lang"}},
				DoUpdates: clause.AssignmentColumns([]string{"name", "sub", "blurb", "content", "status", "source", "updated_at"}),
			}).Create(&m).Error; err != nil {
				return err
			}
		}

		var err error
		detail, err = assembleDetail(tx, ctx, *ch, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return detail, nil
}

// Delete implements channelwrite.Store. It physically deletes the live rows
// whose ids exist and, in the same transaction, their live_url and live_i18n
// rows, returning the number of deleted channels (missing ids ignored,
// duplicates counted once — v11 whereIn + per-row cascade).
func (s *ChannelWriteStore) Delete(ctx context.Context, ids []uint32) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	var deleted int64
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("live_id IN ?", ids).Delete(&LiveURL{}).Error; err != nil {
			return err
		}
		if err := tx.Where("live_id IN ?", ids).Delete(&LiveI18n{}).Error; err != nil {
			return err
		}
		res := tx.Where("id IN ?", ids).Delete(&Live{})
		if res.Error != nil {
			return res.Error
		}
		deleted = res.RowsAffected
		return nil
	})
	if err != nil {
		return 0, err
	}
	return int(deleted), nil
}

// BatchUpdate implements channelwrite.Store: UPDATE ... WHERE id IN with only
// the batch columns (status/is_locked/sort/cate_id), no updated_at touch (v11
// processBatchChunk updates the raw columns only). Missing ids are ignored.
func (s *ChannelWriteStore) BatchUpdate(ctx context.Context, ids []uint32, set channelwrite.BatchSet) error {
	if len(ids) == 0 {
		return nil
	}
	updates := map[string]any{}
	if set.Status != nil {
		updates["status"] = *set.Status
	}
	if set.IsLocked != nil {
		updates["is_locked"] = *set.IsLocked
	}
	if set.Sort != nil {
		updates["sort"] = uint16(*set.Sort)
	}
	if set.CateID != nil {
		updates["cate_id"] = *set.CateID
	}
	if len(updates) == 0 {
		return nil
	}
	return s.db.WithContext(ctx).Model(&Live{}).Where("id IN ?", ids).Updates(updates).Error
}

// assembleDetail re-reads the dependent rows within the transaction and builds
// the persisted detail: the channel plus urls ordered by sort ASC and i18n
// ordered by lang ASC (v11 LiveService::detail).
func assembleDetail(tx *gorm.DB, ctx context.Context, ch channelwrite.Channel, id uint32) (*channelwrite.Detail, error) {
	var urls []LiveURL
	if err := tx.WithContext(ctx).Where("live_id = ?", id).Order("sort ASC").Find(&urls).Error; err != nil {
		return nil, err
	}
	var i18ns []LiveI18n
	if err := tx.WithContext(ctx).Where("live_id = ?", id).Order("lang ASC").Find(&i18ns).Error; err != nil {
		return nil, err
	}

	d := &channelwrite.Detail{Channel: ch}
	d.Channel.ID = id
	d.URLs = make([]channels.URL, 0, len(urls))
	for _, u := range urls {
		d.URLs = append(d.URLs, channels.URL{
			Sort: int(u.Sort), Quality: u.Quality, Protocol: u.Protocol, URL: u.URL,
		})
	}
	d.I18n = make([]channelwrite.I18nEntry, 0, len(i18ns))
	for _, e := range i18ns {
		d.I18n = append(d.I18n, channelwrite.I18nEntry{
			Lang: e.Lang, Name: e.Name, Sub: e.Sub, Blurb: e.Blurb, Content: derefStr(e.Content),
		})
	}
	return d, nil
}

func modelToChannel(m *Live) channelwrite.Channel {
	return channelwrite.Channel{
		ID: m.ID, CateID: m.CateID,
		Name: m.Name, Sub: m.Sub, En: m.En, Pic: m.Pic,
		Status: m.Status, IsLocked: m.IsLocked,
		Sort: uint32(m.Sort), Level: m.Level,
		Blurb: m.Blurb, Content: derefStr(m.Content),
	}
}
