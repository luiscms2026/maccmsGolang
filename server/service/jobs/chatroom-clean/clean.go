// Package chatroomclean implements the D11 chatroom:clean command body (v11
// app/common/command/ChatroomClean.php): it physically removes chat_message rows
// whose created_at is older than config.chatroom.retain_days days, so the
// chatroom history never grows without bound.
//
// Core facts reproduced from v11 ChatroomClean::execute():
//
//   - The retention window comes from the `config` table scope `chatroom` field
//     `retain_days` (ConfigService::get('chatroom')), never from a command-line
//     argument and never from a local file — multiple nodes running this command
//     are equivalent and conflict-free (a created_at-range delete is naturally
//     idempotent).
//   - retain_days <= 0 means "no automatic cleanup": the pass is skipped and
//     exits 0 with no delete (the same "0 关闭" convention as
//     SocialRateLimiter::assert()'s max<=0||window<=0 = no limit).
//   - Otherwise the cutoff is now - retain_days*86400s compared as
//     `created_at < threshold` (strictly less than); rows at or inside the
//     window survive. There is no upper-bound validation on retain_days in v11 —
//     only the <=0 skip — so this slice adds none.
//
// The package is self-contained: persistence is expressed through the Store
// interface and the retention window through the RetainDaysResolver interface,
// so the integrator wires the real `chat_message` table and `config` scope
// without editing this package. GormStore (gorm_store.go) is the provided real
// adapter; MemoryStore backs tests. No database, cache, network or real data is
// touched by the tests.
//
// Out of scope for this slice (left to the integrator / 16 jobs, recorded not
// wired — component ≠ whole site): the schedule registration (chatroom:clean is
// already a ScheduleRegistry entry keyed chatroom_clean, hourly at minute 20),
// the command dispatch (initialize/schedule_worker.go's scheduleCommandRunner
// chatroom_clean case — currently fail-closed "command not implemented"), the
// CLI output rendering and exit-code mapping (a non-nil Clean error → non-zero
// exit), and the production config-table RetainDaysResolver (reading
// config.chatroom.retain_days).
package chatroomclean

import (
	"errors"
	"fmt"
)

// errMissingDependency marks a mis-wired command (nil store / nil resolver): it
// fails closed instead of panicking or reporting a fake success.
var errMissingDependency = errors.New("chatroom-clean: missing dependency")

// Result summarizes one clean pass.
type Result struct {
	// Deleted is the number of chat_message rows physically removed.
	Deleted int64
	// Skipped is true when retain_days <= 0: the pass did nothing.
	Skipped bool
	// Days is the effective retain_days the pass ran with (0 when skipped).
	Days int
}

// Summary renders the v11 command output line for the pass (the <info> line
// ChatroomClean::execute prints), so the dispatch layer can record it verbatim
// into the run output:
//
//   - skipped: "config.chatroom.retain_days<=0，不自动清理，跳过"
//   - cleaned: "已清理 <deleted> 行超过 <days> 天的聊天室历史消息"
func (r Result) Summary() string {
	if r.Skipped {
		return "config.chatroom.retain_days<=0，不自动清理，跳过"
	}
	return fmt.Sprintf("已清理 %d 行超过 %d 天的聊天室历史消息", r.Deleted, r.Days)
}
