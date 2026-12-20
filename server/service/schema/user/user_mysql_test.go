package user

import (
	"context"
	"os"
	"strings"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// openMySQL connects to the isolated synthetic MySQL 8.4 instance, gated on
// USER_TEST_MYSQL_DSN exactly like the established OPENAPP_TEST_MYSQL_DSN /
// ACTOR_TEST_MYSQL_DSN pattern: unset → skip (the pure unit run has no external
// service); set but unreachable → fail (never silently pass). The DSN must point
// at an empty, disposable database; the test drops user and schema_migrations
// first so it is reentrant and never touches real data.
func openMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("USER_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("USER_TEST_MYSQL_DSN 未设置；需指向独立合成 MySQL 8.4 空库实例才能跑空库重放、唯一键与回滚断言")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open mysql: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := sqlDB.Ping(); err != nil {
		t.Fatalf("ping mysql: %v", err)
	}
	return db
}

// resetEmpty drops any prior user / schema_migrations so the test starts from a
// genuinely empty database (the M0 「空库重放」 precondition).
func resetEmpty(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS user`,
		`DROP TABLE IF EXISTS schema_migrations`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("reset %s: %v", stmt, err)
		}
	}
}

// TestEmptyDBReplayUniqueKeyAndRollback is the D08 user schema acceptance: on an
// isolated empty MySQL 8.4 database, applying Migrations() through the
// versionledger service creates the user table, a second Up applies nothing and
// does not drift the schema fingerprint, the UNIQUE KEY uk_name is both present
// and enforced (a duplicate name insert is rejected as MySQL error 1062) while
// the six ordinary KEYs are present, a full active row and a full pending row
// (including the merged mail_notify_pref JSON) insert cleanly while a NULL name
// (NOT NULL column) and an over-long name (VARCHAR(30)) are both rejected, and
// RollbackLast drops the table so a subsequent Up replays it.
func TestEmptyDBReplayUniqueKeyAndRollback(t *testing.T) {
	db := openMySQL(t)
	ctx := context.Background()
	resetEmpty(t, db)

	svc := versionledger.New(versionledger.NewGormStore(db))

	// Empty-DB apply: the first Up applies the single user migration.
	n1, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("first Up: %v", err)
	}
	if n1 != 1 {
		t.Fatalf("first Up applied = %d, want 1", n1)
	}
	if !db.Migrator().HasTable("user") {
		t.Fatal("user table missing after first Up")
	}
	fp1, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after first Up: %v", err)
	}

	// Replay: the second Up applies nothing and the schema does not drift.
	n2, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("second Up: %v", err)
	}
	if n2 != 0 {
		t.Fatalf("second Up applied = %d, want 0", n2)
	}
	fp2, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after second Up: %v", err)
	}
	if fp1 != fp2 {
		t.Fatalf("replay drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp2)
	}

	// Index verification: uk_name is UNIQUE, the six secondary KEYs are present
	// and none of them is UNIQUE (read from live MySQL metadata via Migrator).
	idxs, err := db.Migrator().GetIndexes("user")
	if err != nil {
		t.Fatalf("GetIndexes(user): %v", err)
	}
	unique := map[string]bool{}
	ordinary := map[string]bool{}
	for _, ix := range idxs {
		if u, _ := ix.Unique(); u {
			unique[ix.Name()] = true
		} else {
			ordinary[ix.Name()] = true
		}
	}
	if !unique["uk_name"] {
		t.Fatalf("uk_name missing or not unique among indexes: %v", idxs)
	}
	for _, want := range []string{
		"idx_invite_code", "idx_email", "idx_phone", "idx_created", "idx_pid", "idx_vip_end",
	} {
		if !ordinary[want] {
			t.Fatalf("index %s missing or unexpectedly unique among indexes: %v", want, idxs)
		}
	}

	// Column-shape verification: every owned column exists (including the three
	// 20260917000003 + one 20260917000005 merged ALTER columns), and deleted_at
	// does not (v11 物理删除，无软删除).
	cols, err := db.Migrator().ColumnTypes("user")
	if err != nil {
		t.Fatalf("ColumnTypes(user): %v", err)
	}
	present := make(map[string]bool, len(cols))
	for _, c := range cols {
		present[c.Name()] = true
	}
	for _, col := range []string{
		"id", "name", "password", "nick_name", "qq", "email", "phone", "status",
		"portrait", "portrait_thumb", "openid_qq", "openid_weixin", "question",
		"answer", "lang", "points", "points_froze", "down_quota", "extend",
		"random", "vip_end_at", "pid", "pid_2", "pid_3", "invite_code",
		"invite_count", "invite_reward_at", "invite_reward_level", "reg_ip",
		"login_ip", "last_login_ip", "login_count", "login_at", "last_login_at",
		"created_at", "updated_at", "follow_count", "fans_count",
		"pm_allow_stranger", "mail_notify_pref",
	} {
		if !present[col] {
			t.Errorf("user missing column %q", col)
		}
	}
	if present["deleted_at"] {
		t.Errorf("user must have no deleted_at (v11 物理删除)")
	}

	// insert is a full 39-column INSERT (id excluded, auto-increment) so each
	// call binds exactly one value per column, keeping the positive cases 1:1
	// with the v11 column list.
	insert := `INSERT INTO user
  (name, password, nick_name, qq, email, phone, status, portrait, portrait_thumb,
   openid_qq, openid_weixin, question, answer, lang, points, points_froze,
   down_quota, extend, random, vip_end_at, pid, pid_2, pid_3, invite_code,
   invite_count, invite_reward_at, invite_reward_level, reg_ip, login_ip,
   last_login_ip, login_count, login_at, last_login_at, created_at, updated_at,
   follow_count, fans_count, pm_allow_stranger, mail_notify_pref)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

	// Positive 1: a full active row (status=1), mail_notify_pref NULL.
	if err := db.Exec(insert,
		// name, password, nick_name, qq, email, phone, status, portrait, portrait_thumb
		"alice", "$2y$10$h4sh3dp4ssw0rdh4sh3dp4ssw0rdh4sh3dp4ssw0rdh4sh3d", "爱丽丝", "10001", "alice@example.com", "13800000001", 1, "https://img.test/alice.jpg", "https://img.test/alice_thumb.jpg",
		// openid_qq, openid_weixin, question, answer, lang
		"", "", "我的宠物叫什么", "小白", "zh-Hans",
		// points, points_froze, down_quota, extend, random
		100, 0, 0, 0, "r4nd0ms3ss10nstr1ng",
		// vip_end_at, pid, pid_2, pid_3, invite_code
		"2027-01-01 00:00:00", 0, 0, 0, "alice001",
		// invite_count, invite_reward_at, invite_reward_level, reg_ip, login_ip
		3, "2026-12-19 00:00:00", 1, "10.0.0.1", "10.0.0.2",
		// last_login_ip, login_count, login_at, last_login_at, created_at, updated_at
		"10.0.0.1", 5, "2026-12-19 08:00:00", "2026-12-18 08:00:00", "2026-12-01 00:00:00", "2026-12-19 08:00:00",
		// follow_count, fans_count, pm_allow_stranger, mail_notify_pref
		2, 4, 1, nil,
	).Error; err != nil {
		t.Fatalf("positive active insert: %v", err)
	}

	// Positive 2: a full pending row (status=0) with a JSON mail_notify_pref,
	// exercising the merged 20260917000005 column.
	if err := db.Exec(insert,
		// name, password, nick_name, qq, email, phone, status, portrait, portrait_thumb
		"bob", "$2y$10$h4sh3dp4ssw0rdh4sh3dp4ssw0rdh4sh3dp4ssw0rdh4sh3d", "鲍勃", "", "bob@example.com", "", 0, "", "",
		// openid_qq, openid_weixin, question, answer, lang
		"", "", "", "", "",
		// points, points_froze, down_quota, extend, random
		0, 0, 0, 0, "",
		// vip_end_at, pid, pid_2, pid_3, invite_code
		nil, 0, 0, 0, "",
		// invite_count, invite_reward_at, invite_reward_level, reg_ip, login_ip
		0, nil, 0, "10.0.0.3", "10.0.0.3",
		// last_login_ip, login_count, login_at, last_login_at, created_at, updated_at
		"", 0, nil, nil, "2026-12-19 08:00:00", "2026-12-19 08:00:00",
		// follow_count, fans_count, pm_allow_stranger, mail_notify_pref
		0, 0, 1, `{"mail":true}`,
	).Error; err != nil {
		t.Fatalf("positive pending insert: %v", err)
	}

	// Negative 1: name is NOT NULL — an explicit NULL must be rejected.
	if err := db.Exec(`INSERT INTO user (name) VALUES (NULL)`).Error; err == nil || !strings.Contains(err.Error(), "cannot be null") {
		t.Fatalf("NULL name insert error = %v, want MySQL 1048 cannot be null", err)
	}

	// Negative 2: name is VARCHAR(30) — a 31-character value must be rejected by
	// strict mode (MySQL 1406 data too long).
	overLong := strings.Repeat("x", 31)
	if err := db.Exec(`INSERT INTO user (name) VALUES (?)`, overLong).Error; err == nil || !strings.Contains(err.Error(), "Data too long") {
		t.Fatalf("over-long name insert error = %v, want MySQL 1406 data too long", err)
	}

	// Negative 3: the same name must be rejected by uk_name (MySQL 1062).
	dupErr := db.Exec(insert,
		// name, password, nick_name, qq, email, phone, status, portrait, portrait_thumb
		"alice", "$2y$10$h4sh3dp4ssw0rdh4sh3dp4ssw0rdh4sh3dp4ssw0rdh4sh3d", "另一个爱丽丝", "", "", "", 1, "", "",
		// openid_qq, openid_weixin, question, answer, lang
		"", "", "", "", "",
		// points, points_froze, down_quota, extend, random
		0, 0, 0, 0, "",
		// vip_end_at, pid, pid_2, pid_3, invite_code
		nil, 0, 0, 0, "",
		// invite_count, invite_reward_at, invite_reward_level, reg_ip, login_ip
		0, nil, 0, "", "",
		// last_login_ip, login_count, login_at, last_login_at, created_at, updated_at
		"", 0, nil, nil, "2026-12-19 08:00:00", "2026-12-19 08:00:00",
		// follow_count, fans_count, pm_allow_stranger, mail_notify_pref
		0, 0, 1, nil,
	).Error
	if dupErr == nil || !strings.Contains(dupErr.Error(), "Duplicate entry") {
		t.Fatalf("duplicate name insert error = %v, want MySQL 1062 Duplicate entry", dupErr)
	}

	// Rollback: RollbackLast drops the table and its version record; a
	// subsequent Up replays the identical table.
	if _, err := svc.RollbackLast(ctx, Migrations()); err != nil {
		t.Fatalf("RollbackLast: %v", err)
	}
	if db.Migrator().HasTable("user") {
		t.Fatal("user table still present after RollbackLast")
	}
	n3, err := svc.Up(ctx, Migrations())
	if err != nil {
		t.Fatalf("Up after rollback: %v", err)
	}
	if n3 != 1 {
		t.Fatalf("Up after rollback applied = %d, want 1", n3)
	}
	if !db.Migrator().HasTable("user") {
		t.Fatal("user table not recreated after rollback + Up")
	}
	fp3, err := svc.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("fingerprint after rollback + Up: %v", err)
	}
	if fp3 != fp1 {
		t.Fatalf("rollback + Up drifted the schema:\n--- before ---\n%s\n--- after ---\n%s", fp1, fp3)
	}
}
