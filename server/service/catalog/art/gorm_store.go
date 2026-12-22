package art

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

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/relations"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/taxonomy"
)

// artRow is the GORM shape of the `art` table (see server/service/schema/art
// for the owned DDL). The table carries no GORM deleted_at soft-delete column:
// the domain recycles via `recycled_at`. pic_screenshot is a JSON column held
// as a serialized string here; the service model keeps it as []Screenshot.
type artRow struct {
	ID            int32      `gorm:"column:id;primaryKey;autoIncrement"`
	TypeID        int32      `gorm:"column:type_id"`
	TypeID1       int32      `gorm:"column:type_id_1"`
	GroupID       int32      `gorm:"column:group_id"`
	Name          string     `gorm:"column:name"`
	Sub           string     `gorm:"column:sub"`
	En            string     `gorm:"column:en"`
	Status        int8       `gorm:"column:status"`
	Letter        string     `gorm:"column:letter"`
	Color         string     `gorm:"column:color"`
	SourceName    string     `gorm:"column:source_name"`
	Author        string     `gorm:"column:author"`
	Pic           string     `gorm:"column:pic"`
	PicThumb      string     `gorm:"column:pic_thumb"`
	PicSlide      string     `gorm:"column:pic_slide"`
	PicScreenshot *string    `gorm:"column:pic_screenshot"`
	Blurb         string     `gorm:"column:blurb"`
	Remarks       string     `gorm:"column:remarks"`
	JumpURL       string     `gorm:"column:jump_url"`
	Tpl           string     `gorm:"column:tpl"`
	Level         int8       `gorm:"column:level"`
	IsLocked      int8       `gorm:"column:is_locked"`
	Points        int32      `gorm:"column:points"`
	PointsDetail  int32      `gorm:"column:points_detail"`
	Up            int32      `gorm:"column:up"`
	Down          int32      `gorm:"column:down"`
	Hits          int32      `gorm:"column:hits"`
	HitsDay       int32      `gorm:"column:hits_day"`
	HitsWeek      int32      `gorm:"column:hits_week"`
	HitsMonth     int32      `gorm:"column:hits_month"`
	Score         float64    `gorm:"column:score"`
	ScoreAll      int32      `gorm:"column:score_all"`
	ScoreNum      int32      `gorm:"column:score_num"`
	Pwd           string     `gorm:"column:pwd"`
	PwdURL        string     `gorm:"column:pwd_url"`
	Title         *string    `gorm:"column:title"`
	Note          *string    `gorm:"column:note"`
	Content       *string    `gorm:"column:content"`
	HitsAt        *time.Time `gorm:"column:hits_at"`
	MadeAt        *time.Time `gorm:"column:made_at"`
	RecycledAt    *time.Time `gorm:"column:recycled_at"`
	CreatedAt     *time.Time `gorm:"column:created_at"`
	UpdatedAt     *time.Time `gorm:"column:updated_at"`
}

// TableName pins the model to v11's art table name.
func (artRow) TableName() string { return "art" }

// artI18nRow is the GORM shape of the `art_i18n` table (the five base
// translatable columns; the issue #742/#792 ALTERs are not merged).
type artI18nRow struct {
	ArtID     int32      `gorm:"column:art_id;primaryKey"`
	Lang      string     `gorm:"column:lang;primaryKey"`
	Name      string     `gorm:"column:name"`
	Sub       string     `gorm:"column:sub"`
	Blurb     string     `gorm:"column:blurb"`
	Remarks   string     `gorm:"column:remarks"`
	Content   *string    `gorm:"column:content"`
	Status    int8       `gorm:"column:status"`
	Source    string     `gorm:"column:source"`
	UpdatedAt *time.Time `gorm:"column:updated_at"`
	Tag       string     `gorm:"column:tag"`
	Class     string     `gorm:"column:class"`
	Title     *string    `gorm:"column:title"`
	Note      *string    `gorm:"column:note"`
}

// TableName pins the model to v11's art_i18n table name.
func (artI18nRow) TableName() string { return "art_i18n" }

// typeRow / tagRow / classRow are the minimal related-table shapes the lookup
// and resolver hooks need.
type typeRow struct {
	ID  int32 `gorm:"column:id;primaryKey"`
	Mid int8  `gorm:"column:mid"`
	Pid int32 `gorm:"column:pid"`
}

func (typeRow) TableName() string { return "type" }

type tagRow struct {
	ID   int32  `gorm:"column:id;primaryKey"`
	Name string `gorm:"column:name"`
	Slug string `gorm:"column:slug"`
}

func (tagRow) TableName() string { return "tag" }

type classRow struct {
	ID   int32  `gorm:"column:id;primaryKey"`
	Name string `gorm:"column:name"`
	Mid  int8   `gorm:"column:mid"`
}

func (classRow) TableName() string { return "class" }

// GormStore is the GORM Store + ContentStore adapter over the real `art` table
// and its related tables. A nil db fails closed.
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

// errMissingDependency is the closed failure for a nil db.
var errMissingDependency = errors.New("art: gorm store missing database dependency")

// NewTypeLookup returns a TypeLookup over the real `type` table.
func NewTypeLookup(db *gorm.DB) TypeLookup {
	return func(ctx context.Context, id int32) (*TypeRef, error) {
		if db == nil {
			return nil, errMissingDependency
		}
		var t typeRow
		err := db.WithContext(ctx).Select("id", "mid", "pid").Where("id = ?", id).First(&t).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return &TypeRef{ID: t.ID, Mid: t.Mid, Pid: t.Pid}, nil
	}
}

// NewTagResolver returns a TagResolver that find-or-creates tags by name. It is
// the simple resolver (slug = ASCII transliteration of the name with a hash
// fallback); the richer TagService slug-conflict-retry lives in the tags slice
// and is wired by the integrator once that slice gains a GORM adapter.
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
				slug := slugFor(name)
				t = tagRow{Name: name, Slug: slug}
				if cerr := db.WithContext(ctx).Create(&t).Error; cerr != nil {
					// uk_name/uk_slug conflict → re-select by name (idempotent).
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

// NewClassResolver returns a ClassResolver that find-or-creates classes by
// (mid, name).
func NewClassResolver(db *gorm.DB) ClassResolver {
	return func(ctx context.Context, mid int8, names []string) ([]int32, error) {
		if db == nil {
			return nil, errMissingDependency
		}
		ids := make([]int32, 0, len(names))
		for _, name := range names {
			var c classRow
			err := db.WithContext(ctx).Where("mid = ? AND name = ?", mid, name).First(&c).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				c = classRow{Name: name, Mid: mid}
				if cerr := db.WithContext(ctx).Create(&c).Error; cerr != nil {
					if err2 := db.WithContext(ctx).Where("mid = ? AND name = ?", mid, name).First(&c).Error; err2 != nil {
						return nil, cerr
					}
				}
			} else if err != nil {
				return nil, err
			}
			ids = append(ids, c.ID)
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

// NewClassNames returns a ClassNames reader (content_class JOIN class).
func NewClassNames(db *gorm.DB) ClassNames {
	return func(ctx context.Context, mid int8, rid int32) ([]string, error) {
		if db == nil {
			return nil, errMissingDependency
		}
		var names []string
		err := db.WithContext(ctx).
			Table("content_class").
			Select("class.name").
			Joins("JOIN class ON class.id = content_class.class_id").
			Where("content_class.mid = ? AND content_class.rid = ?", mid, rid).
			Order("content_class.sort ASC").
			Pluck("class.name", &names).Error
		return names, err
	}
}

// slugFor builds a simple tag slug: the ASCII-only pinyin transliteration of
// the name, or a short hash when the name transliterates to nothing.
func slugFor(name string) string {
	slug := taxonomy.Pinyin(name, nil, 60)
	if slug != "" {
		return slug
	}
	sum := sha1.Sum([]byte(name))
	return "tag-" + hex.EncodeToString(sum[:])[:12]
}

// Find implements Store.
func (s *GormStore) Find(ctx context.Context, id int32) (*Art, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	var row artRow
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return fromArtRow(&row), nil
}

// List implements Store.
func (s *GormStore) List(ctx context.Context, f Filter, q Query) ([]ListItem, int64, error) {
	if s == nil || s.db == nil {
		return nil, 0, errMissingDependency
	}
	db := s.db.WithContext(ctx).Model(&artRow{})
	db = applyFilter(db, f)

	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if q.Repeat {
		db = db.Where("name IN (SELECT name FROM art WHERE recycled_at IS NULL GROUP BY name HAVING COUNT(*) > 1)")
	}

	var rows []artRow
	qry := db.Order(orderClause(q))
	if !q.Repeat {
		qry = qry.Order("id DESC")
	} else {
		qry = qry.Order("name ASC").Order("id ASC")
	}
	page, perPage := normalizePage(q.Page, q.PerPage)
	err := qry.Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error
	if err != nil {
		return nil, 0, err
	}

	items := make([]ListItem, 0, len(rows))
	for i := range rows {
		items = append(items, listItemFromRow(&rows[i]))
	}
	return items, total, nil
}

func applyFilter(db *gorm.DB, f Filter) *gorm.DB {
	if f.Recycle {
		db = db.Where("recycled_at IS NOT NULL")
	} else {
		db = db.Where("recycled_at IS NULL")
	}
	if f.TypeID != nil {
		db = db.Where("(type_id = ? OR type_id_1 = ?)", *f.TypeID, *f.TypeID)
	}
	if f.Level != nil {
		db = db.Where("level = ?", *f.Level)
	}
	if f.Status != nil {
		db = db.Where("status = ?", *f.Status)
	}
	if f.IsLocked != nil {
		db = db.Where("is_locked = ?", *f.IsLocked)
	}
	if f.HasPoints != nil {
		if *f.HasPoints == 1 {
			db = db.Where("(points > 0 OR points_detail > 0)")
		} else {
			db = db.Where("points = 0 AND points_detail = 0")
		}
	}
	if f.Pic != nil {
		switch *f.Pic {
		case "empty":
			db = db.Where("pic = ''")
		case "external":
			db = db.Where("(pic LIKE 'http://%' OR pic LIKE 'https://%')")
		case "sync_failed":
			db = db.Where("EXISTS (SELECT 1 FROM image_sync_failure f WHERE f.mid = 2 AND f.rid = art.id AND f.field = 'pic')")
		}
	}
	if f.Wd != nil && *f.Wd != "" {
		like := "%" + escapeLike(*f.Wd) + "%"
		db = db.Where("(name LIKE ? OR sub LIKE ? OR author LIKE ?)", like, like, like)
	}
	return db
}

func orderClause(q Query) string {
	switch q.Order {
	case "id", "hits", "hits_day", "hits_week", "hits_month":
		return q.Order + " DESC"
	default:
		return "updated_at DESC"
	}
}

func escapeLike(v string) string {
	v = strings.ReplaceAll(v, "\\", "\\\\")
	v = strings.ReplaceAll(v, "%", "\\%")
	v = strings.ReplaceAll(v, "_", "\\_")
	return v
}

// Create implements Store (main table only; used when ContentStore is not
// expected).
func (s *GormStore) Create(ctx context.Context, a *Art) (*Art, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	row := toArtRow(a)
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		return nil, err
	}
	return fromArtRow(row), nil
}

// Update implements Store (main table only).
func (s *GormStore) Update(ctx context.Context, a *Art) (*Art, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	row := toArtRow(a)
	if err := s.db.WithContext(ctx).Model(&artRow{}).Where("id = ?", a.ID).Updates(updatesOf(row)).Error; err != nil {
		return nil, err
	}
	var after artRow
	if err := s.db.WithContext(ctx).Where("id = ?", a.ID).First(&after).Error; err != nil {
		return nil, err
	}
	return fromArtRow(&after), nil
}

// I18n implements ContentStore.
func (s *GormStore) I18n(ctx context.Context, id int32) (map[string]I18nRow, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	var rows []artI18nRow
	if err := s.db.WithContext(ctx).Where("art_id = ?", id).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]I18nRow, len(rows))
	for i := range rows {
		out[rows[i].Lang] = I18nRow{
			Name:    rows[i].Name,
			Sub:     rows[i].Sub,
			Blurb:   rows[i].Blurb,
			Remarks: rows[i].Remarks,
			Content: strFromPtr(rows[i].Content),
			Tag:     rows[i].Tag,
			Class:   rows[i].Class,
			Title:   strFromPtr(rows[i].Title),
			Note:    strFromPtr(rows[i].Note),
		}
	}
	return out, nil
}

// Relations implements ContentStore.
func (s *GormStore) Relations(ctx context.Context, id int32) ([]relations.Item, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	type relRow struct {
		DstMid  int8
		DstID   uint32
		DstName string
	}
	var rows []relRow
	err := s.db.WithContext(ctx).
		Table("content_relation").
		Select("dst_mid", "dst_id", "dst_name").
		Where("src_mid = ? AND src_id = ?", MID, id).
		Order("sort ASC").
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]relations.Item, 0, len(rows))
	for _, r := range rows {
		out = append(out, relations.Item{DstMid: relations.Mid(r.DstMid), DstID: r.DstID, DstName: r.DstName})
	}
	return out, nil
}

// CreateWithLinks implements ContentStore: inserts the main row plus its
// content_tag/content_class/art_i18n/content_relation rows in ONE transaction.
func (s *GormStore) CreateWithLinks(ctx context.Context, a *Art, links Links) (*Art, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	row := toArtRow(a)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(row).Error; err != nil {
			return err
		}
		return writeLinks(tx, row.ID, links)
	})
	if err != nil {
		return nil, err
	}
	return fromArtRow(row), nil
}

// UpdateWithLinks implements ContentStore: rewrites the main row and replaces
// its related rows in ONE transaction.
func (s *GormStore) UpdateWithLinks(ctx context.Context, a *Art, links Links) (*Art, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	row := toArtRow(a)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&artRow{}).Where("id = ?", a.ID).Updates(updatesOf(row)).Error; err != nil {
			return err
		}
		return writeLinks(tx, a.ID, links)
	})
	if err != nil {
		return nil, err
	}
	var after artRow
	if err := s.db.WithContext(ctx).Where("id = ?", a.ID).First(&after).Error; err != nil {
		return nil, err
	}
	return fromArtRow(&after), nil
}

// writeLinks writes the content_tag/content_class/art_i18n/content_relation
// rows inside the caller's transaction, mirroring v11's attachIds /
// ContentI18nRepository::write / ContentRelationService::write.
func writeLinks(tx *gorm.DB, artID int32, links Links) error {
	if links.TagIDs != nil {
		if err := tx.Exec("DELETE FROM content_tag WHERE mid = ? AND rid = ?", MID, artID).Error; err != nil {
			return err
		}
		for i, tid := range links.TagIDs {
			if err := tx.Exec("INSERT INTO content_tag (mid, rid, tag_id, sort) VALUES (?, ?, ?, ?)", MID, artID, tid, i+1).Error; err != nil {
				return err
			}
		}
	}
	if links.ClassIDs != nil {
		if err := tx.Exec("DELETE FROM content_class WHERE mid = ? AND rid = ?", MID, artID).Error; err != nil {
			return err
		}
		for i, cid := range links.ClassIDs {
			if err := tx.Exec("INSERT INTO content_class (mid, rid, class_id, sort) VALUES (?, ?, ?, ?)", MID, artID, cid, i+1).Error; err != nil {
				return err
			}
		}
	}
	if links.I18n != nil {
		for lang, r := range links.I18n {
			if r == nil {
				if err := tx.Exec("DELETE FROM art_i18n WHERE art_id = ? AND lang = ?", artID, lang).Error; err != nil {
					return err
				}
				continue
			}
			row := artI18nRow{
				ArtID:     artID,
				Lang:      lang,
				Name:      r.Name,
				Sub:       r.Sub,
				Blurb:     r.Blurb,
				Remarks:   r.Remarks,
				Content:   &r.Content,
				Status:    1,
				Source:    "manual",
				UpdatedAt: timePtr(time.Now()),
				Tag:       r.Tag,
				Class:     r.Class,
				Title:     &r.Title,
				Note:      &r.Note,
			}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "art_id"}, {Name: "lang"}},
				DoUpdates: clause.AssignmentColumns([]string{"name", "sub", "blurb", "remarks", "content", "status", "source", "updated_at", "tag", "class", "title", "note"}),
			}).Create(&row).Error; err != nil {
				return err
			}
		}
	}
	if links.Relations != nil {
		if err := tx.Exec("DELETE FROM content_relation WHERE src_mid = ? AND src_id = ?", MID, artID).Error; err != nil {
			return err
		}
		for i, item := range *links.Relations {
			if err := tx.Exec("INSERT INTO content_relation (src_mid, src_id, dst_mid, dst_id, dst_name, sort) VALUES (?, ?, ?, ?, ?, ?)",
				MID, artID, int8(item.DstMid), item.DstID, item.DstName, i+1).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// ——— mapping helpers ———

func toArtRow(a *Art) *artRow {
	title, note, content := a.Title, a.Note, a.Content
	shot := encodeScreenshots(a.PicScreenshot)
	return &artRow{
		ID:            a.ID,
		TypeID:        a.TypeID,
		TypeID1:       a.TypeID1,
		GroupID:       a.GroupID,
		Name:          a.Name,
		Sub:           a.Sub,
		En:            a.En,
		Status:        a.Status,
		Letter:        a.Letter,
		Color:         a.Color,
		SourceName:    a.SourceName,
		Author:        a.Author,
		Pic:           a.Pic,
		PicThumb:      a.PicThumb,
		PicSlide:      a.PicSlide,
		PicScreenshot: shot,
		Blurb:         a.Blurb,
		Remarks:       a.Remarks,
		JumpURL:       a.JumpURL,
		Tpl:           a.Tpl,
		Level:         a.Level,
		IsLocked:      a.IsLocked,
		Points:        a.Points,
		PointsDetail:  a.PointsDetail,
		Up:            a.Up,
		Down:          a.Down,
		Hits:          a.Hits,
		HitsDay:       a.HitsDay,
		HitsWeek:      a.HitsWeek,
		HitsMonth:     a.HitsMonth,
		Score:         a.Score,
		ScoreAll:      a.ScoreAll,
		ScoreNum:      a.ScoreNum,
		Pwd:           a.Pwd,
		PwdURL:        a.PwdURL,
		Title:         &title,
		Note:          &note,
		Content:       &content,
		RecycledAt:    cloneTime(a.RecycledAt),
		CreatedAt:     timePtr(a.CreatedAt),
		UpdatedAt:     timePtr(a.UpdatedAt),
	}
}

func fromArtRow(r *artRow) *Art {
	return &Art{
		ID:            r.ID,
		TypeID:        r.TypeID,
		TypeID1:       r.TypeID1,
		GroupID:       r.GroupID,
		Name:          r.Name,
		Sub:           r.Sub,
		En:            r.En,
		Status:        r.Status,
		Letter:        r.Letter,
		Color:         r.Color,
		SourceName:    r.SourceName,
		Author:        r.Author,
		Pic:           r.Pic,
		PicThumb:      r.PicThumb,
		PicSlide:      r.PicSlide,
		PicScreenshot: decodeScreenshots(r.PicScreenshot),
		Blurb:         r.Blurb,
		Remarks:       r.Remarks,
		JumpURL:       r.JumpURL,
		Tpl:           r.Tpl,
		Level:         r.Level,
		IsLocked:      r.IsLocked,
		Points:        r.Points,
		PointsDetail:  r.PointsDetail,
		Up:            r.Up,
		Down:          r.Down,
		Hits:          r.Hits,
		HitsDay:       r.HitsDay,
		HitsWeek:      r.HitsWeek,
		HitsMonth:     r.HitsMonth,
		Score:         r.Score,
		ScoreAll:      r.ScoreAll,
		ScoreNum:      r.ScoreNum,
		Pwd:           r.Pwd,
		PwdURL:        r.PwdURL,
		Title:         strFromPtr(r.Title),
		Note:          strFromPtr(r.Note),
		Content:       strFromPtr(r.Content),
		RecycledAt:    cloneTime(r.RecycledAt),
		CreatedAt:     timeVal(r.CreatedAt),
		UpdatedAt:     timeVal(r.UpdatedAt),
	}
}

func updatesOf(row *artRow) map[string]any {
	return map[string]any{
		"type_id":        row.TypeID,
		"type_id_1":      row.TypeID1,
		"group_id":       row.GroupID,
		"name":           row.Name,
		"sub":            row.Sub,
		"en":             row.En,
		"status":         row.Status,
		"letter":         row.Letter,
		"color":          row.Color,
		"source_name":    row.SourceName,
		"author":         row.Author,
		"pic":            row.Pic,
		"pic_thumb":      row.PicThumb,
		"pic_slide":      row.PicSlide,
		"pic_screenshot": row.PicScreenshot,
		"blurb":          row.Blurb,
		"remarks":        row.Remarks,
		"jump_url":       row.JumpURL,
		"tpl":            row.Tpl,
		"level":          row.Level,
		"is_locked":      row.IsLocked,
		"points":         row.Points,
		"points_detail":  row.PointsDetail,
		"up":             row.Up,
		"down":           row.Down,
		"hits":           row.Hits,
		"hits_day":       row.HitsDay,
		"hits_week":      row.HitsWeek,
		"hits_month":     row.HitsMonth,
		"score":          row.Score,
		"score_all":      row.ScoreAll,
		"score_num":      row.ScoreNum,
		"pwd":            row.Pwd,
		"pwd_url":        row.PwdURL,
		"title":          row.Title,
		"note":           row.Note,
		"content":        row.Content,
		"updated_at":     row.UpdatedAt,
	}
}

func listItemFromRow(r *artRow) ListItem {
	return ListItem{
		ID:         r.ID,
		TypeID:     r.TypeID,
		TypeID1:    r.TypeID1,
		Name:       r.Name,
		Sub:        r.Sub,
		Status:     r.Status,
		Level:      r.Level,
		IsLocked:   r.IsLocked,
		Pic:        r.Pic,
		Author:     r.Author,
		Hits:       r.Hits,
		HitsDay:    r.HitsDay,
		HitsWeek:   r.HitsWeek,
		HitsMonth:  r.HitsMonth,
		Score:      r.Score,
		PageCount:  PageCount(strFromPtr(r.Content)),
		UpdatedAt:  timeVal(r.UpdatedAt),
		RecycledAt: cloneTime(r.RecycledAt),
	}
}

// encodeScreenshots serializes the pic_screenshot JSON column (bare URL string
// vs {name, url} object).
func encodeScreenshots(shots []Screenshot) *string {
	if shots == nil {
		return nil
	}
	raw := make([]any, 0, len(shots))
	for _, s := range shots {
		if s.Name == "" {
			raw = append(raw, s.URL)
		} else {
			raw = append(raw, map[string]string{"name": s.Name, "url": s.URL})
		}
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	out := string(b)
	return &out
}

// decodeScreenshots parses the pic_screenshot JSON column.
func decodeScreenshots(raw *string) []Screenshot {
	if raw == nil || *raw == "" {
		return nil
	}
	var items []any
	if err := json.Unmarshal([]byte(*raw), &items); err != nil {
		return nil
	}
	out := make([]Screenshot, 0, len(items))
	for _, it := range items {
		switch v := it.(type) {
		case string:
			out = append(out, Screenshot{URL: v})
		case map[string]any:
			name, _ := v["name"].(string)
			url, _ := v["url"].(string)
			out = append(out, Screenshot{Name: name, URL: url})
		}
	}
	return out
}

func strFromPtr(p *string) string {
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

// cloneTime is shared with store.go (both files are in package art).
