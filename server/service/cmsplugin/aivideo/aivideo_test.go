package aivideo

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// fixedClock is a controllable clock for deterministic tests.
type fixedClock struct{ t time.Time }

func (c *fixedClock) Now() time.Time { return c.t }

// newTestStack wires a TaskService over memory doubles with a fixed clock and a
// deterministic result-key generator.
func newTestStack(now time.Time, cfg ConfigProvider) (*TaskService, *MemoryRepo, *MemoryClient, *MemoryObjectStore, *MemoryLock, *MemoryLimiter) {
	clock := &fixedClock{t: now}
	repo := NewMemoryRepo(clock.Now)
	client := NewMemoryClient()
	store := NewMemoryObjectStore()
	lock := NewMemoryLock()
	limiter := NewMemoryLimiter()
	svc := New(repo, cfg, client, store,
		WithLock(lock),
		WithNow(clock.Now),
		WithKeyGen(func(objID int32) string {
			return fmt.Sprintf("upload/mpt/20260101/key%d.mp4", objID)
		}),
	)
	return svc, repo, client, store, lock, limiter
}

func configWithCronToken(token string) ConfigProvider {
	return ConfigFunc(func(context.Context) (Config, error) {
		c := DefaultConfig()
		c.CronToken = token
		return c, nil
	})
}

func adminFor(svc *TaskService, limiter RateLimiter) *AdminService {
	return NewAdminService(svc, limiter)
}

// seedRunning seeds one RUNNING task that advance can pick up.
func seedRunning(repo *MemoryRepo, now time.Time) Task {
	t := Task{
		ID:        1,
		Mid:       1,
		ObjID:     100,
		ObjName:   "测试影片",
		Subject:   "测试影片",
		Params:    `{"video_subject":"测试影片"}`,
		RemoteID:  "task-000000001",
		Status:    StatusRunning,
		CreatedAt: now,
		UpdatedAt: now,
	}
	submitted := now
	t.SubmittedAt = &submitted
	repo.SeedTask(t)
	return t
}

// TestD07 is the D07 domain entry for the aivideo task-console slice. G08 is
// the cron authentication and config-masking acceptance; the advance-idempotency
// and drop-data orphan-reclaim assertions are the N074 acceptance.
func TestD07(t *testing.T) {
	t.Run("G08_cron_auth", func(t *testing.T) {
		t.Run("disabled_rejected_404", testCronDisabled)
		t.Run("provided_empty_403", testCronProvidedEmpty)
		t.Run("provided_short_403", testCronProvidedShort)
		t.Run("provided_wrong_403", testCronProvidedWrong)
		t.Run("configured_empty_403", testCronConfiguredEmpty)
		t.Run("configured_short_403", testCronConfiguredShort)
		t.Run("correct_token_200", testCronCorrectToken)
	})
	t.Run("disabled_admin_actions_rejected", func(t *testing.T) {
		t.Run("submit_plugin_not_enabled", testSubmitDisabled)
		t.Run("advance_plugin_not_enabled", testAdvanceDisabled)
	})
	t.Run("advance_idempotent", func(t *testing.T) {
		t.Run("busy_lock_does_not_touch", testAdvanceBusyLock)
		t.Run("done_not_readvanced", testAdvanceDoneNotReadvanced)
		t.Run("claim_single_winner", testClaimSingleWinner)
	})
	t.Run("drop_data_orphan_reclaim", func(t *testing.T) {
		t.Run("drop_data_purges_orphans", testDropDataPurgesOrphans)
		t.Run("plain_uninstall_no_purge", testPlainUninstallNoPurge)
	})
}

func testCronDisabled(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	svc, repo, _, _, _, limiter := newTestStack(now, configWithCronToken("0123456789abcdef0123456789"))
	repo.SetEnabled(false)
	a := adminFor(svc, limiter)

	_, err := a.Cron(context.Background(), "1.2.3.4", "0123456789abcdef0123456789", 0)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Cron(disabled) err = %v, want ErrNotFound", err)
	}
	if got := Code(err); got != CodeNotFound {
		t.Fatalf("machine code = %q, want %q", got, CodeNotFound)
	}
}

func testCronProvidedEmpty(t *testing.T) {
	testCronForbidden(t, "", "provided empty token")
}

func testCronProvidedShort(t *testing.T) {
	testCronForbidden(t, "short", "provided short token")
}

func testCronProvidedWrong(t *testing.T) {
	testCronForbidden(t, "wrong-token-000000000", "provided wrong token")
}

func testCronConfiguredEmpty(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	svc, repo, _, _, _, limiter := newTestStack(now, configWithCronToken(""))
	repo.SetEnabled(true)
	a := adminFor(svc, limiter)

	_, err := a.Cron(context.Background(), "1.2.3.4", "whatever", 0)
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("Cron(empty configured) err = %v, want ErrForbidden", err)
	}
}

func testCronConfiguredShort(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	svc, repo, _, _, _, limiter := newTestStack(now, configWithCronToken("short"))
	repo.SetEnabled(true)
	a := adminFor(svc, limiter)

	_, err := a.Cron(context.Background(), "1.2.3.4", "short", 0)
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("Cron(short configured) err = %v, want ErrForbidden", err)
	}
}

func testCronForbidden(t *testing.T, provided, label string) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	svc, repo, _, _, _, limiter := newTestStack(now, configWithCronToken("0123456789abcdef0123456789"))
	repo.SetEnabled(true)
	a := adminFor(svc, limiter)

	_, err := a.Cron(context.Background(), "1.2.3.4", provided, 0)
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("Cron(%s) err = %v, want ErrForbidden", label, err)
	}
	if got := Code(err); got != CodeForbidden {
		t.Fatalf("machine code = %q, want %q", got, CodeForbidden)
	}
}

func testCronCorrectToken(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	svc, repo, client, store, _, limiter := newTestStack(now, configWithCronToken("0123456789abcdef0123456789"))
	repo.SetEnabled(true)
	seedRunning(repo, now)

	client.SetQuery(func(remoteID string) (QueryResult, error) {
		return QueryResult{Progress: 100, Done: true, Path: "tasks/final.mp4"}, nil
	})
	client.SetDownload(func(relPath string) ([]byte, error) {
		return []byte("synthetic video bytes"), nil
	})

	a := adminFor(svc, limiter)
	counts, err := a.Cron(context.Background(), "1.2.3.4", "0123456789abcdef0123456789", 0)
	if err != nil {
		t.Fatalf("Cron(correct token) err = %v, want nil (200)", err)
	}
	if counts.Done != 1 {
		t.Fatalf("counts.Done = %d, want 1", counts.Done)
	}
	if got := client.QueryCalls(); len(got) != 1 || got[0] != "task-000000001" {
		t.Fatalf("QueryCalls = %v, want exactly one query of task-000000001", got)
	}
	task, _ := repo.FindTask(context.Background(), 1)
	if task.Status != StatusDone {
		t.Fatalf("task status = %d, want DONE(%d)", task.Status, StatusDone)
	}
	if len(store.Objects()) != 1 {
		t.Fatalf("stored objects = %v, want exactly one result object", store.Objects())
	}
}

func testSubmitDisabled(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	svc, repo, _, _, _, limiter := newTestStack(now, nil)
	repo.SetEnabled(false)
	repo.SeedVod(Vod{ID: 1, Name: "影片", Sub: "副标题"})
	a := adminFor(svc, limiter)

	_, err := a.Submit(context.Background(), 1, 1, "主题", "脚本", nil)
	if !errors.Is(err, ErrNotEnabled) {
		t.Fatalf("Submit(disabled) err = %v, want ErrNotEnabled", err)
	}
	if got := Code(err); got != CodeNotEnabled {
		t.Fatalf("machine code = %q, want %q", got, CodeNotEnabled)
	}
}

func testAdvanceDisabled(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	svc, repo, _, _, _, limiter := newTestStack(now, nil)
	repo.SetEnabled(false)
	seedRunning(repo, now)
	a := adminFor(svc, limiter)

	_, err := a.Advance(context.Background(), 1)
	if !errors.Is(err, ErrNotEnabled) {
		t.Fatalf("Advance(disabled) err = %v, want ErrNotEnabled", err)
	}
}

func testAdvanceBusyLock(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	svc, repo, client, _, lock, _ := newTestStack(now, nil)
	repo.SetEnabled(true)
	seedRunning(repo, now)
	lock.Hold() // simulate another node holding the whole-round lock

	counts, err := svc.Advance(context.Background(), 0)
	if err != nil {
		t.Fatalf("Advance(busy) err = %v, want nil", err)
	}
	if counts.Busy != 1 {
		t.Fatalf("counts.Busy = %d, want 1", counts.Busy)
	}
	if got := client.QueryCalls(); len(got) != 0 {
		t.Fatalf("QueryCalls = %v, want none (busy round must not touch tasks)", got)
	}
	task, _ := repo.FindTask(context.Background(), 1)
	if task.Status != StatusRunning {
		t.Fatalf("task status = %d, want RUNNING (untouched)", task.Status)
	}
}

func testAdvanceDoneNotReadvanced(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	svc, repo, client, _, _, _ := newTestStack(now, nil)
	repo.SetEnabled(true)
	seedRunning(repo, now)

	client.SetQuery(func(string) (QueryResult, error) {
		return QueryResult{Progress: 100, Done: true, Path: "tasks/final.mp4"}, nil
	})
	client.SetDownload(func(string) ([]byte, error) { return []byte("video"), nil })

	// First advance completes the task.
	if _, err := svc.Advance(context.Background(), 0); err != nil {
		t.Fatalf("Advance() err = %v", err)
	}
	if got := client.QueryCalls(); len(got) != 1 {
		t.Fatalf("after first advance QueryCalls = %v, want 1", got)
	}

	// Second advance must not re-process the now-DONE task.
	counts, err := svc.Advance(context.Background(), 0)
	if err != nil {
		t.Fatalf("Advance() err = %v", err)
	}
	if counts.Checked != 0 || counts.Done != 0 {
		t.Fatalf("second advance counts = %+v, want no task picked (Checked=0 Done=0)", counts)
	}
	if got := client.QueryCalls(); len(got) != 1 {
		t.Fatalf("after second advance QueryCalls = %v, want still 1 (same task not advanced twice)", got)
	}
}

// TestAdvanceConcurrentOneRound exercises the whole-round lock under real
// concurrency: while the winner holds the lock (blocked inside a task query),
// a second advance round reports busy and touches nothing, so the single RUNNING
// task is queried exactly once.
func TestAdvanceConcurrentOneRound(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	svc, repo, client, _, _, _ := newTestStack(now, nil)
	repo.SetEnabled(true)
	seedRunning(repo, now)

	queryStarted := make(chan struct{})
	releaseQuery := make(chan struct{})
	client.SetQuery(func(string) (QueryResult, error) {
		close(queryStarted) // winner reached the query → lock is held
		<-releaseQuery
		return QueryResult{Progress: 5}, nil
	})

	winnerDone := make(chan struct{})
	var winnerCounts AdvanceCounts
	var winnerErr error
	go func() {
		defer close(winnerDone)
		winnerCounts, winnerErr = svc.Advance(context.Background(), 0)
	}()

	<-queryStarted

	// The loser advances while the winner still holds the lock.
	loserCounts, loserErr := svc.Advance(context.Background(), 0)
	if loserErr != nil {
		t.Fatalf("loser Advance err = %v, want nil", loserErr)
	}
	if loserCounts.Busy != 1 {
		t.Fatalf("loser counts.Busy = %d, want 1", loserCounts.Busy)
	}

	close(releaseQuery)
	<-winnerDone
	if winnerErr != nil {
		t.Fatalf("winner Advance err = %v, want nil", winnerErr)
	}
	_ = winnerCounts
	if got := len(client.QueryCalls()); got != 1 {
		t.Fatalf("QueryCalls = %d, want exactly 1 (the single task is advanced once)", got)
	}
}

func testClaimSingleWinner(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	repo := NewMemoryRepo(func() time.Time { return now })
	seedRunning(repo, now)

	won1, err := repo.ClaimRunning(context.Background(), 1, now)
	if err != nil || !won1 {
		t.Fatalf("first ClaimRunning = %v,%v want true,nil", won1, err)
	}
	// A second claim with the same seen timestamp must lose (the row is WORKING now).
	won2, err := repo.ClaimRunning(context.Background(), 1, now)
	if err != nil {
		t.Fatalf("second ClaimRunning err = %v", err)
	}
	if won2 {
		t.Fatalf("second ClaimRunning won, want false (a task is claimed exactly once per round)")
	}
}

func testDropDataPurgesOrphans(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	svc, repo, _, store, _, _ := newTestStack(now, nil)
	repo.SetEnabled(true)

	// Task 1: result key still referenced by a vod play address → preserved.
	repo.SeedTask(Task{ID: 1, Mid: 1, ObjID: 100, ResultURL: "upload/mpt/20260101/keep.mp4", Status: StatusDone, UpdatedAt: now})
	repo.SeedPlayURL(100, "https://cdn.invalid/upload/mpt/20260101/keep.mp4")
	// Task 2: orphan result key → reclaimed.
	repo.SeedTask(Task{ID: 2, Mid: 1, ObjID: 101, ResultURL: "upload/mpt/20260101/orphan.mp4", Status: StatusDone, UpdatedAt: now})
	// Task 3: a non-upload/mpt key → never touched by the reaper.
	repo.SeedTask(Task{ID: 3, Mid: 1, ObjID: 102, ResultURL: "https://outside.invalid/a.mp4", Status: StatusDone, UpdatedAt: now})
	// Task 4: shares the orphan key → the key is only judged after both are cleared.
	repo.SeedTask(Task{ID: 4, Mid: 1, ObjID: 103, ResultURL: "upload/mpt/20260101/orphan.mp4", Status: StatusDone, UpdatedAt: now})

	_ = store.Write(context.Background(), "upload/mpt/20260101/keep.mp4", []byte("keep"))
	_ = store.Write(context.Background(), "upload/mpt/20260101/orphan.mp4", []byte("orphan"))

	life := NewLifecycle(svc, nil)
	if err := life.BeforeUninstall(context.Background(), true); err != nil {
		t.Fatalf("BeforeUninstall(dropData=true) err = %v", err)
	}

	if !containsStr(store.Deleted(), "upload/mpt/20260101/orphan.mp4") {
		t.Fatalf("deleted keys = %v, want orphan key deleted", store.Deleted())
	}
	if containsStr(store.Deleted(), "upload/mpt/20260101/keep.mp4") {
		t.Fatalf("deleted keys = %v, must NOT delete the still-referenced key", store.Deleted())
	}
	if containsStr(store.Deleted(), "https://outside.invalid/a.mp4") {
		t.Fatalf("deleted keys = %v, must NOT delete a non-upload/mpt key", store.Deleted())
	}
	// All result_urls must be cleared so the drop can follow safely.
	task, _ := repo.FindTask(context.Background(), 1)
	if task.ResultURL != "" {
		t.Fatalf("task 1 result_url = %q, want cleared", task.ResultURL)
	}
}

func testPlainUninstallNoPurge(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	svc, repo, _, store, _, _ := newTestStack(now, nil)
	repo.SeedTask(Task{ID: 1, Mid: 1, ObjID: 100, ResultURL: "upload/mpt/20260101/x.mp4", Status: StatusDone, UpdatedAt: now})
	_ = store.Write(context.Background(), "upload/mpt/20260101/x.mp4", []byte("x"))

	life := NewLifecycle(svc, nil)
	if err := life.BeforeUninstall(context.Background(), false); err != nil {
		t.Fatalf("BeforeUninstall(dropData=false) err = %v", err)
	}
	if len(store.Deleted()) != 0 {
		t.Fatalf("deleted keys = %v, want none (plain uninstall keeps data)", store.Deleted())
	}
	task, _ := repo.FindTask(context.Background(), 1)
	if task.ResultURL != "upload/mpt/20260101/x.mp4" {
		t.Fatalf("task result_url = %q, want unchanged", task.ResultURL)
	}
}

// TestValidCronToken pins the fixed-length constant-time comparison: empty,
// short and mismatching tokens are rejected, the exact match is accepted.
func TestValidCronToken(t *testing.T) {
	const expected = "0123456789abcdef0123456789"
	cases := []struct {
		name     string
		expected string
		provided string
		want     bool
	}{
		{"expected_empty", "", expected, false},
		{"expected_short", "short", "short", false},
		{"provided_empty", expected, "", false},
		{"provided_short", expected, "short", false},
		{"mismatch", expected, "0123456789abcdefXXXXXXXXXX", false},
		{"match", expected, expected, true},
	}
	for _, c := range cases {
		if got := validCronToken(c.expected, c.provided); got != c.want {
			t.Errorf("%s: validCronToken(%q,%q) = %v, want %v", c.name, c.expected, c.provided, got, c.want)
		}
	}
}

// TestNormalizeConfig pins the config normalisation: defaults, clamping and the
// cron_token shape whitelist.
func TestNormalizeConfig(t *testing.T) {
	c := NormalizeConfig(nil, "zh-Hans")
	if c.Timeout != 20 || c.VideoCount != 1 || c.VideoAspect != "9:16" || c.PlayFrom != "aivideo" {
		t.Fatalf("defaults wrong: %+v", c)
	}
	if c.VoiceName != "zh-CN-YunxiNeural-Male" {
		t.Fatalf("default voice = %q, want zh-Hans default", c.VoiceName)
	}

	c = NormalizeConfig(map[string]any{
		"timeout":      float64(999),
		"video_count":  float64(99),
		"play_from":    "Bad From!",
		"cron_token":   "not a valid token with spaces",
		"script_mode":  "bogus",
		"video_source": "bogus",
	}, "en")
	if c.Timeout != 60 {
		t.Fatalf("timeout = %d, want clamped to 60", c.Timeout)
	}
	if c.VideoCount != 3 {
		t.Fatalf("video_count = %d, want clamped to 3", c.VideoCount)
	}
	if c.PlayFrom != "" {
		t.Fatalf("play_from = %q, want invalid rejected to empty", c.PlayFrom)
	}
	if c.CronToken != "" {
		t.Fatalf("cron_token = %q, want invalid rejected to empty", c.CronToken)
	}
	if c.ScriptMode != "template" || c.VideoSource != "pexels" {
		t.Fatalf("enum fallback wrong: script_mode=%q video_source=%q", c.ScriptMode, c.VideoSource)
	}
}
