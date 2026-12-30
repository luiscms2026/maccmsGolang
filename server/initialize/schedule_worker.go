// Package initialize 的 schedule.run 消费者接线。
//
// router_biz.go 已把 schedule 手动触发路由接到真实 Valkey enqueuer（RPUSH
// `{queues:schedule.run}`）；本文件把另一半——真实消费者 Worker（v11 RunJob 的
// Go 等价）——接到生产启动路径（core.RunServer）。触发方只提交 running 行并
// RPUSH {run_id, key}，Worker 用 BLPop 消费同一条列表，读取已提交的 running 行，
// 通过 Runner 执行登记命令，再把 run 置 success/failed 并复位 schedule_lock。
// 没有本消费者时，手动触发会卡 running 直到看门狗 1800s（H04 P1#3 的闭环缺口）。
//
// 命令分发：scheduleCommandRunner 只按注册表 key 的精确映射分派到真实处理器
// （现在只有 buffer_flush → 真实 BufferFlushService.FlushAll，即 v11
// buffer:flush-all）。其余登记命令（vod:publish-due、meili:check-tasks 等）的
// 处理器尚未交付，Runner 对其 fail-closed 返回错误（run 置 failed、输出可见），
// 绝不静默 no-op、绝不返回假成功、绝不把命令名拼进任意命令执行或外访。
package initialize

import (
	"context"
	"fmt"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/bufferflush"
	metricprune "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/metric-prune"
	metricrollup "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/metric-rollup"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/schedule"
	searchhotrefresh "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/search-hot-refresh"
	securityprune "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/security-prune"
	sitemapjob "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/sitemap-build"
	statprune "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/stat-prune"
	statretention "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/stat-retention"
	statrollupday "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/stat-rollup-day"
	statrolluphour "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/stat-rollup-hour"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/update"
	userexpirevip "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/user-expire-vip"
	userprofilecalc "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/user-profile-calc"
	opsretention "github.com/flipped-aurora/gin-vue-admin/server/service/ops/retention"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// scheduleCommandRunner 返回 schedule.run 消费者的命令分发 Runner：把注册表条目
// 的命令名映射到真实命令处理器。它只接受显式登记的 key（schedule.DefaultRegistry
// 里的编译期字面量），按精确匹配分派；未知/未实现 key 一律 fail-closed 返回错误，
// 绝不动态拼接命令名、绝不引入任意命令执行或第三方访问。
//
// 已交付处理器：
//   - buffer_flush → buffer:flush-all → bufferflush.Service.FlushAll（真实批次
//     刷写：锁 → RENAME 抽取 → 分块 → 业务表 upsert + buffer_flush_log → HDEL
//     → 崩溃恢复去重；故障隔离按 name 逐个继续）。FlushAll 的逐 name 结果渲染成
//     命令输出（v11 BufferFlushAll 的 <info>/<error> 行），由 Worker 写进
//     run.output —— 单个 name 失败可见且可与「成功空刷」区分，而整体仍 exit 0
//     （v11 契约）。
//   - update_check → update:check → updateCheckService（empty check_url fail-closed）。
//   - user_expire_vip / user_profile_calc / search_hot_refresh / metric_prune /
//     metric_rollup / security_prune / stat_prune / stat_rollup_day /
//     stat_rollup_hour / stat_retention → 各 jobs 包的真实处理器（默认参数）。
//
// 未交付处理器（fail-closed，run 置 failed）：vod:publish-due、meili:check-tasks、
// collect:dispatch-due、push:dispatch-due、cj:history-prune、notify:prune、
// chatroom:clean、dashboard:refresh、sitemap:build、template:prune-versions、
// theme-display:sync-annex、custom-schedule:dispatch-due ——
// 处理器尚未交付或缺生产依赖（DomainInvalidator/Builder/ConfigSource 等），全部
// 返回「command not implemented」可见失败，绝不伪报成功。
func scheduleCommandRunner(db *gorm.DB, rdb redis.Cmdable) schedule.Runner {
	// 真实 BufferFlushService 装配：与生产启动路径同构（真实 GORM 台账 + 真实
	// Valkey 键 + 真实业务表 Flusher）。db/rdb 缺失时 FlushAll 自身 fail-closed。
	flusher := bufferflush.New(bufferflush.DefaultRegistry(), db, rdb, "")
	// 真实 UpdateCheckService 装配：empty CheckURL 时 fail-closed 记 update_trust_unavailable，
	// 不外出请求、不安装制品。db 为 nil 时返回 nil（run 记为可见失败）。
	upd := updateCheckService(db)

	return func(ctx context.Context, entry schedule.Entry) (string, error) {
		switch entry.Key {
		case "sitemap_build":
			store := RustFSObjectStore()
			if db == nil || store == nil {
				return "", fmt.Errorf("sitemap:build: database or object store unavailable")
			}
			return sitemapjob.New(newAdminSitemap(db, store)).Run(ctx)
		case "buffer_flush":
			res, err := flusher.FlushAll(ctx)
			if err != nil {
				return "", fmt.Errorf("buffer:flush-all: %w", err)
			}
			return res.Summary(), nil
		case "update_check":
			if upd == nil {
				return "", fmt.Errorf("update:check not configured (no database)")
			}
			st, err := upd.Check(ctx, false)
			if err != nil {
				return "", fmt.Errorf("update:check: %w", err)
			}
			if st.Error != "" {
				return "", fmt.Errorf("update:check %s: %s", st.Channel, st.Error)
			}
			return fmt.Sprintf("update:check %s: state=%s latest=%s", st.Channel, st.State, st.LatestVersion), nil
		case "user_expire_vip":
			if db == nil {
				return "", fmt.Errorf("user:expire-vip: no database")
			}
			res, err := userexpirevip.New(db).Run(ctx)
			if err != nil {
				return "", fmt.Errorf("user:expire-vip: %w", err)
			}
			return res.Summary(), nil
		case "user_profile_calc":
			if db == nil {
				return "", fmt.Errorf("user:profile-calc: no database")
			}
			res, err := userprofilecalc.New(db).Run(ctx)
			if err != nil {
				return "", fmt.Errorf("user:profile-calc: %w", err)
			}
			return res.Summary(), nil
		case "search_hot_refresh":
			if db == nil || rdb == nil {
				return "", fmt.Errorf("search:hot-refresh: no database or valkey")
			}
			out, err := searchhotrefresh.NewCommand(db, rdb, "").Run(ctx)
			if err != nil {
				return "", fmt.Errorf("search:hot-refresh: %w", err)
			}
			return out, nil
		case "metric_prune":
			if db == nil {
				return "", fmt.Errorf("metric:prune: no database")
			}
			out, err := metricprune.NewProcessor(metricprune.NewGormStore(db)).Run(ctx, "")
			if err != nil {
				return "", fmt.Errorf("metric:prune: %w", err)
			}
			return out, nil
		case "metric_rollup":
			if db == nil || rdb == nil {
				return "", fmt.Errorf("metric:rollup: no database or valkey")
			}
			out, err := metricrollup.New(metricrollup.NewRedisBucketReader(rdb), metricrollup.NewGormStore(db)).Run(ctx, "")
			if err != nil {
				return "", fmt.Errorf("metric:rollup: %w", err)
			}
			return out, nil
		case "security_prune":
			if db == nil {
				return "", fmt.Errorf("security:prune: no database")
			}
			out, err := securityprune.NewCommand(securityprune.New(securityprune.NewGormStore(db))).Run(ctx, nil)
			if err != nil {
				return "", fmt.Errorf("security:prune: %w", err)
			}
			return out, nil
		case "stat_prune":
			if db == nil {
				return "", fmt.Errorf("stat:prune: no database")
			}
			res, err := statprune.New(statprune.NewGormStore(db)).Run(ctx, nil)
			if err != nil {
				return "", fmt.Errorf("stat:prune: %w", err)
			}
			return res.Output(), nil
		case "stat_rollup_day":
			if db == nil {
				return "", fmt.Errorf("stat:rollup-day: no database")
			}
			res, err := statrollupday.New(statrollupday.NewGormStore(db)).RollupDay(ctx, "")
			if err != nil {
				return "", fmt.Errorf("stat:rollup-day: %w", err)
			}
			return res.Output(), nil
		case "stat_rollup_hour":
			if db == nil {
				return "", fmt.Errorf("stat:rollup-hour: no database")
			}
			out, err := statrolluphour.NewHandler(statrolluphour.NewGormStore(db)).Run(ctx, "")
			if err != nil {
				return "", fmt.Errorf("stat:rollup-hour: %w", err)
			}
			return out, nil
		case "stat_retention":
			if db == nil {
				return "", fmt.Errorf("stat:retention: no database")
			}
			out, err := statretention.New(opsretention.New(opsretention.NewGormStore(db))).Run(ctx, "", "")
			if err != nil {
				return "", fmt.Errorf("stat:retention: %w", err)
			}
			return out, nil
		default:
			return "", fmt.Errorf("schedule command not implemented: %s (%s)", entry.Command, entry.Key)
		}
	}
}

// updateCheckService 构造生产 UpdateCheckService（真实 GORM Store + StateService
// + AuditService）。CheckConfig 的 CheckURL 为空（未配置 check_url）时 Check
// fail-closed 返回 update_trust_unavailable，不发出站请求、不落地制品——生产信任根/
// check_url 由后续配置接线。db 为 nil 时返回 nil（调用方 fail-closed）。
func updateCheckService(db *gorm.DB) *update.UpdateCheckService {
	if db == nil {
		return nil
	}
	store := update.NewGormStore(db)
	audit := update.NewAuditService(store)
	state := update.NewStateService(store, audit)
	return update.NewCheckService(store, state, update.CheckServiceConfig{
		Config: update.CheckConfig{Channel: "stable"},
	})
}

// NewScheduleWorker 构造生产 schedule.run 消费者：真实 GORM Store（schedule_lock /
// schedule_run 表）+ 真实 Valkey BLPop 队列 + 命令分发 Runner。它是 core.RunServer
// 与联合测试（integration/h04）共享的生产装配，避免各自手写构造导致测试与生产
// 接线分叉。
func NewScheduleWorker(db *gorm.DB, rdb redis.Cmdable) *schedule.Worker {
	return schedule.NewValkeyWorker(
		schedule.DefaultRegistry(),
		schedule.NewGormStore(db),
		scheduleCommandRunner(db, rdb),
		rdb,
		"",
	)
}

// scheduleConsumer 是消费循环所需的窄入口：*schedule.Worker.Run 满足它，测试用
// 假实现注入瞬态失败。
type scheduleConsumer interface {
	Run(ctx context.Context) error
}

// 瞬断恢复退避：首退 250ms，逐次翻倍，封顶 5s。v11 think-queue worker 用
// --sleep/--tries 表达同类语义；这里等价为「无限重试 + 有界退避」，消费者绝不因
// 一次 BLPop/DB 瞬态错误永久退出（否则已入队 201 的 run 会卡 running 直到看门狗）。
const (
	initialWorkerBackoff = 250 * time.Millisecond
	maxWorkerBackoff     = 5 * time.Second
)

// StartScheduleWorker 在后台启动 schedule.run 消费者（v11 RunJob 等价）。缺 DB 或
// Valkey 时 fail-closed：记录 error 并直接返回，不启动一个必然 panic/空转的 worker；
// 此时手动触发路径在 Trigger 的 enqueue 阶段同样 fail-closed（enqueuer 无 Valkey
// 即 500），不会出现"返回 201 却永无消费者"的假成功。
//
// 启动后消费循环带瞬断恢复：任意 BLPop/FinishRun 瞬态基础设施错误只中止一次迭代，
// 记日志后按退避重试，绝不永久退出 goroutine（P2.2 修复）。
//
// 返回的 stop 取消消费循环并等待其退出（有界：BLPop 随 ctx 取消立即返回）。调用方
// 可忽略返回值（生产 core.RunServer 无需停）；集成测试用它停 worker，避免残留
// goroutine 在全局依赖被清理后空转/panic（check-command-2 P1#3 修复）。
func StartScheduleWorker() (stop func()) {
	if global.GVA_DB == nil || global.GVA_REDIS == nil {
		if global.GVA_LOG != nil {
			global.GVA_LOG.Error("schedule worker: database or valkey not ready, consumer not started (fail-closed)")
		}
		return func() {}
	}
	worker := NewScheduleWorker(global.GVA_DB, global.GVA_REDIS)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = runScheduleConsumerLoop(worker, ctx, initialWorkerBackoff)
	}()
	if global.GVA_LOG != nil {
		global.GVA_LOG.Info("schedule worker started")
	}
	return func() {
		cancel()
		<-done
	}
}

// runScheduleConsumerLoop 驱动消费循环并做瞬断恢复：Run 因基础设施错误返回时
// 记日志、按退避等待后重试；ctx 取消（测试 stop / 生产关闭）时返回。这是生产
// StartScheduleWorker 启动的 goroutine 主体，抽成函数以便用假 consumer 做瞬断
// 恢复回归；initial 是首退避时长，生产传 initialWorkerBackoff，测试传更小值以
// 快速回归。
//
// 日志在函数入口做一次快照：循环可能比其调用者活得久（集成测试停 worker 前会先
// 清理 global.GVA_LOG），入口之后不再读全局，快照非 nil 即安全，nil 则退回
// zap.NewNop()——绝不因清理时序在重试日志处空指针 panic。
func runScheduleConsumerLoop(consumer scheduleConsumer, ctx context.Context, initial time.Duration) error {
	log := global.GVA_LOG
	if log == nil {
		log = zap.NewNop()
	}
	backoff := initial
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := consumer.Run(ctx)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		log.Error("schedule worker iteration failed, retrying", zap.Error(err), zap.Duration("backoff", backoff))
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return ctx.Err()
		}
		if backoff < maxWorkerBackoff {
			backoff *= 2
			if backoff > maxWorkerBackoff {
				backoff = maxWorkerBackoff
			}
		}
	}
}
