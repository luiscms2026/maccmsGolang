package roles

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newRoleTestDB opens a temp-file SQLite DB and creates the role / role_i18n /
// vod / actor tables.
//
// Test limitation: SQLite stands in for MySQL 8.4 to exercise the adapter's SQL
// shape and transaction semantics; the owned DDL stays with service/schema
// (MySQL) and the shared MySQL/Valkey integration run covers real locking.
func newRoleTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "role.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	ddl := []string{
		`CREATE TABLE role (id INTEGER PRIMARY KEY AUTOINCREMENT, vod_id INTEGER NOT NULL DEFAULT 0, actor_id INTEGER NOT NULL DEFAULT 0, actor_name TEXT NOT NULL DEFAULT '', name TEXT NOT NULL DEFAULT '', en TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, is_locked INTEGER NOT NULL DEFAULT 0, letter TEXT NOT NULL DEFAULT '', color TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', pic TEXT NOT NULL DEFAULT '', sort INTEGER NOT NULL DEFAULT 0, level INTEGER NOT NULL DEFAULT 0, hits INTEGER NOT NULL DEFAULT 0, hits_day INTEGER NOT NULL DEFAULT 0, hits_week INTEGER NOT NULL DEFAULT 0, hits_month INTEGER NOT NULL DEFAULT 0, score REAL NOT NULL DEFAULT 0, score_all INTEGER NOT NULL DEFAULT 0, score_num INTEGER NOT NULL DEFAULT 0, up INTEGER NOT NULL DEFAULT 0, down INTEGER NOT NULL DEFAULT 0, tpl TEXT NOT NULL DEFAULT '', jump_url TEXT NOT NULL DEFAULT '', content TEXT, hits_at DATETIME, made_at DATETIME, created_at DATETIME, updated_at DATETIME, recycled_at DATETIME)`,
		`CREATE TABLE role_i18n (role_id INTEGER NOT NULL, lang TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', remarks TEXT NOT NULL DEFAULT '', content TEXT, status INTEGER NOT NULL DEFAULT 0, source TEXT NOT NULL DEFAULT 'manual', updated_at DATETIME, PRIMARY KEY (role_id, lang))`,
		`CREATE TABLE vod (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE actor (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')`,
	}
	for _, stmt := range ddl {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create schema %q: %v", stmt, err)
		}
	}
	for _, id := range []int{1, 2} {
		if err := db.Exec(`INSERT INTO vod (id, name) VALUES (?, ?)`, id, "film").Error; err != nil {
			t.Fatalf("seed vod: %v", err)
		}
	}
	if err := db.Exec(`INSERT INTO actor (id, name) VALUES (1, 'actor')`).Error; err != nil {
		t.Fatalf("seed actor: %v", err)
	}
	return db
}

func gormManager(t *testing.T, db *gorm.DB) *Manager {
	return NewManager(
		New(NewVodExists(db), NewActorExists(db)),
		NewGormStore(db),
		WithNow(func() time.Time { return time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC) }),
	)
}

func TestGormStoreCreateWithI18nRoundTrip(t *testing.T) {
	db := newRoleTestDB(t)
	m := gormManager(t, db)
	ctx := context.Background()

	a, err := m.Create(ctx, RoleInput{
		VodID: ID{State: StateSet, Value: 1},
		Name:  Some("角色名"),
		I18n:  map[string]*I18nInput{"en": {Name: "Role Name", Content: "body"}},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	d, err := m.Detail(ctx, a.ID)
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if d.I18n["en"].Name != "Role Name" {
		t.Fatalf("i18n = %+v", d.I18n)
	}

	var count int64
	db.Table("role_i18n").Where("role_id = ?", a.ID).Count(&count)
	if count != 1 {
		t.Fatalf("role_i18n count = %d, want 1", count)
	}
}

func TestGormStoreAssociationValidation(t *testing.T) {
	db := newRoleTestDB(t)
	m := gormManager(t, db)
	ctx := context.Background()

	// vod_id that does not exist → role_vod_invalid.
	if _, err := m.Create(ctx, RoleInput{VodID: ID{State: StateSet, Value: 999}, Name: Some("x")}); err == nil || Code(err) != CodeRoleVodInvalid {
		t.Fatalf("Create(vod=999) err = %v, want role_vod_invalid", err)
	}
	// actor_id that does not exist → role_actor_invalid.
	if _, err := m.Create(ctx, RoleInput{
		VodID:   ID{State: StateSet, Value: 1},
		ActorID: ID{State: StateSet, Value: 999},
		Name:    Some("x"),
	}); err == nil || Code(err) != CodeRoleActorInvalid {
		t.Fatalf("Create(actor=999) err = %v, want role_actor_invalid", err)
	}
}
