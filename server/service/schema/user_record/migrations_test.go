package user_record

import (
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// TestMigrationsWellFormed verifies the registration entry returns exactly one
// migration that passes the versionledger's list validation (positive, unique,
// strictly ascending versions) and carries non-empty Up/Down.
func TestMigrationsWellFormed(t *testing.T) {
	ms := Migrations()
	if len(ms) != 1 {
		t.Fatalf("len(Migrations()) = %d, want 1", len(ms))
	}
	if err := versionledger.Validate(ms); err != nil {
		t.Fatalf("Validate(Migrations()) = %v, want nil", err)
	}
	m := ms[0]
	if m.Version != Version {
		t.Fatalf("Version = %d, want %d", m.Version, Version)
	}
	if m.Name == "" {
		t.Fatal("migration name is empty")
	}
	if len(m.Up) == 0 {
		t.Fatal("Up is empty: the user_record table would never be created")
	}
	if len(m.Down) == 0 {
		t.Fatal("Down is empty: RollbackLast would report ErrNotReversible for a droppable table")
	}
}

// TestMigrationDDLMatchesV11Shape asserts the structural fidelity of the
// user_record DDL against v11
// database/migrations/20260910000008_create_user_tables.php:102 plus the
// merged 20260913000001 comment-only ALTER: explicit CREATE TABLE (not
// AutoMigrate), the PK id, every column, the UNIQUE KEY uk_user_obj, the two
// non-unique indexes, and the InnoDB/utf8mb4 engine/charset.
//
// The critical v11 structural facts locked here:
//   - id is BIGINT UNSIGNED AUTO_INCREMENT (v11 biginteger identity).
//   - user_id/rid/position/duration are INT UNSIGNED; mid/sid/type are
//     TINYINT UNSIGNED; nid/points are SMALLINT UNSIGNED; touch is BIGINT
//     UNSIGNED.
//   - type TINYINT UNSIGNED NOT NULL DEFAULT 1 — the default is the browse
//     type (v11 `default => 1`), while the comment is the 20260913000001
//     corrected authoritative 口径 (1浏览 2收藏 3想看 4播放 5下载 6顶踩 7评分).
//   - points comment carries the type-overloaded semantics (6=顶踩标记
//     0/1, 7=评分分值), merged from 20260913000001.
//   - UNIQUE KEY uk_user_obj(user_id, mid, type, rid, sid, nid) — the G05
//     "同一对象键仅一行" 兜底约束.
//   - KEY idx_user_list(user_id, mid, type, created_at) and
//     KEY idx_obj(mid, rid, type).
//   - created_at DATETIME NULL; no deleted_at; no foreign key.
func TestMigrationDDLMatchesV11Shape(t *testing.T) {
	m := Migrations()[0]
	ddl := strings.Join(m.Up, "\n")
	down := strings.Join(m.Down, "\n")

	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS user_record",
		"id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT",
		"user_id INT UNSIGNED NOT NULL DEFAULT 0",
		"mid TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"type TINYINT UNSIGNED NOT NULL DEFAULT 1",
		"rid INT UNSIGNED NOT NULL DEFAULT 0",
		"sid TINYINT UNSIGNED NOT NULL DEFAULT 0",
		"nid SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"points SMALLINT UNSIGNED NOT NULL DEFAULT 0",
		"position INT UNSIGNED NOT NULL DEFAULT 0",
		"duration INT UNSIGNED NOT NULL DEFAULT 0",
		"touch BIGINT UNSIGNED NOT NULL DEFAULT 0",
		"created_at DATETIME NULL DEFAULT NULL",
		"PRIMARY KEY (id)",
		"UNIQUE KEY uk_user_obj (user_id, mid, type, rid, sid, nid)",
		"KEY idx_user_list (user_id, mid, type, created_at)",
		"KEY idx_obj (mid, rid, type)",
		"ENGINE=InnoDB",
		"utf8mb4",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("user_record DDL missing %q:\n%s", want, ddl)
		}
	}

	// The merged comment-only ALTER (20260913000001) must have replaced the
	// stale type/points comments with the authoritative 口径.
	if !strings.Contains(ddl, "1浏览/付费解锁 2收藏 3想看 4播放(含章节阅读进度) 5下载 6顶踩 7评分") {
		t.Errorf("user_record.type comment must carry the 20260913000001 corrected 口径:\n%s", ddl)
	}
	if !strings.Contains(ddl, "含义随 type：1=消耗/获得的积分 6=顶踩标记") {
		t.Errorf("user_record.points comment must carry the 20260913000001 type-overloaded 口径:\n%s", ddl)
	}

	if !strings.Contains(down, "DROP TABLE IF EXISTS user_record") {
		t.Errorf("user_record Down missing DROP TABLE IF EXISTS user_record:\n%s", down)
	}
	if strings.Contains(ddl, "AutoMigrate") {
		t.Errorf("user_record migration must be explicit DDL, not AutoMigrate:\n%s", ddl)
	}

	// All columns are v11 unsigned integers: an UNSIGNED omission on any of
	// them would drift away from v11 (`signed => false` on every column).
	for _, bad := range []string{
		"id BIGINT NOT NULL",
		"user_id INT NOT NULL",
		"mid TINYINT NOT NULL",
		"type TINYINT NOT NULL",
		"rid INT NOT NULL",
		"sid TINYINT NOT NULL",
		"nid SMALLINT NOT NULL",
		"points SMALLINT NOT NULL",
		"position INT NOT NULL",
		"duration INT NOT NULL",
		"touch BIGINT NOT NULL",
	} {
		if strings.Contains(ddl, bad) {
			t.Errorf("user_record DDL must not declare %q (v11 columns are all UNSIGNED):\n%s", bad, ddl)
		}
	}

	// No soft delete, no foreign key.
	if strings.Contains(ddl, "deleted_at") {
		t.Errorf("user_record DDL must have no deleted_at (v11 无软删除):\n%s", ddl)
	}
	if strings.Contains(ddl, "FOREIGN KEY") {
		t.Errorf("user_record DDL must declare no FOREIGN KEY (v11 不加外键):\n%s", ddl)
	}
}
