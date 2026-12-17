// Package publicstore is the production persistence adapter for the D02 前台
// public vod read slice: it binds public.Store to the real `vod` main table and
// the `vod_person` / `vod_plot` / `vod_i18n` split tables via GORM.
//
// The slice served here is read-only (public/list/detail — v11
// VodPublicService::list at :241 and ::detail at :301, domain spec
// domains/02-vod.md §F, trace V15498 GET /api/vods and V15716 GET /api/vods/
// {id}). This adapter only reads: List (every main-table row), Find (one main
// row by id) and Parts (the three split tables batched, one query per table —
// never N+1).
//
// The public visibility predicate (status==1 AND recycled_at IS NULL) is
// deliberately NOT applied here. public.Service.visible is the single source of
// truth (see public/store.go and public/doc.go), so List and Find return any
// row — down (status!=1) or recycled — and the service maps both "missing" and
// "invisible" to ErrNotFound. Keeping the predicate out of the adapter is what
// lets the same service run unchanged over MemoryStore (tests/dev) and this
// GORM adapter (production).
//
// The adapter owns no schema: the four tables are created by the migrations
// (owned elsewhere). The column shapes here are the shared entity.Vod /
// entity.VodPerson / entity.VodPlot / entity.VodI18n models.
package publicstore

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/public"
	"gorm.io/gorm"
)

// GormStore adapts public.Store to a *gorm.DB over the real vod / vod_person /
// vod_plot / vod_i18n tables.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

// Compile-time assertion that GormStore satisfies public.Store.
var _ public.Store = (*GormStore)(nil)

// List implements public.Store: every vod main-table row — any status,
// recycled or not — in no particular order. The visibility predicate and the
// filter whitelist stay in public.Service (the adapter deliberately does not
// push them into SQL, so public.Service.visible remains the single source of
// truth).
func (s *GormStore) List(ctx context.Context) ([]entity.Vod, error) {
	var rows []entity.Vod
	if err := s.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// Find implements public.Store: one vod main-table row by id — any status,
// recycled or not — or (nil, nil) when it does not exist. public.Service
// applies the visibility gate (an invisible or missing row both yield
// ErrNotFound).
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

// Parts implements public.Store: the vod_person / vod_plot / vod_i18n rows for
// the given vod ids, batched — exactly one query per table (never N+1). An id
// with no rows in a table is simply absent from that table's map (the service
// treats absent and empty identically). An empty vodIDs slice performs no query
// and returns empty maps.
func (s *GormStore) Parts(ctx context.Context, vodIDs []uint32) (*public.Parts, error) {
	p := &public.Parts{
		Persons: make(map[uint32][]entity.VodPerson),
		Plots:   make(map[uint32][]entity.VodPlot),
		I18n:    make(map[uint32][]entity.VodI18n),
	}
	if len(vodIDs) == 0 {
		return p, nil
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
