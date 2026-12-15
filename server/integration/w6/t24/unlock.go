// Package t24 is the D09 trade content-unlock scope-rules integration slice
// (内容解锁范围规则). It cross-package verifies the read-only
// service/trade/unlock module by wiring its injected storage hooks
// (ArtRowLookup / EpisodeExists) to the real GORM tables that v11
// ContentUnlockService::coordinatesExist consults — art, vod_play_url,
// vod_down_url and manga_chapter — over isolated synthetic data.
//
// It owns only the storage wiring (the adapter) plus the per-(mid,dimension)
// routing that the hook signature forces. Every scope rule — VALID_DIMENSIONS,
// resolvePrice, isPerEpisode, requiresCoordinates, coordinates, ArtPages and
// the sid/nid short-circuits — stays in service/trade/unlock; nothing is
// re-modeled here.
//
// Out of scope and left to the integrator (the full unlock write path, which
// needs the 18-domain PointsLedgerService and a transaction): the
// content_unlock insert, the already-unlocked idempotent lookup, the
// down-quota exchange, the invite-commission hook and the `buy` access log.
package t24

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/unlock"
	"gorm.io/gorm"
)

// artRow is the projection of the `art` columns coordinatesExist reads
// (title, note, content). They are nullable in the v11 schema, hence *string:
// a NULL page field is an empty page list (0 pages), exactly like v11's
// `(string) null === ”`.
type artRow struct {
	ID      uint32  `gorm:"column:id;primaryKey"`
	Title   *string `gorm:"column:title"`
	Note    *string `gorm:"column:note"`
	Content *string `gorm:"column:content"`
}

// TableName pins the table to v11's `art`.
func (artRow) TableName() string { return "art" }

// mangaChapterRow is the (manga_id, sid, nid) key shape of manga_chapter.
type mangaChapterRow struct {
	ID      uint32 `gorm:"column:id;primaryKey"`
	MangaID uint32 `gorm:"column:manga_id"`
	SID     int    `gorm:"column:sid"`
	NID     int    `gorm:"column:nid"`
}

// TableName pins the table to v11's `manga_chapter`.
func (mangaChapterRow) TableName() string { return "manga_chapter" }

// vodPlayURLRow is the (vod_id, sid, nid) key shape of vod_play_url.
type vodPlayURLRow struct {
	ID    uint32 `gorm:"column:id;primaryKey"`
	VodID uint32 `gorm:"column:vod_id"`
	SID   int    `gorm:"column:sid"`
	NID   int    `gorm:"column:nid"`
}

// TableName pins the table to v11's `vod_play_url`.
func (vodPlayURLRow) TableName() string { return "vod_play_url" }

// vodDownURLRow is the (vod_id, sid, nid) key shape of vod_down_url.
type vodDownURLRow struct {
	ID    uint32 `gorm:"column:id;primaryKey"`
	VodID uint32 `gorm:"column:vod_id"`
	SID   int    `gorm:"column:sid"`
	NID   int    `gorm:"column:nid"`
}

// TableName pins the table to v11's `vod_down_url`.
func (vodDownURLRow) TableName() string { return "vod_down_url" }

// Adapter wires unlock.Service's storage hooks to the real content tables.
type Adapter struct {
	db *gorm.DB
}

// NewAdapter returns an Adapter backed by db.
func NewAdapter(db *gorm.DB) *Adapter {
	return &Adapter{db: db}
}

// ServiceFor returns the unlock.Service whose CoordinateExists consults the
// exact table v11 coordinatesExist uses for mid:dimension:
//
//	art:view   -> art (page count from title/note/content)
//	vod:play   -> vod_play_url
//	vod:down   -> vod_down_url
//	manga:view -> manga_chapter
//
// unlock.EpisodeExists carries only (targetID, sid, nid) — no mid/dimension —
// so a single Service cannot tell manga_chapter apart from vod_play_url and
// vod_down_url. The integrator must therefore obtain the Service for the exact
// mid:dimension it is about to check; ServiceFor is that routing. vod:view is
// never per-episode (RequiresCoordinates is always false), so its Service may
// reuse the play hook without effect.
func (a *Adapter) ServiceFor(mid, dimension string, pointsType unlock.PointsType) *unlock.Service {
	switch mid {
	case unlock.MidArt:
		return unlock.New(pointsType, a.artRowLookup(), nil)
	case unlock.MidManga:
		return unlock.New(pointsType, nil, a.episodeExists(&mangaChapterRow{}, "manga_id"))
	case unlock.MidVod:
		if dimension == unlock.DimensionDown {
			return unlock.New(pointsType, nil, a.episodeExists(&vodDownURLRow{}, "vod_id"))
		}
		return unlock.New(pointsType, nil, a.episodeExists(&vodPlayURLRow{}, "vod_id"))
	default:
		return unlock.New(pointsType, nil, nil)
	}
}

// artRowLookup implements unlock.ArtRowLookup over `art`: it fetches the
// page-bearing fields and maps NULL columns to "" (0 pages), matching v11's
// empty-string special case in the page count.
func (a *Adapter) artRowLookup() unlock.ArtRowLookup {
	return func(ctx context.Context, targetID uint32) (*unlock.ArtContent, error) {
		var row artRow
		err := a.db.WithContext(ctx).Where("id = ?", targetID).First(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return &unlock.ArtContent{
			Title:   deref(row.Title),
			Note:    deref(row.Note),
			Content: deref(row.Content),
		}, nil
	}
}

// episodeExists implements unlock.EpisodeExists over the table named by model,
// with ownerColumn as the owner id column (manga_id or vod_id). It mirrors
// v11's `where(owner)->where(sid)->where(nid)->count() > 0` existence check.
func (a *Adapter) episodeExists(model any, ownerColumn string) unlock.EpisodeExists {
	return func(ctx context.Context, targetID uint32, sid, nid int) (bool, error) {
		var n int64
		err := a.db.WithContext(ctx).Model(model).
			Where(ownerColumn+" = ?", targetID).
			Where("sid = ?", sid).
			Where("nid = ?", nid).
			Count(&n).Error
		if err != nil {
			return false, err
		}
		return n > 0, nil
	}
}

// deref converts a nullable column into its Go string form (NULL -> "").
func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
