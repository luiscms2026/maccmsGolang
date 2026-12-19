package accesslogprune

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Command is the access-log:prune command handler (v11
// app/common/command/AccessLogPrune::execute): it parses the --days option, runs
// the Pruner, and returns the command output plus an error that the caller (the
// schedule Runner) maps to a non-zero exit code. Every failure path — a
// non-integer --days, an out-of-range --days, a missing store, or a persistence
// error — returns a non-nil error so the command fails closed and never reports
// a fake success.
type Command struct {
	pruner *Pruner
}

// NewCommand returns a Command backed by pruner.
func NewCommand(pruner *Pruner) *Command {
	return &Command{pruner: pruner}
}

// Run executes the command with args (typically os.Args[1:], e.g.
// "--days=365" or "--days 365"). An omitted --days uses DefaultDays. It returns
// the v11 success message on success; a non-nil error maps to exit code 1.
func (c *Command) Run(ctx context.Context, args []string) (string, error) {
	if c.pruner == nil {
		return "", errMissingDependency
	}

	days, err := parseDays(args)
	if err != nil {
		return "", err
	}

	res, err := c.pruner.Prune(ctx, days)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("已清理 %d 条超过 %d 天的访问日志", res.Deleted, days), nil
}

// parseDays resolves the effective --days from args. It accepts both
// "--days=N" and "--days N" (think-console's Option shapes), rejects any other
// argument, and rejects a non-integer value with ErrDaysNotInteger. Omitted
// --days yields DefaultDays. The returned value is NOT range-validated here —
// Prune owns the [MinDays, MaxDays] bound check (v11 keeps the bound check in
// the service layer).
func parseDays(args []string) (int, error) {
	days := DefaultDays
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--days":
			if i+1 >= len(args) {
				return 0, ErrDaysNotInteger
			}
			i++
			v, err := strconv.Atoi(args[i])
			if err != nil {
				return 0, ErrDaysNotInteger
			}
			days = v
		case strings.HasPrefix(arg, "--days="):
			v, err := strconv.Atoi(strings.TrimPrefix(arg, "--days="))
			if err != nil {
				return 0, ErrDaysNotInteger
			}
			days = v
		default:
			return 0, fmt.Errorf("accesslogprune: 未知参数 %q", arg)
		}
	}
	return days, nil
}

// ExitCode maps a command error to a process exit code, mirroring v11
// AccessLogPrune::execute (0 on success, 1 on any parse/validation/persistence
// failure). It is a convenience for the integrator's schedule Runner, which
// already treats a non-nil error as a failure; the schedule worker itself
// records the error text into run.output rather than surfacing a process code.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	return 1
}

// IsInvalidDays reports whether err is the out-of-range --days failure.
func IsInvalidDays(err error) bool {
	return errors.Is(err, ErrInvalidDays)
}
