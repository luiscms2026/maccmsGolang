package securityprune

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCommandMonitorDisabled(t *testing.T) {
	store := NewMemoryStore()
	store.SeedAccessAnomaly(before(400))
	svc := newTestService(store)
	cmd := NewCommand(svc, WithMonitorEnabled(func(context.Context) (bool, error) { return false, nil }))

	out, err := cmd.Run(context.Background(), nil)
	if err != nil {
		t.Fatalf("Run err = %v, want nil (disabled skip is exit 0)", err)
	}
	if out != MonitorDisabledMessage {
		t.Fatalf("output = %q, want %q", out, MonitorDisabledMessage)
	}
	if got := store.AccessAnomalyCreatedAts(); len(got) != 1 {
		t.Fatalf("monitor-disabled run must not touch data, rows = %d", len(got))
	}
}

func TestCommandDefaultDaysUsesConfigAnomalyWindow(t *testing.T) {
	// days=nil → ip_block uses DefaultDays=90, anomaly uses anomaly_retain_days
	// (default 30). Seed one anomaly 31 days old (deleted under 30) and one
	// ip_block old+revoked (deleted under 90).
	store := NewMemoryStore()
	store.SeedAccessAnomaly(before(31))
	store.SeedMonitorAbnormalAccess(fixedNow.Add(-31 * daySeconds * time.Second).Unix())
	revoked := before(400)
	store.SeedIPBlock(before(200), before(400), &revoked)
	svc := newTestService(store)
	cmd := NewCommand(svc)

	out, err := cmd.Run(context.Background(), nil)
	if err != nil {
		t.Fatalf("Run(nil) err = %v", err)
	}
	want := "已清理：access_anomaly=1 monitor_abnormal_access=1（保留 30 天）ip_block=1（保留 90 天）"
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

func TestCommandExplicitDays(t *testing.T) {
	// days=30 (explicit) → anomaly window == ip_block window == 30.
	store := NewMemoryStore()
	store.SeedAccessAnomaly(before(31))
	svc := newTestService(store)
	cmd := NewCommand(svc)

	out, err := cmd.Run(context.Background(), intPtr(30))
	if err != nil {
		t.Fatalf("Run(30) err = %v", err)
	}
	if !strings.Contains(out, "access_anomaly=1") || !strings.Contains(out, "（保留 30 天）") || !strings.Contains(out, "ip_block=0（保留 30 天）") {
		t.Fatalf("output = %q, want the explicit-30-days summary", out)
	}
}

func TestCommandInvalidDaysFailsClosed(t *testing.T) {
	store := NewMemoryStore()
	store.SeedAccessAnomaly(before(400))
	svc := newTestService(store)
	cmd := NewCommand(svc)

	_, err := cmd.Run(context.Background(), intPtr(0))
	if !errors.Is(err, ErrInvalidDays) {
		t.Fatalf("Run(0) err = %v, want ErrInvalidDays (no fake success)", err)
	}
	if got := store.AccessAnomalyCreatedAts(); len(got) != 1 {
		t.Fatalf("invalid-days run must not touch data")
	}
}

func TestCommandConfigReadErrorFailsClosed(t *testing.T) {
	store := NewMemoryStore()
	svc := newTestService(store)
	boom := errors.New("config unavailable")
	cmd := NewCommand(svc, WithAnomalyRetainDays(func(context.Context) (int, error) { return 0, boom }))

	_, err := cmd.Run(context.Background(), nil)
	if err == nil || !errors.Is(err, boom) {
		t.Fatalf("Run err = %v, want wrapped config read error", err)
	}
}

func TestCommandMonitorSwitchReadErrorFailsClosed(t *testing.T) {
	svc := newTestService(NewMemoryStore())
	boom := errors.New("monitor switch unavailable")
	cmd := NewCommand(svc, WithMonitorEnabled(func(context.Context) (bool, error) { return false, boom }))

	_, err := cmd.Run(context.Background(), nil)
	if err == nil || !errors.Is(err, boom) {
		t.Fatalf("Run err = %v, want wrapped monitor switch read error", err)
	}
}
