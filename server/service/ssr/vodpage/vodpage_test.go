package vodpage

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
		id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, type_id_1 INTEGER NOT NULL DEFAULT 0,
		name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0,
		pic TEXT NOT NULL DEFAULT '', pic_thumb TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', area TEXT NOT NULL DEFAULT '',
		lang TEXT NOT NULL DEFAULT '', state TEXT NOT NULL DEFAULT '', version TEXT NOT NULL DEFAULT '', year INTEGER NOT NULL DEFAULT 0,
		score REAL NOT NULL DEFAULT 0, hits INTEGER NOT NULL DEFAULT 0, hits_day INTEGER NOT NULL DEFAULT 0,
		hits_week INTEGER NOT NULL DEFAULT 0, hits_month INTEGER NOT NULL DEFAULT 0, is_end INTEGER NOT NULL DEFAULT 0,
		blurb TEXT NOT NULL DEFAULT '', content TEXT, total INTEGER NOT NULL DEFAULT 0, serial TEXT NOT NULL DEFAULT '0',
		tv TEXT NOT NULL DEFAULT '', weekday TEXT NOT NULL DEFAULT '', duration TEXT NOT NULL DEFAULT '', pubdate TEXT NOT NULL DEFAULT '',
		jump_url TEXT NOT NULL DEFAULT '', up INTEGER NOT NULL DEFAULT 0, down INTEGER NOT NULL DEFAULT 0, score_num INTEGER NOT NULL DEFAULT 0,
		pwd TEXT NOT NULL DEFAULT '', pwd_url TEXT NOT NULL DEFAULT '', has_plot INTEGER NOT NULL DEFAULT 0,
		created_at DATETIME, updated_at DATETIME, recycled_at DATETIME
	)`,
	"vod_i18n":        `CREATE TABLE vod_i18n (vod_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', sub TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', content TEXT, blurb TEXT NOT NULL DEFAULT '', PRIMARY KEY (vod_id, lang))`,
	"vod_person":      `CREATE TABLE vod_person (id INTEGER PRIMARY KEY AUTOINCREMENT, vod_id INTEGER NOT NULL, role INTEGER NOT NULL DEFAULT 1, name TEXT NOT NULL DEFAULT '', sort INTEGER NOT NULL DEFAULT 0)`,
	"vod_plot":        `CREATE TABLE vod_plot (id INTEGER PRIMARY KEY AUTOINCREMENT, vod_id INTEGER NOT NULL, nid INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', detail TEXT)`,
	"vod_play_source": `CREATE TABLE vod_play_source (id INTEGER PRIMARY KEY AUTOINCREMENT, vod_id INTEGER NOT NULL, sid INTEGER NOT NULL DEFAULT 0, flag TEXT NOT NULL DEFAULT '', server TEXT NOT NULL DEFAULT '', note TEXT NOT NULL DEFAULT '', episode_num INTEGER NOT NULL DEFAULT 0)`,
	"vod_play_url":    `CREATE TABLE vod_play_url (id INTEGER PRIMARY KEY AUTOINCREMENT, vod_id INTEGER NOT NULL, sid INTEGER NOT NULL DEFAULT 0, nid INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', url TEXT NOT NULL DEFAULT '')`,
	"content_tag":     `CREATE TABLE content_tag (mid INTEGER NOT NULL, rid INTEGER NOT NULL, tag_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, tag_id))`,
	"tag":             `CREATE TABLE tag (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '')`,
	"content_class":   `CREATE TABLE content_class (mid INTEGER NOT NULL, rid INTEGER NOT NULL, class_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (mid, rid, class_id))`,
	"class":           `CREATE TABLE class (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', mid INTEGER NOT NULL DEFAULT 0)`,
	"type":            `CREATE TABLE type (id INTEGER PRIMARY KEY AUTOINCREMENT, en TEXT NOT NULL DEFAULT '', name TEXT NOT NULL DEFAULT '')`,
	"type_i18n":       `CREATE TABLE type_i18n (type_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', PRIMARY KEY (type_id, lang))`,
}

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "vodpage.db") + "?_txlock=immediate"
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

func seed(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.Exec(`INSERT INTO type (id, en, name) VALUES (1, 'tv', '电视剧')`).Error; err != nil {
		t.Fatalf("seed type: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod (id, type_id, name, sub, en, status, blurb, area, year, updated_at) VALUES (1, 1, '影片甲', 'sub', 'en-1', 1, 'blurb', '中国', 2020, ?)`, time.Now()).Error; err != nil {
		t.Fatalf("seed vod: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod_person (vod_id, role, name, sort) VALUES (1, 1, '张三', 0), (1, 2, '李四', 0)`).Error; err != nil {
		t.Fatalf("seed persons: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod_plot (vod_id, nid, name, detail) VALUES (1, 1, '第1集', '剧情1')`).Error; err != nil {
		t.Fatalf("seed plot: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod_play_source (vod_id, sid, flag, server, episode_num) VALUES (1, 0, '线路一', 's1', 2)`).Error; err != nil {
		t.Fatalf("seed source: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod_play_url (vod_id, sid, nid, name, url) VALUES (1, 0, 1, '第1集', 'http://x/1')`).Error; err != nil {
		t.Fatalf("seed url: %v", err)
	}
}

func TestListValidation(t *testing.T) {
	s := New(newTestDB(t), urlrule.New(urlrule.DefaultConfig(), nil), Config{DefaultLang: "zh-Hans"})
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"bogus": {"1"}}, Guest); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("unknown key err = %v", err)
	}
	if _, err := s.List(context.Background(), "zh-Hans", map[string][]string{"type_id": {"0"}}, Guest); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("type_id=0 err = %v", err)
	}
}

func TestDetail(t *testing.T) {
	db := newTestDB(t)
	seed(t, db)
	s := New(db, urlrule.New(urlrule.DefaultConfig(), nil), Config{DefaultLang: "zh-Hans", EnabledLangs: []string{"zh-Hans"}}).WithAccessPolicy(allowPolicy{})
	data, err := s.Detail(context.Background(), "zh-Hans", "1", Guest)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if data.Vod == nil || data.Vod.Name != "影片甲" || data.Vod.URL != "/vod/1.html" {
		t.Fatalf("vod = %+v", data.Vod)
	}
	if len(data.Vod.Persons.Actor) != 1 || data.Vod.Persons.Actor[0] != "张三" || len(data.Vod.Persons.Director) != 1 {
		t.Fatalf("persons = %+v", data.Vod.Persons)
	}
	if len(data.Vod.Plots) != 1 || data.Vod.Plots[0].Nid != 1 {
		t.Fatalf("plots = %+v", data.Vod.Plots)
	}
	if len(data.PlaySources) != 1 || len(data.PlaySources[0].Urls) != 1 || data.PlaySources[0].Urls[0].URL != "http://x/1" {
		t.Fatalf("play sources = %+v", data.PlaySources)
	}
	if data.Type == nil || data.Type.Name != "电视剧" {
		t.Fatalf("type = %+v", data.Type)
	}
}

func TestPlay(t *testing.T) {
	db := newTestDB(t)
	seed(t, db)
	s := New(db, urlrule.New(urlrule.DefaultConfig(), nil), Config{DefaultLang: "zh-Hans", EnabledLangs: []string{"zh-Hans"}}).WithAccessPolicy(allowPolicy{})
	data, err := s.Play(context.Background(), "zh-Hans", "1", 0, 1, Guest)
	if err != nil {
		t.Fatalf("play: %v", err)
	}
	if data.Play == nil || data.Play.URL != "http://x/1" || data.Play.Name != "第1集" {
		t.Fatalf("play = %+v", data.Play)
	}
	if _, err := s.Play(context.Background(), "zh-Hans", "1", 9, 9, Guest); !errors.Is(err, ErrNotFound) {
		t.Fatalf("invalid play err = %v", err)
	}
}

func TestDetailFailClosed(t *testing.T) {
	db := newTestDB(t)
	seed(t, db)
	s := New(db, urlrule.New(urlrule.DefaultConfig(), nil), Config{DefaultLang: "zh-Hans"}) // no policy
	if _, err := s.Detail(context.Background(), "zh-Hans", "1", Guest); !errors.Is(err, ErrDependencyUnavailable) {
		t.Fatalf("nil policy err = %v", err)
	}
}

type allowPolicy struct{}

func (allowPolicy) AllowList(context.Context, Identity, int32) (bool, error)   { return true, nil }
func (allowPolicy) AllowDetail(context.Context, Identity, int32) (bool, error) { return true, nil }
func (allowPolicy) AllowPlay(context.Context, Identity, int32) (bool, error)   { return true, nil }
func (allowPolicy) HiddenTypeIDs(context.Context, Identity) ([]int32, error)   { return nil, nil }
