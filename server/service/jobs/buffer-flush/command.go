// Package bufferflushcmd implements the buffer:flush <name> command handler
// (v11 app/common/command/BufferFlush.php). It is a thin, real handler over the
// shared bufferflush.Service.Flush: Run(name) drains one buffer's accumulated
// Valkey increments into its business table via the real service and renders
// the v11 command output. The package holds no flush logic of its own — the
// lock → RENAME drain → chunk → business-table upsert + buffer_flush_log →
// HDEL → crash-recovery pipeline is owned by service/jobs/bufferflush.
//
// Fail-closed contract (v11 BufferFlush::execute): a non-nil Run error maps to
// a non-zero exit code and is returned only for an unregistered buffer name, a
// missing dependency (flush service not wired), or a real flush failure — never
// for a contended, aborted or empty flush. Run never fakes success: it never
// returns exit 0 for a name it did not actually flush, and an "empty" success
// (0 batches, 0 rows) is still a real flush that acquired the lock and found
// nothing pending — distinguishable from a failure, which always surfaces as an
// error rather than a silent success.
//
// Out of scope for this slice (left to the integrator / 16 jobs): the CLI
// argument parsing (the name is the caller's responsibility), the process-level
// exit-code mapping (a non-nil Run error → non-zero exit), and the schedule
// registration. The scheduled task is the sibling buffer:flush-all command
// (schedule key buffer_flush → bufferflush.Service.FlushAll), which is already
// wired; this per-name command is a manual entry point (v11 `php think
// buffer:flush <name>`).
package bufferflushcmd

import (
	"context"
	"fmt"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/bufferflush"
)

// Flusher is the narrow flush surface the command needs. *bufferflush.Service
// satisfies it (verified by the compile-time assertion below); tests inject a
// fake so the command's output/exit-code mapping is exercised without
// Valkey/MySQL.
type Flusher interface {
	Flush(ctx context.Context, name string) (bufferflush.FlushResult, error)
}

// var _ Flusher = (*bufferflush.Service)(nil) proves the real service is the
// production wiring target — Run delegates to a real flush, never to a stub.
var _ Flusher = (*bufferflush.Service)(nil)

// Command implements the buffer:flush <name> command.
type Command struct {
	flush Flusher
}

// New returns a Command over the given flush surface. Production wiring passes
// *bufferflush.Service (bufferflush.New(bufferflush.DefaultRegistry(), db, rdb,
// prefix)); the Flusher interface exists only so tests can inject a fake.
func New(f Flusher) *Command {
	return &Command{flush: f}
}

// Run executes buffer:flush for one name and returns the rendered v11-style
// output line (console markup stripped, matching FlushAllResult.Summary). A
// non-nil error is a fail-closed condition — an unregistered name, a missing
// dependency, or a real flush failure — and must map to a non-zero exit code; a
// nil error is exit 0, including the contended-skip and safe-abort paths (v11
// BufferFlush::execute returns 0 for those, 1 for an unregistered name).
func (c *Command) Run(ctx context.Context, name string) (string, error) {
	if c.flush == nil {
		return "", fmt.Errorf("buffer:flush: flush service not wired (missing dependency)")
	}

	start := time.Now()
	res, err := c.flush.Flush(ctx, name)
	if err != nil {
		return "", fmt.Errorf("buffer:flush %s: %w", name, err)
	}
	elapsed := time.Since(start).Milliseconds()

	if !res.Locked {
		// v11 `<comment>已有刷写者，本次跳过</comment>` → exit 0.
		return "已有刷写者，本次跳过", nil
	}

	if res.Aborted {
		// v11 `<comment>刷写中途安全中止（锁被并发接管）：已处理 N 个批次，M 行，
		// 耗时 Xms，剩余数据留待下一轮</comment>` → exit 0.
		return fmt.Sprintf("刷写中途安全中止（锁被并发接管）：已处理 %d 个批次，%d 行，耗时 %dms，剩余数据留待下一轮",
			res.Batches, res.Rows, elapsed), nil
	}

	// v11 `<info>刷写完成：N 个批次，M 行，耗时 Xms</info>` → exit 0.
	return fmt.Sprintf("刷写完成：%d 个批次，%d 行，耗时 %dms", res.Batches, res.Rows, elapsed), nil
}
