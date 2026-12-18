package admin

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// adminSchemaDDL is the minimal synthetic schema for the GormStore regression
// tests, mirroring the v11 `user` / `user_group` / `user_group_map` column
// shapes this adapter reads and writes (database/migrations/20260910000008).
// The migration layer owns creating the real tables; these tests inline the
// schema so the adapter is exercised against a real SQL database (SQLite)
// without touching the migration layer.
var adminSchemaDDL = []string{
	`CREATE TABLE user (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL DEFAULT '',
		password TEXT NOT NULL DEFAULT '',
		nick_name TEXT NOT NULL DEFAULT '',
		qq TEXT NOT NULL DEFAULT '',
		email TEXT NOT NULL DEFAULT '',
		phone TEXT NOT NULL DEFAULT '',
		status INTEGER NOT NULL DEFAULT 0,
		points INTEGER NOT NULL DEFAULT 0,
		points_froze INTEGER NOT NULL DEFAULT 0,
		vip_end_at TEXT NULL,
		pid INTEGER NOT NULL DEFAULT 0,
		pid_2 INTEGER NOT NULL DEFAULT 0,
		pid_3 INTEGER NOT NULL DEFAULT 0,
		invite_code TEXT NOT NULL DEFAULT '',
		invite_count INTEGER NOT NULL DEFAULT 0,
		login_count INTEGER NOT NULL DEFAULT 0,
		login_at TEXT NULL,
		last_login_at TEXT NULL,
		portrait TEXT NOT NULL DEFAULT '',
		question TEXT NOT NULL DEFAULT '',
		answer TEXT NOT NULL DEFAULT '',
		created_at TEXT NULL,
		updated_at TEXT NULL
	)`,
	`CREATE UNIQUE INDEX uk_name ON user (name)`,
	`CREATE TABLE user_group (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL DEFAULT '',
		status INTEGER NOT NULL DEFAULT 1,
		type_rules TEXT,
		popedom TEXT,
		created_at TEXT,
		updated_at TEXT
	)`,
	`CREATE TABLE user_group_map (
		user_id INTEGER NOT NULL,
		group_id INTEGER NOT NULL,
		sort INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (user_id, group_id)
	)`,
}

func openAdminTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "admin.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, s := range adminSchemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func seedSQLGroup(db *gorm.DB, t *testing.T, id uint16, name string, status int) {
	t.Helper()
	if err := db.Exec(`INSERT INTO user_group (id, name, status) VALUES (?, ?, ?)`, id, name, status).Error; err != nil {
		t.Fatalf("seed group: %v", err)
	}
}

func seedSQLUser(db *gorm.DB, t *testing.T, id uint32, name string) {
	t.Helper()
	if err := db.Exec(`INSERT INTO user (id, name, status) VALUES (?, ?, 1)`, id, name).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
}

// TestD08Gorm is the SQLite regression for the GormStore: it drives the real
// adapter through the Service (and the atomic DeleteGroup), so the adapter's
// SQL is exercised against a real database.
func TestD08Gorm(t *testing.T) {
	db := openAdminTestDB(t)
	seedSQLGroup(db, t, 1, "游客", 1)
	seedSQLGroup(db, t, 2, "默认会员", 1)
	seedSQLGroup(db, t, 3, "VIP", 1)

	gstore := NewGormStore(db)

	t.Run("delete_protected_group_via_service", func(t *testing.T) {
		svc := NewGroupService(gstore)
		err := svc.Delete(ctx(), 1)
		if Code(err) != CodeUserGroupProtected {
			t.Fatalf("Delete(1) Code() = %q, want %q", Code(err), CodeUserGroupProtected)
		}
	})

	t.Run("delete_in_use_group_via_store", func(t *testing.T) {
		seedSQLUser(db, t, 10, "alice01")
		if err := db.Exec(`INSERT INTO user_group_map (user_id, group_id, sort) VALUES (10, 3, 0)`).Error; err != nil {
			t.Fatalf("seed map: %v", err)
		}
		err := gstore.DeleteGroup(ctx(), 3)
		if Code(err) != CodeUserGroupInUse {
			t.Fatalf("DeleteGroup(3) Code() = %q, want %q", Code(err), CodeUserGroupInUse)
		}
	})

	t.Run("delete_not_found_via_store", func(t *testing.T) {
		err := gstore.DeleteGroup(ctx(), 999)
		if Code(err) != CodeNotFound {
			t.Fatalf("DeleteGroup(999) Code() = %q, want %q", Code(err), CodeNotFound)
		}
	})

	t.Run("create_duplicate_name_via_service", func(t *testing.T) {
		svc := New(gstore, Deps{Hasher: fakeHasher{}, Now: func() time.Time { return fixedNow }})
		if _, err := svc.Create(ctx(), CreateInput{Name: "bob01", Password: "secret123"}); err != nil {
			t.Fatalf("Create() err = %v", err)
		}
		_, err := svc.Create(ctx(), CreateInput{Name: "bob01", Password: "secret123"})
		if Code(err) != CodeUserNameDuplicate {
			t.Fatalf("Code() = %q, want %q", Code(err), CodeUserNameDuplicate)
		}
	})

	t.Run("paid_group_without_future_vip_via_service", func(t *testing.T) {
		seedSQLUser(db, t, 20, "carol01")
		svc := New(gstore, Deps{Hasher: fakeHasher{}, Now: func() time.Time { return fixedNow }})
		_, err := svc.UpdateGroups(ctx(), 20, GroupsInput{GroupIDs: []uint16{3}})
		if Code(err) != CodeVIPEndAtMustFuture {
			t.Fatalf("Code() = %q, want %q", Code(err), CodeVIPEndAtMustFuture)
		}
	})

	t.Run("group_create_and_read_round_trip", func(t *testing.T) {
		svc := NewGroupService(gstore)
		rules := []TypeRule{{Wildcard: true}, {TypeID: 1}}
		popedom := map[string]map[int]bool{"*": {1: true, 2: true, 3: true, 4: true, 5: true}}
		g, err := svc.Create(ctx(), GroupWrite{Name: strPtr("全开组"), TypeRules: &rules, Popedom: &popedom})
		if err != nil {
			t.Fatalf("Create() err = %v", err)
		}
		got, err := svc.Detail(ctx(), g.ID)
		if err != nil {
			t.Fatalf("Detail() err = %v", err)
		}
		if len(got.TypeRules) != 2 || !got.TypeRules[0].Wildcard || got.TypeRules[1].TypeID != 1 {
			t.Fatalf("type_rules = %+v", got.TypeRules)
		}
		if !got.Popedom["*"][3] {
			t.Fatalf("popedom = %+v", got.Popedom)
		}
	})
}
