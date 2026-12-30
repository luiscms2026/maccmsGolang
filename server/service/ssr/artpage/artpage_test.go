package artpage

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var testTables = map[string]string{
	"config": `CREATE TABLE config (scope TEXT, name TEXT, value TEXT)`,
	"art": `CREATE TABLE art (
		id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0,
		type_id_1 INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '',
		en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, letter TEXT NOT NULL DEFAULT '',
		color TEXT NOT NULL DEFAULT '', source_name TEXT NOT NULL DEFAULT '', author TEXT NOT NULL DEFAULT '',
		pic TEXT NOT NULL DEFAULT '', pic_thumb TEXT NOT NULL DEFAULT '', pic_slide TEXT NOT NULL DEFAULT '',
		blurb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', jump_url TEXT NOT NULL DEFAULT '',
		level INTEGER NOT NULL DEFAULT 0, points INTEGER NOT NULL DEFAULT 0, points_detail INTEGER NOT NULL DEFAULT 0,
		up INTEGER NOT NULL DEFAULT 0, down INTEGER NOT NULL DEFAULT 0, hits INTEGER NOT NULL DEFAULT 0,
		hits_day INTEGER NOT NULL DEFAULT 0, hits_week INTEGER NOT NULL DEFAULT 0, hits_month INTEGER NOT NULL DEFAULT 0,
		score REAL NOT NULL DEFAULT 0, score_num INTEGER NOT NULL DEFAULT 0, pwd TEXT NOT NULL DEFAULT '',
		pwd_url TEXT NOT NULL DEFAULT '', title TEXT, note TEXT, content TEXT,
		created_at DATETIME, updated_at DATETIME, recycled_at DATETIME
	)`,
	"art_i18n": `CREATE TABLE art_i18n (
		art_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '',
		blurb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', title TEXT, note TEXT, content TEXT,
		tag TEXT NOT NULL DEFAULT '', class TEXT NOT NULL DEFAULT '', PRIMARY KEY (art_id, lang)
	)`,
	"type": `CREATE TABLE type (
		id INTEGER PRIMARY KEY AUTOINCREMENT, pid INTEGER NOT NULL DEFAULT 0, mid INTEGER NOT NULL DEFAULT 0,
		en TEXT NOT NULL DEFAULT '', name TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0,
		sort INTEGER NOT NULL DEFAULT 0
	)`,
	"type_i18n": `CREATE TABLE type_i18n (
		type_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', PRIMARY KEY (type_id, lang)
	)`,
	"content_tag":   `CREATE TABLE content_tag (mid INTEGER NOT NULL, rid INTEGER NOT NULL, tag_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, tag_id))`,
	"tag":           `CREATE TABLE tag (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '')`,
	"content_class": `CREATE TABLE content_class (mid INTEGER NOT NULL, rid INTEGER NOT NULL, class_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, class_id))`,
	"class":         `CREATE TABLE class (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', mid INTEGER NOT NULL DEFAULT 0)`,
}

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "artpage.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for name, ddl := range testTables {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}
	return db
}

func newService(t *testing.T, db *gorm.DB) *Service {
	t.Helper()
	return New(db, urlrule.New(urlrule.DefaultConfig(), nil), Config{
		SiteName:     "测试站",
		DefaultLang:  "zh-Hans",
		EnabledLangs: []string{"zh-Hans", "en"},
	})
}

func seedArt(t *testing.T, db *gorm.DB, id uint32, name, author string, typeID uint16, status int, title, content string, points uint16, pwd string) {
	t.Helper()
	if err := db.Exec(`INSERT INTO art (id, type_id, name, sub, en, status, letter, author, pic, pic_thumb, blurb, remarks, level, hits, hits_week, points, pwd, pwd_url, title, note, content, updated_at)
		VALUES (?, ?, ?, 'sub', ?, ?, 'A', ?, '/p', '/t', 'blurb', 'rem', 1, 10, 5, ?, ?, '', ?, 'note', ?, ?)`,
		id, typeID, name, "en-"+name, status, author, points, pwd, title, content, time.Now()).Error; err != nil {
		t.Fatalf("seed art %d: %v", id, err)
	}
}

func TestListValidationFailed(t *testing.T) {
	s := newService(t, newTestDB(t))
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"bogus": {"1"}}, Guest); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("unknown key err = %v, want validation_failed", err)
	}
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"page": {"0"}}, Guest); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("page=0 err = %v, want validation_failed", err)
	}
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"type_id": {"0"}}, Guest); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("type_id=0 err = %v, want validation_failed", err)
	}
}

func TestListFilterSortPaginate(t *testing.T) {
	db := newTestDB(t)
	for i := 1; i <= 5; i++ {
		tid := uint16(1)
		if i%2 == 0 {
			tid = 2
		}
		seedArt(t, db, uint32(i), "文章"+string(rune('0'+i)), "作者", tid, 1, "t", "c", 0, "")
	}
	s := newService(t, db).WithAccessPolicy(allowPolicy{allowList: true})

	res, err := s.List(context.Background(), "zh-Hans", map[string][]string{
		"type_id": {"2"}, "order": {"id"}, "sort": {"asc"}, "per_page": {"1"}, "page": {"2"},
	}, Guest)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if res.Total != 2 || res.Page != 2 || res.PerPage != 1 || len(res.Items) != 1 || res.Items[0].ID != 4 {
		t.Fatalf("result = %+v, want total=2 page=2 item id=4", res)
	}
	if res.Items[0].URL != "/art/4.html" {
		t.Fatalf("url = %q, want /art/4.html", res.Items[0].URL)
	}
}

func TestListI18nOverlay(t *testing.T) {
	db := newTestDB(t)
	seedArt(t, db, 1, "文章一", "作者", 1, 1, "t", "c", 0, "")
	if err := db.Exec(`INSERT INTO art_i18n (art_id, lang, name, sub, blurb) VALUES (1, 'en', 'Article One', 'Sub EN', 'Blurb EN')`).Error; err != nil {
		t.Fatalf("seed i18n: %v", err)
	}
	s := newService(t, db)
	res, err := s.List(context.Background(), "en", map[string][]string{"per_page": {"10"}}, Guest)
	if err != nil {
		t.Fatalf("list en: %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].Name != "Article One" || res.Items[0].Sub != "Sub EN" {
		t.Fatalf("en items = %+v, want translated name/sub", res.Items)
	}
}

func TestListTypeIDForbidden(t *testing.T) {
	db := newTestDB(t)
	seedArt(t, db, 1, "文章一", "作者", 1, 1, "t", "c", 0, "")
	s := newService(t, db).WithAccessPolicy(allowPolicy{allowList: false})
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"type_id": {"1"}}, Guest); !errors.Is(err, ErrForbidden) {
		t.Fatalf("err = %v, want forbidden", err)
	}
	// nil policy + explicit type_id -> dependency_unavailable (fail closed).
	s = newService(t, db)
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"type_id": {"1"}}, Guest); !errors.Is(err, ErrDependencyUnavailable) {
		t.Fatalf("nil policy err = %v, want dependency_unavailable", err)
	}
}

func TestDetail(t *testing.T) {
	db := newTestDB(t)
	seedArt(t, db, 1, "文章一", "作者", 1, 1, "标题1$$$标题2", "正文1$$$正文2", 0, "")
	seedArt(t, db, 2, "文章二", "作者", 1, 1, "t", "c", 0, "")
	// tags/classes
	if err := db.Exec(`INSERT INTO tag (id, name) VALUES (1, '标签甲')`).Error; err != nil {
		t.Fatalf("seed tag: %v", err)
	}
	if err := db.Exec(`INSERT INTO content_tag (mid, rid, tag_id) VALUES (2, 1, 1)`).Error; err != nil {
		t.Fatalf("seed content_tag: %v", err)
	}
	if err := db.Exec(`INSERT INTO class (id, name, mid) VALUES (1, '分类甲', 2)`).Error; err != nil {
		t.Fatalf("seed class: %v", err)
	}
	if err := db.Exec(`INSERT INTO content_class (mid, rid, class_id, sort) VALUES (2, 1, 1, 0)`).Error; err != nil {
		t.Fatalf("seed content_class: %v", err)
	}
	// type
	if err := db.Exec(`INSERT INTO type (id, pid, mid, en, name, status, sort) VALUES (1, 0, 2, 'news', '资讯', 1, 0)`).Error; err != nil {
		t.Fatalf("seed type: %v", err)
	}

	s := newService(t, db)
	data, err := s.Detail(context.Background(), "zh-Hans", "1", Guest)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if data.Art == nil || data.Art.Name != "文章一" || data.Art.URL != "/art/1.html" || data.Art.PageCount != 2 {
		t.Fatalf("art = %+v", data.Art)
	}
	if len(data.Art.Tags) != 1 || data.Art.Tags[0] != "标签甲" || len(data.Art.Classes) != 1 || data.Art.Classes[0] != "分类甲" {
		t.Fatalf("tags/classes = %v/%v", data.Art.Tags, data.Art.Classes)
	}
	if data.Type == nil || data.Type.Name != "资讯" {
		t.Fatalf("type = %+v", data.Type)
	}
	// prev/next: id=1 -> next=2 (same type_id).
	if data.PrevNext == nil || data.PrevNext.Next == nil || data.PrevNext.Next.ID != 2 || data.PrevNext.Next.Name != "文章二" {
		t.Fatalf("prevnext = %+v", data.PrevNext)
	}
}

func TestDetailPasswordPending(t *testing.T) {
	db := newTestDB(t)
	seedArt(t, db, 1, "文章一", "作者", 1, 1, "t", "c", 0, "secret")
	s := newService(t, db) // no password unlock wired -> locked
	data, err := s.Detail(context.Background(), "zh-Hans", "1", Guest)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if data.Password == nil || !data.Password.Pending || data.Password.Text != "secret" {
		t.Fatalf("password = %+v, want pending with text", data.Password)
	}
	if data.Art == nil || !data.Art.AccessRestricted {
		t.Fatalf("access_restricted = %v, want true", data.Art.AccessRestricted)
	}
}

func TestRead(t *testing.T) {
	db := newTestDB(t)
	seedArt(t, db, 1, "文章一", "作者", 1, 1, "标题1$$$标题2", "正文1$$$正文2", 0, "")
	s := newService(t, db).WithAccessPolicy(allowPolicy{allowRead: true})

	data, err := s.Read(context.Background(), "zh-Hans", "1", 1, Guest)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if data.ReadPage == nil || data.ReadPage.Page != 1 || data.ReadPage.PageCount != 2 || data.ReadPage.Content != "正文1" || data.ReadPage.Restricted {
		t.Fatalf("read_page = %+v", data.ReadPage)
	}
	if data.ReadPage.Prev != nil || data.ReadPage.Next == nil || *data.ReadPage.Next != 2 {
		t.Fatalf("prev/next = %v/%v, want nil/2", data.ReadPage.Prev, data.ReadPage.Next)
	}
	if data.Param == nil || data.Param.ID != 1 || data.Param.Page != 1 {
		t.Fatalf("param = %+v", data.Param)
	}
	// Out-of-range page -> not_found.
	if _, err := s.Read(context.Background(), "zh-Hans", "1", 9, Guest); !errors.Is(err, ErrNotFound) {
		t.Fatalf("out-of-range err = %v, want not_found", err)
	}
}

func TestReadRestricted(t *testing.T) {
	db := newTestDB(t)
	seedArt(t, db, 1, "文章一", "作者", 1, 1, "标题1$$$标题2", "正文1$$$正文2", 100, "") // points locked
	s := newService(t, db).WithAccessPolicy(allowPolicy{allowRead: true})   // not exempt, no purchase -> restricted
	data, err := s.Read(context.Background(), "zh-Hans", "1", 1, Guest)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !data.ReadPage.Restricted || data.ReadPage.Content != "" || data.ReadPage.Note != "" {
		t.Fatalf("restricted read_page = %+v, want restricted + blanked content/note", data.ReadPage)
	}
	if data.ReadPage.Title != "标题1" {
		t.Fatalf("title = %q, want 标题1 (title preserved)", data.ReadPage.Title)
	}
}

func TestReadFailClosedNoPolicy(t *testing.T) {
	db := newTestDB(t)
	seedArt(t, db, 1, "文章一", "作者", 1, 1, "t", "c", 0, "")
	s := newService(t, db) // no policy
	if _, err := s.Read(context.Background(), "zh-Hans", "1", 1, Guest); !errors.Is(err, ErrDependencyUnavailable) {
		t.Fatalf("nil policy err = %v, want dependency_unavailable", err)
	}
}

// --- test doubles ---

type allowPolicy struct {
	allowList bool
	allowRead bool
	exempt    bool
	hidden    []int32
}

func (p allowPolicy) AllowList(context.Context, Identity, int32) (bool, error) {
	return p.allowList, nil
}
func (p allowPolicy) AllowRead(context.Context, Identity, int32) (bool, error) {
	return p.allowRead, nil
}
func (p allowPolicy) IsPointsExempt(context.Context, Identity) (bool, error)   { return p.exempt, nil }
func (p allowPolicy) HiddenTypeIDs(context.Context, Identity) ([]int32, error) { return p.hidden, nil }
