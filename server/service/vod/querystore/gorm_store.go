// Package querystore is the production persistence adapter for the D02 后台影片
// read slice: it binds query.Store to the real `vod` main table and the seven
// split tables (`vod_play_source` / `vod_play_url` / `vod_down_source` /
// `vod_down_url` / `vod_person` / `vod_plot` / `vod_i18n`) via GORM.
//
// The slice served here is read-only (admin list/detail/posters — v11
// VodService::list / ::detail / ::posters, domain spec domains/02-vod.md §F,
// trace V12062 GET /admin/vods, V12539 GET /admin/vods/{id}, V12376 GET
// /admin/vods/posters). This adapter only reads: List (every main-table row),
// Find (one main row by id) and Parts (the seven split tables batched, one query
// per table — never N+1).
//
// The list filter whitelist, recycle scope, sort and pagination are deliberately
// NOT applied here. query.VodService.list is the single source of truth (see
// query/store.go, query/service.go and query/doc.go): List and Find return any
// row — down (status!=1) or recycled — and the service then applies the v11
// whereNull/whereNotNull('recycled_at') scope plus the filter whitelist and the
// order/pagination. Keeping that logic out of the adapter is what lets the same
// service run unchanged over query.MemoryStore (tests/dev) and this GORM adapter
// (production), and what lets recycle=true still read recycle-bin rows.
//
// The adapter owns no schema: the eight tables are created by the migrations
// (owned elsewhere). The column shapes here are the shared entity.Vod /
// entity.VodPlaySource / entity.VodPlayURL / entity.VodDownSource /
// entity.VodDownURL / entity.VodPerson / entity.VodPlot / entity.VodI18n models.
package querystore

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/query"
	"gorm.io/gorm"
)

// GormStore adapts query.Store to a *gorm.DB over the real vod / vod_play_source
// / vod_play_url / vod_down_source / vod_down_url / vod_person / vod_plot /
// vod_i18n tables.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

// Compile-time assertion that GormStore satisfies query.Store.
var _ query.Store = (*GormStore)(nil)

// List implements query.Store: every vod main-table row — any status, recycled
// or not — in no particular order. The recycle scope and the filter whitelist
// stay in query.VodService (the adapter deliberately does not push them into
// SQL, so query.VodService.list remains the single source of truth and
// recycle=true can still read recycle-bin rows).
func (s *GormStore) List(ctx context.Context) ([]entity.Vod, error) {
	var rows []entity.Vod
	if err := s.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// Find implements query.Store: one vod main-table row by id — any status,
// recycled or not — or (nil, nil) when it does not exist. A recycled row is
// still returned (v11 detail reads recycle-bin rows); query.VodService.Detail
// maps only a truly-missing id to ErrNotFound.
func (s *GormStore) Find(ctx context.Context, id uint32) (*entity.Vod, error) {
	var row entity.Vod
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// Parts implements query.Store: the seven split-table row sets for the given vod
// ids, batched — exactly one query per table (never N+1). Every requested id
// gets a present entry in each map (nil for an id with no rows in that table),
// mirroring query.MemoryStore.Parts so the service's `len(parts.X[id])` reads
// behave identically over both adapters. An empty vodIDs slice performs no query
// and returns empty maps.
func (s *GormStore) Parts(ctx context.Context, vodIDs []uint32) (*query.Parts, error) {
	p := &query.Parts{
		PlaySources: make(map[uint32][]entity.VodPlaySource, len(vodIDs)),
		PlayURLs:    make(map[uint32][]entity.VodPlayURL, len(vodIDs)),
		DownSources: make(map[uint32][]entity.VodDownSource, len(vodIDs)),
		DownURLs:    make(map[uint32][]entity.VodDownURL, len(vodIDs)),
		Persons:     make(map[uint32][]entity.VodPerson, len(vodIDs)),
		Plots:       make(map[uint32][]entity.VodPlot, len(vodIDs)),
		I18n:        make(map[uint32][]entity.VodI18n, len(vodIDs)),
	}
	if len(vodIDs) == 0 {
		return p, nil
	}

	// Seed a present (nil) entry for every requested id, matching
	// query.MemoryStore.Parts so an id with no rows reads as an empty slice
	// rather than an absent key.
	for _, id := range vodIDs {
		p.PlaySources[id] = nil
		p.PlayURLs[id] = nil
		p.DownSources[id] = nil
		p.DownURLs[id] = nil
		p.Persons[id] = nil
		p.Plots[id] = nil
		p.I18n[id] = nil
	}

	var playSources []entity.VodPlaySource
	if err := s.db.WithContext(ctx).Where("vod_id IN ?", vodIDs).Find(&playSources).Error; err != nil {
		return nil, err
	}
	for _, r := range playSources {
		p.PlaySources[r.VodID] = append(p.PlaySources[r.VodID], r)
	}

	var playURLs []entity.VodPlayURL
	if err := s.db.WithContext(ctx).Where("vod_id IN ?", vodIDs).Find(&playURLs).Error; err != nil {
		return nil, err
	}
	for _, r := range playURLs {
		p.PlayURLs[r.VodID] = append(p.PlayURLs[r.VodID], r)
	}

	var downSources []entity.VodDownSource
	if err := s.db.WithContext(ctx).Where("vod_id IN ?", vodIDs).Find(&downSources).Error; err != nil {
		return nil, err
	}
	for _, r := range downSources {
		p.DownSources[r.VodID] = append(p.DownSources[r.VodID], r)
	}

	var downURLs []entity.VodDownURL
	if err := s.db.WithContext(ctx).Where("vod_id IN ?", vodIDs).Find(&downURLs).Error; err != nil {
		return nil, err
	}
	for _, r := range downURLs {
		p.DownURLs[r.VodID] = append(p.DownURLs[r.VodID], r)
	}

	var persons []entity.VodPerson
	if err := s.db.WithContext(ctx).Where("vod_id IN ?", vodIDs).Find(&persons).Error; err != nil {
		return nil, err
	}
	for _, r := range persons {
		p.Persons[r.VodID] = append(p.Persons[r.VodID], r)
	}

	var plots []entity.VodPlot
	if err := s.db.WithContext(ctx).Where("vod_id IN ?", vodIDs).Find(&plots).Error; err != nil {
		return nil, err
	}
	for _, r := range plots {
		p.Plots[r.VodID] = append(p.Plots[r.VodID], r)
	}

	var i18n []entity.VodI18n
	if err := s.db.WithContext(ctx).Where("vod_id IN ?", vodIDs).Find(&i18n).Error; err != nil {
		return nil, err
	}
	for _, r := range i18n {
		p.I18n[r.VodID] = append(p.I18n[r.VodID], r)
	}

	return p, nil
}
