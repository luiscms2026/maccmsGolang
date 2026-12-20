package heartbeatping

import (
	"context"
	"errors"
)

// Command output lines (v11 MonitorHeartbeatPing::execute).
const (
	// OutputDisabled is printed when monitor.enabled is off (exit 0, no request).
	OutputDisabled = "monitor disabled"
	// OutputNotConfigured is printed when heartbeat_url is empty (exit 0, no request).
	OutputNotConfigured = "monitor.heartbeat_url 未配置，跳过"
	// OutputSent is printed when the external service answered 2xx/3xx (exit 0).
	OutputSent = "外部心跳已发送"
	// OutputFailed is printed when the heartbeat failed (exit 1).
	OutputFailed = "外部心跳失败（详见日志）"
)

// ErrHeartbeatFailed is returned by Run when the external heartbeat failed.
// The schedule command layer maps a non-nil error to a non-zero exit code
// (run=failed), exactly as v11 returns exit 1.
var ErrHeartbeatFailed = errors.New("monitor:heartbeat-ping: external heartbeat failed")

// Command is the monitor:heartbeat-ping command body (v11
// MonitorHeartbeatPing::execute). Run returns the command output and a nil
// error for exit 0, or an error for exit 1. It never reports success when the
// heartbeat did not actually reach the external service.
type Command struct {
	sw     *Switch
	pinger *Pinger
}

// NewCommand returns a Command over the switch and pinger.
func NewCommand(sw *Switch, pinger *Pinger) *Command {
	return &Command{sw: sw, pinger: pinger}
}

// Run executes one heartbeat pass. A nil error maps to exit 0, a non-nil error
// to exit 1 (the integrator's schedule command runner already applies this
// mapping via schedule.Runner).
func (c *Command) Run(ctx context.Context) (string, error) {
	on, err := c.sw.Enabled(ctx)
	if err != nil {
		return "", err
	}
	if !on {
		return OutputDisabled, nil
	}

	result, err := c.pinger.Ping(ctx)
	if err != nil {
		return "", err
	}
	switch result {
	case ResultNotConfigured:
		return OutputNotConfigured, nil
	case ResultOK:
		return OutputSent, nil
	default:
		return OutputFailed, ErrHeartbeatFailed
	}
}
