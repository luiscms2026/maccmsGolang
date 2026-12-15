// Package cataloglinks is the D03 integration slice that wires the friend-link
// (links) and website-directory (website) service packages to a shared,
// SQLite-backed Store and verifies the public-read ("公开读") contract end to
// end:
//
//   - 友链 (GET /api/links): only status=1 rows are returned, optionally
//     narrowed by type∈{0,1} (any other value → validation_failed/422),
//     ordered sort ASC, id ASC, with the per-language name resolution and its
//     name_fallback flag (v11 LinkService::publicList / ApiLinkHttpTest).
//   - 导航 (website): the public navigation exposes only approved and
//     non-recycled rows (status=1 AND recycled_at IS NULL), and the
//     recycle/restore/delete transitions keep that query consistent
//     (v11 WebsitePublicService::visibleQuery + WebsiteService recycle rules).
//
// The package owns only the persistence wiring (the Store adapters) and the
// integration tests. No business rule is re-implemented here: the links
// service does the status/type/sort/fallback decisions and the website service
// does the recycle/restore/delete rules; both are driven as-is over the
// adapter below. The adapters speak the real `link` / `link_i18n` / `website`
// column shapes, so the same SQL is portable to MySQL via GORM's dialect.
package cataloglinks

import (
	"context"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/links"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/website"
	"gorm.io/gorm"
)

// linkRow is the GORM scan shape for the `link` columns the public-read slice
// touches (20260910000007_create_actor_topic_website_live_tables.php:304 plus
// the later `status` column 20260918001101_add_status_to_link_and_vod_play_fail.php).
type linkRow struct {
	ID     int32  `gorm:"column:id"`
	Type   int8   `gorm:"column:type"`
	Name   string `gorm:"column:name"`
	URL    string `gorm:"column:url"`
	Logo   string `gorm:"column:logo"`
	Sort   int16  `gorm:"column:sort"`
	Status int8   `gorm:"column:status"`
}

// linksStore adapts the `link` / `link_i18n` tables to links.Store. The
// status=1 filter lives here (the Store contract), mirroring how v11
// LinkService::publicList applies `where('status', 1)`.
type linksStore struct{ db *gorm.DB }

// NewLinksStore returns a links.Store backed by db.
func NewLinksStore(db *gorm.DB) links.Store {
	return &linksStore{db: db}
}

// ListPublic implements links.Store: enabled rows (status=1), optionally
// narrowed to a single type. Ordering is left to the service (SortLinks).
func (s *linksStore) ListPublic(ctx context.Context, typeFilter *int8) ([]links.Link, error) {
	q := s.db.WithContext(ctx).Table("link").Where("status = ?", 1)
	if typeFilter != nil {
		q = q.Where("type = ?", *typeFilter)
	}
	var rows []linkRow
	if err := q.Select("id, type, name, url, logo, sort, status").Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]links.Link, len(rows))
	for i, r := range rows {
		out[i] = links.Link{
			ID: r.ID, Type: r.Type, Name: r.Name,
			URL: r.URL, Logo: r.Logo, Sort: r.Sort, Status: r.Status,
		}
	}
	return out, nil
}

// Names implements links.Store: the link_i18n name for each id in lang. A row
// with an empty name is still returned (id → ""); the service treats an empty
// value as "no translation" and falls back, matching v11 pick's null-or-empty
// check (LinkService::i18nForIds keeps the full row regardless of name).
func (s *linksStore) Names(ctx context.Context, ids []int32, lang string) (map[int32]string, error) {
	var rows []struct {
		LinkID int32  `gorm:"column:link_id"`
		Name   string `gorm:"column:name"`
	}
	if err := s.db.WithContext(ctx).Table("link_i18n").
		Select("link_id, name").
		Where("link_id IN ? AND lang = ?", ids, lang).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int32]string, len(rows))
	for _, r := range rows {
		out[r.LinkID] = r.Name
	}
	return out, nil
}

// websiteStore adapts the `website` table to website.Store. Only the columns
// the status/recycle rules need are modelled (id, status, recycled_at); the
// remaining website columns carry no information for this slice.
type websiteStore struct{ db *gorm.DB }

// NewWebsiteStore returns a website.Store backed by db.
func NewWebsiteStore(db *gorm.DB) website.Store {
	return &websiteStore{db: db}
}

// Recycle implements website.Store: set recycled_at on the non-recycled rows
// among ids (v11 whereNull guard) and report how many rows actually changed.
func (s *websiteStore) Recycle(ctx context.Context, ids []int32, at time.Time) (int, error) {
	res := s.db.WithContext(ctx).Table("website").
		Where("id IN ? AND recycled_at IS NULL", ids).
		Update("recycled_at", at)
	if res.Error != nil {
		return 0, res.Error
	}
	return int(res.RowsAffected), nil
}

// Restore implements website.Store: clear recycled_at on the recycled rows
// among ids and report how many rows actually changed.
func (s *websiteStore) Restore(ctx context.Context, ids []int32) (int, error) {
	res := s.db.WithContext(ctx).Table("website").
		Where("id IN ? AND recycled_at IS NOT NULL", ids).
		Updates(map[string]interface{}{"recycled_at": nil})
	if res.Error != nil {
		return 0, res.Error
	}
	return int(res.RowsAffected), nil
}

// PurgeRecycled implements website.Store. The all-or-nothing check runs before
// any deletion inside one transaction: if any id refers to an existing,
// non-recycled row the whole batch is rejected (hasLive=true) and nothing is
// deleted; otherwise the recycled rows are physically deleted and their ids
// returned in ascending order. Ids that do not exist are ignored.
func (s *websiteStore) PurgeRecycled(ctx context.Context, ids []int32) ([]int32, bool, error) {
	var deleted []int32
	hasLive := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var live int64
		if err := tx.Table("website").
			Where("id IN ? AND recycled_at IS NULL", ids).
			Count(&live).Error; err != nil {
			return err
		}
		if live > 0 {
			hasLive = true
			return nil
		}
		if err := tx.Table("website").Select("id").
			Where("id IN ? AND recycled_at IS NOT NULL", ids).
			Order("id ASC").
			Scan(&deleted).Error; err != nil {
			return err
		}
		return tx.Table("website").
			Where("id IN ? AND recycled_at IS NOT NULL", ids).
			Delete(nil).Error
	})
	if err != nil {
		return nil, false, err
	}
	return deleted, hasLive, nil
}

// websiteRow is the GORM scan shape for the public-read visibility query.
type websiteRow struct {
	ID         int32      `gorm:"column:id"`
	Status     int8       `gorm:"column:status"`
	RecycledAt *time.Time `gorm:"column:recycled_at"`
}

// VisibleWebsites returns the website rows publicly visible in the navigation
// directory: approved (status=1) and not recycled (recycled_at IS NULL),
// mirroring v11 WebsitePublicService::visibleQuery(). Rows are returned as
// website.Row so callers can cross-check website.Visible on each row. The
// name/sub i18n overlay and the remaining list filters are out of scope for
// this slice (no Go counterpart exists yet).
func VisibleWebsites(ctx context.Context, db *gorm.DB) ([]website.Row, error) {
	var rows []websiteRow
	if err := db.WithContext(ctx).Table("website").
		Where("status = ? AND recycled_at IS NULL", 1).
		Order("id ASC").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]website.Row, len(rows))
	for i, r := range rows {
		out[i] = website.Row{ID: r.ID, Status: website.Status(r.Status), RecycledAt: r.RecycledAt}
	}
	return out, nil
}
