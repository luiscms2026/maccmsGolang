// Package aivideoadvance implements the `aivideo:advance` scheduled command
// (v11 app/common/command/AivideoAdvance.php, issue #748): one round of AI
// short-video task advancement for the aivideo plugin (domain 07), driven by
// the scheduler every 60 seconds. It wraps the real
// github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/aivideo
// TaskService.Advance orchestration — never a stub, never a fake success —
// and fails closed on every error.
//
// The handler mirrors v11 AivideoAdvance::execute exactly:
//
//   - --limit must be an integer in 0..20 (0 means "use the plugin's
//     poll_limit"); an out-of-range value is rejected (exit non-zero).
//   - the plugin must be enabled (plugin.status == 2); a disabled or
//     not-installed plugin skips with exit 0 and touches no task (the
//     scheduler invokes this command every cycle, so the no-op skip is the
//     normal idle path, not a hidden failure).
//   - an advance failure is reported (exit non-zero), never swallowed into a
//     fake success.
//   - the summary line mirrors v11's checked/done/failed/pending/deferred
//     wording; a busy round (another node holds the whole-round lock) reports
//     the "skip" line and exits 0.
//
// Fail-closed construction: New rejects a nil *aivideo.TaskService with
// ErrNoService rather than silently substituting the memory-disabled stub. A
// missing production wiring (GORM/Valkey/HTTP/S3 adapters not yet assembled by
// the integrator) must surface as an explicit wiring error, never be disguised
// as a healthy "plugin not enabled" idle skip. The zero-value Command is
// likewise rejected by Run, so a bare &Command{} can never nil-dereference.
//
// Registering this command into the schedule — a `schedule.DefaultRegistry`
// entry `aivideo_advance` plus a dispatch case in
// initialize/schedule_worker.go — is the integrator's serial wiring and is
// deliberately not done in this package.
package aivideoadvance

import (
	"context"
	"errors"
	"fmt"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/aivideo"
)

// limitMax mirrors v11 AivideoAdvance::execute: --limit is an optional integer
// 0..20, where 0 means "use the plugin's poll_limit".
const limitMax = 20

// ErrNoService is returned by New for a nil *aivideo.TaskService and by Run for
// a zero-value Command. Without a real TaskService the command cannot read the
// plugin status or advance tasks, so this is a wiring error that must fail
// closed — never a memory-disabled stub reporting a healthy "not enabled" skip.
var ErrNoService = errors.New("aivideo:advance: aivideo.TaskService is not wired (nil service)")

// Command is the `aivideo:advance` command handler. It holds the real
// aivideo.TaskService and drives exactly one advance round per Run call.
type Command struct {
	svc *aivideo.TaskService
}

// New returns a Command over the given TaskService. A nil svc returns
// ErrNoService: the command must never run against a memory-disabled stub and
// report a healthy "plugin not enabled" skip while the real production wiring
// is missing. Production wiring must inject the real TaskService assembled by
// the integrator (GORM/Valkey/HTTP/S3 adapters).
func New(svc *aivideo.TaskService) (*Command, error) {
	if svc == nil {
		return nil, ErrNoService
	}
	return &Command{svc: svc}, nil
}

// Run executes one `aivideo:advance` round and returns the command output plus
// an error (nil = exit 0). It fails closed: a zero-value command, an
// out-of-range limit, a plugin-status read failure, or an advance failure is
// returned as a non-nil error — never a silent skip or a fake success.
func (c *Command) Run(ctx context.Context, limit int) (string, error) {
	if c == nil || c.svc == nil {
		return "", ErrNoService
	}
	if limit < 0 || limit > limitMax {
		return "", fmt.Errorf("aivideo:advance: --limit must be an integer in 0-%d, got %d", limitMax, limit)
	}

	enabled, err := c.svc.IsEnabled(ctx)
	if err != nil {
		return "", fmt.Errorf("aivideo:advance: read plugin status: %w", err)
	}
	if !enabled {
		return "AI 短视频插件未启用，跳过", nil
	}

	counts, err := c.svc.Advance(ctx, limit)
	if err != nil {
		return "", fmt.Errorf("aivideo:advance: %w", err)
	}
	if counts.Busy == 1 {
		return "另一个节点正在推进，跳过", nil
	}
	return fmt.Sprintf("检查 %d 条：完成 %d、失败 %d、未完成 %d、留到下一轮 %d",
		counts.Checked, counts.Done, counts.Failed, counts.Pending, counts.Deferred), nil
}
