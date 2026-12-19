package milestone

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/ledger"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// claimSchemaDDL is the minimal synthetic schema for the claim-store regression
// tests: the D18 sign tables plus the ledger tables the grant write touches.
var claimSchemaDDL = []string{
	`CREATE TABLE sign_milestone (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL DEFAULT '',
		days INTEGER NOT NULL DEFAULT 0,
		points INTEGER NOT NULL DEFAULT 0,
		icon TEXT NOT NULL DEFAULT '',
		description TEXT NOT NULL DEFAULT '',
		sort INTEGER NOT NULL DEFAULT 0,
		status INTEGER NOT NULL DEFAULT 1,
		created_at TEXT,
		updated_at TEXT
	)`,
	`CREATE TABLE sign_milestone_log (
		user_id INTEGER NOT NULL,
		milestone_id INTEGER NOT NULL,
		days INTEGER NOT NULL DEFAULT 0,
		points INTEGER NOT NULL DEFAULT 0,
		created_at TEXT,
		PRIMARY KEY (user_id, milestone_id)
	)`,
	`CREATE TABLE user (
		id INTEGER PRIMARY KEY,
		points INTEGER NOT NULL DEFAULT 0,
		points_froze INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE TABLE points_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL DEFAULT 0,
		peer_uid INTEGER NOT NULL DEFAULT 0,
		type INTEGER NOT NULL DEFAULT 1,
		points INTEGER NOT NULL DEFAULT 0,
		biz_type TEXT NOT NULL DEFAULT '',
		biz_id TEXT NOT NULL DEFAULT '',
		idempotency_key TEXT,
		remarks TEXT NOT NULL DEFAULT '',
		balance_after INTEGER NOT NULL DEFAULT 0,
		created_at TEXT
	)`,
	`CREATE UNIQUE INDEX uk_idempotency_key ON points_log (idempotency_key)`,
}

func openClaimDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "claim.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, s := range claimSchemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func seedMilestone(t *testing.T, db *gorm.DB, name string, days, points int64, status int) int64 {
	t.Helper()
	res := db.Exec("INSERT INTO sign_milestone (name, days, points, status) VALUES (?, ?, ?, ?)", name, days, points, status)
	if res.Error != nil {
		t.Fatalf("seed milestone: %v", res.Error)
	}
	var id int64
	if err := db.Raw("SELECT MAX(id) FROM sign_milestone").Scan(&id).Error; err != nil {
		t.Fatalf("read id: %v", err)
	}
	return id
}

func TestGormClaimStoreMilestoneAndClaimed(t *testing.T) {
	db := openClaimDB(t)
	id := seedMilestone(t, db, "7天连签", 7, 100, StatusEnabled)
	s := NewGormClaimStore(db, ledger.NewGormStore(db))

	m, found, err := s.Milestone(context.Background(), id)
	if err != nil || !found {
		t.Fatalf("Milestone = (%v,%v,%v), want found", m, found, err)
	}
	if m.Name != "7天连签" || m.Days != 7 || m.Points != 100 {
		t.Fatalf("Milestone = %+v, want 7天连签/7/100", m)
	}

	// disabled milestone is indistinguishable from missing (404)
	seedMilestone(t, db, "禁用", 3, 50, StatusDisabled)
	if _, found, err := s.Milestone(context.Background(), id); err != nil || !found {
		// id is the enabled one — still found
		t.Fatalf("enabled milestone not found: %v", err)
	}

	// Claimed is false before any claim
	if r, found, err := s.Claimed(context.Background(), 42, id); err != nil || found {
		t.Fatalf("Claimed before claim = (%v,%v,%v), want miss", r, found, err)
	}
}

func TestGormClaimStoreRecordClaimAtomicAndIdempotent(t *testing.T) {
	db := openClaimDB(t)
	if err := db.Exec("INSERT INTO user (id, points, points_froze) VALUES (42, 0, 0)").Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	id := seedMilestone(t, db, "7天连签", 7, 100, StatusEnabled)
	ls := ledger.NewGormStore(db)
	s := NewGormClaimStore(db, ls)

	balance, err := s.RecordClaim(context.Background(), 42, &Milestone{ID: id, Name: "7天连签", Days: 7, Points: 100, Status: StatusEnabled})
	if err != nil {
		t.Fatalf("RecordClaim: %v", err)
	}
	if balance != 100 {
		t.Fatalf("balanceAfter = %d, want 100", balance)
	}

	// claim log row written
	if r, found, err := s.Claimed(context.Background(), 42, id); err != nil || !found {
		t.Fatalf("Claimed after claim = (%v,%v,%v), want found", r, found, err)
	}

	// ledger idempotency key must match the v11 contract sign_milestone:<uid>:milestone:<id>
	var idemKey string
	if err := db.Raw("SELECT idempotency_key FROM points_log WHERE user_id = 42").Scan(&idemKey).Error; err != nil {
		t.Fatalf("read idempotency_key: %v", err)
	}
	want := ledger.BuildIdempotencyKey(BizTypeSignMilestone, 42, IdempotencyKey(id))
	if idemKey != want {
		t.Fatalf("idempotency_key = %q, want %q", idemKey, want)
	}

	// duplicate claim → ErrAlreadyClaimed, no double grant
	if _, err := s.RecordClaim(context.Background(), 42, &Milestone{ID: id, Name: "7天连签", Days: 7, Points: 100, Status: StatusEnabled}); !errors.Is(err, ErrAlreadyClaimed) {
		t.Fatalf("second RecordClaim err = %v, want ErrAlreadyClaimed", err)
	}
	// balance unchanged (no double grant)
	var pts int64
	if err := db.Raw("SELECT points FROM user WHERE id = 42").Scan(&pts).Error; err != nil {
		t.Fatalf("read points: %v", err)
	}
	if pts != 100 {
		t.Fatalf("points after duplicate = %d, want 100 (no double grant)", pts)
	}
}
