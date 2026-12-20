package themedisplaysyncannex

import (
	"context"
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

func TestCommandRunSuccess(t *testing.T) {
	store := NewMemoryStore(annex.Record{ID: 1, Disk: "s3", Path: "uploads/a.jpg"})
	cfg := map[string]any{"logo": map[string]any{"bpic": url("uploads/a.jpg")}}
	cmd := NewCommand(testService(cfg, store))

	out, err := cmd.Run(context.Background(), nil)
	if err != nil {
		t.Fatalf("Run err = %v, want nil", err)
	}
	if out != "主题呈现配置附件引用已同步" {
		t.Fatalf("Run output = %q, want the v11 summary", out)
	}
	if ExitCode(nil) != 0 {
		t.Fatalf("ExitCode(nil) = %d, want 0", ExitCode(nil))
	}
}

func TestCommandRunNilServiceFailsClosed(t *testing.T) {
	cmd := NewCommand(nil)
	if _, err := cmd.Run(context.Background(), nil); !errors.Is(err, errMissingService) {
		t.Fatalf("Run(nil service) err = %v, want errMissingService", err)
	}
}

func TestCommandRunRejectsArgs(t *testing.T) {
	cmd := NewCommand(testService(map[string]any{}, NewMemoryStore()))
	out, err := cmd.Run(context.Background(), []string{"--dir=x"})
	if !IsUnexpectedArgs(err) {
		t.Fatalf("Run(--dir=x) err = %v, want errUnexpectedArgs", err)
	}
	if out != "" {
		t.Fatalf("Run output = %q, want empty", out)
	}
}

func TestCommandRunPropagatesReconcileError(t *testing.T) {
	store := NewMemoryStore()
	store.FailList(errors.New("ledger read failed"))
	cmd := NewCommand(testService(map[string]any{}, store))

	out, err := cmd.Run(context.Background(), nil)
	if err == nil {
		t.Fatal("Run err = nil, want non-nil (reconcile failure)")
	}
	if out != "" {
		t.Fatalf("Run output = %q, want empty on failure", out)
	}
	if ExitCode(err) != 1 {
		t.Fatalf("ExitCode = %d, want 1", ExitCode(err))
	}
}

// TestCommandRunMissingDiskURLFailsClosed: the mis-wired-resolver state must
// propagate to the command as a failure (non-zero exit), never the success line.
func TestCommandRunMissingDiskURLFailsClosed(t *testing.T) {
	store := NewMemoryStore(annex.Record{ID: 1, Disk: "s3", Path: "uploads/a.jpg", MID: annex.MidThemeDisplay, RID: 0})
	cfg := map[string]any{"logo": map[string]any{"bpic": url("uploads/a.jpg")}}
	cmd := NewCommand(New(ConfigFunc(func(context.Context) (map[string]any, error) { return cfg, nil }), store))

	out, err := cmd.Run(context.Background(), nil)
	if !errors.Is(err, errMissingDiskURL) {
		t.Fatalf("Run err = %v, want errMissingDiskURL", err)
	}
	if out != "" {
		t.Fatalf("Run output = %q, want empty on failure", out)
	}
	if ExitCode(err) != 1 {
		t.Fatalf("ExitCode = %d, want 1", ExitCode(err))
	}
}

func TestExitCode(t *testing.T) {
	if ExitCode(nil) != 0 {
		t.Fatalf("ExitCode(nil) = %d, want 0", ExitCode(nil))
	}
	for _, err := range []error{errMissingService, errUnexpectedArgs, errMissingConfig, errMissingStore, errMissingDiskURL, errTooManyImages} {
		if ExitCode(err) != 1 {
			t.Fatalf("ExitCode(%v) = %d, want 1", err, ExitCode(err))
		}
	}
}
