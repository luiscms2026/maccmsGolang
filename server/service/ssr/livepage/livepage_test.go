package livepage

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
	"live": `CREATE TABLE live (
		id INTEGER PRIMARY KEY AUTOINCREMENT, cate_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '',
		sub TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', pic TEXT NOT NULL DEFAULT '',
		status INTEGER NOT NULL DEFAULT 1, sort INTEGER NOT NULL DEFAULT 0, level INTEGER NOT NULL DEFAULT 0,
		hits INTEGER NOT NULL DEFAULT 0, hits_day INTEGER NOT NULL DEFAULT 0, hits_week INTEGER NOT NULL DEFAULT 0,
		hits_month INTEGER NOT NULL DEFAULT 0, blurb TEXT NOT NULL DEFAULT '', content TEXT,
		updated_at DATETIME
	)`,
	"live_url": `CREATE TABLE live_url (
		id INTEGER PRIMARY KEY AUTOINCREMENT, live_id INTEGER NOT NULL, sort INTEGER NOT NULL DEFAULT 0,
		quality TEXT NOT NULL DEFAULT '', protocol TEXT NOT NULL DEFAULT 'hls', url TEXT NOT NULL DEFAULT ''
	)`,
	"live_category": `CREATE TABLE live_category (
		id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '',
		pic TEXT NOT NULL DEFAULT '', sort INTEGER NOT NULL DEFAULT 0, status INTEGER NOT NULL DEFAULT 1
	)`,
}

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "livepage.db") + "?_txlock=immediate"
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
	return New(db, urlrule.New(urlrule.DefaultConfig(), nil))
}

func TestListCateOrderAndPaginate(t *testing.T) {
	db := newTestDB(t)
	// cate 1: sort values 3,1,2 -> sort DESC,id ASC => sort3(id1), sort2(id3), sort1(id2).
	for _, r := range []struct {
		id, cate, sort uint32
	}{{1, 1, 3}, {2, 1, 1}, {3, 1, 2}, {4, 2, 0}} {
		if err := db.Exec(`INSERT INTO live (id, cate_id, name, en, status, sort, updated_at) VALUES (?, ?, '频道', 'en', 1, ?, ?)`,
			r.id, r.cate, r.sort, time.Now()).Error; err != nil {
			t.Fatalf("seed live: %v", err)
		}
	}
	s := newService(t, db)

	cate := int32(1)
	res, err := s.List(context.Background(), &cate, 1, 10)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if res.Total != 3 || len(res.Items) != 3 || res.Items[0].ID != 1 || res.Items[1].ID != 3 || res.Items[2].ID != 2 {
		t.Fatalf("cate items = %+v, want ids [1,3,2]", res.Items)
	}
	if res.Items[0].URL != "/live/1.html" {
		t.Fatalf("url = %q, want /live/1.html", res.Items[0].URL)
	}

	// No cate -> updated_at DESC, id DESC (all 4).
	res, err = s.List(context.Background(), nil, 1, 10)
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	if res.Total != 4 {
		t.Fatalf("all total = %d, want 4", res.Total)
	}
}

func TestDetail(t *testing.T) {
	db := newTestDB(t)
	if err := db.Exec(`INSERT INTO live (id, cate_id, name, en, status, blurb, content, updated_at) VALUES (1, 1, '频道一', 'en', 1, 'blurb', 'content', ?)`, time.Now()).Error; err != nil {
		t.Fatalf("seed live: %v", err)
	}
	if err := db.Exec(`INSERT INTO live_url (live_id, sort, quality, protocol, url) VALUES (1, 1, '高清', 'hls', 'http://x/1'), (1, 0, '标清', 'hls', 'http://x/0')`).Error; err != nil {
		t.Fatalf("seed live_url: %v", err)
	}
	s := newService(t, db)
	card, err := s.Detail(context.Background(), "1")
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if card.Name != "频道一" || card.Content != "content" || card.URL != "/live/1.html" {
		t.Fatalf("card = %+v", card)
	}
	// urls ordered by sort ASC -> [0, 1].
	if len(card.Urls) != 2 || card.Urls[0].Sort != 0 || card.Urls[0].Quality != "标清" || card.Urls[1].Sort != 1 {
		t.Fatalf("urls = %+v", card.Urls)
	}
}

func TestCategories(t *testing.T) {
	db := newTestDB(t)
	if err := db.Exec(`INSERT INTO live_category (id, name, en, status, sort) VALUES (1, '分类甲', 'a', 1, 0), (2, '分类乙', 'b', 0, 1)`).Error; err != nil {
		t.Fatalf("seed category: %v", err)
	}
	s := newService(t, db)
	cats, err := s.Categories(context.Background())
	if err != nil {
		t.Fatalf("categories: %v", err)
	}
	if len(cats) != 1 || cats[0].ID != 1 || cats[0].Name != "分类甲" {
		t.Fatalf("categories = %+v, want only enabled 分类甲", cats)
	}
}

func TestDetailNotFound(t *testing.T) {
	s := newService(t, newTestDB(t))
	if _, err := s.Detail(context.Background(), "999"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want not_found", err)
	}
}
