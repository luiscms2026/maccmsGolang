package initialize

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/schedule"
	"go.uber.org/zap"
)

func init() {
	// runScheduleConsumerLoop 记日志用 global.GVA_LOG；单测置 no-op 避免 nil。
	global.GVA_LOG = zap.NewNop()
}

// fakeConsumer 是 scheduleConsumer 的假实现：可注入 N 次瞬态失败，之后进入
// 健康等待（阻塞到 ctx 取消），用于锁定瞬断恢复。
type fakeConsumer struct {
	mu            sync.Mutex
	runs          int
	failRemaining int
}

func (f *fakeConsumer) Run(ctx context.Context) error {
	f.mu.Lock()
	f.runs++
	fail := f.failRemaining > 0
	if fail {
		f.failRemaining--
	}
	f.mu.Unlock()
	if fail {
		return errors.New("transient blpop failure")
	}
	<-ctx.Done()
	return ctx.Err()
}

// TestRunScheduleConsumerLoopRecovers 锁定消费者瞬断恢复：Run 先返回一次瞬态
// 基础设施错误，循环记日志、退避后重试，绝不永久退出（P2.2 修复）。
func TestRunScheduleConsumerLoopRecovers(t *testing.T) {
	f := &fakeConsumer{failRemaining: 1}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runScheduleConsumerLoop(f, ctx, time.Millisecond) }()

	// 等待第二次 Run 进入（第一次失败、退避后重试），证明循环未退出。
	deadline := time.After(2 * time.Second)
	for {
		f.mu.Lock()
		runs := f.runs
		f.mu.Unlock()
		if runs >= 2 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("consumer loop did not retry after transient failure")
		case <-time.After(5 * time.Millisecond):
		}
	}

	cancel()
	if err := <-done; err != context.Canceled && err != nil {
		t.Fatalf("loop returned %v, want context.Canceled", err)
	}
}

// TestRunScheduleConsumerLoopStopsOnCancel 锁定 ctx 取消时循环退出。
func TestRunScheduleConsumerLoopStopsOnCancel(t *testing.T) {
	f := &fakeConsumer{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runScheduleConsumerLoop(f, ctx, time.Millisecond) }()
	cancel()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatalf("loop returned %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("loop did not stop on ctx cancel")
	}
}

// TestScheduleCommandRunnerDispatch 锁定命令分发：buffer_flush 派发到真实
// FlushAll（缺 DB 时返回 missing dependency 而非「未实现」），其余登记命令
// fail-closed 返回 command not implemented，绝不伪报成功。
func TestScheduleCommandRunnerDispatch(t *testing.T) {
	runner := scheduleCommandRunner(nil, nil)

	out, err := runner(context.Background(), schedule.Entry{Key: "buffer_flush", Command: "buffer:flush-all"})
	if err == nil {
		t.Fatal("buffer_flush with nil db returned nil, want missing-dependency error")
	}
	if strings.Contains(err.Error(), "command not implemented") {
		t.Fatalf("buffer_flush must dispatch to FlushAll, got unimplemented: %v", err)
	}
	if !strings.Contains(err.Error(), "missing dependency") {
		t.Fatalf("buffer_flush error = %v, want missing dependency (db not wired)", err)
	}
	if out != "" {
		t.Fatalf("buffer_flush missing-dependency output = %q, want empty", out)
	}

	out, err = runner(context.Background(), schedule.Entry{Key: "vod_publish_due", Command: "vod:publish-due"})
	if err == nil || !strings.Contains(err.Error(), "command not implemented") {
		t.Fatalf("vod_publish_due error = %v, want fail-closed command not implemented", err)
	}
	if out != "" {
		t.Fatalf("vod_publish_due output = %q, want empty", out)
	}
}

// TestStartScheduleWorkerFailClosed 锁定启动入口缺依赖 fail-closed：global 依赖
// 为 nil 时返回一个 no-op stop，不 panic、不启动空转 goroutine。
func TestStartScheduleWorkerFailClosed(t *testing.T) {
	oldDB := global.GVA_DB
	oldRedis := global.GVA_REDIS
	oldLog := global.GVA_LOG
	t.Cleanup(func() {
		global.GVA_DB = oldDB
		global.GVA_REDIS = oldRedis
		global.GVA_LOG = oldLog
	})
	global.GVA_DB = nil
	global.GVA_REDIS = nil
	global.GVA_LOG = nil // nil logger 也不得 panic（fail-closed 日志走 nil 守卫）

	stop := StartScheduleWorker()
	stop() // no-op，不得阻塞或 panic
}
