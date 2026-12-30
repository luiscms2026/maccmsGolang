package usergrouppage

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestGroups(t *testing.T) {
	db := newDB(t)
	if err := db.Exec(`INSERT INTO user_group (id, name, status, type_rules, popedom, points_exempt) VALUES (2, '普通会员', 1, '["*"]', '{"*":{"1":true,"2":true,"3":true,"4":true,"5":true}}', 0)`).Error; err != nil {
		t.Fatalf("seed group: %v", err)
	}
	if err := db.Exec(`INSERT INTO user_group_map (user_id, group_id) VALUES (1, 2)`).Error; err != nil {
		t.Fatalf("seed map: %v", err)
	}
	s := New(db, Config{DefaultLang: "zh-Hans"})
	data, err := s.Groups(context.Background(), "zh-Hans", Identity{UserID: 1, Authenticated: true})
	if err != nil || len(data.Groups) != 1 || data.Groups[0].Name != "普通会员" {
		t.Fatalf("data = %+v, %v", data, err)
	}
	if _, err := s.Groups(context.Background(), "zh-Hans", Guest); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("guest err = %v", err)
	}
}

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "ug.db") + "?_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	for name, ddl := range map[string]string{
		"user_group":     `CREATE TABLE user_group (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 1, type_rules TEXT, popedom TEXT, points_exempt INTEGER NOT NULL DEFAULT 0)`,
		"user_group_map": `CREATE TABLE user_group_map (user_id INTEGER NOT NULL, group_id INTEGER NOT NULL, PRIMARY KEY (user_id, group_id))`,
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}
	return db
}
