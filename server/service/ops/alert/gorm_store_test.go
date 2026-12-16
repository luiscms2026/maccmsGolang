package alert

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// schemaDDL is the minimal synthetic schema for the GormStore regression tests,
// mirroring the v11 `alert_rule` / `alert_event` shapes (issue #747 final).
var schemaDDL = []string{
	`CREATE TABLE alert_rule (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		enabled INTEGER NOT NULL DEFAULT 1,
		source TEXT NOT NULL DEFAULT 'metric',
		metric TEXT NOT NULL,
		tag TEXT NOT NULL DEFAULT '',
		aggregate TEXT NOT NULL DEFAULT 'count',
		window_minutes INTEGER NOT NULL DEFAULT 5,
		comparator TEXT NOT NULL DEFAULT 'gt',
		threshold REAL NOT NULL DEFAULT 0,
		for_minutes INTEGER NOT NULL DEFAULT 3,
		severity INTEGER NOT NULL DEFAULT 2,
		silence_minutes INTEGER NOT NULL DEFAULT 30,
		recover_minutes INTEGER NOT NULL DEFAULT 3,
		channels TEXT NOT NULL DEFAULT '',
		channel_target TEXT NOT NULL DEFAULT '',
		detect_mode TEXT NOT NULL DEFAULT 'threshold',
		detect_param TEXT NOT NULL DEFAULT '',
		pending_since INTEGER NOT NULL DEFAULT 0,
		pending_last_hit INTEGER NOT NULL DEFAULT 0,
		recover_since INTEGER NOT NULL DEFAULT 0,
		last_value REAL,
		last_evaluated_at TEXT,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`,
	`CREATE TABLE alert_event (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		alert_rule_id INTEGER NOT NULL,
		rule_name TEXT NOT NULL DEFAULT '',
		metric TEXT NOT NULL DEFAULT '',
		severity INTEGER NOT NULL DEFAULT 2,
		status TEXT NOT NULL DEFAULT 'triggered',
		value REAL NOT NULL DEFAULT 0,
		baseline REAL NOT NULL DEFAULT 0,
		threshold REAL NOT NULL DEFAULT 0,
		summary TEXT NOT NULL DEFAULT '',
		start_ts INTEGER NOT NULL DEFAULT 0,
		last_ts INTEGER NOT NULL DEFAULT 0,
		end_ts INTEGER NOT NULL DEFAULT 0,
		notify_ts INTEGER NOT NULL DEFAULT 0,
		notify_cnt INTEGER NOT NULL DEFAULT 0,
		notify_result TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL
	)`,
}

// openTestDB opens a temp-file SQLite database with the synthetic schema.
// `_txlock=immediate` acquires the write lock at BEGIN (the closest SQLite
// analogue to MySQL row-level FOR UPDATE) and busy_timeout makes concurrent
// transactions wait instead of failing.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "alert.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	for _, s := range schemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

func seedRule(t *testing.T, db *gorm.DB) AlertRule {
	t.Helper()
	store := NewGormStore(db)
	rule := AlertRule{
		Name:           "gorm-rule",
		Enabled:        1,
		Source:         SourceMetric,
		Metric:         "http_error",
		Aggregate:      "count",
		WindowMinutes:  5,
		Comparator:     ComparatorGte,
		Threshold:      1,
		Severity:       2,
		SilenceMinutes: 30,
	}
	id, err := store.CreateRule(context.Background(), &rule)
	if err != nil {
		t.Fatalf("create rule: %v", err)
	}
	rule.ID = id
	return rule
}

func TestGormFireEventUpsert(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	store := NewGormStore(db)
	rule := seedRule(t, db)

	ev, created, err := store.FireEvent(ctx, rule, 1000, 1000, 1, 0, 1, "count(http_error, 5m) = 1")
	if err != nil {
		t.Fatalf("first FireEvent: %v", err)
	}
	if !created || ev.Status != StatusTriggered || ev.AlertRuleID != rule.ID {
		t.Fatalf("first = (%+v, created=%v), want created triggered", ev, created)
	}

	// Second fire within the active window updates in place — no duplicate.
	ev2, created2, err := store.FireEvent(ctx, rule, 1000, 1060, 2, 0, 1, "count(http_error, 5m) = 2")
	if err != nil {
		t.Fatalf("second FireEvent: %v", err)
	}
	if created2 {
		t.Fatalf("second FireEvent created=true, want in-place update")
	}
	if ev2.ID != ev.ID || ev2.Value != 2 || ev2.LastTs != 1060 {
		t.Fatalf("second = %+v, want same id with value=2 last_ts=1060", ev2)
	}

	var n int64
	if err := db.Table("alert_event").Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 1 {
		t.Fatalf("alert_event rows = %d, want 1", n)
	}
}

func TestGormAcknowledgeOnlyTriggered(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	store := NewGormStore(db)
	rule := seedRule(t, db)

	ev, _, err := store.FireEvent(ctx, rule, 1000, 1000, 1, 0, 1, "s")
	if err != nil {
		t.Fatalf("FireEvent: %v", err)
	}
	if err := store.AcknowledgeEvent(ctx, ev.ID); err != nil {
		t.Fatalf("ack: %v", err)
	}
	got, _ := store.FindEvent(ctx, ev.ID)
	if got.Status != StatusAcknowledged {
		t.Fatalf("status = %q, want acknowledged", got.Status)
	}

	// Recover an acknowledged event is allowed (it is still active), then a
	// second ack is a no-op.
	if err := store.UpdateEventStatus(ctx, ev.ID, StatusRecovered, 2000); err != nil {
		t.Fatalf("recover: %v", err)
	}
	if err := store.AcknowledgeEvent(ctx, ev.ID); err != nil {
		t.Fatalf("ack after recover: %v", err)
	}
	got, _ = store.FindEvent(ctx, ev.ID)
	if got.Status != StatusRecovered {
		t.Fatalf("status after second ack = %q, want recovered", got.Status)
	}
}

func TestGormDeleteRuleKeepsRecoveredHistory(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	store := NewGormStore(db)
	rule := seedRule(t, db)

	// An active event + a recovered event (two rows).
	active, _, err := store.FireEvent(ctx, rule, 1000, 1000, 1, 0, 1, "s")
	if err != nil {
		t.Fatalf("FireEvent active: %v", err)
	}
	if err := store.UpdateEventStatus(ctx, active.ID, StatusRecovered, 2000); err != nil {
		t.Fatalf("recover active: %v", err)
	}
	second, _, err := store.FireEvent(ctx, rule, 3000, 3000, 1, 0, 1, "s2")
	if err != nil {
		t.Fatalf("FireEvent second: %v", err)
	}
	_ = second

	if err := store.DeleteRule(ctx, rule.ID); err != nil {
		t.Fatalf("DeleteRule: %v", err)
	}
	var ruleCount int64
	db.Table("alert_rule").Count(&ruleCount)
	if ruleCount != 0 {
		t.Fatalf("alert_rule rows = %d, want 0", ruleCount)
	}
	var events []AlertEvent
	if err := db.Table("alert_event").Order("id ASC").Find(&events).Error; err != nil {
		t.Fatalf("load events: %v", err)
	}
	// Recovered history kept; the active event deleted.
	if len(events) != 1 || events[0].ID != active.ID || events[0].EndTs == 0 {
		t.Fatalf("events = %+v, want only the recovered event kept", events)
	}
}

func TestGormUpdateRuleKeepsRuntimeState(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	store := NewGormStore(db)
	rule := seedRule(t, db)

	// Evaluator writes runtime state.
	if err := store.UpdateRuleMetrics(ctx, rule.ID, 7, "2026-12-16 10:00:00"); err != nil {
		t.Fatalf("UpdateRuleMetrics: %v", err)
	}
	if err := store.UpdateRulePending(ctx, rule.ID, 111, 222); err != nil {
		t.Fatalf("UpdateRulePending: %v", err)
	}

	// CRUD update changes only config columns.
	rule.Name = "renamed"
	rule.Threshold = 9
	rule.UpdatedAt = "2026-12-16 11:00:00"
	if err := store.UpdateRule(ctx, &rule); err != nil {
		t.Fatalf("UpdateRule: %v", err)
	}

	got, err := store.FindRule(ctx, rule.ID)
	if err != nil {
		t.Fatalf("FindRule: %v", err)
	}
	if got.Name != "renamed" || got.Threshold != 9 {
		t.Fatalf("config = %+v, want renamed/9", got)
	}
	if got.PendingSince != 111 || got.PendingLastHit != 222 {
		t.Fatalf("runtime pending = (%d,%d), want (111,222) preserved", got.PendingSince, got.PendingLastHit)
	}
	if got.LastValue == nil || *got.LastValue != 7 {
		t.Fatalf("last_value = %v, want 7 preserved", got.LastValue)
	}
}
