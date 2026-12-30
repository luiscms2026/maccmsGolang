package manga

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

type mangaRow struct {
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
	Content       *string    `gorm:"column:content"`
	Serial        string     `gorm:"column:serial"`
	Total         int32      `gorm:"column:total"`
	ChapterFrom   string     `gorm:"column:chapter_from"`
	AgeRating     int8       `gorm:"column:age_rating"`
	Orientation   int8       `gorm:"column:orientation"`
	IsVip         int8       `gorm:"column:is_vip"`
	CopyrightInfo string     `gorm:"column:copyright_info"`
	HitsAt        *time.Time `gorm:"column:hits_at"`
	MadeAt        *time.Time `gorm:"column:made_at"`
	LastChapterAt *time.Time `gorm:"column:last_chapter_at"`
	RecycledAt    *time.Time `gorm:"column:recycled_at"`
	CreatedAt     *time.Time `gorm:"column:created_at"`
	UpdatedAt     *time.Time `gorm:"column:updated_at"`
}

func (mangaRow) TableName() string { return "manga" }

type mangaI18nRow struct {
	MangaID   int32      `gorm:"column:manga_id;primaryKey"`
	Lang      string     `gorm:"column:lang;primaryKey"`
	Name      string     `gorm:"column:name"`
	Sub       string     `gorm:"column:sub"`
	Blurb     string     `gorm:"column:blurb"`
	Remarks   string     `gorm:"column:remarks"`
	Content   *string    `gorm:"column:content"`
	Status    int8       `gorm:"column:status"`
	Source    string     `gorm:"column:source"`
	UpdatedAt *time.Time `gorm:"column:updated_at"`
}

func (mangaI18nRow) TableName() string { return "manga_i18n" }

type mangaChapterRow struct {
	ID        int64      `gorm:"column:id;primaryKey;autoIncrement"`
	MangaID   int32      `gorm:"column:manga_id"`
	SID       int        `gorm:"column:sid"`
	NID       int        `gorm:"column:nid"`
	Name      string     `gorm:"column:name"`
	URL       string     `gorm:"column:url"`
	Pages     *string    `gorm:"column:pages"`
	CreatedAt *time.Time `gorm:"column:created_at"`
}

func (mangaChapterRow) TableName() string { return "manga_chapter" }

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

// GormStore is the GORM MangaStore + ContentStore adapter.
type GormStore struct {
	db *gorm.DB
}

func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

var (
	_ MangaStore   = (*GormStore)(nil)
	_ ContentStore = (*GormStore)(nil)
)

var errMissingDependency = errors.New("manga: gorm store missing database dependency")

// NewTypeLookup returns a TypeLookup over the real `type` table.
func NewTypeLookup(db *gorm.DB) TypeLookup {
	return func(ctx context.Context, id int32) (int8, int32, bool, error) {
		if db == nil {
			return 0, 0, false, errMissingDependency
		}
		var t typeRow
		err := db.WithContext(ctx).Where("id = ?", id).First(&t).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, 0, false, nil
		}
		if err != nil {
			return 0, 0, false, err
		}
		return t.Mid, t.Pid, true, nil
	}
}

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

func NewTagNames(db *gorm.DB) TagNames {
	return func(ctx context.Context, mid int8, rid int32) ([]string, error) {
		if db == nil {
			return nil, errMissingDependency
		}
		var names []string
		err := db.WithContext(ctx).Table("content_tag").
			Select("tag.name").Joins("JOIN tag ON tag.id = content_tag.tag_id").
			Where("content_tag.mid = ? AND content_tag.rid = ?", mid, rid).
			Order("content_tag.sort ASC").Pluck("tag.name", &names).Error
		return names, err
	}
}

func NewClassNames(db *gorm.DB) ClassNames {
	return func(ctx context.Context, mid int8, rid int32) ([]string, error) {
		if db == nil {
			return nil, errMissingDependency
		}
		var names []string
		err := db.WithContext(ctx).Table("content_class").
			Select("class.name").Joins("JOIN class ON class.id = content_class.class_id").
			Where("content_class.mid = ? AND content_class.rid = ?", mid, rid).
			Order("content_class.sort ASC").Pluck("class.name", &names).Error
		return names, err
	}
}

func NewRelationExists(db *gorm.DB) RelationExists {
	return func(ctx context.Context, dstMid int8, dstID int32) (bool, error) {
		if db == nil {
			return false, errMissingDependency
		}
		table := "vod"
		if dstMid == 2 {
			table = "art"
		}
		var count int64
		err := db.WithContext(ctx).Table(table).Where("id = ?", dstID).Count(&count).Error
		return count > 0, err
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

func (s *GormStore) FindByID(ctx context.Context, id int32) (*Manga, bool, error) {
	if s == nil || s.db == nil {
		return nil, false, errMissingDependency
	}
	var row mangaRow
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return fromRow(&row), true, nil
}

func (s *GormStore) List(ctx context.Context, f ListFilter, page, perPage int) ([]ListItem, int64, error) {
	if s == nil || s.db == nil {
		return nil, 0, errMissingDependency
	}
	db := s.db.WithContext(ctx).Model(&mangaRow{})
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
	if f.Pic != nil && *f.Pic == "empty" {
		db = db.Where("pic = ''")
	}
	if f.Wd != nil && strings.TrimSpace(*f.Wd) != "" {
		like := "%" + escapeLike(strings.TrimSpace(*f.Wd)) + "%"
		db = db.Where("(name LIKE ? OR sub LIKE ? OR author LIKE ?)", like, like, like)
	}

	var total int64
	if f.Repeat {
		db = db.Where("name IN (SELECT name FROM manga WHERE recycled_at IS NULL GROUP BY name HAVING COUNT(*)>1)")
	}
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []mangaRow
	order := "updated_at DESC"
	switch f.Order {
	case "id", "hits", "hits_day", "hits_week", "hits_month":
		order = f.Order + " DESC"
	}
	if err := db.Order(order).Order("id DESC").Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	items := make([]ListItem, 0, len(rows))
	for i := range rows {
		items = append(items, ListItem{Manga: *fromRow(&rows[i])})
	}
	return items, total, nil
}

func escapeLike(v string) string {
	v = strings.ReplaceAll(v, "\\", "\\\\")
	v = strings.ReplaceAll(v, "%", "\\%")
	v = strings.ReplaceAll(v, "_", "\\_")
	return v
}

func (s *GormStore) Create(ctx context.Context, f MangaFields, chapters []ChapterRow) (*Manga, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	row := toRow(nil, f)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(row).Error; err != nil {
			return err
		}
		return writeChapters(tx, row.ID, chapters)
	})
	if err != nil {
		return nil, err
	}
	return fromRow(row), nil
}

func (s *GormStore) Update(ctx context.Context, id int32, f MangaFields, chapters []ChapterRow) (*Manga, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&mangaRow{}).Where("id = ?", id).Updates(updatesOf(f)).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM manga_chapter WHERE manga_id = ?", id).Error; err != nil {
			return err
		}
		return writeChapters(tx, id, chapters)
	})
	if err != nil {
		return nil, err
	}
	var row mangaRow
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error; err != nil {
		return nil, err
	}
	return fromRow(&row), nil
}

func (s *GormStore) I18n(ctx context.Context, id int32) (map[string]I18nRow, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	var rows []mangaI18nRow
	if err := s.db.WithContext(ctx).Where("manga_id = ?", id).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]I18nRow, len(rows))
	for i := range rows {
		out[rows[i].Lang] = I18nRow{Name: rows[i].Name, Sub: rows[i].Sub, Blurb: rows[i].Blurb, Remarks: rows[i].Remarks, Content: strPtr(rows[i].Content)}
	}
	return out, nil
}

func (s *GormStore) Relations(ctx context.Context, id int32) ([]RelationRef, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	type relRow struct {
		DstMid int8
		DstID  int32
	}
	var rows []relRow
	err := s.db.WithContext(ctx).Table("content_relation").
		Select("dst_mid", "dst_id").
		Where("src_mid = ? AND src_id = ?", MID, id).
		Order("sort ASC").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]RelationRef, 0, len(rows))
	for _, r := range rows {
		out = append(out, RelationRef{DstMid: r.DstMid, DstID: r.DstID})
	}
	return out, nil
}

func (s *GormStore) Chapters(ctx context.Context, id int32) ([]ChapterRow, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	var rows []mangaChapterRow
	if err := s.db.WithContext(ctx).Where("manga_id = ?", id).Order("sid ASC").Order("nid ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]ChapterRow, 0, len(rows))
	for i := range rows {
		pages := []string{}
		if rows[i].Pages != nil {
			_ = json.Unmarshal([]byte(*rows[i].Pages), &pages)
		}
		out = append(out, ChapterRow{SID: rows[i].SID, NID: rows[i].NID, Name: rows[i].Name, URL: rows[i].URL, Pages: pages})
	}
	return out, nil
}

func (s *GormStore) CreateWithContent(ctx context.Context, f MangaFields, chapters []ChapterRow, links Links) (*Manga, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	row := toRow(nil, f)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(row).Error; err != nil {
			return err
		}
		if err := writeChapters(tx, row.ID, chapters); err != nil {
			return err
		}
		return writeLinks(tx, row.ID, links)
	})
	if err != nil {
		return nil, err
	}
	return fromRow(row), nil
}

func (s *GormStore) UpdateWithContent(ctx context.Context, id int32, f MangaFields, chapters []ChapterRow, links Links) (*Manga, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&mangaRow{}).Where("id = ?", id).Updates(updatesOf(f)).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM manga_chapter WHERE manga_id = ?", id).Error; err != nil {
			return err
		}
		if err := writeChapters(tx, id, chapters); err != nil {
			return err
		}
		return writeLinks(tx, id, links)
	})
	if err != nil {
		return nil, err
	}
	var row mangaRow
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error; err != nil {
		return nil, err
	}
	return fromRow(&row), nil
}

func writeChapters(tx *gorm.DB, mangaID int32, chapters []ChapterRow) error {
	for _, c := range chapters {
		pages, _ := json.Marshal(c.Pages)
		s := string(pages)
		row := mangaChapterRow{
			MangaID: mangaID, SID: c.SID, NID: c.NID,
			Name: c.Name, URL: c.URL, Pages: &s,
			CreatedAt: timeToPtr(time.Now()),
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

func writeLinks(tx *gorm.DB, id int32, links Links) error {
	if links.TagIDs != nil {
		if err := tx.Exec("DELETE FROM content_tag WHERE mid = ? AND rid = ?", MID, id).Error; err != nil {
			return err
		}
		for i, tid := range links.TagIDs {
			if err := tx.Exec("INSERT INTO content_tag (mid, rid, tag_id, sort) VALUES (?, ?, ?, ?)", MID, id, tid, i+1).Error; err != nil {
				return err
			}
		}
	}
	if links.ClassIDs != nil {
		if err := tx.Exec("DELETE FROM content_class WHERE mid = ? AND rid = ?", MID, id).Error; err != nil {
			return err
		}
		for i, cid := range links.ClassIDs {
			if err := tx.Exec("INSERT INTO content_class (mid, rid, class_id, sort) VALUES (?, ?, ?, ?)", MID, id, cid, i+1).Error; err != nil {
				return err
			}
		}
	}
	if links.I18n != nil {
		for lang, r := range links.I18n {
			if r == nil {
				if err := tx.Exec("DELETE FROM manga_i18n WHERE manga_id = ? AND lang = ?", id, lang).Error; err != nil {
					return err
				}
				continue
			}
			row := mangaI18nRow{
				MangaID: id, Lang: lang, Name: r.Name, Sub: r.Sub, Blurb: r.Blurb,
				Remarks: r.Remarks, Content: &r.Content, Status: 1, Source: "manual",
				UpdatedAt: timeToPtr(time.Now()),
			}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "manga_id"}, {Name: "lang"}},
				DoUpdates: clause.AssignmentColumns([]string{"name", "sub", "blurb", "remarks", "content", "status", "source", "updated_at"}),
			}).Create(&row).Error; err != nil {
				return err
			}
		}
	}
	if links.Relations != nil {
		if err := tx.Exec("DELETE FROM content_relation WHERE src_mid = ? AND src_id = ?", MID, id).Error; err != nil {
			return err
		}
		for i, rel := range *links.Relations {
			if err := tx.Exec("INSERT INTO content_relation (src_mid, src_id, dst_mid, dst_id, dst_name, sort) VALUES (?, ?, ?, ?, '', ?)",
				MID, id, rel.DstMid, rel.DstID, i).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// ——— mapping ———

func toRow(existing *Manga, f MangaFields) *mangaRow {
	content := f.Content
	var shot *string
	if f.PicScreenshot != nil {
		b, _ := json.Marshal(f.PicScreenshot)
		s := string(b)
		shot = &s
	}
	return &mangaRow{
		TypeID: f.TypeID, TypeID1: f.TypeID1, GroupID: f.GroupID,
		Name: f.Name, Sub: f.Sub, En: f.En, Status: f.Status, Letter: f.Letter,
		Color: f.Color, SourceName: f.SourceName, Author: f.Author,
		Pic: f.Pic, PicThumb: f.PicThumb, PicSlide: f.PicSlide, PicScreenshot: shot,
		Blurb: f.Blurb, Remarks: f.Remarks, JumpURL: f.JumpURL, Tpl: f.Tpl,
		Level: f.Level, IsLocked: f.IsLocked, Points: f.Points, PointsDetail: f.PointsDetail,
		Up: f.Up, Down: f.Down, Hits: f.Hits, HitsDay: f.HitsDay, HitsWeek: f.HitsWeek, HitsMonth: f.HitsMonth,
		Score: f.Score, ScoreAll: f.ScoreAll, ScoreNum: f.ScoreNum,
		Pwd: f.Pwd, PwdURL: f.PwdURL, Content: &content, Serial: f.Serial, Total: f.Total,
		AgeRating: f.AgeRating, Orientation: f.Orientation, IsVip: f.IsVip, CopyrightInfo: f.CopyrightInfo,
		MadeAt: cloneTime(f.MadeAt),
	}
}

func fromRow(r *mangaRow) *Manga {
	shots := []Screenshot{}
	if r.PicScreenshot != nil {
		_ = json.Unmarshal([]byte(*r.PicScreenshot), &shots)
	}
	return &Manga{
		ID: r.ID, TypeID: r.TypeID, TypeID1: r.TypeID1, GroupID: r.GroupID,
		Name: r.Name, Sub: r.Sub, En: r.En, Status: r.Status, Letter: r.Letter,
		Color: r.Color, SourceName: r.SourceName, Author: r.Author,
		Pic: r.Pic, PicThumb: r.PicThumb, PicSlide: r.PicSlide, PicScreenshot: shots,
		Blurb: r.Blurb, Remarks: r.Remarks, JumpURL: r.JumpURL, Tpl: r.Tpl,
		Level: r.Level, IsLocked: r.IsLocked, Points: r.Points, PointsDetail: r.PointsDetail,
		Up: r.Up, Down: r.Down, Hits: r.Hits, HitsDay: r.HitsDay, HitsWeek: r.HitsWeek, HitsMonth: r.HitsMonth,
		Score: r.Score, ScoreAll: r.ScoreAll, ScoreNum: r.ScoreNum,
		Pwd: r.Pwd, PwdURL: r.PwdURL, Content: strPtr(r.Content), Serial: r.Serial, Total: r.Total,
		ChapterFrom: r.ChapterFrom, AgeRating: r.AgeRating, Orientation: r.Orientation, IsVip: r.IsVip,
		CopyrightInfo: r.CopyrightInfo, LastChapterAt: cloneTime(r.LastChapterAt),
		MadeAt: cloneTime(r.MadeAt), CreatedAt: timeVal(r.CreatedAt), UpdatedAt: timeVal(r.UpdatedAt), RecycledAt: cloneTime(r.RecycledAt),
	}
}

func updatesOf(f MangaFields) map[string]any {
	content := f.Content
	var shot *string
	if f.PicScreenshot != nil {
		b, _ := json.Marshal(f.PicScreenshot)
		s := string(b)
		shot = &s
	}
	return map[string]any{
		"type_id": f.TypeID, "type_id_1": f.TypeID1, "group_id": f.GroupID,
		"name": f.Name, "sub": f.Sub, "en": f.En, "status": f.Status, "letter": f.Letter,
		"color": f.Color, "source_name": f.SourceName, "author": f.Author,
		"pic": f.Pic, "pic_thumb": f.PicThumb, "pic_slide": f.PicSlide, "pic_screenshot": shot,
		"blurb": f.Blurb, "remarks": f.Remarks, "jump_url": f.JumpURL, "tpl": f.Tpl,
		"level": f.Level, "is_locked": f.IsLocked, "points": f.Points, "points_detail": f.PointsDetail,
		"up": f.Up, "down": f.Down, "hits": f.Hits, "hits_day": f.HitsDay, "hits_week": f.HitsWeek, "hits_month": f.HitsMonth,
		"score": f.Score, "score_all": f.ScoreAll, "score_num": f.ScoreNum,
		"pwd": f.Pwd, "pwd_url": f.PwdURL, "content": &content, "serial": f.Serial, "total": f.Total,
		"age_rating": f.AgeRating, "orientation": f.Orientation, "is_vip": f.IsVip, "copyright_info": f.CopyrightInfo,
		"made_at": cloneTime(f.MadeAt),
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
