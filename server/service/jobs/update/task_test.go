package update

import (
	"context"
	"sync"
	"testing"
	"time"
)

func validTaskCreate(now time.Time) TaskCreate {
	return TaskCreate{
		Action:           actionInstall,
		Channel:          channelSecurity,
		Version:          "1.1.0",
		Sequence:         1,
		ArtifactSHA256:   sha256Hex([]byte("artifact")),
		ManifestSHA256:   sha256Hex([]byte("manifest")),
		ManifestEnvelope: `{"schema":"cmsai.update.envelope/1"}`,
		RequestedBy:      0,
		Deadline:         now.Add(2 * time.Hour),
		Actor:            "scheduler:auto-security",
	}
}

func newTaskSvc(t *testing.T) (*UpdateTaskService, *GormStore, *time.Time) {
	t.Helper()
	db := openTestDB(t)
	store := NewGormStore(db)
	audit := NewAuditService(store)
	state := NewStateService(store, audit)
	svc := NewUpdateTaskService(store, state, audit)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	svc.now = func() time.Time { return now }
	return svc, store, &now
}

func TestTaskRejectsURLPathShell(t *testing.T) {
	cases := []struct {
		name  string
		value string
	}{
		{"url", "https://evil.example/x"},
		{"url-short", "http://x"},
		{"scheme", "ftp://x"},
		{"absolute-path", "/etc/passwd"},
		{"relative-path", "./malicious"},
		{"parent-path", "../etc"},
		{"tilde-path", "~/x"},
		{"backslash", `C:\windows`},
		{"semicolon", "a;rm -rf /"},
		{"pipe", "a|sh"},
		{"dollar", "$(whoami)"},
		{"backtick", "a`id`"},
		{"space", "a b"},
		{"redirect", "a>out"},
		// Review probes (P1): previously-accepted unsafe inputs must now be
		// rejected — relative paths without a ./ prefix, Windows drive paths,
		// scheme-less URLs and shell wildcards/expansion metacharacters.
		{"relative-noslash", "etc/passwd"},
		{"relative-subdir", "foo/bar"},
		{"relative-sub", "sub/dir"},
		{"windows-drive", "C:/x"},
		{"no-scheme-url", "example.com/manifest"},
		{"wildcard", "*.go"},
		{"question", "a?b"},
		{"bang", "!x"},
		{"tilde-home", "~root"},
		{"dot-domain", "example.com"},
	}
	for _, c := range cases {
		if err := RejectUnsafeInput("value", c.value); err == nil {
			t.Errorf("expected reject of %s %q", c.name, c.value)
		}
	}
	// Safe inputs pass.
	for _, ok := range []string{"host-1", "admin:123", "scheduler:auto-security", "cli", "update_executor_timeout", "ABCDEFGHJKMNPQRSTVWXYZ0123456789"} {
		if err := RejectUnsafeInput("value", ok); err != nil {
			t.Errorf("expected accept of %q, got %v", ok, err)
		}
	}
}

func TestTaskServiceMethodsRejectUnsafeInput(t *testing.T) {
	svc, _, _ := newTaskSvc(t)
	ctx := context.Background()

	if _, err := svc.ClaimNext(ctx, "https://evil"); Code(err) == "" {
		t.Fatalf("expected claimNext to reject URL executor")
	}
	if _, err := svc.Heartbeat(ctx, "/etc/passwd", "host-1"); Code(err) == "" {
		t.Fatalf("expected heartbeat to reject path task id")
	}
	if err := svc.Finish(ctx, "A;rm -rf /", true, "", "cli"); Code(err) == "" {
		t.Fatalf("expected finish to reject shell task id")
	}

	// Review probes (P1): the review showed these were still accepted by the
	// service methods. They must now be rejected with a machine code.
	if _, err := svc.ClaimNext(ctx, "etc/passwd"); Code(err) == "" {
		t.Fatalf("expected claimNext to reject relative path executor")
	}
	if _, err := svc.ClaimNext(ctx, "example.com"); Code(err) == "" {
		t.Fatalf("expected claimNext to reject scheme-less URL executor")
	}
	if _, err := svc.ClaimNext(ctx, "*.go"); Code(err) == "" {
		t.Fatalf("expected claimNext to reject shell wildcard executor")
	}
	if _, err := svc.Heartbeat(ctx, "a?b", "host-1"); Code(err) == "" {
		t.Fatalf("expected heartbeat to reject wildcard task id")
	}
}

// TestTaskCreateRejectsUnsafeActor locks the review finding that CreateTask
// accepted Actor="sub/dir": the Web path must reject URL/path/shell actor
// fragments before any row is written.
func TestTaskCreateRejectsUnsafeActor(t *testing.T) {
	svc, store, now := newTaskSvc(t)
	ctx := context.Background()

	for _, actor := range []string{"sub/dir", "C:/x", "example.com/manifest", "*.go", "~root", "!x"} {
		c := validTaskCreate(*now)
		c.Actor = actor
		if _, err := svc.CreateTask(ctx, c); Code(err) == "" {
			t.Fatalf("expected CreateTask to reject unsafe actor %q", actor)
		}
	}
	if n := countTasks(t, store.db); n != 0 {
		t.Fatalf("expected zero task rows after unsafe actor rejections, got %d", n)
	}
}

func TestTaskClaimHeartbeatLease(t *testing.T) {
	svc, store, now := newTaskSvc(t)
	ctx := context.Background()

	task, err := svc.CreateTask(ctx, validTaskCreate(*now))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if task.Status != statusQueued || task.TaskID == "" {
		t.Fatalf("unexpected created task: %+v", task)
	}

	claimed, err := svc.ClaimNext(ctx, "host-1")
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if claimed == nil || claimed.TaskID != task.TaskID {
		t.Fatalf("expected the queued task to be claimed, got %+v", claimed)
	}
	if claimed.Status != statusInstalling || claimed.ClaimedBy != "host-1" {
		t.Fatalf("unexpected claimed state: %+v", claimed)
	}
	if claimed.Attempts != 1 {
		t.Fatalf("expected attempts=1, got %d", claimed.Attempts)
	}
	if claimed.ClaimedAt.IsZero() || claimed.HeartbeatAt.IsZero() {
		t.Fatalf("expected lease timestamps set: %+v", claimed)
	}

	// Heartbeat by the owner advances heartbeat_at.
	*now = now.Add(30 * time.Second)
	ok, err := svc.Heartbeat(ctx, task.TaskID, "host-1")
	if err != nil || !ok {
		t.Fatalf("heartbeat: ok=%v err=%v", ok, err)
	}
	got, _ := store.GetTask(ctx, task.TaskID)
	if !got.HeartbeatAt.Equal(*now) {
		t.Fatalf("expected heartbeat_at advanced to %v, got %v", *now, got.HeartbeatAt)
	}

	// Heartbeat by a different executor fails.
	ok, err = svc.Heartbeat(ctx, task.TaskID, "host-2")
	if err != nil || ok {
		t.Fatalf("expected wrong-executor heartbeat to fail, ok=%v err=%v", ok, err)
	}
}

func TestTaskStaleHeartbeatReap(t *testing.T) {
	svc, store, now := newTaskSvc(t)
	ctx := context.Background()

	task, err := svc.CreateTask(ctx, validTaskCreate(*now))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := svc.ClaimNext(ctx, "host-1"); err != nil {
		t.Fatalf("claim: %v", err)
	}

	// Advance past the heartbeat timeout so the lease is stale.
	*now = now.Add(20 * time.Minute)
	n, err := svc.FailStale(ctx, 10*time.Minute)
	if err != nil {
		t.Fatalf("failStale: %v", err)
	}
	if n != 1 {
		t.Fatalf("expected 1 reaped task, got %d", n)
	}
	got, _ := store.GetTask(ctx, task.TaskID)
	if got.Status != statusInstallFailed || got.ErrorCode != CodeExecutorTimeout {
		t.Fatalf("expected install_failed/update_executor_timeout, got %+v", got)
	}
}

func TestTaskConcurrentClaimOneWins(t *testing.T) {
	svc, store, now := newTaskSvc(t)
	ctx := context.Background()

	// Two queued tasks; the site-level mutex allows only one in-flight install.
	c1 := validTaskCreate(*now)
	c2 := validTaskCreate(*now)
	c2.Version = "1.2.0"
	c2.Sequence = 2
	if _, err := svc.CreateTask(ctx, c1); err != nil {
		t.Fatalf("create c1: %v", err)
	}
	if _, err := svc.CreateTask(ctx, c2); err != nil {
		t.Fatalf("create c2: %v", err)
	}

	var wg sync.WaitGroup
	results := make([]*Task, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			task, err := svc.ClaimNext(ctx, "host-1")
			if err != nil {
				t.Errorf("claim %d: %v", i, err)
				return
			}
			results[i] = task
		}(i)
	}
	wg.Wait()

	var claimed, nilCount int
	for _, r := range results {
		if r == nil {
			nilCount++
		} else {
			claimed++
		}
	}
	if claimed != 1 || nilCount != 1 {
		t.Fatalf("expected exactly one claim winner (one nil loser), got claimed=%d nil=%d", claimed, nilCount)
	}
	// The claimed task was claimed exactly once (attempts=1).
	for _, r := range results {
		if r != nil && r.Attempts != 1 {
			t.Fatalf("expected attempts=1 on winner, got %d", r.Attempts)
		}
	}
	// No duplicate claim: the other task is still queued.
	var queued int64
	store.db.Model(&updateTaskRow{}).Where("status = ?", statusQueued).Count(&queued)
	if queued != 1 {
		t.Fatalf("expected one queued task remaining, got %d", queued)
	}
}

func TestTaskLifecycleTransitions(t *testing.T) {
	svc, store, now := newTaskSvc(t)
	ctx := context.Background()

	// install → claim → finish(success) → installed.
	task, _ := svc.CreateTask(ctx, validTaskCreate(*now))
	if _, err := svc.ClaimNext(ctx, "host-1"); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := svc.Finish(ctx, task.TaskID, true, "", "host-1"); err != nil {
		t.Fatalf("finish: %v", err)
	}
	got, _ := store.GetTask(ctx, task.TaskID)
	if got.Status != statusInstalled {
		t.Fatalf("expected installed, got %s", got.Status)
	}
	// installed → rollback → rolled_back.
	if err := svc.Rollback(ctx, task.TaskID, "host-1"); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	got, _ = store.GetTask(ctx, task.TaskID)
	if got.Status != statusRolledBack {
		t.Fatalf("expected rolled_back, got %s", got.Status)
	}

	// Invalid transition (rolled_back has no outgoing edges) is rejected.
	if err := svc.Finish(ctx, task.TaskID, true, "", "host-1"); Code(err) != CodeInvalidTransition {
		t.Fatalf("expected invalid_transition, got %v", err)
	}
}

func TestTaskCancelQueuedAndInstalling(t *testing.T) {
	svc, store, now := newTaskSvc(t)
	ctx := context.Background()

	// queued → cancel → cancelled.
	q := validTaskCreate(*now)
	task, _ := svc.CreateTask(ctx, q)
	status, err := svc.Cancel(ctx, task.TaskID, "admin:1")
	if err != nil || status != statusCancelled {
		t.Fatalf("cancel queued: status=%s err=%v", status, err)
	}

	// installing → cancel → cancel_requested.
	q2 := validTaskCreate(*now)
	q2.Version = "1.3.0"
	task2, _ := svc.CreateTask(ctx, q2)
	if _, err := svc.ClaimNext(ctx, "host-1"); err != nil {
		t.Fatalf("claim: %v", err)
	}
	status, err = svc.Cancel(ctx, task2.TaskID, "admin:1")
	if err != nil || status != statusCancelRequested {
		t.Fatalf("cancel installing: status=%s err=%v", status, err)
	}
	got, _ := store.GetTask(ctx, task2.TaskID)
	if got.Status != statusCancelRequested {
		t.Fatalf("expected cancel_requested, got %s", got.Status)
	}
}

func TestTaskCreateIdempotentByVersion(t *testing.T) {
	svc, store, now := newTaskSvc(t)
	ctx := context.Background()

	c := validTaskCreate(*now)
	first, err := svc.CreateTask(ctx, c)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	second, err := svc.CreateTask(ctx, c)
	if err != nil {
		t.Fatalf("duplicate create: %v", err)
	}
	if first.TaskID != second.TaskID {
		t.Fatalf("expected same task returned, got %s vs %s", first.TaskID, second.TaskID)
	}
	if n := countTasks(t, store.db); n != 1 {
		t.Fatalf("expected exactly one task row, got %d", n)
	}
}
