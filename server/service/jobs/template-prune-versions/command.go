package templatepruneversions

import (
	"context"
	"errors"
	"fmt"
)

// Command is the template:prune-versions command handler (v11
// app/common/command/TemplatePruneVersions::execute). It has no options — the
// keep count is read from config, never from the CLI — and it fails closed: a
// mis-wired command, an unexpected argument, or a pass with any failure returns
// a non-nil error (mapped to exit code 1), so it never reports a fake success.
type Command struct {
	pruner *Pruner
}

// NewCommand returns a Command backed by pruner.
func NewCommand(pruner *Pruner) *Command {
	return &Command{pruner: pruner}
}

// Run executes the command. args must be empty (the command takes no options).
// It always returns the v11 summary message; a non-nil error — a pass with
// failures, an unexpected argument, or a mis-wired command — maps to exit code 1.
func (c *Command) Run(ctx context.Context, args []string) (string, error) {
	if c.pruner == nil {
		return "", errMissingDependency
	}
	if len(args) > 0 {
		return "", errUnexpectedArgs
	}
	res, err := c.pruner.PruneAll(ctx)
	if err != nil {
		return "", err
	}
	msg := fmt.Sprintf(
		"已处理 %d 个模板包，回收 %d 个历史版本、%d 个孤儿文件目录，失败 %d 项",
		res.Packs, res.DeletedVersions, res.DeletedOrphans, res.Failures,
	)
	if res.Failures > 0 {
		return msg, fmt.Errorf("%w: %d 项", errPruneFailures, res.Failures)
	}
	return msg, nil
}

// ExitCode maps a command error to a process exit code (0 on success, 1 on any
// failure), mirroring v11 TemplatePruneVersions::execute's `failures > 0 ? 1 : 0`.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	return 1
}

// IsFailures reports whether err is the "a pass completed with failures" error,
// distinct from a mis-wiring or unexpected-argument error.
func IsFailures(err error) bool {
	return errors.Is(err, errPruneFailures)
}
