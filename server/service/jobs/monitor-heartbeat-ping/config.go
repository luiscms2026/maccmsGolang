package heartbeatping

import "context"

// MonitorConfig is the `monitor` config-scope subset this command reads. The
// integrator adapts it from the D01 settings store (scope "monitor", keys
// enabled / heartbeat_url / webhook_allow_private); this package only declares
// the narrow view it needs.
type MonitorConfig struct {
	// Enabled mirrors v11 monitor.enabled. A nil pointer means the key is
	// absent, which MonitorSwitch::enabled() resolves to true (the v11
	// `?? true` default).
	Enabled *bool
	// HeartbeatURL mirrors v11 monitor.heartbeat_url (trimmed at read).
	HeartbeatURL string
	// WebhookAllowPrivate mirrors v11 monitor.webhook_allow_private (issue
	// #607): when true the outbound heartbeat skips the private-network SSRF
	// check, reproducing v10 PushHttp::guardUrl() behaviour.
	WebhookAllowPrivate bool
}

// IsEnabled resolves monitor.enabled with its v11 default (true when absent).
func (c MonitorConfig) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}

// ConfigSource reads the `monitor` config scope. A non-nil error means the
// config could not be read (e.g. the config store is unavailable); the command
// treats it as a visible failure (fail-closed), never as "disabled" or a
// silent skip.
type ConfigSource interface {
	MonitorConfig(ctx context.Context) (MonitorConfig, error)
}
