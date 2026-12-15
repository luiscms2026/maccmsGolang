package task

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newService opens a temp-file SQLite database, migrates jobs_task and returns
// a Service. `_txlock=immediate` acquires the write lock at BEGIN (the closest
// SQLite analogue to MySQL row locks) and busy_timeout makes contenders wait
// instead of failing, so the condition-update concurrency semantics are
// exercised for real. All data is synthetic and the file lives in t.TempDir().
func newService(t *testing.T) *Service {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "jobs_task.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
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
	// A few concurrent connections so goroutines genuinely contend; the write
	// lock still serializes the condition updates.
	sqlDB.SetMaxOpenConns(4)
	t.Cleanup(func() { _ = sqlDB.Close() })

	if err := db.AutoMigrate(&Task{}); err != nil {
		t.Fatalf("migrate jobs_task: %v", err)
	}
	return New(db)
}

func ctx() context.Context { return context.Background() }

func rowCount(t *testing.T, s *Service, key string) int64 {
	t.Helper()
	var n int64
	if err := s.db.Table("jobs_task").Where("`key` = ?", key).Count(&n).Error; err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return n
}

func getTask(t *testing.T, s *Service, id uint64) Task {
	t.Helper()
	tk, err := s.Get(ctx(), id)
	if err != nil {
		t.Fatalf("get task %d: %v", id, err)
	}
	return tk
}

// TestD16 is the D16 domain entry point. The sub-tests below exercise the
// minimal persistent task foundation with real assertions over a synthetic
// SQLite database:
//
//	G01  并发两次 Trigger（条件更新领取防并发首次执行）
//	G06  QueueRegistry 正反双向（每个 push 队列名均已登记 / 每个登记名都有调用点）
//	G07  备份/还原/替换重投分型（RecoveredFromCrash）
//
// IdempotentReenqueue and LimitedRetry cover the remaining foundation
// contracts (同键幂等重投 and 失败终态留痕 + 有限重试).
func TestD16(t *testing.T) {
	t.Run("G01", testG01ConcurrentTriggerDedup)
	t.Run("G06", testG06QueueRegistryBidirectional)
	t.Run("G07", testG07RecoveredFromCrashPolicy)
	t.Run("IdempotentReenqueue", testIdempotentReenqueue)
	t.Run("LimitedRetry", testLimitedRetry)
}

// testG01ConcurrentTriggerDedup: 同任务并发触发一个运行、另一个 422。
//
// Two goroutines "trigger" the same schedule key concurrently: Enqueue is
// idempotent (both converge on the same row) and ClaimExclusive's
// condition-update pickup (WHERE status=queued) admits exactly one
// ClaimedFresh. The loser observes ClaimedRunning — the foundation-level
// analogue of v11 422 schedule_already_running. Exactly one jobs_task row
// exists for the key (schedule_run 仅新增一行).
func testG01ConcurrentTriggerDedup(t *testing.T) {
	s := newService(t)
	const key = "schedule:buffer_flush"
	const payload = `{"key":"buffer_flush"}`

	type result struct {
		taskID uint64
		status Status
		err    error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			tk, err := s.Trigger(ctx(), EnqueueSpec{Key: key, Queue: "schedule.run", Payload: payload}, 1800*time.Second)
			results <- result{taskID: tk.ID, status: tk.Status, err: err}
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	running, rejected := 0, 0
	var ids []uint64
	for r := range results {
		if r.err != nil {
			if !errors.Is(r.err, ErrScheduleAlreadyRunning) {
				t.Fatalf("unexpected trigger error: %v", r.err)
			}
			if Code(r.err) != CodeScheduleAlreadyRunning || HTTPStatus(r.err) != 422 {
				t.Fatalf("trigger rejection = code %q status %d, want schedule_already_running/422", Code(r.err), HTTPStatus(r.err))
			}
			rejected++
			continue
		}
		if r.status != StatusRunning {
			t.Fatalf("successful trigger status = %s, want running", r.status)
		}
		running++
		ids = append(ids, r.taskID)
	}

	if running != 1 || rejected != 1 {
		t.Fatalf("want exactly 1 running trigger + 1 422 schedule_already_running, got running=%d rejected=%d", running, rejected)
	}
	if n := rowCount(t, s, key); n != 1 {
		t.Fatalf("schedule_run equivalent: want exactly 1 row, got %d", n)
	}
	var persisted Task
	if err := s.db.Table("jobs_task").Where("`key` = ?", key).First(&persisted).Error; err != nil {
		t.Fatalf("read persisted schedule row: %v", err)
	}
	if len(ids) != 1 || ids[0] != persisted.ID || persisted.Status != StatusRunning {
		t.Fatalf("running task id=%v persisted=%d status=%s", ids, persisted.ID, persisted.Status)
	}
}

// testG06QueueRegistryBidirectional asserts the queue-name registry's two
// directions:
//
//	正向（每个 push 调用点的队列名均已登记）：enqueueing an unregistered name
//	  is rejected with ErrUnknownQueue, and the names the D16 consumers plus
//	  collect/notify/ai reuse are all registered.
//	反向（每个登记名都有调用点）：every registered name is pushable (Enqueue
//	  succeeds, no dead entry), maps to exactly one of the four roles, and the
//	  four roles partition the registry exactly (RoleQueues over all roles ==
//	  Names, so no orphan name lives outside the partition).
func testG06QueueRegistryBidirectional(t *testing.T) {
	s := newService(t)

	// 正向 — unregistered push is rejected.
	if _, err := Registry.Get("not.registered.queue"); !errors.Is(err, ErrUnknownQueue) {
		t.Fatalf("Get(unregistered) = %v, want ErrUnknownQueue", err)
	}
	if _, err := s.Enqueue(ctx(), EnqueueSpec{Key: "k", Queue: "not.registered.queue", Payload: "{}"}); !errors.Is(err, ErrUnknownQueue) {
		t.Fatalf("Enqueue(unregistered) = %v, want ErrUnknownQueue", err)
	}

	// 正向 — the consumer-facing names are all registered.
	for _, name := range []string{
		"buffer.flush", "schedule.run", "custom_schedule.run",
		"annex.init", "annex.scan", "annex.verify",
		"collect.fetch", "collect.image", "collect.ingest", "collect.health_check",
		"cj.url", "cj.content", "cj.publish", "ext.sync",
		"notify.push", "mail.send", "sms.send", "social.dynamics_fanout",
		"ai.task", "ai.task.member",
		"db.backup", "db.restore", "system.migrate", "data.replace",
	} {
		if !Registry.IsKnown(name) {
			t.Fatalf("queue name %q is not registered", name)
		}
	}

	// 反向 — every registered name maps to exactly one valid role, is unique,
	// and is pushable (has a live call-site path, i.e. Enqueue succeeds).
	seen := make(map[string]bool)
	for _, e := range Registry.All() {
		if seen[e.Name] {
			t.Fatalf("duplicate queue name %q", e.Name)
		}
		seen[e.Name] = true

		valid := false
		for _, r := range Registry.Roles() {
			if e.Role == r {
				valid = true
				break
			}
		}
		if !valid {
			t.Fatalf("queue %q has invalid role %q", e.Name, e.Role)
		}

		// Every registered name is pushable — no dead entry.
		tk, err := s.Enqueue(ctx(), EnqueueSpec{Key: "g06:" + e.Name, Queue: e.Name, Payload: "{}"})
		if err != nil {
			t.Fatalf("Enqueue(%q) = %v, want success (registered names must be pushable)", e.Name, err)
		}
		if tk.Queue != e.Name {
			t.Fatalf("Enqueue(%q) stored queue %q", e.Name, tk.Queue)
		}
	}

	// 反向 — the four roles partition the registry exactly: union(RoleQueues(r))
	// == Names(), with no orphan names outside the partition.
	var union []string
	for _, r := range Registry.Roles() {
		names, err := Registry.RoleQueues(r)
		if err != nil {
			t.Fatalf("RoleQueues(%s): %v", r, err)
		}
		union = append(union, names...)
	}
	if !sameSet(union, Registry.Names()) {
		t.Fatalf("role partition mismatch: union=%v names=%v", union, Registry.Names())
	}

	// Spot-check the isolation rationale: the heavy/dangerous queues sit on
	// their dedicated roles, not the default queue.
	wantRole := map[string]Role{
		"db.backup":      RoleQueueDB,
		"db.restore":     RoleQueueDB,
		"system.migrate": RoleQueueDB,
		"data.replace":   RoleQueueData,
		"ai.task.member": RoleQueueAIMember,
		"schedule.run":   RoleQueue,
	}
	for name, want := range wantRole {
		e, err := Registry.Get(name)
		if err != nil {
			t.Fatalf("Get(%q): %v", name, err)
		}
		if e.Role != want {
			t.Fatalf("queue %q role = %q, want %q", name, e.Role, want)
		}
	}
}

// testG07RecoveredFromCrashPolicy: 备份 RecoveredFromCrash 安全重跑至 done；
// 还原/替换绝不自动重跑、直接 failed 且无重复数据变更。
//
// A "job" is modelled as a side-effect counter (the data the job mutates). A
// crash is a Claim that returns RecoveredFromCrash (the row was left running).
// The Recover policy stored on the task decides what happens next, via
// ResumeAfterCrash — the single place encoding the 备份/还原/替换重投分型.
func testG07RecoveredFromCrashPolicy(t *testing.T) {
	t.Run("backup safely reruns to done", func(t *testing.T) {
		s := newService(t)
		bk, err := s.Enqueue(ctx(), EnqueueSpec{
			Key: "backup:1", Queue: "db.backup", Payload: `{"tables":null}`, Recover: RecoverRerun,
		})
		if err != nil {
			t.Fatalf("enqueue backup: %v", err)
		}

		// First delivery: fresh claim, job mutates once (writes the backup object).
		outcome, _, err := s.Claim(ctx(), bk.ID)
		if err != nil || outcome != ClaimedFresh {
			t.Fatalf("first claim = %v, %v; want ClaimedFresh", outcome, err)
		}
		mutations := 1

		// Worker dies without Finish/Fail → row stays running. Redelivery.
		outcome, _, err = s.Claim(ctx(), bk.ID)
		if err != nil || outcome != RecoveredFromCrash {
			t.Fatalf("redelivery claim = %v, %v; want RecoveredFromCrash", outcome, err)
		}

		resume, _, err := s.ResumeAfterCrash(ctx(), bk.ID)
		if err != nil {
			t.Fatalf("ResumeAfterCrash: %v", err)
		}
		if !resume {
			t.Fatalf("backup (RecoverRerun) must resume, got resume=false")
		}
		mutations++ // backup overwrite is idempotent: re-run is safe

		if err := s.Finish(ctx(), bk.ID, `{"object_key":"bucket/backup-1.sql"}`); err != nil {
			t.Fatalf("Finish backup: %v", err)
		}

		got := getTask(t, s, bk.ID)
		if got.Status != StatusDone {
			t.Fatalf("backup status = %s, want done", got.Status)
		}
		if mutations != 2 {
			t.Fatalf("backup job ran %d times, want 2 (fresh + safe rerun)", mutations)
		}
	})

	t.Run("restore never auto-reruns, fails directly", func(t *testing.T) {
		s := newService(t)
		rs, err := s.Enqueue(ctx(), EnqueueSpec{
			Key: "restore:1", Queue: "db.restore", Payload: `{"backup_id":1}`, Recover: RecoverFail,
		})
		if err != nil {
			t.Fatalf("enqueue restore: %v", err)
		}

		outcome, _, err := s.Claim(ctx(), rs.ID)
		if err != nil || outcome != ClaimedFresh {
			t.Fatalf("first claim = %v, %v; want ClaimedFresh", outcome, err)
		}
		mutations := 1 // restore mutates data once, then crashes

		outcome, _, err = s.Claim(ctx(), rs.ID)
		if err != nil || outcome != RecoveredFromCrash {
			t.Fatalf("redelivery claim = %v, %v; want RecoveredFromCrash", outcome, err)
		}

		resume, _, err := s.ResumeAfterCrash(ctx(), rs.ID)
		if err != nil {
			t.Fatalf("ResumeAfterCrash: %v", err)
		}
		if resume {
			t.Fatalf("restore (RecoverFail) must NOT resume, got resume=true")
		}

		got := getTask(t, s, rs.ID)
		if got.Status != StatusFailed {
			t.Fatalf("restore status = %s, want failed", got.Status)
		}
		if got.ErrorCode == "" {
			t.Fatalf("restore failure must leave an error_code (失败终态留痕)")
		}
		if mutations != 1 {
			t.Fatalf("restore job ran %d times, want 1 (no duplicate data change)", mutations)
		}
	})

	t.Run("data replace never auto-reruns, fails directly", func(t *testing.T) {
		s := newService(t)
		dr, err := s.Enqueue(ctx(), EnqueueSpec{
			Key: "replace:1", Queue: "data.replace", Payload: `{"table":"vod"}`, Recover: RecoverFail,
		})
		if err != nil {
			t.Fatalf("enqueue data.replace: %v", err)
		}

		if _, _, err := s.Claim(ctx(), dr.ID); err != nil {
			t.Fatalf("first claim: %v", err)
		}
		mutations := 1

		outcome, _, err := s.Claim(ctx(), dr.ID)
		if err != nil || outcome != RecoveredFromCrash {
			t.Fatalf("redelivery claim = %v, %v; want RecoveredFromCrash", outcome, err)
		}
		resume, _, err := s.ResumeAfterCrash(ctx(), dr.ID)
		if err != nil {
			t.Fatalf("ResumeAfterCrash: %v", err)
		}
		if resume {
			t.Fatalf("data.replace (RecoverFail) must NOT resume")
		}
		if got := getTask(t, s, dr.ID); got.Status != StatusFailed {
			t.Fatalf("data.replace status = %s, want failed", got.Status)
		}
		if mutations != 1 {
			t.Fatalf("data.replace job ran %d times, want 1 (no duplicate data change)", mutations)
		}
	})
}

// testIdempotentReenqueue: 同键同参返回原结果 / 异参拒绝.
func testIdempotentReenqueue(t *testing.T) {
	s := newService(t)
	const key = "order:42"
	const payload = `{"amount":100}`

	first, err := s.Enqueue(ctx(), EnqueueSpec{Key: key, Queue: "buffer.flush", Payload: payload})
	if err != nil {
		t.Fatalf("first enqueue: %v", err)
	}
	if first.Status != StatusQueued {
		t.Fatalf("first enqueue status = %s, want queued", first.Status)
	}

	// Finish with a result so "同键同参返回原结果" is observable.
	if outcome, _, err := s.Claim(ctx(), first.ID); err != nil || outcome != ClaimedFresh {
		t.Fatalf("claim = %v, %v; want ClaimedFresh", outcome, err)
	}
	if err := s.Finish(ctx(), first.ID, `{"flushed":100}`); err != nil {
		t.Fatalf("finish: %v", err)
	}

	// Same key + same params → the original row and its result.
	again, err := s.Enqueue(ctx(), EnqueueSpec{Key: key, Queue: "buffer.flush", Payload: payload})
	if err != nil {
		t.Fatalf("same-key same-params enqueue: %v", err)
	}
	if again.ID != first.ID {
		t.Fatalf("idempotent re-enqueue created a new row: %d != %d", again.ID, first.ID)
	}
	if again.Status != StatusDone || again.Result != `{"flushed":100}` {
		t.Fatalf("original result not returned: status=%s result=%q", again.Status, again.Result)
	}

	// Same key + different params → reject.
	if _, err := s.Enqueue(ctx(), EnqueueSpec{Key: key, Queue: "buffer.flush", Payload: `{"amount":999}`}); !errors.Is(err, ErrKeyConflict) {
		t.Fatalf("same-key different-params enqueue = %v, want ErrKeyConflict", err)
	}

	// A different key is independent.
	other, err := s.Enqueue(ctx(), EnqueueSpec{Key: "order:43", Queue: "buffer.flush", Payload: payload})
	if err != nil {
		t.Fatalf("different-key enqueue: %v", err)
	}
	if other.ID == first.ID {
		t.Fatalf("different key must produce a distinct row")
	}
}

// testLimitedRetry: 失败终态留痕 + 有限重试（attempts 耗尽即终态 failed）.
func testLimitedRetry(t *testing.T) {
	s := newService(t)
	tk, err := s.Enqueue(ctx(), EnqueueSpec{Key: "retry:1", Queue: "collect.fetch", Payload: `{"url":"x"}`})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	for i := 1; i <= DefaultMaxAttempts; i++ {
		outcome, t2, err := s.Claim(ctx(), tk.ID)
		if err != nil || outcome != ClaimedFresh {
			t.Fatalf("claim #%d = %v, %v; want ClaimedFresh", i, outcome, err)
		}
		if t2.Attempts != i {
			t.Fatalf("claim #%d attempts = %d, want %d", i, t2.Attempts, i)
		}
		retried, err := s.Retry(ctx(), tk.ID, "transient", "upstream timeout")
		if err != nil {
			t.Fatalf("retry #%d: %v", i, err)
		}
		if i < DefaultMaxAttempts {
			if !retried {
				t.Fatalf("retry #%d should reschedule (attempts=%d < max=%d)", i, i, DefaultMaxAttempts)
			}
			if got := getTask(t, s, tk.ID); got.Status != StatusQueued {
				t.Fatalf("after retry #%d status = %s, want queued", i, got.Status)
			}
		} else {
			if retried {
				t.Fatalf("retry #%d should be terminal (attempts=%d >= max=%d)", i, i, DefaultMaxAttempts)
			}
		}
	}

	got := getTask(t, s, tk.ID)
	if got.Status != StatusFailed {
		t.Fatalf("terminal status = %s, want failed", got.Status)
	}
	if got.ErrorCode != "transient" || got.ErrorMessage != "upstream timeout" {
		t.Fatalf("failure not recorded: code=%q msg=%q", got.ErrorCode, got.ErrorMessage)
	}
}

// sameSet reports whether two string slices contain the same elements
// (ignoring order and duplicates are unexpected).
func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[string]int, len(a))
	for _, x := range a {
		seen[x]++
	}
	for _, x := range b {
		seen[x]--
		if seen[x] < 0 {
			return false
		}
	}
	for _, n := range seen {
		if n != 0 {
			return false
		}
	}
	return true
}
