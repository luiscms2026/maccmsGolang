package heartbeatping

import (
	"context"
	"errors"
	"testing"
)

func newTestCommand(cfg MonitorConfig, client Client) (*Command, *MemoryConfigSource) {
	src := NewMemoryConfigSource(cfg)
	sw := NewSwitch(src)
	p := NewPinger(src, client, nil)
	return NewCommand(sw, p), src
}

// TestCommandRunMapsExitCodes pins the v11 CLI exit mapping end to end:
//
//   - disabled → "monitor disabled", nil (exit 0)
//   - not configured → "未配置", nil (exit 0)
//   - 2xx/3xx → "已发送", nil (exit 0)
//   - failure → "失败", ErrHeartbeatFailed (exit 1)
//   - config read failure → error (exit 1)
func TestCommandRunMapsExitCodes(t *testing.T) {
	ctx := context.Background()

	t.Run("disabled", func(t *testing.T) {
		cli := &fakeClient{resp: &Response{Status: 200}}
		c, _ := newTestCommand(MonitorConfig{Enabled: boolPtr(false), HeartbeatURL: "https://hc-ping.com/x"}, cli)
		out, err := c.Run(ctx)
		if err != nil || out != OutputDisabled {
			t.Fatalf("Run = (%q, %v), want (%q, nil)", out, err, OutputDisabled)
		}
		if cli.hitCount() != 0 {
			t.Fatalf("disabled still issued %d requests, want 0", cli.hitCount())
		}
	})

	t.Run("not_configured", func(t *testing.T) {
		cli := &fakeClient{resp: &Response{Status: 200}}
		c, _ := newTestCommand(MonitorConfig{HeartbeatURL: "  "}, cli)
		out, err := c.Run(ctx)
		if err != nil || out != OutputNotConfigured {
			t.Fatalf("Run = (%q, %v), want (%q, nil)", out, err, OutputNotConfigured)
		}
		if cli.hitCount() != 0 {
			t.Fatalf("not-configured still issued %d requests, want 0", cli.hitCount())
		}
	})

	t.Run("success", func(t *testing.T) {
		cli := &fakeClient{resp: &Response{Status: 204}}
		c, _ := newTestCommand(MonitorConfig{HeartbeatURL: "https://hc-ping.com/ok"}, cli)
		out, err := c.Run(ctx)
		if err != nil || out != OutputSent {
			t.Fatalf("Run = (%q, %v), want (%q, nil)", out, err, OutputSent)
		}
	})

	t.Run("failure_exit_1", func(t *testing.T) {
		cli := &fakeClient{err: &Failure{Kind: KindServerError, StatusCode: 500}}
		c, _ := newTestCommand(MonitorConfig{HeartbeatURL: "https://hc-ping.com/fail"}, cli)
		out, err := c.Run(ctx)
		if !errors.Is(err, ErrHeartbeatFailed) {
			t.Fatalf("Run err = %v, want ErrHeartbeatFailed", err)
		}
		if out != OutputFailed {
			t.Fatalf("Run out = %q, want %q", out, OutputFailed)
		}
	})

	t.Run("config_read_failure_exit_1", func(t *testing.T) {
		boom := errors.New("db unavailable")
		src := &errConfigSource{err: boom}
		c := NewCommand(NewSwitch(src), NewPinger(src, &fakeClient{}, nil))
		_, err := c.Run(ctx)
		if !errors.Is(err, boom) {
			t.Fatalf("Run err = %v, want the config read error (fail-closed)", err)
		}
	})
}

// TestCommandDefaultEnabledOn pins the MonitorSwitch default: an absent
// `enabled` key resolves to on (v11 `?? true`), so the heartbeat is sent.
func TestCommandDefaultEnabledOn(t *testing.T) {
	ctx := context.Background()
	cli := &fakeClient{resp: &Response{Status: 200}}
	c, _ := newTestCommand(MonitorConfig{HeartbeatURL: "https://hc-ping.com/x"}, cli)
	out, err := c.Run(ctx)
	if err != nil || out != OutputSent {
		t.Fatalf("Run (enabled absent) = (%q, %v), want (%q, nil)", out, err, OutputSent)
	}
	if cli.hitCount() != 1 {
		t.Fatalf("default-on issued %d requests, want 1", cli.hitCount())
	}
}
