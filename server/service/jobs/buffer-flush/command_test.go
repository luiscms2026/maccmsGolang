package bufferflushcmd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/buffer"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/bufferflush"
)

// fakeFlusher is a test double for Flusher. It returns a canned result/error and
// records every call so tests can prove Run actually delegates to the flush
// surface (and derives its output from the returned result) rather than
// returning a canned success string.
type fakeFlusher struct {
	res      bufferflush.FlushResult
	err      error
	lastName string
	calls    int
}

func (f *fakeFlusher) Flush(_ context.Context, name string) (bufferflush.FlushResult, error) {
	f.lastName = name
	f.calls++
	return f.res, f.err
}

// TestRunFlushSuccess 正例：真实刷写完成 → 输出「刷写完成：N 个批次，M 行」且无
// 错误（exit 0），并证明 Run 确实调用了注入的 flush 面（非返回罐头成功）。
func TestRunFlushSuccess(t *testing.T) {
	f := &fakeFlusher{res: bufferflush.FlushResult{Locked: true, Batches: 3, Rows: 5}}
	c := New(f)

	out, err := c.Run(context.Background(), "vod_hits")
	if err != nil {
		t.Fatalf("Run error = %v, want nil (real flush success)", err)
	}
	if !strings.HasPrefix(out, "刷写完成：3 个批次，5 行，耗时 ") || !strings.HasSuffix(out, "ms") {
		t.Fatalf("Run output = %q, want prefix 刷写完成：3 个批次，5 行，耗时  and suffix ms", out)
	}
	if f.calls != 1 || f.lastName != "vod_hits" {
		t.Fatalf("flush calls = %d, name = %q, want 1 call with name vod_hits (Run must delegate)", f.calls, f.lastName)
	}
}

// TestRunEmptyFlushIsRealNotFaked 正例/边界：空刷（0 批次 0 行）仍是真实拿锁后的
// 成功（exit 0），与「失败」可区分——失败一定以 error 返回，绝不伪报成功。
func TestRunEmptyFlushIsRealNotFaked(t *testing.T) {
	f := &fakeFlusher{res: bufferflush.FlushResult{Locked: true, Batches: 0, Rows: 0}}
	c := New(f)

	out, err := c.Run(context.Background(), "vod_hits")
	if err != nil {
		t.Fatalf("Run error = %v, want nil (empty flush is a real success)", err)
	}
	if !strings.HasPrefix(out, "刷写完成：0 个批次，0 行，耗时 ") {
		t.Fatalf("Run output = %q, want prefix 刷写完成：0 个批次，0 行，耗时 ", out)
	}
}

// TestRunContendedSkip 正例：已有刷写者（拿不到锁）→ 输出「已有刷写者，本次跳过」
// 且 exit 0，绝不把「没刷」当「刷完」。
func TestRunContendedSkip(t *testing.T) {
	f := &fakeFlusher{res: bufferflush.FlushResult{Locked: false}}
	c := New(f)

	out, err := c.Run(context.Background(), "vod_hits")
	if err != nil {
		t.Fatalf("Run error = %v, want nil (contended skip is exit 0)", err)
	}
	if out != "已有刷写者，本次跳过" {
		t.Fatalf("Run output = %q, want 已有刷写者，本次跳过", out)
	}
}

// TestRunAborted 正例：刷写中途锁被并发接管 → 输出安全中止文案且 exit 0，剩余数据
// 留待下一轮（不丢计数）。
func TestRunAborted(t *testing.T) {
	f := &fakeFlusher{res: bufferflush.FlushResult{Locked: true, Aborted: true, Batches: 2, Rows: 3}}
	c := New(f)

	out, err := c.Run(context.Background(), "vod_hits")
	if err != nil {
		t.Fatalf("Run error = %v, want nil (safe abort is exit 0)", err)
	}
	if !strings.HasPrefix(out, "刷写中途安全中止（锁被并发接管）：已处理 2 个批次，3 行，耗时 ") ||
		!strings.HasSuffix(out, "剩余数据留待下一轮") {
		t.Fatalf("Run output = %q, want aborted format", out)
	}
}

// TestRunUnregisteredNameFailsClosed 反例：未登记缓冲名 → 非 nil 错误（非零退出码），
// 绝不动态拼接、绝不静默成功。
func TestRunUnregisteredNameFailsClosed(t *testing.T) {
	f := &fakeFlusher{err: fmt.Errorf("%w: %s", buffer.ErrUnknownName, "art_hits")}
	c := New(f)

	out, err := c.Run(context.Background(), "art_hits")
	if err == nil {
		t.Fatal("Run error = nil, want non-nil (unregistered name must fail closed)")
	}
	if !strings.Contains(err.Error(), "buffer:flush art_hits:") || !strings.Contains(err.Error(), "unregistered buffer name") {
		t.Fatalf("Run error = %q, want to wrap buffer:flush art_hits and unregistered buffer name", err)
	}
	if out != "" {
		t.Fatalf("Run output = %q, want empty on fail-closed error", out)
	}
}

// TestRunMissingDependencyFailsClosed 反例：刷写服务缺 db/valkey → 非 nil 错误，绝
// 不伪报成功。
func TestRunMissingDependencyFailsClosed(t *testing.T) {
	f := &fakeFlusher{err: errors.New("bufferflush: vod_hits: missing dependency (db or valkey not wired)")}
	c := New(f)

	out, err := c.Run(context.Background(), "vod_hits")
	if err == nil {
		t.Fatal("Run error = nil, want non-nil (missing dependency must fail closed)")
	}
	if !strings.Contains(err.Error(), "missing dependency") {
		t.Fatalf("Run error = %q, want missing dependency", err)
	}
	if out != "" {
		t.Fatalf("Run output = %q, want empty on fail-closed error", out)
	}
}

// TestRunRealFlushFailureFailsClosed 反例：真实刷写事务/基础设施失败 → 非 nil 错误
// 传播（非零退出码），绝不吞掉失败冒充成功。
func TestRunRealFlushFailureFailsClosed(t *testing.T) {
	f := &fakeFlusher{err: errors.New("injected flush failure")}
	c := New(f)

	out, err := c.Run(context.Background(), "vod_hits")
	if err == nil {
		t.Fatal("Run error = nil, want non-nil (real flush failure must propagate)")
	}
	if !strings.Contains(err.Error(), "injected flush failure") {
		t.Fatalf("Run error = %q, want injected flush failure", err)
	}
	if out != "" {
		t.Fatalf("Run output = %q, want empty on fail-closed error", out)
	}
}

// TestRunNilFlusherFailsClosed 反例：未接线 flush 服务 → fail-closed 报错，绝不 panic
// 或静默成功。
func TestRunNilFlusherFailsClosed(t *testing.T) {
	c := New(nil)

	out, err := c.Run(context.Background(), "vod_hits")
	if err == nil {
		t.Fatal("Run error = nil, want non-nil (nil flush service must fail closed)")
	}
	if !strings.Contains(err.Error(), "not wired") {
		t.Fatalf("Run error = %q, want not wired", err)
	}
	if out != "" {
		t.Fatalf("Run output = %q, want empty on fail-closed error", out)
	}
}
