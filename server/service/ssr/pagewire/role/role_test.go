package role

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/rolepage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestParseRolePath(t *testing.T) {
	cases := []struct {
		path string
		kind roleKind
		id   string
		ok   bool
	}{
		{"/role", roleKindList, "", true},
		{"/en/role", roleKindList, "", true},
		{"/role/1.html", roleKindDetail, "1", true},
		{"/en/role/42.html", roleKindDetail, "42", true},
		{"/vod/1.html", roleKindList, "", false},
	}
	for _, c := range cases {
		kind, id, ok := parseRolePath(c.path)
		if kind != c.kind || id != c.id || ok != c.ok {
			t.Errorf("parseRolePath(%q) = (%d,%q,%v), want (%d,%q,%v)", c.path, kind, id, ok, c.kind, c.id, c.ok)
		}
	}
}

func TestMapRoleError(t *testing.T) {
	cases := []struct {
		err    error
		status int
	}{
		{rolepage.ErrNotFound, http.StatusNotFound},
		{rolepage.ErrValidationFailed, http.StatusUnprocessableEntity},
		{rolepage.ErrContentListDisabled, http.StatusForbidden},
		{rolepage.ErrVerificationRequired, http.StatusForbidden},
	}
	for _, c := range cases {
		res, err := mapRoleError(c.err)
		if err != nil || res.Kind != resolve.KindReject || res.Status != c.status {
			t.Errorf("mapRoleError(%v) = (%+v,%v), want reject %d", c.err, res, err, c.status)
		}
	}
	if _, err := mapRoleError(rolepage.ErrDependencyUnavailable); err == nil {
		t.Fatalf("dependency_unavailable -> nil error, want 502/503")
	}
}

func TestResolverProjection(t *testing.T) {
	db := newRoleDB(t)
	seed(t, db)

	svc := rolepage.New(db, urlrule.New(urlrule.DefaultConfig(), nil), rolepage.Config{
		SiteName:     "测试站",
		DefaultLang:  "zh-Hans",
		EnabledLangs: []string{"zh-Hans", "en"},
	}).WithShowGate(allowGate{})

	r := New(svc, Meta{SiteName: "测试站", DefaultLang: "zh-Hans"})

	// Non-role route -> miss.
	res, err := r.Resolve(context.Background(), &resolve.Site{Template: "default"}, resolve.Route{Kind: "vod", ID: "1"}, resolve.Request{Path: "/vod/1.html"})
	if err != nil || res.Kind != resolve.KindMiss {
		t.Fatalf("non-role -> (%+v,%v), want miss", res, err)
	}

	// List.
	fr, err := r.ResolveFull(context.Background(), &resolve.Site{Template: "default"}, resolve.Request{Path: "/role"})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if fr.page.Template != "default/role_index" || fr.page.Title != "角色 - 测试站" || fr.page.Canonical != "/role" {
		t.Fatalf("list page = %+v", fr.page)
	}
	if fr.role == nil || len(fr.role.Items) == 0 {
		t.Fatalf("list role = %+v", fr.role)
	}

	// Detail.
	fr, err = r.ResolveFull(context.Background(), &resolve.Site{Template: "default"}, resolve.Request{Path: "/role/1.html"})
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if fr.page.Template != "default/role_detail" || fr.page.Title != "角色一 - 测试站" || fr.page.Canonical != "/role/1.html" {
		t.Fatalf("detail page = %+v", fr.page)
	}
	if fr.role == nil || fr.role.Role == nil || fr.role.Role.ID != 1 || fr.role.Vod == nil {
		t.Fatalf("detail role = %+v", fr.role)
	}
}

type allowGate struct{}

func (allowGate) CheckShow(context.Context, string) error { return nil }

var tables = map[string]string{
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
	"vod_i18n": `CREATE TABLE vod_i18n (vod_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', PRIMARY KEY (vod_id, lang))`,
	"type":     `CREATE TABLE type (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '')`,
}

func newRoleDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "role.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for name, ddl := range tables {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}
	return db
}

func seed(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.Exec(`INSERT INTO role (id, vod_id, actor_name, name, en, status, letter, color, remarks, pic, sort, hits, updated_at)
		VALUES (1, 10, '', '角色一', 'en-1', 1, 'A', '', '备注', '/rp', 1, 5, ?)`, time.Now()).Error; err != nil {
		t.Fatalf("seed role: %v", err)
	}
	if err := db.Exec(`INSERT INTO type (id, name) VALUES (5, '电影')`).Error; err != nil {
		t.Fatalf("seed type: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod (id, type_id, name, en, status, pic, pic_thumb) VALUES (10, 5, '影片甲', 'v10', 1, '/p', '/t')`).Error; err != nil {
		t.Fatalf("seed vod: %v", err)
	}
}
