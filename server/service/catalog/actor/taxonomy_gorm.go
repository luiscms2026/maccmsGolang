package actor

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// gormTaxonomyWriter implements TaxonomyWriter over the tag / class /
// content_tag / content_class / actor_i18n tables (v11 TagService::attachIds +
// KlassService::attachIds + ContentI18nRepository::write, mid=8).
type gormTaxonomyWriter struct{ db *gorm.DB }

// NewGormTaxonomyWriter returns a GORM-backed TaxonomyWriter. A nil db makes
// WriteActorTaxonomy a no-op (never a failure on the write path).
func NewGormTaxonomyWriter(db *gorm.DB) TaxonomyWriter {
	return &gormTaxonomyWriter{db: db}
}

func (w *gormTaxonomyWriter) WriteActorTaxonomy(ctx context.Context, actorID int32, tags, classes []string, i18n []I18nRow) error {
	if w.db == nil {
		return nil
	}
	return w.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return w.WriteActorTaxonomyTx(ctx, tx, actorID, tags, classes, i18n)
	})
}

// WriteActorTaxonomyTx runs the taxonomy write inside an already-open
// transaction (the atomic save path shared with the actor row write).
func (w *gormTaxonomyWriter) WriteActorTaxonomyTx(_ context.Context, tx *gorm.DB, actorID int32, tags, classes []string, i18n []I18nRow) error {
	if tx == nil {
		return nil
	}
	if err := w.attachTags(tx, actorID, tags); err != nil {
		return err
	}
	if err := w.attachClasses(tx, actorID, classes); err != nil {
		return err
	}
	return w.upsertI18n(tx, actorID, i18n)
}

// tagRow / classRow / contentTagRow / contentClassRow are the minimal columns
// the taxonomy write touches.
type tagRow struct {
	ID   int64  `gorm:"column:id;primaryKey;autoIncrement"`
	Name string `gorm:"column:name"`
	Slug string `gorm:"column:slug"`
}

func (tagRow) TableName() string { return "tag" }

type classRow struct {
	ID   int64  `gorm:"column:id;primaryKey;autoIncrement"`
	Name string `gorm:"column:name"`
	Mid  int8   `gorm:"column:mid"`
}

func (classRow) TableName() string { return "class" }

type contentTagRow struct {
	Mid   int8  `gorm:"column:mid;primaryKey"`
	Rid   int32 `gorm:"column:rid;primaryKey"`
	TagID int64 `gorm:"column:tag_id;primaryKey"`
	Sort  int16 `gorm:"column:sort"`
}

func (contentTagRow) TableName() string { return "content_tag" }

type contentClassRow struct {
	Mid     int8  `gorm:"column:mid;primaryKey"`
	Rid     int32 `gorm:"column:rid;primaryKey"`
	ClassID int64 `gorm:"column:class_id;primaryKey"`
	Sort    int16 `gorm:"column:sort"`
}

func (contentClassRow) TableName() string { return "content_class" }

// attachTags replaces content_tag rows for the actor and resolves/creates tag
// ids by name (v11 TagService::attachIds, order-preserving).
func (w *gormTaxonomyWriter) attachTags(tx *gorm.DB, actorID int32, tags []string) error {
	if err := tx.Where("mid = ? AND rid = ?", MID, actorID).Delete(&contentTagRow{}).Error; err != nil {
		return err
	}
	for i, name := range tags {
		var t tagRow
		if err := tx.Where("name = ?", name).First(&t).Error; err != nil {
			if err != gorm.ErrRecordNotFound {
				return err
			}
			t = tagRow{Name: name, Slug: name}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&t).Error; err != nil {
				return err
			}
			if err := tx.Where("name = ?", name).First(&t).Error; err != nil {
				return err
			}
		}
		if err := tx.Create(&contentTagRow{Mid: int8(MID), Rid: actorID, TagID: t.ID, Sort: int16(i)}).Error; err != nil {
			return err
		}
	}
	return nil
}

// attachClasses replaces content_class rows for the actor and resolves/creates
// class ids by name within mid=8 (v11 KlassService::attachIds).
func (w *gormTaxonomyWriter) attachClasses(tx *gorm.DB, actorID int32, classes []string) error {
	if err := tx.Where("mid = ? AND rid = ?", MID, actorID).Delete(&contentClassRow{}).Error; err != nil {
		return err
	}
	for i, name := range classes {
		var c classRow
		if err := tx.Where("name = ? AND mid = ?", name, MID).First(&c).Error; err != nil {
			if err != gorm.ErrRecordNotFound {
				return err
			}
			c = classRow{Name: name, Mid: int8(MID)}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&c).Error; err != nil {
				return err
			}
			if err := tx.Where("name = ? AND mid = ?", name, MID).First(&c).Error; err != nil {
				return err
			}
		}
		if err := tx.Create(&contentClassRow{Mid: int8(MID), Rid: actorID, ClassID: c.ID, Sort: int16(i)}).Error; err != nil {
			return err
		}
	}
	return nil
}

// actorI18nRow is the actor_i18n columns the write touches (I18N_FIELDS + the
// bookkeeping status/source).
type actorI18nRow struct {
	ActorID   int32     `gorm:"column:actor_id;primaryKey"`
	Lang      string    `gorm:"column:lang;primaryKey"`
	Name      string    `gorm:"column:name"`
	Alias     string    `gorm:"column:alias"`
	Blurb     string    `gorm:"column:blurb"`
	Content   string    `gorm:"column:content"`
	Area      string    `gorm:"column:area"`
	BirthArea string    `gorm:"column:birth_area"`
	Starsign  string    `gorm:"column:starsign"`
	School    string    `gorm:"column:school"`
	Remarks   string    `gorm:"column:remarks"`
	Works     string    `gorm:"column:works"`
	Tag       string    `gorm:"column:tag"`
	Class     string    `gorm:"column:class"`
	Status    int8      `gorm:"column:status"`
	Source    string    `gorm:"column:source"`
	UpdatedAt time.Time `gorm:"column:updated_at"`
}

func (actorI18nRow) TableName() string { return "actor_i18n" }

// upsertI18n upserts the actor_i18n rows (v11 ContentI18nRepository::write:
// insert or update per (actor_id, lang); a Delete-marked lang is removed
// (issue #790), and languages absent from i18n are never touched).
func (w *gormTaxonomyWriter) upsertI18n(tx *gorm.DB, actorID int32, i18n []I18nRow) error {
	for _, r := range i18n {
		if r.Delete {
			if err := tx.Where("actor_id = ? AND lang = ?", actorID, r.Lang).Delete(&actorI18nRow{}).Error; err != nil {
				return err
			}
			continue
		}
		row := actorI18nRow{
			ActorID: actorID, Lang: r.Lang,
			Name: r.Name, Alias: r.Alias, Blurb: r.Blurb, Content: r.Content,
			Area: r.Area, BirthArea: r.BirthArea, Starsign: r.Starsign, School: r.School,
			Remarks: r.Remarks, Works: r.Works, Tag: r.Tag, Class: r.Class,
			Status: 1, Source: "manual",
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "actor_id"}, {Name: "lang"}},
			DoUpdates: clause.AssignmentColumns(i18nUpdateColumns),
		}).Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

var i18nUpdateColumns = []string{
	"name", "alias", "blurb", "content", "area", "birth_area", "starsign",
	"school", "remarks", "works", "tag", "class", "status", "source", "updated_at",
}

// ReadActorTaxonomy reads the actor's persisted tags / classes / i18n (ordered
// by content_tag/content_class sort). A nil db returns empty slices (no-op).
func (w *gormTaxonomyWriter) ReadActorTaxonomy(ctx context.Context, actorID int32) ([]string, []string, []I18nRow, error) {
	if w.db == nil {
		return nil, nil, nil, nil
	}
	db := w.db.WithContext(ctx)

	var tags []string
	if err := db.Table("content_tag").
		Select("tag.name").
		Joins("JOIN tag ON tag.id = content_tag.tag_id").
		Where("content_tag.mid = ? AND content_tag.rid = ?", MID, actorID).
		Order("content_tag.sort ASC").
		Pluck("tag.name", &tags).Error; err != nil {
		return nil, nil, nil, err
	}

	var classes []string
	if err := db.Table("content_class").
		Select("class.name").
		Joins("JOIN class ON class.id = content_class.class_id").
		Where("content_class.mid = ? AND content_class.rid = ?", MID, actorID).
		Order("content_class.sort ASC").
		Pluck("class.name", &classes).Error; err != nil {
		return nil, nil, nil, err
	}

	var rows []actorI18nRow
	if err := db.Where("actor_id = ?", actorID).Find(&rows).Error; err != nil {
		return nil, nil, nil, err
	}
	i18n := make([]I18nRow, 0, len(rows))
	for _, r := range rows {
		i18n = append(i18n, I18nRow{
			Lang: r.Lang, Name: r.Name, Alias: r.Alias, Blurb: r.Blurb, Content: r.Content,
			Area: r.Area, BirthArea: r.BirthArea, Starsign: r.Starsign, School: r.School,
			Remarks: r.Remarks, Works: r.Works, Tag: r.Tag, Class: r.Class,
		})
	}
	return tags, classes, i18n, nil
}
