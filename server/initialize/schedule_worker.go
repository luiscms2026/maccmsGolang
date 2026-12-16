// Package initialize 的 schedule.run 消费者接线。
//
// router_biz.go 已把 schedule 手动触发路由接到真实 Valkey enqueuer（RPUSH
// `{queues:schedule.run}`）；本文件把另一半——真实消费者 Worker（v11 RunJob 的
// Go 等价）——接到生产启动路径（core.RunServer）。触发方只提交 running 行并
// RPUSH {run_id, key}，Worker 用 BLPop 消费同一条列表，读取已提交的 running 行，
// 通过 Runner 执行登记命令，再把 run 置 success/failed 并复位 schedule_lock。
// 没有本消费者时，手动触发会卡 running 直到看门狗 1800s（H04 P1#3 的闭环缺口）。
//
// 真实命令处理器（buffer:flush-all 的 BufferFlushService 等）属 wave10 D16，尚未
// 交付：Runner 对未实现命令 fail-closed 返回错误（run 置 failed、输出可见），绝不
// 静默 no-op、绝不返回假成功。wave10 交付处理器后在此 switch 追加分派即可。
package initialize

import (
	"context"
	"fmt"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/schedule"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// scheduleCommandRunner 返回 schedule.run 消费者的命令分发 Runner：把注册表条目
// 的命令名映射到真实命令处理器。当前所有命令处理器均属 wave10 D16（未交付），
// 故对每条命令都 fail-closed 返回错误——Worker 据此把 run 置 failed（可见失败），
// 而不是卡 running 或假成功。
func scheduleCommandRunner() schedule.Runner {
	return func(_ context.Context, entry schedule.Entry) error {
		return fmt.Errorf("schedule command not implemented: %s (%s)", entry.Command, entry.Key)
	}
}

// NewScheduleWorker 构造生产 schedule.run 消费者：真实 GORM Store（schedule_lock /
// schedule_run 表）+ 真实 Valkey BLPop 队列 + 命令分发 Runner。它是 core.RunServer
// 与联合测试（integration/h04）共享的生产装配，避免各自手写构造导致测试与生产
// 接线分叉。
func NewScheduleWorker(db *gorm.DB, rdb redis.Cmdable) *schedule.Worker {
	return schedule.NewValkeyWorker(
		schedule.DefaultRegistry(),
		schedule.NewGormStore(db),
		scheduleCommandRunner(),
		rdb,
		"",
	)
}

// StartScheduleWorker 在后台启动 schedule.run 消费者（v11 RunJob 等价）。缺 DB 或
// Valkey 时 fail-closed：记录 error 并直接返回，不启动一个必然 panic/空转的 worker；
// 此时手动触发路径在 Trigger 的 enqueue 阶段同样 fail-closed（enqueuer 无 Valkey
// 即 500），不会出现"返回 201 却永无消费者"的假成功。
func StartScheduleWorker() {
	if global.GVA_DB == nil || global.GVA_REDIS == nil {
		global.GVA_LOG.Error("schedule worker: database or valkey not ready, consumer not started (fail-closed)")
		return
	}
	worker := NewScheduleWorker(global.GVA_DB, global.GVA_REDIS)
	go func() {
		if err := worker.Run(context.Background()); err != nil {
			global.GVA_LOG.Error("schedule worker stopped", zap.Error(err))
		}
	}()
	global.GVA_LOG.Info("schedule worker started")
}
