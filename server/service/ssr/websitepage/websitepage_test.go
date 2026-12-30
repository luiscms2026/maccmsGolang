package websitepage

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
	"website": `CREATE TABLE website (
		id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, type_id_1 INTEGER NOT NULL DEFAULT 0,
		name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0,
		letter TEXT NOT NULL DEFAULT '', color TEXT NOT NULL DEFAULT '', jump_url TEXT NOT NULL DEFAULT '',
		pic TEXT NOT NULL DEFAULT '', pic_screenshot TEXT, logo TEXT NOT NULL DEFAULT '', area TEXT NOT NULL DEFAULT '',
		lang TEXT NOT NULL DEFAULT '', level INTEGER NOT NULL DEFAULT 0, hits INTEGER NOT NULL DEFAULT 0,
		hits_day INTEGER NOT NULL DEFAULT 0, hits_week INTEGER NOT NULL DEFAULT 0, hits_month INTEGER NOT NULL DEFAULT 0,
		score REAL NOT NULL DEFAULT 0, score_num INTEGER NOT NULL DEFAULT 0, up INTEGER NOT NULL DEFAULT 0,
		down INTEGER NOT NULL DEFAULT 0, remarks TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '',
		content TEXT, created_at DATETIME, updated_at DATETIME, recycled_at DATETIME
	)`,
	"website_i18n": `CREATE TABLE website_i18n (
		website_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '',
		blurb TEXT NOT NULL DEFAULT '', content TEXT, area TEXT NOT NULL DEFAULT '', language TEXT NOT NULL DEFAULT '',
		tag TEXT NOT NULL DEFAULT '', class TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (website_id, lang)
	)`,
	"content_tag":   `CREATE TABLE content_tag (mid INTEGER NOT NULL, rid INTEGER NOT NULL, tag_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, tag_id))`,
	"tag":           `CREATE TABLE tag (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '')`,
	"content_class": `CREATE TABLE content_class (mid INTEGER NOT NULL, rid INTEGER NOT NULL, class_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, class_id))`,
	"class":         `CREATE TABLE class (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', mid INTEGER NOT NULL DEFAULT 0)`,
}

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "websitepage.db") + "?_txlock=immediate"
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

func seedWebsite(t *testing.T, db *gorm.DB, id uint32, name string, typeID uint16, status int) {
	t.Helper()
	if err := db.Exec(`INSERT INTO website (id, type_id, name, sub, en, status, letter, pic, area, lang, hits, updated_at)
		VALUES (?, ?, ?, 'sub', ?, ?, 'A', '/p', '中国内地', 'zh', 5, ?)`,
		id, typeID, name, "en-"+name, status, time.Now()).Error; err != nil {
		t.Fatalf("seed website %d: %v", id, err)
	}
}

func TestListValidationFailed(t *testing.T) {
	s := newService(t, newTestDB(t))
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"bogus": {"1"}}, ""); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("unknown key err = %v", err)
	}
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"page": {"0"}}, ""); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("page=0 err = %v", err)
	}
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"type_id": {"0"}}, ""); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("type_id=0 err = %v", err)
	}
}

func TestListFilterSortPaginate(t *testing.T) {
	db := newTestDB(t)
	for i := 1; i <= 5; i++ {
		tid := uint16(1)
		if i%2 == 0 {
			tid = 2
		}
		seedWebsite(t, db, uint32(i), "网站"+string(rune('0'+i)), tid, 1)
	}
	s := newService(t, db).WithShowGate(allowGate{})

	data, err := s.List(context.Background(), "zh-Hans", map[string][]string{
		"type_id": {"2"}, "order": {"id"}, "sort": {"asc"}, "per_page": {"1"}, "page": {"2"},
	}, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if data.Pagination.Total != 2 || data.Pagination.Page != 2 || len(data.Items) != 1 || data.Items[0].ID != 4 {
		t.Fatalf("pagination/items = %+v / %+v", data.Pagination, data.Items)
	}
	if data.Items[0].URL != "/website/4.html" {
		t.Fatalf("url = %q, want /website/4.html", data.Items[0].URL)
	}
}

func TestListI18nOverlay(t *testing.T) {
	db := newTestDB(t)
	seedWebsite(t, db, 1, "网站一", 1, 1)
	if err := db.Exec(`INSERT INTO website_i18n (website_id, lang, name, sub) VALUES (1, 'en', 'Site One', 'Sub EN')`).Error; err != nil {
		t.Fatalf("seed i18n: %v", err)
	}
	s := newService(t, db)
	data, err := s.List(context.Background(), "en", map[string][]string{"per_page": {"10"}}, "")
	if err != nil {
		t.Fatalf("list en: %v", err)
	}
	if len(data.Items) != 1 || data.Items[0].Name != "Site One" || data.Items[0].Sub != "Sub EN" {
		t.Fatalf("en items = %+v", data.Items)
	}
}

func TestListShowGateFailClosed(t *testing.T) {
	s := newService(t, newTestDB(t)) // no show gate
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"type_id": {"1"}}, ""); !errors.Is(err, ErrDependencyUnavailable) {
		t.Fatalf("filtered list err = %v, want dependency_unavailable", err)
	}
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"page": {"1"}}, ""); err != nil {
		t.Fatalf("plain list err = %v, want nil", err)
	}
}

func TestDetail(t *testing.T) {
	db := newTestDB(t)
	seedWebsite(t, db, 1, "网站一", 1, 1)
	// tags/classes
	if err := db.Exec(`INSERT INTO tag (id, name) VALUES (1, '标签甲')`).Error; err != nil {
		t.Fatalf("seed tag: %v", err)
	}
	if err := db.Exec(`INSERT INTO content_tag (mid, rid, tag_id, sort) VALUES (11, 1, 1, 0)`).Error; err != nil {
		t.Fatalf("seed content_tag: %v", err)
	}
	if err := db.Exec(`INSERT INTO class (id, name, mid) VALUES (1, '分类甲', 11)`).Error; err != nil {
		t.Fatalf("seed class: %v", err)
	}
	if err := db.Exec(`INSERT INTO content_class (mid, rid, class_id, sort) VALUES (11, 1, 1, 0)`).Error; err != nil {
		t.Fatalf("seed content_class: %v", err)
	}

	s := newService(t, db).WithAccessPolicy(allowPolicy{allowDetail: true})
	data, err := s.Detail(context.Background(), "zh-Hans", "1", Guest)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if data.Website == nil || data.Website.Name != "网站一" || data.Website.URL != "/website/1.html" {
		t.Fatalf("website = %+v", data.Website)
	}
	if len(data.Website.Tags) != 1 || data.Website.Tags[0] != "标签甲" || len(data.Website.Classes) != 1 || data.Website.Classes[0] != "分类甲" {
		t.Fatalf("tags/classes = %v/%v", data.Website.Tags, data.Website.Classes)
	}
}

func TestDetailPermissionFailClosed(t *testing.T) {
	db := newTestDB(t)
	seedWebsite(t, db, 1, "网站一", 1, 1)
	// nil policy -> dependency_unavailable.
	s := newService(t, db)
	if _, err := s.Detail(context.Background(), "zh-Hans", "1", Guest); !errors.Is(err, ErrDependencyUnavailable) {
		t.Fatalf("nil policy err = %v", err)
	}
	// denied -> forbidden.
	s = newService(t, db).WithAccessPolicy(allowPolicy{allowDetail: false})
	if _, err := s.Detail(context.Background(), "zh-Hans", "1", Guest); !errors.Is(err, ErrForbidden) {
		t.Fatalf("denied err = %v, want forbidden", err)
	}
}

func TestDetailNotFound(t *testing.T) {
	s := newService(t, newTestDB(t))
	if _, err := s.Detail(context.Background(), "zh-Hans", "999", Guest); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want not_found", err)
	}
}

type allowPolicy struct {
	allowDetail bool
}

func (p allowPolicy) AllowDetail(context.Context, Identity, int32) (bool, error) {
	return p.allowDetail, nil
}

type allowGate struct{}

func (allowGate) CheckShow(context.Context, string) error { return nil }
