package heartbeatping

import (
	"context"
	"errors"
	"net/url"
	"strings"
)

// Logger is the narrow logging boundary for heartbeat failures. The production
// wiring adapts a *zap.SugaredLogger (Warnf); tests inject a buffer to assert
// that only the host — never the full URL — is logged.
type Logger interface {
	Warnf(template string, args ...any)
}

// Switch mirrors v11 MonitorSwitch: the monitor.enabled master switch.
type Switch struct {
	config ConfigSource
}

// NewSwitch returns a Switch over config.
func NewSwitch(config ConfigSource) *Switch {
	return &Switch{config: config}
}

// Enabled reports whether monitor.enabled is on (default true when the key is
// absent). A config read failure is returned as an error so the command layer
// can fail closed instead of treating an unreadable config as "disabled".
func (s *Switch) Enabled(ctx context.Context) (bool, error) {
	cfg, err := s.config.MonitorConfig(ctx)
	if err != nil {
		return false, err
	}
	return cfg.IsEnabled(), nil
}

// Result is the tri-state ping outcome (v11 ?bool: null / true / false).
type Result int

const (
	// ResultNotConfigured = v11 null: heartbeat_url is empty/whitespace.
	ResultNotConfigured Result = iota
	// ResultOK = v11 true: the external service answered 2xx/3xx.
	ResultOK
	// ResultFailed = v11 false: blocked / network / timeout / 4xx-5xx / too large.
	ResultFailed
)

// Pinger mirrors v11 MonitorHeartbeatPinger: read monitor.heartbeat_url, send
// one GET, map the outcome. It never returns an error for a heartbeat failure
// — a blocked / timeout / connection-failed / 4xx-5xx / too-large outcome is a
// definitive ResultFailed, logged with the host only. The sole error path is a
// config read failure (fail-closed at the command layer).
type Pinger struct {
	config ConfigSource
	client Client
	logger Logger
}

// NewPinger returns a Pinger over config, client and logger (logger may be nil
// to suppress the failure log).
func NewPinger(config ConfigSource, client Client, logger Logger) *Pinger {
	return &Pinger{config: config, client: client, logger: logger}
}

// Ping performs one heartbeat and returns its tri-state outcome.
func (p *Pinger) Ping(ctx context.Context) (Result, error) {
	cfg, err := p.config.MonitorConfig(ctx)
	if err != nil {
		return ResultFailed, err
	}
	rawURL := strings.TrimSpace(cfg.HeartbeatURL)
	if rawURL == "" {
		return ResultNotConfigured, nil
	}

	_, err = p.client.Get(ctx, rawURL, cfg.WebhookAllowPrivate)
	if err != nil {
		var f *Failure
		if !errors.As(err, &f) {
			// Defensive: any non-Failure error is still a failure, never a
			// success (fail-closed).
			f = &Failure{Kind: KindConnectionFailed, cause: err}
		}
		p.logFailure(rawURL, f)
		return ResultFailed, nil
	}
	return ResultOK, nil
}

// logFailure logs host + reason, never the full URL (the path carries the uuid
// credential). v11 message: "监控外部心跳失败：host=%s，%s".
func (p *Pinger) logFailure(rawURL string, f *Failure) {
	if p.logger == nil {
		return
	}
	host := ""
	if u, err := url.Parse(rawURL); err == nil {
		host = u.Hostname()
	}
	p.logger.Warnf("监控外部心跳失败：host=%s，%s", host, f.Reason())
}
