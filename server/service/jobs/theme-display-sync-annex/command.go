package themedisplaysyncannex

import (
	"context"
	"errors"
)

// Command is the theme-display:sync-annex command handler (v11
// ThemeDisplaySyncAnnex::execute). It takes no options and fails closed: a
// mis-wired command, an unexpected argument, or any reconcile failure returns a
// non-nil error (mapped to exit code 1), so it never reports a fake success.
type Command struct {
	service *Service
}

// NewCommand returns a Command backed by service.
func NewCommand(service *Service) *Command {
	return &Command{service: service}
}

// Run executes the command. args must be empty (the command takes no options).
// On success it returns the v11 summary message and a nil error; a non-nil error
// maps to exit code 1.
func (c *Command) Run(ctx context.Context, args []string) (string, error) {
	if c.service == nil {
		return "", errMissingService
	}
	if len(args) > 0 {
		return "", errUnexpectedArgs
	}
	res, err := c.service.Reconcile(ctx)
	if err != nil {
		return "", err
	}
	return res.Output(), nil
}

// ExitCode maps a command error to a process exit code (0 on success, 1 on any
// failure), mirroring v11 ThemeDisplaySyncAnnex::execute returning 0 on success
// and the integrator's worker mapping a non-nil error to non-zero.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	return 1
}

// IsUnexpectedArgs reports whether err is the unexpected-argument error,
// distinct from a mis-wiring or a reconcile failure.
func IsUnexpectedArgs(err error) bool {
	return errors.Is(err, errUnexpectedArgs)
}
