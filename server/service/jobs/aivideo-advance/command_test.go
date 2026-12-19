package aivideoadvance

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/aivideo"
)

// newStack wires a Command over a real aivideo.TaskService backed by memory
// doubles with a fixed clock, so tests exercise the real advance orchestration
// (claim → query → finish → store) with synthetic values only.
func newStack(now time.Time) (*Command, *aivideo.MemoryRepo, *aivideo.MemoryClient, *aivideo.MemoryLock) {
	repo := aivideo.NewMemoryRepo(func() time.Time { return now })
	client := aivideo.NewMemoryClient()
	store := aivideo.NewMemoryObjectStore()
	lock := aivideo.NewMemoryLock()
	svc := aivideo.New(repo,
		aivideo.ConfigFunc(func(context.Context) (aivideo.Config, error) {
			return aivideo.DefaultConfig(), nil
		}),
		client, store,
		aivideo.WithLock(lock),
		aivideo.WithNow(func() time.Time { return now }),
		aivideo.WithKeyGen(func(objID int32) string { return "upload/mpt/20260101/result.mp4" }),
	)
	cmd, err := New(svc)
	if err != nil {
		// A fully-wired svc can never be rejected; fail the test immediately.
		panic("newStack: " + err.Error())
	}
	return cmd, repo, client, lock
}

// seedRunning seeds one RUNNING task that advance can pick up.
func seedRunning(repo *aivideo.MemoryRepo, now time.Time) {
	submitted := now
	repo.SeedTask(aivideo.Task{
		ID:          1,
		Mid:         1,
		ObjID:       100,
		ObjName:     "测试影片",
		Subject:     "测试影片",
		Params:      `{"video_subject":"测试影片"}`,
		RemoteID:    "task-000000001",
		Status:      aivideo.StatusRunning,
		CreatedAt:   now,
		SubmittedAt: &submitted,
		UpdatedAt:   now,
	})
}

// errRepo overrides one Repository method to force a failure (DB-down
// simulation) while delegating the rest to the in-memory double.
type errRepo struct {
	*aivideo.MemoryRepo
	enabledErr error
	listErr    error
}

func (e *errRepo) IsEnabled(ctx context.Context) (bool, error) {
	if e.enabledErr != nil {
		return false, e.enabledErr
	}
	return e.MemoryRepo.IsEnabled(ctx)
}

func (e *errRepo) ListRunning(ctx context.Context, limit int) ([]aivideo.Task, error) {
	if e.listErr != nil {
		return nil, e.listErr
	}
	return e.MemoryRepo.ListRunning(ctx, limit)
}

// TestD07 is the D07 domain entry for the `aivideo:advance` command slice. It
// aggregates the acceptance cases (positive: enabled advances a task, disabled
// skips, busy skips; negative: invalid limit, nil service, zero-value command,
// enabled-read failure, advance failure all fail closed) so `go test -run
// '^TestD07$'` runs real cases (no zero-test pass). The V-numbered task-console
// rows and the cron auth are covered by the cmsplugin/aivideo package; this
// slice owns the command layer.
func TestD07(t *testing.T) {
	t.Run("enabled_advance_completes_task", testCompletesTask)
	t.Run("disabled_skips_without_touching_tasks", testDisabledSkips)
	t.Run("busy_round_skips", testBusySkips)
	t.Run("invalid_limit_rejected", testRejectsInvalidLimit)
	t.Run("nil_service_rejected", testNilServiceRejected)
	t.Run("zero_value_command_fails_closed", testZeroValueFailsClosed)
	t.Run("enabled_read_failure_fails_closed", testEnabledCheckFailsClosed)
	t.Run("advance_failure_fails_closed", testAdvanceFailureFailsClosed)
}

// testCompletesTask is the positive path: with the plugin enabled, one RUNNING
// task whose remote reports done is advanced to DONE, the result is downloaded
// to the object store, and the output is the v11 summary line.
func testCompletesTask(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	cmd, repo, client, _ := newStack(now)
	repo.SetEnabled(true)
	seedRunning(repo, now)

	client.SetQuery(func(string) (aivideo.QueryResult, error) {
		return aivideo.QueryResult{Progress: 100, Done: true, Path: "tasks/final.mp4"}, nil
	})
	client.SetDownload(func(string) ([]byte, error) {
		return []byte("synthetic video bytes"), nil
	})

	out, err := cmd.Run(context.Background(), 0)
	if err != nil {
		t.Fatalf("Run(enabled, done) err = %v, want nil (exit 0)", err)
	}
	if !strings.Contains(out, "完成 1") {
		t.Fatalf("Run output = %q, want summary containing 完成 1", out)
	}
	if got := client.QueryCalls(); len(got) != 1 || got[0] != "task-000000001" {
		t.Fatalf("QueryCalls = %v, want exactly one query of task-000000001", got)
	}
	task, _ := repo.FindTask(context.Background(), 1)
	if task == nil || task.Status != aivideo.StatusDone {
		t.Fatalf("task status = %v, want DONE(%d)", task, aivideo.StatusDone)
	}
}

// testDisabledSkips is the idle-path positive: a disabled (or not-installed)
// plugin skips with exit 0 and must not query or mutate any task.
func testDisabledSkips(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	cmd, repo, client, _ := newStack(now)
	repo.SetEnabled(false)
	seedRunning(repo, now)

	out, err := cmd.Run(context.Background(), 0)
	if err != nil {
		t.Fatalf("Run(disabled) err = %v, want nil (exit 0 skip)", err)
	}
	if !strings.Contains(out, "跳过") {
		t.Fatalf("Run(disabled) output = %q, want skip message", out)
	}
	if got := client.QueryCalls(); len(got) != 0 {
		t.Fatalf("QueryCalls = %v, want none (disabled must not touch tasks)", got)
	}
	task, _ := repo.FindTask(context.Background(), 1)
	if task == nil || task.Status != aivideo.StatusRunning {
		t.Fatalf("task status = %v, want RUNNING (untouched)", task)
	}
}

// testBusySkips pins the whole-round lock semantics: when another node holds
// the advance lock, the command reports the skip line and exits 0, and no task
// is queried.
func testBusySkips(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	cmd, repo, client, lock := newStack(now)
	repo.SetEnabled(true)
	seedRunning(repo, now)
	lock.Hold() // simulate another node holding the whole-round lock

	out, err := cmd.Run(context.Background(), 0)
	if err != nil {
		t.Fatalf("Run(busy) err = %v, want nil (exit 0 skip)", err)
	}
	if !strings.Contains(out, "另一个节点正在推进") {
		t.Fatalf("Run(busy) output = %q, want busy skip message", out)
	}
	if got := client.QueryCalls(); len(got) != 0 {
		t.Fatalf("QueryCalls = %v, want none (busy round must not touch tasks)", got)
	}
}

// testRejectsInvalidLimit pins the --limit validation: an out-of-range limit is
// rejected (exit non-zero), mirroring v11's <error> output on a bad --limit.
func testRejectsInvalidLimit(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	cmd, _, _, _ := newStack(now)

	for _, lim := range []int{-1, 21} {
		if _, err := cmd.Run(context.Background(), lim); err == nil {
			t.Fatalf("Run(limit=%d) err = nil, want non-nil (out-of-range rejected)", lim)
		}
	}
}

// testNilServiceRejected pins fail-closed construction: New(nil) must return
// ErrNoService, never a memory-disabled stub that would report a healthy
// "plugin not enabled" skip while the real production wiring is missing.
func testNilServiceRejected(t *testing.T) {
	cmd, err := New(nil)
	if err == nil {
		t.Fatalf("New(nil) err = nil, want ErrNoService (fail closed)")
	}
	if !errors.Is(err, ErrNoService) {
		t.Fatalf("New(nil) err = %v, want ErrNoService", err)
	}
	if cmd != nil {
		t.Fatalf("New(nil) cmd = %v, want nil", cmd)
	}
}

// testZeroValueFailsClosed pins the zero-value defense: a bare &Command{} (or a
// nil *Command) must return ErrNoService from Run rather than nil-dereference.
func testZeroValueFailsClosed(t *testing.T) {
	var zero *Command
	if _, err := zero.Run(context.Background(), 0); !errors.Is(err, ErrNoService) {
		t.Fatalf("(*Command)(nil).Run err = %v, want ErrNoService", err)
	}
	if _, err := (&Command{}).Run(context.Background(), 0); !errors.Is(err, ErrNoService) {
		t.Fatalf("(&Command{}).Run err = %v, want ErrNoService", err)
	}
}

// testEnabledCheckFailsClosed pins fail-closed on a plugin-status read failure:
// the command must return an error, never a fake skip (which would look like a
// healthy idle no-op while the DB is down).
func testEnabledCheckFailsClosed(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	repo := &errRepo{MemoryRepo: aivideo.NewMemoryRepo(func() time.Time { return now }), enabledErr: errors.New("db down")}
	client := aivideo.NewMemoryClient()
	svc := aivideo.New(repo,
		aivideo.ConfigFunc(func(context.Context) (aivideo.Config, error) { return aivideo.DefaultConfig(), nil }),
		client, aivideo.NewMemoryObjectStore(),
	)
	cmd, err := New(svc)
	if err != nil {
		t.Fatalf("New(svc) err = %v, want nil", err)
	}

	_, err = cmd.Run(context.Background(), 0)
	if err == nil {
		t.Fatalf("Run(enabled-read failure) err = nil, want non-nil (fail closed)")
	}
	if !strings.Contains(err.Error(), "read plugin status") {
		t.Fatalf("Run(enabled-read failure) err = %q, want wrapped plugin-status error", err)
	}
}

// testAdvanceFailureFailsClosed pins fail-closed on an advance failure: a
// repository read failure mid-advance must surface as a non-nil error, never a
// fake success summary.
func testAdvanceFailureFailsClosed(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	repo := &errRepo{MemoryRepo: aivideo.NewMemoryRepo(func() time.Time { return now }), listErr: errors.New("db down")}
	repo.SetEnabled(true)
	seedRunning(repo.MemoryRepo, now)

	client := aivideo.NewMemoryClient()
	svc := aivideo.New(repo,
		aivideo.ConfigFunc(func(context.Context) (aivideo.Config, error) { return aivideo.DefaultConfig(), nil }),
		client, aivideo.NewMemoryObjectStore(),
	)
	cmd, err := New(svc)
	if err != nil {
		t.Fatalf("New(svc) err = %v, want nil", err)
	}

	_, err = cmd.Run(context.Background(), 0)
	if err == nil {
		t.Fatalf("Run(advance failure) err = nil, want non-nil (fail closed)")
	}
	if !strings.Contains(err.Error(), "aivideo:advance:") {
		t.Fatalf("Run(advance failure) err = %q, want command-prefixed error", err)
	}
}
