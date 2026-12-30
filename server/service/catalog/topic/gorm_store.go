package topic

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// topicRow is the GORM shape of the `topic` table (see
// server/service/schema/topic for the owned DDL; recycled_at comes from
// 20260912000002_add_recycled_at_to_topic_website). extend is a JSON column
// held as a serialized string.
type topicRow struct {
	ID         int32      `gorm:"column:id;primaryKey;autoIncrement"`
	Name       string     `gorm:"column:name"`
	En         string     `gorm:"column:en"`
	Sub        string     `gorm:"column:sub"`
	Status     int8       `gorm:"column:status"`
	Sort       int32      `gorm:"column:sort"`
	Letter     string     `gorm:"column:letter"`
	Color      string     `gorm:"column:color"`
	Tpl        string     `gorm:"column:tpl"`
	MidScope   string     `gorm:"column:mid_scope"`
	Pic        string     `gorm:"column:pic"`
	PicThumb   string     `gorm:"column:pic_thumb"`
	PicSlide   string     `gorm:"column:pic_slide"`
	SeoKey     string     `gorm:"column:seo_key"`
	SeoDes     string     `gorm:"column:seo_des"`
	SeoTitle   string     `gorm:"column:seo_title"`
	Blurb      string     `gorm:"column:blurb"`
	Remarks    string     `gorm:"column:remarks"`
	Level      int8       `gorm:"column:level"`
	Up         int64      `gorm:"column:up"`
	Down       int64      `gorm:"column:down"`
	Score      float64    `gorm:"column:score"`
	ScoreAll   int64      `gorm:"column:score_all"`
	ScoreNum   int64      `gorm:"column:score_num"`
	Hits       int64      `gorm:"column:hits"`
	HitsDay    int64      `gorm:"column:hits_day"`
	HitsWeek   int64      `gorm:"column:hits_week"`
	HitsMonth  int64      `gorm:"column:hits_month"`
	Content    *string    `gorm:"column:content"`
	Extend     *string    `gorm:"column:extend"`
	HitsAt     *time.Time `gorm:"column:hits_at"`
	MadeAt     *time.Time `gorm:"column:made_at"`
	CreatedAt  *time.Time `gorm:"column:created_at"`
	UpdatedAt  *time.Time `gorm:"column:updated_at"`
	RecycledAt *time.Time `gorm:"column:recycled_at"`
}

// TableName pins the model to v11's topic table name.
func (topicRow) TableName() string { return "topic" }

// topicI18nRow is the GORM shape of the `topic_i18n` table (the eight
// translatable columns; remarks/tag i18n are not merged in the Go schema).
type topicI18nRow struct {
	TopicID   int32      `gorm:"column:topic_id;primaryKey"`
	Lang      string     `gorm:"column:lang;primaryKey"`
	Name      string     `gorm:"column:name"`
	Sub       string     `gorm:"column:sub"`
	Blurb     string     `gorm:"column:blurb"`
	SeoKey    string     `gorm:"column:seo_key"`
	SeoDes    string     `gorm:"column:seo_des"`
	SeoTitle  string     `gorm:"column:seo_title"`
	Content   *string    `gorm:"column:content"`
	Type      string     `gorm:"column:type"`
	Status    int8       `gorm:"column:status"`
	Source    string     `gorm:"column:source"`
	UpdatedAt *time.Time `gorm:"column:updated_at"`
}

// TableName pins the model to v11's topic_i18n table name.
func (topicI18nRow) TableName() string { return "topic_i18n" }

type tagRow struct {
	ID   int32  `gorm:"column:id;primaryKey"`
	Name string `gorm:"column:name"`
	Slug string `gorm:"column:slug"`
}

func (tagRow) TableName() string { return "tag" }

// GormStore is the GORM Store + ContentStore adapter over the real `topic`
// table and its related tables. A nil db fails closed.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a Store (and ContentStore) backed by db.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

// Compile-time assertions.
var (
	_ Store        = (*GormStore)(nil)
	_ ContentStore = (*GormStore)(nil)
)

var errMissingDependency = errors.New("topic: gorm store missing database dependency")

// NewRelationExists returns a RelationExists over the real vod/art tables.
func NewRelationExists(db *gorm.DB) RelationExists {
	return func(ctx context.Context, dstMid int8, dstID int32) (bool, error) {
		if db == nil {
			return false, errMissingDependency
		}
		table := "vod"
		if dstMid == MIDArt {
			table = "art"
		}
		var count int64
		err := db.WithContext(ctx).Table(table).Where("id = ?", dstID).Count(&count).Error
		return count > 0, err
	}
}

// NewTagResolver returns a TagResolver that find-or-creates tags by name (the
// simple resolver; the richer TagService lives in the tags slice).
func NewTagResolver(db *gorm.DB) TagResolver {
	return func(ctx context.Context, names []string) ([]int32, error) {
		if db == nil {
			return nil, errMissingDependency
		}
		ids := make([]int32, 0, len(names))
		for _, name := range names {
			var t tagRow
			err := db.WithContext(ctx).Where("name = ?", name).First(&t).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				t = tagRow{Name: name, Slug: slugFor(name)}
				if cerr := db.WithContext(ctx).Create(&t).Error; cerr != nil {
					if err2 := db.WithContext(ctx).Where("name = ?", name).First(&t).Error; err2 != nil {
						return nil, cerr
					}
				}
			} else if err != nil {
				return nil, err
			}
			ids = append(ids, t.ID)
		}
		return ids, nil
	}
}

// NewTagNames returns a TagNames reader (content_tag JOIN tag).
func NewTagNames(db *gorm.DB) TagNames {
	return func(ctx context.Context, mid int8, rid int32) ([]string, error) {
		if db == nil {
			return nil, errMissingDependency
		}
		var names []string
		err := db.WithContext(ctx).
			Table("content_tag").
			Select("tag.name").
			Joins("JOIN tag ON tag.id = content_tag.tag_id").
			Where("content_tag.mid = ? AND content_tag.rid = ?", mid, rid).
			Order("content_tag.sort ASC").
			Pluck("tag.name", &names).Error
		return names, err
	}
}

func slugFor(name string) string {
	// ASCII-only transliteration of the name; a hash fallback when empty.
	s := strings.ToLower(strings.TrimSpace(name))
	if s == "" {
		sum := sha1.Sum([]byte(name))
		return "tag-" + hex.EncodeToString(sum[:])[:12]
	}
	return s
}

// Find implements Store.
func (s *GormStore) Find(ctx context.Context, id int32) (*Topic, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	var row topicRow
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return fromTopicRow(&row), nil
}

// List implements Store.
func (s *GormStore) List(ctx context.Context, f Filter, page, perPage int) ([]ListItem, int64, error) {
	if s == nil || s.db == nil {
		return nil, 0, errMissingDependency
	}
	db := s.db.WithContext(ctx).Model(&topicRow{})
	if f.Recycle {
		db = db.Where("recycled_at IS NOT NULL")
	} else {
		db = db.Where("recycled_at IS NULL")
	}
	if f.Status != nil {
		db = db.Where("status = ?", *f.Status)
	}
	if strings.TrimSpace(f.Wd) != "" {
		like := "%" + escapeLike(strings.TrimSpace(f.Wd)) + "%"
		db = db.Where("(name LIKE ? OR sub LIKE ? OR en LIKE ?)", like, like, like)
	}

	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var rows []topicRow
	if err := db.Order("updated_at DESC").Order("id DESC").Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	items := make([]ListItem, 0, len(rows))
	for i := range rows {
		items = append(items, listItemFromRow(&rows[i]))
	}
	return items, total, nil
}

func escapeLike(v string) string {
	v = strings.ReplaceAll(v, "\\", "\\\\")
	v = strings.ReplaceAll(v, "%", "\\%")
	v = strings.ReplaceAll(v, "_", "\\_")
	return v
}

// Create implements Store (main table only).
func (s *GormStore) Create(ctx context.Context, t *Topic) (*Topic, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	row := toTopicRow(t)
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		return nil, err
	}
	return fromTopicRow(row), nil
}

// Update implements Store (main table only).
func (s *GormStore) Update(ctx context.Context, t *Topic) (*Topic, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	row := toTopicRow(t)
	if err := s.db.WithContext(ctx).Model(&topicRow{}).Where("id = ?", t.ID).Updates(topicUpdates(row)).Error; err != nil {
		return nil, err
	}
	var after topicRow
	if err := s.db.WithContext(ctx).Where("id = ?", t.ID).First(&after).Error; err != nil {
		return nil, err
	}
	return fromTopicRow(&after), nil
}

// ReplaceRelations implements Store.
func (s *GormStore) ReplaceRelations(ctx context.Context, topicID int32, rels []Relation) error {
	if s == nil || s.db == nil {
		return errMissingDependency
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM content_relation WHERE src_mid = ? AND src_id = ?", MID, topicID).Error; err != nil {
			return err
		}
		for i, r := range rels {
			if err := tx.Exec("INSERT INTO content_relation (src_mid, src_id, dst_mid, dst_id, dst_name, sort) VALUES (?, ?, ?, ?, '', ?)",
				MID, topicID, r.DstMid, r.DstID, i).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// Relations implements Store.
func (s *GormStore) Relations(ctx context.Context, topicID int32) ([]Relation, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	type relRow struct {
		ID     int64
		DstMid int8
		DstID  int32
		Sort   int16
	}
	var rows []relRow
	err := s.db.WithContext(ctx).
		Table("content_relation").
		Select("id", "dst_mid", "dst_id", "sort").
		Where("src_mid = ? AND src_id = ?", MID, topicID).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]Relation, 0, len(rows))
	for _, r := range rows {
		out = append(out, Relation{ID: r.ID, DstMid: r.DstMid, DstID: r.DstID, Sort: r.Sort})
	}
	return out, nil
}

// I18n implements ContentStore.
func (s *GormStore) I18n(ctx context.Context, id int32) (map[string]I18nRow, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	var rows []topicI18nRow
	if err := s.db.WithContext(ctx).Where("topic_id = ?", id).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]I18nRow, len(rows))
	for i := range rows {
		out[rows[i].Lang] = I18nRow{
			Name:     rows[i].Name,
			Sub:      rows[i].Sub,
			Blurb:    rows[i].Blurb,
			SeoKey:   rows[i].SeoKey,
			SeoDes:   rows[i].SeoDes,
			SeoTitle: rows[i].SeoTitle,
			Content:  strPtr(rows[i].Content),
			Type:     rows[i].Type,
		}
	}
	return out, nil
}

// CreateWithContent implements ContentStore: inserts the main row plus its
// content_tag / topic_i18n rows in ONE transaction.
func (s *GormStore) CreateWithContent(ctx context.Context, t *Topic, tagIDs []int32, i18n map[string]*I18nRow) (*Topic, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	row := toTopicRow(t)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(row).Error; err != nil {
			return err
		}
		return writeContent(tx, row.ID, tagIDs, i18n)
	})
	if err != nil {
		return nil, err
	}
	return fromTopicRow(row), nil
}

// UpdateWithContent implements ContentStore: rewrites the main row and
// replaces its content_tag / topic_i18n rows in ONE transaction.
func (s *GormStore) UpdateWithContent(ctx context.Context, t *Topic, tagIDs []int32, i18n map[string]*I18nRow) (*Topic, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	row := toTopicRow(t)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&topicRow{}).Where("id = ?", t.ID).Updates(topicUpdates(row)).Error; err != nil {
			return err
		}
		return writeContent(tx, t.ID, tagIDs, i18n)
	})
	if err != nil {
		return nil, err
	}
	var after topicRow
	if err := s.db.WithContext(ctx).Where("id = ?", t.ID).First(&after).Error; err != nil {
		return nil, err
	}
	return fromTopicRow(&after), nil
}

// writeContent writes the content_tag (full replace) and topic_i18n
// (upsert/null delete) rows inside the caller's transaction.
func writeContent(tx *gorm.DB, topicID int32, tagIDs []int32, i18n map[string]*I18nRow) error {
	if tagIDs != nil {
		if err := tx.Exec("DELETE FROM content_tag WHERE mid = ? AND rid = ?", MID, topicID).Error; err != nil {
			return err
		}
		for i, tid := range tagIDs {
			if err := tx.Exec("INSERT INTO content_tag (mid, rid, tag_id, sort) VALUES (?, ?, ?, ?)", MID, topicID, tid, i+1).Error; err != nil {
				return err
			}
		}
	}
	if i18n != nil {
		for lang, r := range i18n {
			if r == nil {
				if err := tx.Exec("DELETE FROM topic_i18n WHERE topic_id = ? AND lang = ?", topicID, lang).Error; err != nil {
					return err
				}
				continue
			}
			row := topicI18nRow{
				TopicID:   topicID,
				Lang:      lang,
				Name:      r.Name,
				Sub:       r.Sub,
				Blurb:     r.Blurb,
				SeoKey:    r.SeoKey,
				SeoDes:    r.SeoDes,
				SeoTitle:  r.SeoTitle,
				Content:   &r.Content,
				Type:      r.Type,
				Status:    1,
				Source:    "manual",
				UpdatedAt: timePtr(time.Now()),
			}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "topic_id"}, {Name: "lang"}},
				DoUpdates: clause.AssignmentColumns([]string{"name", "sub", "blurb", "seo_key", "seo_des", "seo_title", "content", "type", "status", "source", "updated_at"}),
			}).Create(&row).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// ——— mapping helpers ———

func toTopicRow(t *Topic) *topicRow {
	content := t.Content
	var extend *string
	if t.Extend != nil {
		b, err := json.Marshal(t.Extend)
		if err == nil {
			s := string(b)
			extend = &s
		}
	}
	return &topicRow{
		ID:         t.ID,
		Name:       t.Name,
		En:         t.En,
		Sub:        t.Sub,
		Status:     t.Status,
		Sort:       t.Sort,
		Letter:     t.Letter,
		Color:      t.Color,
		Tpl:        t.Tpl,
		MidScope:   t.MidScope,
		Pic:        t.Pic,
		PicThumb:   t.PicThumb,
		PicSlide:   t.PicSlide,
		SeoKey:     t.SeoKey,
		SeoDes:     t.SeoDes,
		SeoTitle:   t.SeoTitle,
		Blurb:      t.Blurb,
		Remarks:    t.Remarks,
		Level:      t.Level,
		Up:         t.Up,
		Down:       t.Down,
		Score:      t.Score,
		ScoreAll:   t.ScoreAll,
		ScoreNum:   t.ScoreNum,
		Hits:       t.Hits,
		HitsDay:    t.HitsDay,
		HitsWeek:   t.HitsWeek,
		HitsMonth:  t.HitsMonth,
		Content:    &content,
		Extend:     extend,
		HitsAt:     cloneTime(t.HitsAt),
		MadeAt:     cloneTime(t.MadeAt),
		CreatedAt:  timePtr(t.CreatedAt),
		UpdatedAt:  timePtr(t.UpdatedAt),
		RecycledAt: cloneTime(t.RecycledAt),
	}
}

func fromTopicRow(r *topicRow) *Topic {
	extend := map[string]string{}
	if r.Extend != nil {
		_ = json.Unmarshal([]byte(*r.Extend), &extend)
	}
	return &Topic{
		ID:         r.ID,
		Name:       r.Name,
		En:         r.En,
		Sub:        r.Sub,
		Status:     r.Status,
		Sort:       r.Sort,
		Letter:     r.Letter,
		Color:      r.Color,
		Tpl:        r.Tpl,
		MidScope:   r.MidScope,
		Pic:        r.Pic,
		PicThumb:   r.PicThumb,
		PicSlide:   r.PicSlide,
		SeoKey:     r.SeoKey,
		SeoDes:     r.SeoDes,
		SeoTitle:   r.SeoTitle,
		Blurb:      r.Blurb,
		Remarks:    r.Remarks,
		Level:      r.Level,
		Up:         r.Up,
		Down:       r.Down,
		Score:      r.Score,
		ScoreAll:   r.ScoreAll,
		ScoreNum:   r.ScoreNum,
		Hits:       r.Hits,
		HitsDay:    r.HitsDay,
		HitsWeek:   r.HitsWeek,
		HitsMonth:  r.HitsMonth,
		Content:    strPtr(r.Content),
		Extend:     extend,
		HitsAt:     cloneTime(r.HitsAt),
		MadeAt:     cloneTime(r.MadeAt),
		CreatedAt:  timeVal(r.CreatedAt),
		UpdatedAt:  timeVal(r.UpdatedAt),
		RecycledAt: cloneTime(r.RecycledAt),
	}
}

func topicUpdates(row *topicRow) map[string]any {
	return map[string]any{
		"name":       row.Name,
		"en":         row.En,
		"sub":        row.Sub,
		"status":     row.Status,
		"sort":       row.Sort,
		"letter":     row.Letter,
		"color":      row.Color,
		"tpl":        row.Tpl,
		"mid_scope":  row.MidScope,
		"pic":        row.Pic,
		"pic_thumb":  row.PicThumb,
		"pic_slide":  row.PicSlide,
		"seo_key":    row.SeoKey,
		"seo_des":    row.SeoDes,
		"seo_title":  row.SeoTitle,
		"blurb":      row.Blurb,
		"remarks":    row.Remarks,
		"level":      row.Level,
		"up":         row.Up,
		"down":       row.Down,
		"score":      row.Score,
		"score_all":  row.ScoreAll,
		"score_num":  row.ScoreNum,
		"hits":       row.Hits,
		"hits_day":   row.HitsDay,
		"hits_week":  row.HitsWeek,
		"hits_month": row.HitsMonth,
		"content":    row.Content,
		"extend":     row.Extend,
		"made_at":    row.MadeAt,
		"updated_at": row.UpdatedAt,
	}
}

func listItemFromRow(r *topicRow) ListItem {
	return ListItem{
		ID:         r.ID,
		Name:       r.Name,
		En:         r.En,
		Status:     r.Status,
		Sort:       r.Sort,
		Level:      r.Level,
		Pic:        r.Pic,
		Hits:       r.Hits,
		HitsDay:    r.HitsDay,
		HitsWeek:   r.HitsWeek,
		HitsMonth:  r.HitsMonth,
		UpdatedAt:  timeVal(r.UpdatedAt),
		RecycledAt: cloneTime(r.RecycledAt),
	}
}

func strPtr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func timePtr(t time.Time) *time.Time { return &t }

func timeVal(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

func cloneTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}
