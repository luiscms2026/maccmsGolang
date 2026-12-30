package website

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

// websiteRow is the GORM shape of the `website` table (see
// server/service/schema/website for the owned DDL; recycled_at comes from
// 20260912000002_add_recycled_at_to_topic_website). pic_screenshot is a JSON
// column held as a serialized string. The read-only stats (referer*/score*/
// up/down/hits_at/referer_at) are not modelled: the Go Website struct never
// reads or writes them.
type websiteRow struct {
	ID            int32      `gorm:"column:id;primaryKey;autoIncrement"`
	TypeID        int32      `gorm:"column:type_id"`
	TypeID1       int32      `gorm:"column:type_id_1"`
	Name          string     `gorm:"column:name"`
	Sub           string     `gorm:"column:sub"`
	En            string     `gorm:"column:en"`
	Status        int8       `gorm:"column:status"`
	Letter        string     `gorm:"column:letter"`
	Color         string     `gorm:"column:color"`
	IsLocked      int8       `gorm:"column:is_locked"`
	Sort          int32      `gorm:"column:sort"`
	JumpURL       string     `gorm:"column:jump_url"`
	Pic           string     `gorm:"column:pic"`
	PicScreenshot *string    `gorm:"column:pic_screenshot"`
	Logo          string     `gorm:"column:logo"`
	Area          string     `gorm:"column:area"`
	Lang          string     `gorm:"column:lang"`
	Level         int8       `gorm:"column:level"`
	Hits          int64      `gorm:"column:hits"`
	HitsDay       int64      `gorm:"column:hits_day"`
	HitsWeek      int64      `gorm:"column:hits_week"`
	HitsMonth     int64      `gorm:"column:hits_month"`
	Remarks       string     `gorm:"column:remarks"`
	Tpl           string     `gorm:"column:tpl"`
	Blurb         string     `gorm:"column:blurb"`
	Content       *string    `gorm:"column:content"`
	MadeAt        *time.Time `gorm:"column:made_at"`
	CreatedAt     *time.Time `gorm:"column:created_at"`
	UpdatedAt     *time.Time `gorm:"column:updated_at"`
	RecycledAt    *time.Time `gorm:"column:recycled_at"`
}

// TableName pins the model to v11's website table name.
func (websiteRow) TableName() string { return "website" }

// websiteI18nRow is the GORM shape of the `website_i18n` table (the nine
// translatable columns).
type websiteI18nRow struct {
	WebsiteID int32      `gorm:"column:website_id;primaryKey"`
	Lang      string     `gorm:"column:lang;primaryKey"`
	Name      string     `gorm:"column:name"`
	Sub       string     `gorm:"column:sub"`
	Blurb     string     `gorm:"column:blurb"`
	Content   *string    `gorm:"column:content"`
	Area      string     `gorm:"column:area"`
	Language  string     `gorm:"column:language"`
	Tag       string     `gorm:"column:tag"`
	Class     string     `gorm:"column:class"`
	Remarks   string     `gorm:"column:remarks"`
	Status    int8       `gorm:"column:status"`
	Source    string     `gorm:"column:source"`
	UpdatedAt *time.Time `gorm:"column:updated_at"`
}

// TableName pins the model to v11's website_i18n table name.
func (websiteI18nRow) TableName() string { return "website_i18n" }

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

// GormStore is the GORM Repository + ContentStore adapter over the real
// `website` table and its related tables. A nil db fails closed.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a Repository (and ContentStore) backed by db.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

// Compile-time assertions.
var (
	_ Repository   = (*GormStore)(nil)
	_ ContentStore = (*GormStore)(nil)
)

var errMissingDependency = errors.New("website: gorm store missing database dependency")

// NewTagResolver returns a TagResolver that find-or-creates tags by name.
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

func slugFor(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	if s == "" {
		sum := sha1.Sum([]byte(name))
		return "tag-" + hex.EncodeToString(sum[:])[:12]
	}
	return s
}

// Find implements Repository.
func (s *GormStore) Find(ctx context.Context, id int32) (*Website, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	var row websiteRow
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return fromWebsiteRow(&row), nil
}

// FindType implements Repository.
func (s *GormStore) FindType(ctx context.Context, typeID int32) (*TypeRef, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	var t struct {
		ID  int32
		Mid int8
		Pid int32
	}
	err := s.db.WithContext(ctx).Table("type").Select("id", "mid", "pid").Where("id = ?", typeID).First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &TypeRef{ID: t.ID, Mid: t.Mid, Pid: t.Pid}, nil
}

// List implements Repository.
func (s *GormStore) List(ctx context.Context, f Filter, page, perPage int, order string) ([]ListItem, int64, error) {
	if s == nil || s.db == nil {
		return nil, 0, errMissingDependency
	}
	db := s.db.WithContext(ctx).Model(&websiteRow{})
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
	if f.Locked != nil {
		db = db.Where("is_locked = ?", *f.Locked)
	}
	if f.Audit != nil {
		db = db.Where("status = ?", int8(*f.Audit))
	}
	if f.Pic == "empty" {
		db = db.Where("pic = ''")
	} else if f.Pic == "external" {
		db = db.Where("(pic LIKE 'http://%' OR pic LIKE 'https://%')")
	}
	if strings.TrimSpace(f.Wd) != "" {
		like := "%" + escapeLike(strings.TrimSpace(f.Wd)) + "%"
		db = db.Where("(name LIKE ? OR sub LIKE ?)", like, like)
	}

	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	col := order
	switch order {
	case "id", "hits", "hits_day", "hits_week", "hits_month", "updated_at":
	default:
		col = "updated_at"
	}
	var rows []websiteRow
	if err := db.Order(col + " DESC").Order("id DESC").Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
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

// Create implements Repository (main table only).
func (s *GormStore) Create(ctx context.Context, w *Website) (*Website, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	row := toWebsiteRow(w)
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		return nil, err
	}
	return fromWebsiteRow(row), nil
}

// Update implements Repository (main table only).
func (s *GormStore) Update(ctx context.Context, w *Website) (*Website, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	row := toWebsiteRow(w)
	if err := s.db.WithContext(ctx).Model(&websiteRow{}).Where("id = ?", w.ID).Updates(websiteUpdates(row)).Error; err != nil {
		return nil, err
	}
	var after websiteRow
	if err := s.db.WithContext(ctx).Where("id = ?", w.ID).First(&after).Error; err != nil {
		return nil, err
	}
	return fromWebsiteRow(&after), nil
}

// I18n implements ContentStore.
func (s *GormStore) I18n(ctx context.Context, id int32) (map[string]I18nRow, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	var rows []websiteI18nRow
	if err := s.db.WithContext(ctx).Where("website_id = ?", id).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]I18nRow, len(rows))
	for i := range rows {
		out[rows[i].Lang] = I18nRow{
			Name:     rows[i].Name,
			Sub:      rows[i].Sub,
			Blurb:    rows[i].Blurb,
			Content:  strPtr(rows[i].Content),
			Area:     rows[i].Area,
			Language: rows[i].Language,
			Tag:      rows[i].Tag,
			Class:    rows[i].Class,
			Remarks:  rows[i].Remarks,
		}
	}
	return out, nil
}

// CreateWithContent implements ContentStore: inserts the main row plus its
// content_tag / content_class / website_i18n rows in ONE transaction.
func (s *GormStore) CreateWithContent(ctx context.Context, w *Website, tagIDs, classIDs []int32, i18n map[string]*I18nRow) (*Website, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	row := toWebsiteRow(w)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(row).Error; err != nil {
			return err
		}
		return writeContent(tx, row.ID, tagIDs, classIDs, i18n)
	})
	if err != nil {
		return nil, err
	}
	return fromWebsiteRow(row), nil
}

// UpdateWithContent implements ContentStore: rewrites the main row and
// replaces its content_tag / content_class / website_i18n rows in ONE
// transaction.
func (s *GormStore) UpdateWithContent(ctx context.Context, w *Website, tagIDs, classIDs []int32, i18n map[string]*I18nRow) (*Website, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	row := toWebsiteRow(w)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&websiteRow{}).Where("id = ?", w.ID).Updates(websiteUpdates(row)).Error; err != nil {
			return err
		}
		return writeContent(tx, w.ID, tagIDs, classIDs, i18n)
	})
	if err != nil {
		return nil, err
	}
	var after websiteRow
	if err := s.db.WithContext(ctx).Where("id = ?", w.ID).First(&after).Error; err != nil {
		return nil, err
	}
	return fromWebsiteRow(&after), nil
}

// writeContent writes the content_tag / content_class (full replace) and
// website_i18n (upsert/null delete) rows inside the caller's transaction.
func writeContent(tx *gorm.DB, websiteID int32, tagIDs, classIDs []int32, i18n map[string]*I18nRow) error {
	if tagIDs != nil {
		if err := tx.Exec("DELETE FROM content_tag WHERE mid = ? AND rid = ?", MID, websiteID).Error; err != nil {
			return err
		}
		for i, tid := range tagIDs {
			if err := tx.Exec("INSERT INTO content_tag (mid, rid, tag_id, sort) VALUES (?, ?, ?, ?)", MID, websiteID, tid, i+1).Error; err != nil {
				return err
			}
		}
	}
	if classIDs != nil {
		if err := tx.Exec("DELETE FROM content_class WHERE mid = ? AND rid = ?", MID, websiteID).Error; err != nil {
			return err
		}
		for i, cid := range classIDs {
			if err := tx.Exec("INSERT INTO content_class (mid, rid, class_id, sort) VALUES (?, ?, ?, ?)", MID, websiteID, cid, i+1).Error; err != nil {
				return err
			}
		}
	}
	if i18n != nil {
		for lang, r := range i18n {
			if r == nil {
				if err := tx.Exec("DELETE FROM website_i18n WHERE website_id = ? AND lang = ?", websiteID, lang).Error; err != nil {
					return err
				}
				continue
			}
			row := websiteI18nRow{
				WebsiteID: websiteID,
				Lang:      lang,
				Name:      r.Name,
				Sub:       r.Sub,
				Blurb:     r.Blurb,
				Content:   &r.Content,
				Area:      r.Area,
				Language:  r.Language,
				Tag:       r.Tag,
				Class:     r.Class,
				Remarks:   r.Remarks,
				Status:    1,
				Source:    "manual",
				UpdatedAt: timeToPtr(time.Now()),
			}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "website_id"}, {Name: "lang"}},
				DoUpdates: clause.AssignmentColumns([]string{"name", "sub", "blurb", "content", "area", "language", "tag", "class", "remarks", "status", "source", "updated_at"}),
			}).Create(&row).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// ——— mapping helpers ———

func toWebsiteRow(w *Website) *websiteRow {
	content := w.Content
	var shot *string
	if w.PicScreenshot != nil {
		b, err := json.Marshal(w.PicScreenshot)
		if err == nil {
			s := string(b)
			shot = &s
		}
	}
	return &websiteRow{
		ID:            w.ID,
		TypeID:        w.TypeID,
		TypeID1:       w.TypeID1,
		Name:          w.Name,
		Sub:           w.Sub,
		En:            w.En,
		Status:        int8(w.Status),
		Letter:        w.Letter,
		Color:         w.Color,
		IsLocked:      w.IsLocked,
		Sort:          w.Sort,
		JumpURL:       w.JumpURL,
		Pic:           w.Pic,
		PicScreenshot: shot,
		Logo:          w.Logo,
		Area:          w.Area,
		Lang:          w.Lang,
		Level:         w.Level,
		Hits:          w.Hits,
		HitsDay:       w.HitsDay,
		HitsWeek:      w.HitsWeek,
		HitsMonth:     w.HitsMonth,
		Remarks:       w.Remarks,
		Tpl:           w.Tpl,
		Blurb:         w.Blurb,
		Content:       &content,
		MadeAt:        cloneTime(w.MadeAt),
		CreatedAt:     timeToPtr(w.CreatedAt),
		UpdatedAt:     timeToPtr(w.UpdatedAt),
		RecycledAt:    cloneTime(w.RecycledAt),
	}
}

func fromWebsiteRow(r *websiteRow) *Website {
	shots := []string{}
	if r.PicScreenshot != nil {
		_ = json.Unmarshal([]byte(*r.PicScreenshot), &shots)
	}
	return &Website{
		ID:            r.ID,
		TypeID:        r.TypeID,
		TypeID1:       r.TypeID1,
		Name:          r.Name,
		Sub:           r.Sub,
		En:            r.En,
		Letter:        r.Letter,
		Color:         r.Color,
		IsLocked:      r.IsLocked,
		Sort:          r.Sort,
		JumpURL:       r.JumpURL,
		Pic:           r.Pic,
		PicScreenshot: shots,
		Logo:          r.Logo,
		Area:          r.Area,
		Lang:          r.Lang,
		Level:         r.Level,
		Hits:          r.Hits,
		HitsDay:       r.HitsDay,
		HitsWeek:      r.HitsWeek,
		HitsMonth:     r.HitsMonth,
		Remarks:       r.Remarks,
		Tpl:           r.Tpl,
		Blurb:         r.Blurb,
		Content:       strPtr(r.Content),
		Status:        Status(r.Status),
		MadeAt:        cloneTime(r.MadeAt),
		CreatedAt:     timeVal(r.CreatedAt),
		UpdatedAt:     timeVal(r.UpdatedAt),
		RecycledAt:    cloneTime(r.RecycledAt),
	}
}

func websiteUpdates(row *websiteRow) map[string]any {
	return map[string]any{
		"type_id":        row.TypeID,
		"type_id_1":      row.TypeID1,
		"name":           row.Name,
		"sub":            row.Sub,
		"en":             row.En,
		"status":         row.Status,
		"letter":         row.Letter,
		"color":          row.Color,
		"is_locked":      row.IsLocked,
		"sort":           row.Sort,
		"jump_url":       row.JumpURL,
		"pic":            row.Pic,
		"pic_screenshot": row.PicScreenshot,
		"logo":           row.Logo,
		"area":           row.Area,
		"lang":           row.Lang,
		"level":          row.Level,
		"remarks":        row.Remarks,
		"tpl":            row.Tpl,
		"blurb":          row.Blurb,
		"content":        row.Content,
		"made_at":        row.MadeAt,
		"updated_at":     row.UpdatedAt,
	}
}

func listItemFromRow(r *websiteRow) ListItem {
	return ListItem{
		ID:         r.ID,
		TypeID:     r.TypeID,
		TypeID1:    r.TypeID1,
		Name:       r.Name,
		En:         r.En,
		Status:     Status(r.Status),
		Sort:       r.Sort,
		Level:      r.Level,
		IsLocked:   r.IsLocked,
		JumpURL:    r.JumpURL,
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

func timeToPtr(t time.Time) *time.Time { return &t }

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
