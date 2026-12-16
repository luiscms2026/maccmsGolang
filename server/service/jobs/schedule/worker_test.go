package schedule

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// fakePopClient 模拟消费者所需的窄 Valkey BLPop 命令面。它每次返回预设好的
// *redis.StringSliceCmd（带值或带错误），并记录调用次数，以便在不依赖 Valkey
// 实例的情况下断言 Worker 的状态机与 fail-closed 分支。生产路径（真实 BLPop）
// 由集成测试 server/integration/h04 在真实 Valkey 上覆盖。
type fakePopClient struct {
	cmd   *redis.StringSliceCmd
	calls int
}

func (f *fakePopClient) BLPop(_ context.Context, _ time.Duration, _ ...string) *redis.StringSliceCmd {
	f.calls++
	return f.cmd
}

// popValue 构造一个返回 [key, payload] 的 BLPop 命令。
func popValue(t *testing.T, key string, payload scheduleRunPayload) *redis.StringSliceCmd {
	t.Helper()
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	cmd := redis.NewStringSliceCmd(context.Background())
	cmd.SetVal([]string{key, string(b)})
	return cmd
}

// popNil 构造一个返回 redis.Nil（空闲超时，无任务）的 BLPop 命令。
func popNil() *redis.StringSliceCmd {
	cmd := redis.NewStringSliceCmd(context.Background())
	cmd.SetErr(redis.Nil)
	return cmd
}

// newWorkerWithMemoryStore 构造一个带确定性时钟的 Worker，跑在 MemoryStore 上，
// runner 恒成功。queue 由各用例注入。
func newWorkerWithMemoryStore(t *testing.T, queue queuePopClient, runner Runner) (*Worker, *MemoryStore) {
	t.Helper()
	store := NewMemoryStore()
	store.SeedLock("buffer_flush", "idle", 0, true)
	store.SeedLock("update_check", "idle", 0, true)
	if runner == nil {
		runner = func(context.Context, Entry) (string, error) { return "", nil }
	}
	w := NewWorker(DefaultRegistry(), store, runner, queue, "")
	w.now = func() time.Time { return time.Date(2026, 9, 22, 0, 0, 0, 0, time.UTC) }
	return w, store
}

// TestWorkerRunOnceCompletesRun 是消费者闭环的正向用例：队列里有一条 {run_id,
// key}，Worker.RunOnce 执行命令后把 run 置 success、锁复位 idle，并返回
// processed=true。
func TestWorkerRunOnceCompletesRun(t *testing.T) {
	store := NewMemoryStore()
	store.SeedLock("buffer_flush", "idle", 0, true)
	run := store.SeedRun(Run{
		ScheduleKey: "buffer_flush",
		TriggerType: triggerTypeManual,
		Status:      RunStatusRunning,
		StartedAt:   time.Date(2026, 9, 22, 0, 0, 0, 0, time.UTC),
	})
	// 锁指向该 run（模拟 TriggerRun 已提交）。
	store.mu.Lock()
	lk := store.locks["buffer_flush"]
	id := run.ID
	lk.status = RunStatusRunning
	lk.currentRunID = &id
	store.mu.Unlock()

	var ran bool
	runner := func(_ context.Context, e Entry) (string, error) {
		ran = true
		if e.Key != "buffer_flush" || e.Command != "buffer:flush-all" {
			t.Fatalf("runner got entry %+v, want buffer_flush/buffer:flush-all", e)
		}
		return "buffer:flush-all 命令输出", nil
	}

	queue := &fakePopClient{cmd: popValue(t, "{queues:schedule.run}", scheduleRunPayload{RunID: run.ID, Key: "buffer_flush"})}
	w := NewWorker(DefaultRegistry(), store, runner, queue, "")
	w.now = func() time.Time { return time.Date(2026, 9, 22, 0, 1, 0, 0, time.UTC) }

	processed, err := w.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce error = %v", err)
	}
	if !processed {
		t.Fatal("RunOnce processed = false, want true")
	}
	if !ran {
		t.Fatal("runner not invoked")
	}

	got, err := store.GetRun(context.Background(), run.ID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if got.Status != RunStatusSuccess {
		t.Fatalf("run status = %q, want success", got.Status)
	}
	if got.FinishedAt == nil {
		t.Fatal("run finished_at = nil, want set")
	}
	if got.Output == nil || *got.Output != "buffer:flush-all 命令输出" {
		t.Fatalf("run output = %v, want the runner command output (written even on success)", got.Output)
	}
	status, current, enabled, ok := store.Lock("buffer_flush")
	if !ok {
		t.Fatal("lock row missing")
	}
	if status != "idle" || current != 0 || !enabled {
		t.Fatalf("lock = {status=%q current=%d enabled=%v}, want idle/0/true", status, current, enabled)
	}
}

// TestWorkerRunOnceCommandFailure 是失败分支：Runner 返回错误 → run 置 failed、
// 锁复位 idle（可见失败，绝不卡 running）。
func TestWorkerRunOnceCommandFailure(t *testing.T) {
	store := NewMemoryStore()
	store.SeedLock("buffer_flush", "idle", 0, true)
	run := store.SeedRun(Run{
		ScheduleKey: "buffer_flush",
		TriggerType: triggerTypeManual,
		Status:      RunStatusRunning,
		StartedAt:   time.Date(2026, 9, 22, 0, 0, 0, 0, time.UTC),
	})
	store.mu.Lock()
	id := run.ID
	lk := store.locks["buffer_flush"]
	lk.status = RunStatusRunning
	lk.currentRunID = &id
	store.mu.Unlock()

	queue := &fakePopClient{cmd: popValue(t, "{queues:schedule.run}", scheduleRunPayload{RunID: run.ID, Key: "buffer_flush"})}
	w := NewWorker(DefaultRegistry(), store, func(context.Context, Entry) (string, error) {
		return "", errors.New("command blew up")
	}, queue, "")
	w.now = func() time.Time { return time.Date(2026, 9, 22, 0, 1, 0, 0, time.UTC) }

	processed, err := w.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce error = %v", err)
	}
	if !processed {
		t.Fatal("RunOnce processed = false, want true")
	}
	got, err := store.GetRun(context.Background(), run.ID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if got.Status != RunStatusFailed {
		t.Fatalf("run status = %q, want failed", got.Status)
	}
	if got.Output == nil || *got.Output != "command blew up" {
		t.Fatalf("run output = %v, want the runner error", got.Output)
	}
	status, current, _, _ := store.Lock("buffer_flush")
	if status != "idle" || current != 0 {
		t.Fatalf("lock = {status=%q current=%d}, want idle/0", status, current)
	}
}

// TestWorkerRunOnceSkipsNonRunning 锁定重复投递/看门狗复位去重：run 已非 running
// 时 Runner 绝不执行、状态不变（BLPop 已 ack）。
func TestWorkerRunOnceSkipsNonRunning(t *testing.T) {
	store := NewMemoryStore()
	store.SeedLock("buffer_flush", "idle", 0, true)
	run := store.SeedRun(Run{
		ScheduleKey: "buffer_flush",
		TriggerType: triggerTypeManual,
		Status:      RunStatusFailed,
		StartedAt:   time.Date(2026, 9, 22, 0, 0, 0, 0, time.UTC),
	})

	ran := false
	queue := &fakePopClient{cmd: popValue(t, "{queues:schedule.run}", scheduleRunPayload{RunID: run.ID, Key: "buffer_flush"})}
	w := NewWorker(DefaultRegistry(), store, func(context.Context, Entry) (string, error) {
		ran = true
		return "", nil
	}, queue, "")

	processed, err := w.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce error = %v", err)
	}
	if !processed {
		t.Fatal("RunOnce processed = false, want true (job was popped and acked)")
	}
	if ran {
		t.Fatal("runner must not run for a non-running run")
	}
}

// TestWorkerRunOnceUnknownRun 锁定 run 不存在（重复投递已 ack）直接跳过、不报错。
func TestWorkerRunOnceUnknownRun(t *testing.T) {
	store := NewMemoryStore()
	store.SeedLock("buffer_flush", "idle", 0, true)
	queue := &fakePopClient{cmd: popValue(t, "{queues:schedule.run}", scheduleRunPayload{RunID: 999, Key: "buffer_flush"})}
	w := NewWorker(DefaultRegistry(), store, func(context.Context, Entry) (string, error) {
		t.Fatal("runner must not run for an unknown run")
		return "", nil
	}, queue, "")

	processed, err := w.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce error = %v", err)
	}
	if !processed {
		t.Fatal("RunOnce processed = false, want true")
	}
}

// TestWorkerIdleNoJob 锁定空闲路径：BLPop 超时返回 redis.Nil 时 processed=false、
// 无 error。
func TestWorkerIdleNoJob(t *testing.T) {
	queue := &fakePopClient{cmd: popNil()}
	w := NewWorker(DefaultRegistry(), NewMemoryStore(), func(context.Context, Entry) (string, error) { return "", nil }, queue, "")

	processed, err := w.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce error = %v", err)
	}
	if processed {
		t.Fatal("RunOnce processed = true, want false (no job)")
	}
	if queue.calls != 1 {
		t.Fatalf("BLPop calls = %d, want 1", queue.calls)
	}
}

// TestWorkerNilQueueFailsClosed 锁定缺失队列依赖时 fail-closed：不 panic、返回
// 错误，绝不静默成功。
func TestWorkerNilQueueFailsClosed(t *testing.T) {
	w := NewWorker(DefaultRegistry(), NewMemoryStore(), func(context.Context, Entry) (string, error) { return "", nil }, nil, "")
	if _, err := w.RunOnce(context.Background()); err == nil {
		t.Fatal("RunOnce(nil queue) error = nil, want error (fail closed)")
	}
}

// TestWorkerNilStoreFailsClosed 锁定缺失 store 依赖时 fail-closed：不 panic（原
// 实现在 GetRun 处空指针 panic）、返回错误，且绝不弹出任何任务（破坏性 BLPop 之前
// 即失败，任务不出队）。
func TestWorkerNilStoreFailsClosed(t *testing.T) {
	queue := &fakePopClient{cmd: popValue(t, "{queues:schedule.run}", scheduleRunPayload{RunID: 1, Key: "buffer_flush"})}
	w := NewWorker(DefaultRegistry(), nil, func(context.Context, Entry) (string, error) { return "", nil }, queue, "")
	if _, err := w.RunOnce(context.Background()); err == nil {
		t.Fatal("RunOnce(nil store) error = nil, want error (fail closed)")
	}
	if queue.calls != 0 {
		t.Fatalf("BLPop calls = %d, want 0 (must not pop before dependency check)", queue.calls)
	}
}

// TestWorkerNilRunnerFailsClosed 锁定缺失 runner 依赖时 fail-closed：不 panic（原
// 实现在 runner 调用处空指针 panic）、返回错误，且绝不弹出任务。
func TestWorkerNilRunnerFailsClosed(t *testing.T) {
	queue := &fakePopClient{cmd: popValue(t, "{queues:schedule.run}", scheduleRunPayload{RunID: 1, Key: "buffer_flush"})}
	w := NewWorker(DefaultRegistry(), NewMemoryStore(), nil, queue, "")
	if _, err := w.RunOnce(context.Background()); err == nil {
		t.Fatal("RunOnce(nil runner) error = nil, want error (fail closed)")
	}
	if queue.calls != 0 {
		t.Fatalf("BLPop calls = %d, want 0 (must not pop before dependency check)", queue.calls)
	}
}

// TestWorkerNilRegistryFailsClosed 锁定缺失 registry 依赖时 fail-closed：不 panic
// （原实现在 registry.Get 处空指针 panic）、返回错误，且绝不弹出任务。
func TestWorkerNilRegistryFailsClosed(t *testing.T) {
	queue := &fakePopClient{cmd: popValue(t, "{queues:schedule.run}", scheduleRunPayload{RunID: 1, Key: "buffer_flush"})}
	w := NewWorker(nil, NewMemoryStore(), func(context.Context, Entry) (string, error) { return "", nil }, queue, "")
	if _, err := w.RunOnce(context.Background()); err == nil {
		t.Fatal("RunOnce(nil registry) error = nil, want error (fail closed)")
	}
	if queue.calls != 0 {
		t.Fatalf("BLPop calls = %d, want 0 (must not pop before dependency check)", queue.calls)
	}
}

// TestWorkerProcessUsesRunScheduleKey 锁定 P2 修复：payload.Key 与 run 行
// ScheduleKey 不一致时，注册表查找与 FinishRun 都按 run.ScheduleKey 执行，锁复位
// 命中真实锁行（而不是 payload 里那个损坏 key 的错误锁行）。
func TestWorkerProcessUsesRunScheduleKey(t *testing.T) {
	store := NewMemoryStore()
	store.SeedLock("buffer_flush", "idle", 0, true)
	run := store.SeedRun(Run{
		ScheduleKey: "buffer_flush",
		TriggerType: triggerTypeManual,
		Status:      RunStatusRunning,
		StartedAt:   time.Date(2026, 9, 22, 0, 0, 0, 0, time.UTC),
	})
	store.mu.Lock()
	id := run.ID
	lk := store.locks["buffer_flush"]
	lk.status = RunStatusRunning
	lk.currentRunID = &id
	store.mu.Unlock()

	// payload.Key 故意与 run 行不一致（模拟损坏/不匹配投递）。
	queue := &fakePopClient{cmd: popValue(t, "{queues:schedule.run}", scheduleRunPayload{RunID: run.ID, Key: "other_key"})}
	w := NewWorker(DefaultRegistry(), store, func(context.Context, Entry) (string, error) { return "", nil }, queue, "")
	w.now = func() time.Time { return time.Date(2026, 9, 22, 0, 1, 0, 0, time.UTC) }

	processed, err := w.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce error = %v", err)
	}
	if !processed {
		t.Fatal("RunOnce processed = false, want true")
	}

	got, err := store.GetRun(context.Background(), run.ID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if got.Status != RunStatusSuccess {
		t.Fatalf("run status = %q, want success (run.ScheduleKey= buffer_flush is registered)", got.Status)
	}
	status, current, _, _ := store.Lock("buffer_flush")
	if status != "idle" || current != 0 {
		t.Fatalf("real lock = {status=%q current=%d}, want idle/0 (FinishRun keyed by run.ScheduleKey)", status, current)
	}
}

// TestValkeyWorkerNilRedisFailsClosed 锁定生产构造函数 NewValkeyWorker(nil cmd)
// 不 panic、返回带错误的命令（与生产者 NewValkeyEnqueuerFromRedis(nil) 对称）。
func TestValkeyWorkerNilRedisFailsClosed(t *testing.T) {
	w := NewValkeyWorker(DefaultRegistry(), NewMemoryStore(), func(context.Context, Entry) (string, error) { return "", nil }, nil, "")
	if w == nil {
		t.Fatal("NewValkeyWorker(nil cmd) returned nil")
	}
	if _, err := w.RunOnce(context.Background()); err == nil {
		t.Fatal("RunOnce(nil redis client) error = nil, want error (fail closed)")
	}
}
