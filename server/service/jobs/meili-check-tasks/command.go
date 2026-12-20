package meilichecktasks

import (
	"context"
	"errors"
	"fmt"
)

// Command is the `meili:check-tasks` command handler (v11 MeiliTaskCheck.php).
// It owns no state that must outlive a run beyond the injected monitor.
type Command struct {
	monitor *Monitor
}

// NewCommand returns a Command over monitor. A nil monitor fails closed in Run
// (never a fake success).
func NewCommand(monitor *Monitor) *Command {
	return &Command{monitor: monitor}
}

// Result is the command outcome (v11 MeiliTaskCheck::execute output).
type Result struct {
	// FailedCount is the number of newly found+logged failed tasks.
	FailedCount int
}

// Summary renders the v11 command output line.
func (r Result) Summary() string {
	return fmt.Sprintf("本次检查发现 %d 个新失败任务（已记入日志）", r.FailedCount)
}

// Run executes the command: poll Meili's recent tasks, log newly failed ones,
// and render the outcome. A non-nil error means the check itself failed
// (fail-closed — e.g. Meili unreachable or missing wiring), never a fake
// success. A disabled Meili yields (Result{FailedCount: 0}, nil).
func (c *Command) Run(ctx context.Context) (Result, error) {
	if c.monitor == nil {
		return Result{}, errors.New("meili:check-tasks: monitor not wired")
	}
	n, err := c.monitor.CheckFailedTasks(ctx)
	if err != nil {
		return Result{}, err
	}
	return Result{FailedCount: n}, nil
}
