package roles

import (
	"context"
	"os"
	"testing"
	"time"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// TestGormStoreMySQL runs the role GORM adapter against a real MySQL 8.4
// instance. It is skipped unless ROLE_TEST_MYSQL_DSN points at an isolated,
// disposable database (the shared MySQL/Valkey integration run is owned by the
// integrator; this test only exercises the adapter when a DSN is provided).
//
// It follows the established ACTOR_TEST_MYSQL_DSN / OPENAPP_TEST_MYSQL_DSN /
// TAG_TEST_MYSQL_DSN pattern: unset → skip (never a silent pass).
func TestGormStoreMySQL(t *testing.T) {
	dsn := os.Getenv("ROLE_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("ROLE_TEST_MYSQL_DSN 未设置；需指向独立合成 MySQL 8.4 空库实例才能跑真实持久层断言")
	}

	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open mysql: %v", err)
	}

	// Minimal synthetic schema (the owned DDL stays with service/schema; this
	// test creates only the columns the adapter touches).
	ddl := []string{
		`CREATE TABLE IF NOT EXISTS role (
			id INT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
			vod_id INT UNSIGNED NOT NULL DEFAULT 0,
			actor_id INT UNSIGNED NOT NULL DEFAULT 0,
			actor_name VARCHAR(255) NOT NULL DEFAULT '',
			name VARCHAR(255) NOT NULL DEFAULT '',
			en VARCHAR(255) NOT NULL DEFAULT '',
			status TINYINT UNSIGNED NOT NULL DEFAULT 0,
			is_locked TINYINT UNSIGNED NOT NULL DEFAULT 0,
			letter CHAR(1) NOT NULL DEFAULT '',
			color VARCHAR(6) NOT NULL DEFAULT '',
			remarks VARCHAR(100) NOT NULL DEFAULT '',
			pic VARCHAR(1024) NOT NULL DEFAULT '',
			sort SMALLINT UNSIGNED NOT NULL DEFAULT 0,
			level TINYINT UNSIGNED NOT NULL DEFAULT 0,
			hits INT UNSIGNED NOT NULL DEFAULT 0,
			hits_day INT UNSIGNED NOT NULL DEFAULT 0,
			hits_week INT UNSIGNED NOT NULL DEFAULT 0,
			hits_month INT UNSIGNED NOT NULL DEFAULT 0,
			score DECIMAL(3,1) UNSIGNED NOT NULL DEFAULT 0.0,
			score_all MEDIUMINT UNSIGNED NOT NULL DEFAULT 0,
			score_num MEDIUMINT UNSIGNED NOT NULL DEFAULT 0,
			up MEDIUMINT UNSIGNED NOT NULL DEFAULT 0,
			down MEDIUMINT UNSIGNED NOT NULL DEFAULT 0,
			tpl VARCHAR(30) NOT NULL DEFAULT '',
			jump_url VARCHAR(150) NOT NULL DEFAULT '',
			content TEXT NULL,
			hits_at DATETIME NULL,
			made_at DATETIME NULL,
			created_at DATETIME NULL,
			updated_at DATETIME NULL,
			recycled_at DATETIME NULL,
			KEY idx_vod (vod_id, sort), KEY idx_actor (actor_id), KEY idx_recycle (recycled_at)
		)`,
		`CREATE TABLE IF NOT EXISTS role_i18n (
			role_id INT UNSIGNED NOT NULL,
			lang VARCHAR(12) NOT NULL,
			name VARCHAR(255) NOT NULL DEFAULT '',
			remarks VARCHAR(100) NOT NULL DEFAULT '',
			content TEXT NULL,
			status TINYINT UNSIGNED NOT NULL DEFAULT 0,
			source VARCHAR(10) NOT NULL DEFAULT 'manual',
			updated_at DATETIME NULL,
			PRIMARY KEY (role_id, lang)
		)`,
		`CREATE TABLE IF NOT EXISTS vod (id INT UNSIGNED NOT NULL PRIMARY KEY, name VARCHAR(255) NOT NULL DEFAULT '')`,
		`CREATE TABLE IF NOT EXISTS actor (id INT UNSIGNED NOT NULL PRIMARY KEY, name VARCHAR(255) NOT NULL DEFAULT '')`,
	}
	for _, stmt := range ddl {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	db.Exec(`DELETE FROM role_i18n`)
	db.Exec(`DELETE FROM role`)
	db.Exec(`DELETE FROM vod`)
	db.Exec(`DELETE FROM actor`)
	if err := db.Exec(`INSERT INTO vod (id, name) VALUES (1, 'film')`).Error; err != nil {
		t.Fatalf("seed vod: %v", err)
	}

	m := NewManager(
		New(NewVodExists(db), NewActorExists(db)),
		NewGormStore(db),
		WithNow(func() time.Time { return time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC) }),
	)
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

	// Association validation against the real tables: a missing vod rejects.
	if _, err := m.Create(ctx, RoleInput{VodID: ID{State: StateSet, Value: 999}, Name: Some("x")}); err == nil || Code(err) != CodeRoleVodInvalid {
		t.Fatalf("Create(vod=999) err = %v, want role_vod_invalid", err)
	}
}
