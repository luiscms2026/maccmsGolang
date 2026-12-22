package plotpage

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
	"vod": `CREATE TABLE vod (
		id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '',
		sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0,
		pic TEXT NOT NULL DEFAULT '', pic_thumb TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '',
		area TEXT NOT NULL DEFAULT '', year INTEGER NOT NULL DEFAULT 0, hits INTEGER NOT NULL DEFAULT 0,
		has_plot INTEGER NOT NULL DEFAULT 0, updated_at DATETIME, recycled_at DATETIME
	)`,
	"vod_i18n":  `CREATE TABLE vod_i18n (vod_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', blurb TEXT NOT NULL DEFAULT '', PRIMARY KEY (vod_id, lang))`,
	"vod_plot":  `CREATE TABLE vod_plot (id INTEGER PRIMARY KEY AUTOINCREMENT, vod_id INTEGER NOT NULL, nid INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', detail TEXT)`,
	"type":      `CREATE TABLE type (id INTEGER PRIMARY KEY AUTOINCREMENT, en TEXT NOT NULL DEFAULT '', name TEXT NOT NULL DEFAULT '')`,
	"type_i18n": `CREATE TABLE type_i18n (type_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', PRIMARY KEY (type_id, lang))`,
}

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "plotpage.db") + "?_txlock=immediate"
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

func TestListHasPlot(t *testing.T) {
	db := newTestDB(t)
	if err := db.Exec(`INSERT INTO vod (id, type_id, name, en, status, has_plot, updated_at) VALUES (1, 1, '影片甲', 'a', 1, 1, ?), (2, 1, '影片乙', 'b', 1, 0, ?)`, time.Now(), time.Now()).Error; err != nil {
		t.Fatalf("seed vod: %v", err)
	}
	s := New(db, urlrule.New(urlrule.DefaultConfig(), nil), Config{DefaultLang: "zh-Hans", EnabledLangs: []string{"zh-Hans"}})
	data, err := s.List(context.Background(), "zh-Hans", 1, 30, "", Guest)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if data.Pagination.Total != 1 || len(data.Items) != 1 || data.Items[0].ID != 1 {
		t.Fatalf("items = %+v, want only has_plot vod 1", data.Items)
	}
	if data.Items[0].URL != "/vod/1.html" {
		t.Fatalf("url = %q, want /vod/1.html", data.Items[0].URL)
	}
}

func TestDetailPlots(t *testing.T) {
	db := newTestDB(t)
	if err := db.Exec(`INSERT INTO type (id, en, name) VALUES (1, 'tv', '电视剧')`).Error; err != nil {
		t.Fatalf("seed type: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod (id, type_id, name, en, status, has_plot, updated_at) VALUES (1, 1, '影片甲', 'a', 1, 1, ?)`, time.Now()).Error; err != nil {
		t.Fatalf("seed vod: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod_plot (vod_id, nid, name, detail) VALUES (1, 2, '第2集', '剧情2'), (1, 1, '第1集', '剧情1')`).Error; err != nil {
		t.Fatalf("seed plots: %v", err)
	}
	s := New(db, urlrule.New(urlrule.DefaultConfig(), nil), Config{DefaultLang: "zh-Hans", EnabledLangs: []string{"zh-Hans"}}).WithAccessPolicy(allowPolicy{})
	data, err := s.Detail(context.Background(), "zh-Hans", "1", Guest)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if data.Vod == nil || data.Vod.Name != "影片甲" || len(data.Vod.Plots) != 2 {
		t.Fatalf("vod = %+v", data.Vod)
	}
	// plots ordered by nid asc.
	if data.Vod.Plots[0].Nid != 1 || data.Vod.Plots[1].Nid != 2 {
		t.Fatalf("plots = %+v", data.Vod.Plots)
	}
	if data.Type == nil || data.Type.Name != "电视剧" {
		t.Fatalf("type = %+v", data.Type)
	}
}

func TestDetailPermissionFailClosed(t *testing.T) {
	db := newTestDB(t)
	if err := db.Exec(`INSERT INTO vod (id, type_id, name, en, status, has_plot, updated_at) VALUES (1, 1, '影片甲', 'a', 1, 1, ?)`, time.Now()).Error; err != nil {
		t.Fatalf("seed vod: %v", err)
	}
	s := New(db, urlrule.New(urlrule.DefaultConfig(), nil), Config{DefaultLang: "zh-Hans"}) // no policy
	if _, err := s.Detail(context.Background(), "zh-Hans", "1", Guest); !errors.Is(err, ErrDependencyUnavailable) {
		t.Fatalf("nil policy err = %v", err)
	}
}

type allowPolicy struct{}

func (allowPolicy) AllowDetail(context.Context, Identity, int32) (bool, error) { return true, nil }
