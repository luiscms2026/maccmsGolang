package content

import (
	"context"
	"errors"
	"sort"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// GormStore is the GORM Store adapter for the shared recycle/restore/delete
// slice: it binds the Store interface to the real six catalog content tables
// (art / manga / actor / role / topic / website) and their related rows. It is
// the production persistence layer the MemoryStore stands in for in tests; a
// nil db fails closed rather than panicking or reporting a fake success.
//
// The table names come from the Store contract (Entity.Name), so they are
// always one of the six known tables; the store still validates them against
// the whitelist so an unknown table is rejected instead of turning into a
// dynamic SQL injection surface.
//
// PurgeRecycled runs in a single transaction and reproduces v11's per-entity
// delete gate + deleteRelatedRows:
//   - it locks the candidate rows (SELECT ... FOR UPDATE, v11 lock(true)),
//   - rejects the whole batch (hasLive=true, nothing deleted) when any
//     existing row is not recycled (v11 <entity>_not_in_recycle),
//   - otherwise deletes each entity's related rows exactly as v11's
//     deleteRelatedRows does (i18n, content_tag/content_class by mid+rid,
//     content_relation by src/dst, manga_chapter, and the actor de-association
//     that resets vod_person.actor_id / role.actor_id to 0), then deletes the
//     main rows.
//
// Related-row deletes use raw SQL over the whitelisted table/column names (all
// constants from v11, never caller input), so no GORM model is invented per
// related table and no foreign-key cascade is assumed: the tables carry no FK
// constraints, matching v11's Db::name() application-level cleanup.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a Store backed by db.
func NewGormStore(db *gorm.DB) Store { return &GormStore{db: db} }

// Compile-time assertion that GormStore satisfies Store.
var _ Store = (*GormStore)(nil)

// ErrUnknownTable is returned when a method is asked to operate on a table that
// is not one of the six catalog content tables. It is a programming error (the
// service only ever passes Entity.Name), surfaced as a 500 by the HTTP adapter.
var ErrUnknownTable = errors.New("content: unknown table")

// errMissingDependency is the closed failure for a nil db.
var errMissingDependency = errors.New("content: gorm store missing database dependency")

// recycleRow is the minimal row shape PurgeRecycled locks and inspects.
type recycleRow struct {
	ID         int32
	TypeID     int32
	RecycledAt *time.Time
}

// deassocCol is one de-association target: a related table whose FK column is
// reset to 0 (rather than the row deleted) to preserve the original name text
// (v11 "解除关联，原始文本留痕").
type deassocCol struct {
	table  string
	column string
}

// entitySpec is the per-table related-row cleanup v11's deleteRelatedRows
// performs. The i18n row is always `<table>_i18n.<table>_id`; the other flags
// and the de-associate columns differ per entity.
type entitySpec struct {
	entity Entity
	// tag / class / relation control content_tag, content_class and
	// content_relation cleanup by (mid, rid) / (src_mid,src_id)+(dst_mid,dst_id).
	tag      bool
	class    bool
	relation bool
	// hasTypeID reports whether the table carries a type_id channel column
	// that must be returned for category page-cache invalidation.
	hasTypeID bool
	// chapters is the optional chapter table (manga only), whose FK column is
	// "<table>_id".
	chapters string
	// deassociate lists related columns whose FK is reset to 0 rather than
	// deleted (actor → vod_person.actor_id, role.actor_id).
	deassociate []deassocCol
}

// tableSpecs is the closed whitelist of tables the store accepts, keyed by the
// v11 table name, each with the mid and the related-row cleanup it needs.
var tableSpecs = map[string]entitySpec{
	"art":     {entity: Art, tag: true, class: true, relation: true, hasTypeID: true},
	"manga":   {entity: Manga, tag: true, class: true, relation: true, chapters: "manga_chapter", hasTypeID: true},
	"topic":   {entity: Topic, tag: true, relation: true, hasTypeID: true},
	"website": {entity: Website, tag: true, class: true, hasTypeID: true},
	"actor": {
		entity: Actor,
		tag:    true,
		class:  true,
		deassociate: []deassocCol{
			{table: "vod_person", column: "actor_id"},
			{table: "role", column: "actor_id"},
		},
	},
	"role": {entity: Role},
}

// specFor validates and resolves table to its cleanup spec.
func specFor(table string) (entitySpec, error) {
	spec, ok := tableSpecs[table]
	if !ok {
		return entitySpec{}, ErrUnknownTable
	}
	return spec, nil
}

// Recycle implements Store: sets recycled_at = at only on the non-recycled rows
// among ids in table (`WHERE id IN ? AND recycled_at IS NULL`), returning the
// number of rows changed. Rows already recycled and missing ids are not
// counted (idempotent).
func (s *GormStore) Recycle(ctx context.Context, table string, ids []int32, at time.Time) (int64, error) {
	if s == nil || s.db == nil {
		return 0, errMissingDependency
	}
	if _, err := specFor(table); err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).
		Table(table).
		Where("id IN ? AND recycled_at IS NULL", ids).
		Update("recycled_at", at)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// Restore implements Store: clears recycled_at only on the recycled rows among
// ids in table (`WHERE id IN ? AND recycled_at IS NOT NULL`), returning the
// number of rows changed (idempotent).
func (s *GormStore) Restore(ctx context.Context, table string, ids []int32) (int64, error) {
	if s == nil || s.db == nil {
		return 0, errMissingDependency
	}
	if _, err := specFor(table); err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).
		Table(table).
		Where("id IN ? AND recycled_at IS NOT NULL", ids).
		Update("recycled_at", nil)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// PurgeRecycled implements Store in a single transaction: lock the candidate
// rows, reject all-or-nothing when any existing row is not recycled
// (hasLive=true, nothing deleted), otherwise delete the related rows and the
// main rows. Missing ids are ignored. It returns the deleted ids ascending.
func (s *GormStore) PurgeRecycled(ctx context.Context, table string, ids []int32) ([]Purged, bool, error) {
	if s == nil || s.db == nil {
		return nil, false, errMissingDependency
	}
	spec, err := specFor(table)
	if err != nil {
		return nil, false, err
	}
	if len(ids) == 0 {
		return nil, false, nil
	}

	var deleted []Purged
	var hasLive bool
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Lock the candidate rows (v11 lock(true)); SELECT the full id set, not
		// only the recycled ones, so a live row is detected below.
		selectCols := []string{"id", "recycled_at"}
		if spec.hasTypeID {
			selectCols = []string{"id", "type_id", "recycled_at"}
		}
		var rows []recycleRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Table(table).
			Select(selectCols).
			Where("id IN ?", ids).
			Find(&rows).Error; err != nil {
			return err
		}

		// All-or-nothing gate: any existing non-recycled row rejects the whole
		// batch before anything is deleted.
		for _, r := range rows {
			if r.RecycledAt == nil {
				hasLive = true
				return nil
			}
		}

		deleted = make([]Purged, 0, len(rows))
		for _, r := range rows {
			deleted = append(deleted, Purged{ID: r.ID, TypeID: r.TypeID})
		}
		sort.Slice(deleted, func(i, j int) bool { return deleted[i].ID < deleted[j].ID })

		if len(deleted) == 0 {
			return nil
		}

		purgedIDs := make([]int32, 0, len(deleted))
		for _, p := range deleted {
			purgedIDs = append(purgedIDs, p.ID)
		}
		if err := cleanupRelated(tx, spec, purgedIDs); err != nil {
			return err
		}

		return tx.Exec("DELETE FROM "+table+" WHERE id IN ?", purgedIDs).Error
	})
	if err != nil {
		return nil, false, err
	}
	if hasLive {
		return nil, true, nil
	}
	return deleted, false, nil
}

// cleanupRelated runs v11's per-entity deleteRelatedRows inside the transaction.
// All table/column names are constants from v11 (never caller input).
func cleanupRelated(tx *gorm.DB, spec entitySpec, ids []int32) error {
	// <table>_i18n.<table>_id — every entity has one.
	i18nTable := spec.entity.Name + "_i18n"
	i18nCol := spec.entity.Name + "_id"
	if err := tx.Exec("DELETE FROM "+i18nTable+" WHERE "+i18nCol+" IN ?", ids).Error; err != nil {
		return err
	}

	if spec.tag {
		if err := tx.Exec("DELETE FROM content_tag WHERE mid = ? AND rid IN ?", spec.entity.Mid, ids).Error; err != nil {
			return err
		}
	}
	if spec.class {
		if err := tx.Exec("DELETE FROM content_class WHERE mid = ? AND rid IN ?", spec.entity.Mid, ids).Error; err != nil {
			return err
		}
	}
	if spec.relation {
		if err := tx.Exec("DELETE FROM content_relation WHERE src_mid = ? AND src_id IN ?", spec.entity.Mid, ids).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM content_relation WHERE dst_mid = ? AND dst_id IN ?", spec.entity.Mid, ids).Error; err != nil {
			return err
		}
	}
	if spec.chapters != "" {
		if err := tx.Exec("DELETE FROM "+spec.chapters+" WHERE "+spec.entity.Name+"_id IN ?", ids).Error; err != nil {
			return err
		}
	}
	for _, d := range spec.deassociate {
		if err := tx.Exec("UPDATE "+d.table+" SET "+d.column+" = 0 WHERE "+d.column+" IN ?", ids).Error; err != nil {
			return err
		}
	}
	return nil
}
