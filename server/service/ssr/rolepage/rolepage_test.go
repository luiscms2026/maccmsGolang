package rolepage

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
	"role": `CREATE TABLE role (
		id INTEGER PRIMARY KEY AUTOINCREMENT, vod_id INTEGER NOT NULL DEFAULT 0, actor_id INTEGER NOT NULL DEFAULT 0,
		actor_name TEXT NOT NULL DEFAULT '', name TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '',
		status INTEGER NOT NULL DEFAULT 0, letter TEXT NOT NULL DEFAULT '', color TEXT NOT NULL DEFAULT '',
		remarks TEXT NOT NULL DEFAULT '', pic TEXT NOT NULL DEFAULT '', sort INTEGER NOT NULL DEFAULT 0,
		level INTEGER NOT NULL DEFAULT 0, hits INTEGER NOT NULL DEFAULT 0, hits_day INTEGER NOT NULL DEFAULT 0,
		hits_week INTEGER NOT NULL DEFAULT 0, hits_month INTEGER NOT NULL DEFAULT 0, score REAL NOT NULL DEFAULT 0,
		score_num INTEGER NOT NULL DEFAULT 0, up INTEGER NOT NULL DEFAULT 0, down INTEGER NOT NULL DEFAULT 0,
		jump_url TEXT NOT NULL DEFAULT '', content TEXT, created_at DATETIME, updated_at DATETIME, recycled_at DATETIME
	)`,
	"role_i18n": `CREATE TABLE role_i18n (
		role_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '',
		content TEXT, PRIMARY KEY (role_id, lang)
	)`,
	"vod": `CREATE TABLE vod (
		id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '',
		en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, pic TEXT NOT NULL DEFAULT '',
		pic_thumb TEXT NOT NULL DEFAULT '', recycled_at DATETIME
	)`,
	"vod_i18n": `CREATE TABLE vod_i18n (
		vod_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', PRIMARY KEY (vod_id, lang)
	)`,
	"type": `CREATE TABLE type (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '')`,
}

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "rolepage.db") + "?_txlock=immediate"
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

func seedRole(t *testing.T, db *gorm.DB, id uint32, name string, vodID uint32, letter string, status int) {
	t.Helper()
	if err := db.Exec(`INSERT INTO role (id, vod_id, actor_id, actor_name, name, en, status, letter, color, remarks, pic, sort, hits, updated_at)
		VALUES (?, ?, 0, '', ?, ?, ?, ?, '', '备注', '/rp', 1, 5, ?)`,
		id, vodID, name, "en-"+name, status, letter, time.Now()).Error; err != nil {
		t.Fatalf("seed role %d: %v", id, err)
	}
}

func TestListValidationFailed(t *testing.T) {
	s := newService(t, newTestDB(t))
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"bogus": {"1"}}, ""); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("unknown key err = %v, want validation_failed", err)
	}
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"page": {"0"}}, ""); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("page=0 err = %v, want validation_failed", err)
	}
}

func TestListFilterSortPaginate(t *testing.T) {
	db := newTestDB(t)
	for i := 1; i <= 5; i++ {
		vod := uint32(1)
		if i%2 == 0 {
			vod = 2
		}
		seedRole(t, db, uint32(i), "角色"+string(rune('0'+i)), vod, "A", 1)
	}
	s := newService(t, db).WithShowGate(allowGate{})

	data, err := s.List(context.Background(), "zh-Hans", map[string][]string{
		"vod_id": {"2"}, "by": {"id"}, "order": {"asc"}, "per_page": {"1"}, "page": {"2"},
	}, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if data.Pagination.Total != 2 || data.Pagination.Page != 2 || len(data.Items) != 1 || data.Items[0].ID != 4 {
		t.Fatalf("pagination/items = %+v / %+v", data.Pagination, data.Items)
	}
	if data.Items[0].URL != "/role/4.html" {
		t.Fatalf("url = %q, want /role/4.html", data.Items[0].URL)
	}
}

func TestListI18nOverlay(t *testing.T) {
	db := newTestDB(t)
	seedRole(t, db, 1, "角色一", 1, "A", 1)
	if err := db.Exec(`INSERT INTO role_i18n (role_id, lang, name, remarks) VALUES (1, 'en', 'Role One', 'RM EN')`).Error; err != nil {
		t.Fatalf("seed i18n: %v", err)
	}
	s := newService(t, db)
	data, err := s.List(context.Background(), "en", map[string][]string{"per_page": {"10"}}, "")
	if err != nil {
		t.Fatalf("list en: %v", err)
	}
	if len(data.Items) != 1 || data.Items[0].Name != "Role One" || data.Items[0].Remarks != "RM EN" {
		t.Fatalf("en items = %+v", data.Items)
	}
	if len(data.Alternates) != 2 || data.Alternates[0].Href != "/role" || data.Alternates[1].Href != "/en/role" {
		t.Fatalf("alternates = %+v", data.Alternates)
	}
}

func TestListShowGateFailClosed(t *testing.T) {
	s := newService(t, newTestDB(t)) // no show gate
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"vod_id": {"1"}}, ""); !errors.Is(err, ErrDependencyUnavailable) {
		t.Fatalf("filtered list err = %v, want dependency_unavailable", err)
	}
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"page": {"1"}}, ""); err != nil {
		t.Fatalf("plain list err = %v, want nil", err)
	}
}

func TestDetail(t *testing.T) {
	db := newTestDB(t)
	seedRole(t, db, 1, "角色一", 10, "A", 1)
	seedRole(t, db, 2, "角色二", 10, "B", 1)
	// vod + type
	if err := db.Exec(`INSERT INTO type (id, name) VALUES (5, '电影')`).Error; err != nil {
		t.Fatalf("seed type: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod (id, type_id, name, en, status, pic, pic_thumb) VALUES (10, 5, '影片甲', 'v10', 1, '/p', '/t')`).Error; err != nil {
		t.Fatalf("seed vod: %v", err)
	}
	if err := db.Exec(`INSERT INTO role_i18n (role_id, lang, name, remarks) VALUES (1, 'en', 'Role One', 'RM EN')`).Error; err != nil {
		t.Fatalf("seed role i18n: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod_i18n (vod_id, lang, name) VALUES (10, 'en', 'Film A')`).Error; err != nil {
		t.Fatalf("seed vod i18n: %v", err)
	}

	s := newService(t, db)
	data, err := s.Detail(context.Background(), "zh-Hans", "1")
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if data.Role == nil || data.Role.Name != "角色一" || data.Role.URL != "/role/1.html" {
		t.Fatalf("role = %+v", data.Role)
	}
	if data.Vod == nil || data.Vod.ID != 10 || data.Vod.Name != "影片甲" || data.Vod.TypeName != "电影" || data.Vod.URL != "/vod/10.html" {
		t.Fatalf("vod = %+v", data.Vod)
	}
	if len(data.RelatedRoles) != 2 {
		t.Fatalf("related_roles = %+v, want 2 (same film)", data.RelatedRoles)
	}
	if len(data.Alternates) != 2 || data.Alternates[0].Href != "/role/1.html" || data.Alternates[1].Href != "/en/role/1.html" {
		t.Fatalf("alternates = %+v", data.Alternates)
	}

	// en detail overlays role name + vod name.
	dataEn, err := s.Detail(context.Background(), "en", "1")
	if err != nil {
		t.Fatalf("detail en: %v", err)
	}
	if dataEn.Role.Name != "Role One" || dataEn.Vod.Name != "Film A" {
		t.Fatalf("en role/vod = %+v / %+v", dataEn.Role, dataEn.Vod)
	}
}

func TestDetailNotFound(t *testing.T) {
	s := newService(t, newTestDB(t))
	if _, err := s.Detail(context.Background(), "zh-Hans", "999"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want not_found", err)
	}
}

type allowGate struct{}

func (allowGate) CheckShow(context.Context, string) error { return nil }
