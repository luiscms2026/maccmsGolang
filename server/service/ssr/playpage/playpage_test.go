package playpage

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestPlayAndDown(t *testing.T) {
	db := newDB(t)
	if err := db.Exec(`INSERT INTO vod (id, type_id, name, en, status) VALUES (1, 1, '影片甲', 'a', 1)`).Error; err != nil {
		t.Fatalf("seed vod: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod_play_source (vod_id, sid, flag, server, episode_num) VALUES (1, 0, '线路一', 's1', 1)`).Error; err != nil {
		t.Fatalf("seed play source: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod_play_url (vod_id, sid, nid, name, url) VALUES (1, 0, 1, '第1集', 'http://x/1')`).Error; err != nil {
		t.Fatalf("seed play url: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod_down_source (vod_id, sid, flag, server, episode_num) VALUES (1, 0, '下载线路', 'd1', 1)`).Error; err != nil {
		t.Fatalf("seed down source: %v", err)
	}
	if err := db.Exec(`INSERT INTO vod_down_url (vod_id, sid, nid, name, url) VALUES (1, 0, 1, '第1集', 'http://d/1')`).Error; err != nil {
		t.Fatalf("seed down url: %v", err)
	}
	s := New(db, Config{DefaultLang: "zh-Hans"}).WithAccessPolicy(allowPolicy{})

	play, err := s.Play(context.Background(), "zh-Hans", "1", 0, 1, Guest)
	if err != nil || play.Page == nil || play.Page.URL != "http://x/1" || len(play.Sources) != 1 {
		t.Fatalf("play = %+v, %v", play, err)
	}
	down, err := s.Down(context.Background(), "zh-Hans", "1", 0, 1, Guest)
	if err != nil || down.Page == nil || down.Page.URL != "http://d/1" {
		t.Fatalf("down = %+v, %v", down, err)
	}
	if _, err := s.Play(context.Background(), "zh-Hans", "1", 9, 9, Guest); !errors.Is(err, ErrNotFound) {
		t.Fatalf("invalid play err = %v", err)
	}
}

func TestFailClosed(t *testing.T) {
	db := newDB(t)
	if err := db.Exec(`INSERT INTO vod (id, type_id, name, en, status) VALUES (1, 1, '影片甲', 'a', 1)`).Error; err != nil {
		t.Fatalf("seed vod: %v", err)
	}
	s := New(db, Config{DefaultLang: "zh-Hans"}) // no policy
	if _, err := s.Play(context.Background(), "zh-Hans", "1", 0, 1, Guest); !errors.Is(err, ErrDependencyUnavailable) {
		t.Fatalf("nil policy err = %v", err)
	}
}

type allowPolicy struct{}

func (allowPolicy) AllowPlay(context.Context, Identity, int32) (bool, error) { return true, nil }
func (allowPolicy) AllowDown(context.Context, Identity, int32) (bool, error) { return true, nil }

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "play.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	for name, ddl := range map[string]string{
		"vod":             `CREATE TABLE vod (id INTEGER PRIMARY KEY AUTOINCREMENT, type_id INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, recycled_at DATETIME)`,
		"vod_play_source": `CREATE TABLE vod_play_source (id INTEGER PRIMARY KEY AUTOINCREMENT, vod_id INTEGER NOT NULL, sid INTEGER NOT NULL DEFAULT 0, flag TEXT NOT NULL DEFAULT '', server TEXT NOT NULL DEFAULT '', note TEXT NOT NULL DEFAULT '', episode_num INTEGER NOT NULL DEFAULT 0)`,
		"vod_play_url":    `CREATE TABLE vod_play_url (id INTEGER PRIMARY KEY AUTOINCREMENT, vod_id INTEGER NOT NULL, sid INTEGER NOT NULL DEFAULT 0, nid INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', url TEXT NOT NULL DEFAULT '')`,
		"vod_down_source": `CREATE TABLE vod_down_source (id INTEGER PRIMARY KEY AUTOINCREMENT, vod_id INTEGER NOT NULL, sid INTEGER NOT NULL DEFAULT 0, flag TEXT NOT NULL DEFAULT '', server TEXT NOT NULL DEFAULT '', note TEXT NOT NULL DEFAULT '', episode_num INTEGER NOT NULL DEFAULT 0)`,
		"vod_down_url":    `CREATE TABLE vod_down_url (id INTEGER PRIMARY KEY AUTOINCREMENT, vod_id INTEGER NOT NULL, sid INTEGER NOT NULL DEFAULT 0, nid INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '', url TEXT NOT NULL DEFAULT '')`,
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}
	return db
}
