// Schedule.run 队列的真实消费者（v11 app/common/job/Schedule/RunJob 的 Go 等价）。
//
// 触发方（ScheduleService.Trigger）只提交 running 行并 RPUSH 一条
// {run_id, key} 到 `{queues:schedule.run}` 列表，绝不在请求内同步执行命令；
// 本 Worker 消费同一条列表，读取已提交的 running 行，通过 Runner 执行登记命令，
// 然后把 run 置为 success/failed 并把 schedule_lock 复位为 idle——v11 RunJob 的
// 状态回写 + finally 锁复位。没有本消费者时，手动触发的 run 会卡在 running 直到
// 看门狗 1800s（H04 P1#3 的闭环缺口）；有本消费者后，一次 RunOnce 就把 run 推进
// 到终态并释放锁。
//
// 消费采用 BLPop（阻塞弹出，破坏性读取 = 至少一次投递的 ack），与生产者的 RPUSH
// 对称；重复投递/看门狗复位由 run 行状态去重（非 running 的 run 直接跳过）。命令
// 执行通过 Runner 注入（与 ScheduleTickRunner 同一 Runner 抽象）：Runner 返回
// error 即退出码非 0，run 置 failed（可见失败，绝不静默跳过）。真实命令处理器
// （buffer:flush-all 的 BufferFlushService 等）属 wave10 D16，缺处理器时 Runner
// 报「command not implemented」，run 置 failed 而非卡 running。
package schedule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// queuePopClient 是消费者所需的窄 Valkey 命令面：仅 BLPop（阻塞弹出队列列表）。
// 与生产者的 valkeyQueueClient（仅 RPush）对称，故意没有 DEL/FLUSH，误接线的
// 消费者无法清空队列。
type queuePopClient interface {
	BLPop(ctx context.Context, timeout time.Duration, keys ...string) *redis.StringSliceCmd
}

// popTimeout 是 RunOnce 空闲等待时长：BLPop 在无任务时最多阻塞这么久，超时返回
// redis.Nil（无任务）。足够短以让调用方可轮询/退出，足够长以避免忙等。
const popTimeout = 2 * time.Second

// Worker 消费 schedule.run 队列。它是一次只处理一条任务的阻塞消费者；多任务的
// 长循环由调用方（wave10 的 worker 进程）围绕 RunOnce/Run 编排。
type Worker struct {
	registry *Registry
	store    Store
	runner   Runner
	queue    queuePopClient
	prefix   string
	now      func() time.Time
}

// NewWorker 返回一个消费 schedule.run 队列的 Worker。registry 决定 key 是否登记
// 与命令名；store 读写 schedule_run / schedule_lock；runner 执行登记命令；queue
// 是 BLPop 命令面；prefix 是队列键前缀（空串 = 裸 v11 键）。所有依赖都是必需的：
// nil registry/store/runner/queue 在消费时 fail-closed（返回错误），绝不 panic、
// 绝不静默跳过。
func NewWorker(registry *Registry, store Store, runner Runner, queue queuePopClient, prefix string) *Worker {
	return &Worker{
		registry: registry,
		store:    store,
		runner:   runner,
		queue:    queue,
		prefix:   prefix,
		now:      time.Now,
	}
}

// NewValkeyWorker 返回消费真实 go-redis 命令面的 Worker（*redis.Client /
// *redis.ClusterClient / redis.UniversalClient）。它是生产接线：与
// NewValkeyEnqueuerFromRedis 写入的同一列表配对。
func NewValkeyWorker(registry *Registry, store Store, runner Runner, cmd redis.Cmdable, prefix string) *Worker {
	return NewWorker(registry, store, runner, redisPopClient{cmd: cmd}, prefix)
}

// RunOnce 弹出并处理至多一条任务。返回 processed=true 表示确实弹出了一条（无论
// 执行成功、失败还是跳过）；error 仅表示基础设施故障（队列读取失败、DB 写入失败），
// 供调用方决定是否停止循环。任务执行失败本身已落 run 行（status=failed），不在此
// 以 error 返回（与 v11 RunJob 把命令异常写入 run.output 而非向上抛一致）。
func (w *Worker) RunOnce(ctx context.Context) (bool, error) {
	if err := w.validateDeps(); err != nil {
		return false, err
	}
	payload, popped, err := w.pop(ctx)
	if err != nil {
		return false, err
	}
	if !popped {
		return false, nil
	}
	if err := w.process(ctx, payload); err != nil {
		return true, err
	}
	return true, nil
}

// Run 循环消费直到 ctx 取消。无任务时空闲等待 popTimeout，不忙等。任何基础设施
// 错误都会中止循环并返回（调用方据此重试或退出）。
func (w *Worker) Run(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := w.RunOnce(ctx); err != nil {
			return err
		}
	}
}

// validateDeps 在弹出任务前检查所有必需依赖（registry / store / runner / queue）
// 是否已注入。任何一项为 nil 都返回错误（fail-closed），绝不 panic、绝不在弹出
// 任务后才发现缺依赖（BLPop 是破坏性弹出，弹出后才发现缺依赖会让任务出队却无人
// 处理、run/lock 卡 running）。
func (w *Worker) validateDeps() error {
	switch {
	case w.registry == nil:
		return errors.New("schedule: worker registry not wired (missing dependency)")
	case w.store == nil:
		return errors.New("schedule: worker store not wired (missing dependency)")
	case w.runner == nil:
		return errors.New("schedule: worker runner not wired (missing dependency)")
	case w.queue == nil:
		return errors.New("schedule: worker queue client not wired (missing dependency)")
	default:
		return nil
	}
}

// pop 从 {queues:schedule.run} 阻塞弹出一条并解码 {run_id, key}。
func (w *Worker) pop(ctx context.Context) (scheduleRunPayload, bool, error) {
	if w.queue == nil {
		return scheduleRunPayload{}, false, errors.New("schedule: worker queue client not wired (missing dependency)")
	}
	res := w.queue.BLPop(ctx, popTimeout, w.queueKey())
	if err := res.Err(); err != nil {
		if errors.Is(err, redis.Nil) {
			return scheduleRunPayload{}, false, nil // 空闲超时，无任务
		}
		return scheduleRunPayload{}, false, fmt.Errorf("schedule: worker blpop %s: %w", w.queueKey(), err)
	}
	vals, err := res.Result()
	if err != nil {
		return scheduleRunPayload{}, false, fmt.Errorf("schedule: worker blpop result: %w", err)
	}
	if len(vals) < 2 {
		return scheduleRunPayload{}, false, fmt.Errorf("schedule: worker blpop returned %d elements, want [key, value]", len(vals))
	}
	var payload scheduleRunPayload
	if err := json.Unmarshal([]byte(vals[1]), &payload); err != nil {
		return scheduleRunPayload{}, false, fmt.Errorf("schedule: worker decode payload %q: %w", vals[1], err)
	}
	return payload, true, nil
}

// process 执行一条已弹出任务的完整生命周期（v11 RunJob.fire）：
//
//  1. 读 run：不存在（重复投递已 ack）或非 running（看门狗复位/重复投递）直接返回；
//  2. 查注册表：未登记 key 置 failed（可见失败，绝不静默跳过）；
//  3. 执行 Runner：error → 置 failed；nil → 置 success；命令输出（无论成功/失败）
//     截断后写入 run.output（v11 RunJob 无条件写 mb_substr($text, 0, 20000)）；
//  4. FinishRun 同时复位锁（单事务，条件更新）。
//
// run 行里的 ScheduleKey 是权威来源（队列 payload 的 Key 是生产者写入的，可能
// 损坏或与 run 行不一致）：注册表查找与 FinishRun 都按 run.ScheduleKey 执行，这样
// 不匹配的 payload 绝不会更新错误的锁行、也不会让真实锁卡 running（v11 RunJob 按
// run 行自身的 schedule_key 回写）。
func (w *Worker) process(ctx context.Context, payload scheduleRunPayload) error {
	run, err := w.store.GetRun(ctx, payload.RunID)
	if errors.Is(err, ErrRunNotFound) {
		return nil // 已随 BLPop ack，无事可做
	}
	if err != nil {
		return err
	}
	if run.Status != RunStatusRunning {
		return nil // 看门狗复位或重复投递，跳过
	}

	key := run.ScheduleKey
	entry, ok := w.registry.Get(key)
	if !ok {
		return w.store.FinishRun(ctx, key, run.ID, RunStatusFailed,
			truncateRunOutput(fmt.Sprintf("unregistered schedule key %q", key)), w.now())
	}

	output, runErr := w.runner(ctx, entry)
	if runErr != nil {
		return w.store.FinishRun(ctx, key, run.ID, RunStatusFailed, truncateRunOutput(runErr.Error()), w.now())
	}
	return w.store.FinishRun(ctx, key, run.ID, RunStatusSuccess, truncateRunOutput(output), w.now())
}

// maxRunOutput is the run.output column cap in characters (v11 RunJob
// mb_substr($text, 0, 20000)).
const maxRunOutput = 20000

// truncateRunOutput bounds a command output to maxRunOutput runes so a runaway
// command cannot overflow the schedule_run.output column; it never corrupts a
// multi-byte rune boundary.
func truncateRunOutput(s string) string {
	r := []rune(s)
	if len(r) <= maxRunOutput {
		return s
	}
	return string(r[:maxRunOutput])
}

// queueKey 返回物理列表键，与 ValkeyEnqueuer.queueKey 完全一致（生产者写、消费
// 者读同一列表；{queues:<name>} 哈希标签让列表与 :delayed/:reserved 兄弟键落在
// 同一集群槽位）。
func (w *Worker) queueKey() string {
	return w.prefix + "{queues:" + ScheduleRunQueueName + "}"
}

// redisPopClient 把 go-redis 命令面适配到 queuePopClient。零值不可用；经
// NewValkeyWorker 构造。
type redisPopClient struct {
	cmd redis.Cmdable
}

// BLPop 实现 queuePopClient。nil 命令面 fail-closed：返回一个带错误的命令，绝不
// panic（与 redisQueueClient.RPush 的 errNilRedisClient 对称）。
func (r redisPopClient) BLPop(ctx context.Context, timeout time.Duration, keys ...string) *redis.StringSliceCmd {
	if r.cmd == nil {
		cmd := redis.NewStringSliceCmd(ctx)
		cmd.SetErr(errNilRedisClient)
		return cmd
	}
	return r.cmd.BLPop(ctx, timeout, keys...)
}
