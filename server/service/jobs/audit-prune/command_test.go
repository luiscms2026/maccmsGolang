package auditprune

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// TestParseDays locks the option resolution: omitted → DefaultDays, both
// "--days=N" and "--days N" forms, non-integer → ErrDaysNotInteger, unknown
// args → error.
func TestParseDays(t *testing.T) {
	cases := []struct {
		name      string
		args      []string
		want      int
		wantErr   bool
		wantErrIs error // when non-nil, err must satisfy errors.Is(err, wantErrIs)
	}{
		{"omitted", nil, DefaultDays, false, nil},
		{"equals_form", []string{"--days=200"}, 200, false, nil},
		{"space_form", []string{"--days", "200"}, 200, false, nil},
		{"zero", []string{"--days=0"}, 0, false, nil}, // parsed fine; range-checked by Prune
		{"non_integer", []string{"--days=abc"}, 0, true, ErrDaysNotInteger},
		{"space_non_integer", []string{"--days", "abc"}, 0, true, ErrDaysNotInteger},
		{"missing_value", []string{"--days"}, 0, true, ErrDaysNotInteger},
		{"unknown_arg", []string{"--foo=1"}, 0, true, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := parseDays(c.args)
			if c.wantErr {
				if err == nil {
					t.Fatalf("parseDays(%v) err = nil, want an error", c.args)
				}
				if c.wantErrIs != nil && !errors.Is(err, c.wantErrIs) {
					t.Fatalf("parseDays(%v) err = %v, want errors.Is %v", c.args, err, c.wantErrIs)
				}
			} else if err != nil {
				t.Fatalf("parseDays(%v) err = %v, want nil", c.args, err)
			}
			if got != c.want {
				t.Fatalf("parseDays(%v) = %d, want %d", c.args, got, c.want)
			}
		})
	}
}

// TestCommandRunDefaultSuccess locks the happy path: omitted --days uses
// DefaultDays and the output is the v11 success message.
func TestCommandRunDefaultSuccess(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(fixedNow.Add(-400 * 24 * time.Hour))
	cmd := NewCommand(newTestPruner(store))

	out, err := cmd.Run(ctx, nil)
	if err != nil {
		t.Fatalf("Run(nil) err = %v, want nil", err)
	}
	want := "已清理 1 条超过 365 天的管理员审计记录"
	if out != want {
		t.Fatalf("Run(nil) output = %q, want %q", out, want)
	}
}

// TestCommandRunExplicitDays locks the --days=N path end to end.
func TestCommandRunExplicitDays(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore(
		fixedNow.Add(-181*24*time.Hour), // over 180 days → deleted
		fixedNow.Add(-time.Hour),        // inside window → survives
	)
	cmd := NewCommand(newTestPruner(store))

	out, err := cmd.Run(ctx, []string{"--days=180"})
	if err != nil {
		t.Fatalf("Run(--days=180) err = %v, want nil", err)
	}
	if out != "已清理 1 条超过 180 天的管理员审计记录" {
		t.Fatalf("Run(--days=180) output = %q", out)
	}
}

// TestCommandRunFailClosed locks the fail-closed contract: every invalid or
// failing input returns a non-nil error (→ exit code 1) and never the success
// message.
func TestCommandRunFailClosed(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{"non_integer", []string{"--days=abc"}},
		{"zero", []string{"--days=0"}},
		{"negative", []string{"--days=-1"}},
		{"above_max", []string{"--days=3651"}},
		{"unknown_arg", []string{"--bogus"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			store := NewMemoryStore(fixedNow.Add(-400 * 24 * time.Hour))
			cmd := NewCommand(newTestPruner(store))

			out, err := cmd.Run(ctx, c.args)
			if err == nil {
				t.Fatalf("Run(%v) err = nil, want non-nil (fail-closed)", c.args)
			}
			if strings.HasPrefix(out, "已清理") {
				t.Fatalf("Run(%v) output = %q, want empty (no fake success)", c.args, out)
			}
			// No rows may be deleted on an invalid input (zero/negative/out-of-range
			// and unknown args must not reach the delete; non-integer fails parse).
			ids, records := store.Snapshot()
			if len(ids) != 1 || len(records) != 0 {
				t.Fatalf("Run(%v) must not delete or record: rows=%v records=%d", c.args, ids, len(records))
			}
		})
	}
}

// TestCommandRunPersistenceFailureFailClosed pins that a store failure surfaces
// as a non-nil error from Run (not a success message).
func TestCommandRunPersistenceFailureFailClosed(t *testing.T) {
	boom := errors.New("db down")
	pruner := newTestPruner(&errStore{deleteErr: boom})
	cmd := NewCommand(pruner)

	out, err := cmd.Run(context.Background(), []string{"--days=180"})
	if err != boom {
		t.Fatalf("Run err = %v, want the raw store error", err)
	}
	if out != "" {
		t.Fatalf("Run output = %q, want empty", out)
	}
}

// TestCommandNilPrunerFailsClosed pins the mis-wiring contract at the command
// layer.
func TestCommandNilPrunerFailsClosed(t *testing.T) {
	cmd := NewCommand(nil)
	_, err := cmd.Run(context.Background(), nil)
	if !errors.Is(err, errMissingDependency) {
		t.Fatalf("Run(nil pruner) err = %v, want errMissingDependency", err)
	}
}

// TestExitCode locks the exit-code mapping helper.
func TestExitCode(t *testing.T) {
	if ExitCode(nil) != 0 {
		t.Fatalf("ExitCode(nil) = %d, want 0", ExitCode(nil))
	}
	if ExitCode(ErrInvalidDays) != 1 {
		t.Fatalf("ExitCode(ErrInvalidDays) = %d, want 1", ExitCode(ErrInvalidDays))
	}
	if !IsInvalidDays(ErrInvalidDays) {
		t.Fatal("IsInvalidDays(ErrInvalidDays) = false, want true")
	}
}
