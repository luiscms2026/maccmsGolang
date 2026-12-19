// Package searchhotrefresh implements the D04 `search:hot-refresh` command
// (v11 app/common/command/SearchHotRefresh.php, commands.tsv 域 04): it drains
// the buffered search_query_log counters into the table (through the D16
// buffer flush service) and invalidates the hot-words cache, so
// GET /api/search/hot and GET /admin/search-logs see fresh data.
//
// The command is a real handler, not a placeholder: it executes the production
// querylog.Refresher (flush + hot-cache invalidation) and fails closed when any
// dependency is missing or the flush genuinely fails — it never reports a fake
// success. Registering the command into the schedule runner
// (initialize/schedule_worker.go's scheduleCommandRunner) is the integrator's
// concern and is deliberately out of scope here, as is the HTTP twin
// (V21550 POST /admin/search-logs/refresh-hot, search_log.refresh permission).
package searchhotrefresh

import (
	"context"
	"errors"
	"fmt"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/bufferflush"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/querylog"
)

// ErrNilRefresher is returned when Run is called on a Command whose refresher
// was never wired. A mis-wired command fails closed instead of pretending to
// have flushed the search-word buffer.
var ErrNilRefresher = errors.New("search:hot-refresh: refresher not wired (missing dependency)")

// Command is the search:hot-refresh command handler. It wraps the production
// querylog.Refresher and renders the v11 command output for the schedule.run
// worker's run.output column.
type Command struct {
	refresh *querylog.Refresher
}

// New returns a Command over refresh. refresh may be nil at construction time,
// but Run fails closed (ErrNilRefresher) rather than reporting a fake success.
func New(refresh *querylog.Refresher) *Command {
	return &Command{refresh: refresh}
}

// Run executes search:hot-refresh and returns the v11-style command output. It
// fails closed: a nil refresher or a real flush failure returns a non-nil
// error (the schedule worker records the run as failed, never success). A
// hot-cache invalidation failure is swallowed by the refresher (v11 try/catch
// around bumpDomain), so a committed flush is never reported as failed just
// because the cache bump could not run — matching the v11 command, which exits
// 0 for locked=false and aborted=true alike.
func (c *Command) Run(ctx context.Context) (string, error) {
	if c.refresh == nil {
		return "", ErrNilRefresher
	}
	res, err := c.refresh.RefreshHotWords(ctx)
	if err != nil {
		return "", err
	}
	return renderOutput(res), nil
}

// renderOutput renders the v11 SearchHotRefresh::execute output, without the
// console formatter's <info>/<comment> channel tags (those do not apply to the
// schedule.run output column). locked=false is a normal skip ("已有刷写者"),
// aborted=true is a safe mid-pass stop ("锁被并发接管，剩余留待下一轮") — both
// are reported faithfully and never as a success that did not happen.
func renderOutput(res bufferflush.FlushResult) string {
	if !res.Locked {
		return "已有刷写者在处理搜索关键词缓冲，本次跳过"
	}
	if res.Aborted {
		return fmt.Sprintf("搜索关键词缓冲：%d 个批次，%d 行（锁被并发接管，剩余留待下一轮）", res.Batches, res.Rows)
	}
	return fmt.Sprintf("搜索关键词缓冲：%d 个批次，%d 行", res.Batches, res.Rows)
}
