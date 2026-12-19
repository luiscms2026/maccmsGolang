package statrollup

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// TestD15 is the D15 domain acceptance entry for the stat:rollup command slice
// (docs/AGENTS.md requires a real TestDxx entry per slice; run with
// `go test ./service/jobs/stat-rollup/... -run '^TestD15$' -count=1 -v`). It
// exercises the real Handler over the real GormStore (SQLite) — not the
// in-memory store — so a `-run '^TestD15$'` run is never empty and proves the
// command is the "real handler", not a stub.
//
// stat:rollup is a cron command, not an HTTP endpoint, so it has no V row in
// trace.tsv and no G row in cases.tsv (like stat:prune); its acceptance is the
// command's own semantics (15-ops.md 第 B/D 节 + StatRollup / StatRollupService
// 类文档, and the v11 tests/Feature/Analytics/StatRollupServiceTest.php /
// StatRollupCommandTest.php):
//
//  1. `stat:rollup --granularity=hour|day [--at=]` computes pv/uv/session/
//     bounce/event_counts into stat_hour / stat_day, with UV =
//     COUNT(DISTINCT non-empty visitor_id) (issue #1950) and bounce = sessions
//     whose lifetime stat_pv count <= 1;
//  2. replaying the same bucket converges to exactly one row with stable counts
//     (DELETE+INSERT idempotent), never a second row;
//  3. a missing/invalid --granularity or a malformed --at returns a non-nil
//     error (→ non-zero exit) and writes nothing (fail-closed).
func TestD15(t *testing.T) {
	t.Run("stat_rollup", func(t *testing.T) {
		t.Run("hour_rollup_replay_idempotent", testD15HourRollupReplayIdempotent)
		t.Run("day_rollup_replay_idempotent", testD15DayRollupReplayIdempotent)
		t.Run("invalid_granularity_fails_closed", testD15InvalidGranularityFailsClosed)
		t.Run("invalid_at_fails_closed", testD15InvalidAtFailsClosed)
	})
}

// testD15HourRollupReplayIdempotent drives the full command path
// (ParseArgs → Handler.Run → GormStore) twice over the same synthetic detail
// data and asserts the hour aggregation contract and the DELETE+INSERT
// idempotency.
func testD15HourRollupReplayIdempotent(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	seedGormSession(t, db, "sA", "v1", "2026-09-20 13:05:00")
	seedGormSession(t, db, "sB", "v1", "2026-09-20 13:10:00")
	seedGormSession(t, db, "sC", "v2", "2026-09-20 13:15:00")
	seedGormPV(t, db, "sA", "2026-09-20 13:06:00")
	seedGormPV(t, db, "sA", "2026-09-20 13:06:30")
	seedGormPV(t, db, "sC", "2026-09-20 13:16:00")
	seedGormPV(t, db, "orphan", "2026-09-20 13:20:00")
	seedGormEvent(t, db, "vod_play_start", "2026-09-20 13:07:00")
	seedGormEvent(t, db, "vod_play_start", "2026-09-20 13:09:00")
	seedGormEvent(t, db, "search_submit", "2026-09-20 13:11:00")

	h := NewHandler(NewGormStore(db), WithClock(fixedNow))

	args, err := ParseArgs([]string{"--granularity=hour", "--at=2026-09-20 13:00"})
	if err != nil {
		t.Fatalf("ParseArgs: %v", err)
	}

	first, err := h.Run(ctx, args.Granularity, args.At)
	if err != nil {
		t.Fatalf("first Run: %v", err)
	}
	want := "已计算 hour 聚合（bucket=2026-09-20 13:00:00）：pv=4 uv=2 session=3 bounce=2 events=2"
	if first != want {
		t.Fatalf("first Run output = %q, want %q", first, want)
	}

	second, err := h.Run(ctx, args.Granularity, args.At)
	if err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if second != first {
		t.Fatalf("replay output drifted:\nfirst =%q\nsecond=%q", first, second)
	}

	var n int64
	if err := db.Table("stat_hour").Where("bucket_start = ?", "2026-09-20 13:00:00").Count(&n).Error; err != nil {
		t.Fatalf("count stat_hour: %v", err)
	}
	if n != 1 {
		t.Fatalf("stat_hour rows = %d, want exactly 1", n)
	}

	var row struct {
		PvCount   int    `gorm:"column:pv_count"`
		UvCount   int    `gorm:"column:uv_count"`
		Session   int    `gorm:"column:session_count"`
		Bounce    int    `gorm:"column:bounce_session_count"`
		EventJSON string `gorm:"column:event_counts"`
	}
	if err := db.Table("stat_hour").
		Select("pv_count", "uv_count", "session_count", "bounce_session_count", "event_counts").
		Where("bucket_start = ?", "2026-09-20 13:00:00").
		Scan(&row).Error; err != nil {
		t.Fatalf("read stat_hour: %v", err)
	}
	if row.PvCount != 4 || row.UvCount != 2 || row.Session != 3 || row.Bounce != 2 {
		t.Fatalf("persisted counts = pv:%d uv:%d session:%d bounce:%d, want 4/2/3/2",
			row.PvCount, row.UvCount, row.Session, row.Bounce)
	}
	var events map[string]int
	if err := json.Unmarshal([]byte(row.EventJSON), &events); err != nil {
		t.Fatalf("event_counts JSON %q: %v", row.EventJSON, err)
	}
	if events["vod_play_start"] != 2 || events["search_submit"] != 1 {
		t.Fatalf("event_counts = %v, want vod_play_start=2 search_submit=1", events)
	}
}

// testD15DayRollupReplayIdempotent drives the day-granularity command path and
// asserts the same idempotency contract over stat_day.
func testD15DayRollupReplayIdempotent(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	seedGormSession(t, db, "sA", "v1", "2026-09-20 08:00:00")
	seedGormSession(t, db, "sB", "v2", "2026-09-20 23:59:00")
	seedGormSession(t, db, "sC", "v3", "2026-09-21 00:00:00") // next day, excluded
	seedGormPV(t, db, "sA", "2026-09-20 08:01:00")
	seedGormPV(t, db, "sB", "2026-09-20 23:59:30")
	seedGormEvent(t, db, "search_submit", "2026-09-20 08:02:00")

	h := NewHandler(NewGormStore(db), WithClock(fixedNow))

	args, err := ParseArgs([]string{"--granularity=day", "--at=2026-09-20"})
	if err != nil {
		t.Fatalf("ParseArgs: %v", err)
	}

	first, err := h.Run(ctx, args.Granularity, args.At)
	if err != nil {
		t.Fatalf("first Run: %v", err)
	}
	want := "已计算 day 聚合（bucket=2026-09-20）：pv=2 uv=2 session=2 bounce=2 events=1"
	if first != want {
		t.Fatalf("first Run output = %q, want %q", first, want)
	}

	if _, err := h.Run(ctx, args.Granularity, args.At); err != nil {
		t.Fatalf("second Run: %v", err)
	}

	var n int64
	if err := db.Table("stat_day").Where("bucket_date = ?", "2026-09-20").Count(&n).Error; err != nil {
		t.Fatalf("count stat_day: %v", err)
	}
	if n != 1 {
		t.Fatalf("stat_day rows = %d, want exactly 1", n)
	}
}

// testD15InvalidGranularityFailsClosed drives the command's fail-closed path
// over the real GormStore: a missing/invalid --granularity returns a non-nil
// error (→ non-zero exit) and writes nothing, mirroring the v11 CLI tests
// "缺失 --granularity 返回非 0 退出码" and "--granularity=week 返回非 0".
func testD15InvalidGranularityFailsClosed(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	seedGormSession(t, db, "sA", "v1", "2026-09-20 09:05:00")
	seedGormPV(t, db, "sA", "2026-09-20 09:06:00")

	h := NewHandler(NewGormStore(db), WithClock(fixedNow))

	for _, gran := range []string{"", "week"} {
		out, err := h.Run(ctx, gran, "")
		if !errors.Is(err, ErrInvalidGranularity) {
			t.Fatalf("Run(granularity=%q) err = %v, want ErrInvalidGranularity", gran, err)
		}
		if out != "" {
			t.Fatalf("Run(granularity=%q) output = %q, want empty", gran, out)
		}
	}
	var hourN, dayN int64
	if err := db.Table("stat_hour").Count(&hourN).Error; err != nil {
		t.Fatalf("count stat_hour: %v", err)
	}
	if err := db.Table("stat_day").Count(&dayN).Error; err != nil {
		t.Fatalf("count stat_day: %v", err)
	}
	if hourN != 0 || dayN != 0 {
		t.Fatalf("after invalid granularity: stat_hour=%d stat_day=%d, want 0/0", hourN, dayN)
	}
}

// testD15InvalidAtFailsClosed drives the --at validation over the real
// GormStore: a malformed --at returns a non-nil error and writes nothing.
func testD15InvalidAtFailsClosed(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	seedGormSession(t, db, "sA", "v1", "2026-09-20 09:05:00")
	seedGormPV(t, db, "sA", "2026-09-20 09:06:00")

	h := NewHandler(NewGormStore(db), WithClock(fixedNow))

	out, err := h.Run(ctx, GranularityHour, "bogus")
	if !errors.Is(err, ErrInvalidAt) {
		t.Fatalf("Run(--at=bogus) err = %v, want ErrInvalidAt", err)
	}
	if out != "" {
		t.Fatalf("Run(--at=bogus) output = %q, want empty", out)
	}
	var n int64
	if err := db.Table("stat_hour").Count(&n).Error; err != nil {
		t.Fatalf("count stat_hour: %v", err)
	}
	if n != 0 {
		t.Fatalf("stat_hour rows after invalid --at = %d, want 0", n)
	}
}
