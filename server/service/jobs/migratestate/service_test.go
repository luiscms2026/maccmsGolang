package migratestate

import (
	"context"
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// fakeLedger is an in-memory AppliedVersionsReader for Service tests.
type fakeLedger struct {
	versions []int
	err      error
}

func (f fakeLedger) AppliedVersions(context.Context) ([]int, error) { return f.versions, f.err }

// fakeRunner is an in-memory Runner for Service tests.
type fakeRunner struct {
	trigger    RunView
	triggerErr error
	run        *RunView
	runErr     error
}

func (f fakeRunner) Trigger(context.Context) (RunView, error) { return f.trigger, f.triggerErr }
func (f fakeRunner) Run(context.Context) (*RunView, error)    { return f.run, f.runErr }

func testMigrations() []versionledger.Migration {
	return []versionledger.Migration{
		{Version: 1, Name: "core_tables"},
		{Version: 2, Name: "audit_log"},
		{Version: 3, Name: "open_app"},
	}
}

// TestPendingAppliedAgainstLedger locks the pending/applied difference:
// an empty ledger (fresh database) yields every migration pending; after the
// ledger records some/all versions the lists flip accordingly; a ledger error
// propagates.
func TestPendingAppliedAgainstLedger(t *testing.T) {
	ctx := context.Background()

	t.Run("empty ledger all pending", func(t *testing.T) {
		svc := New(fakeLedger{versions: nil}, fakeRunner{})
		pending, err := svc.Pending(ctx, testMigrations())
		if err != nil {
			t.Fatalf("Pending = %v", err)
		}
		if len(pending) != 3 {
			t.Fatalf("Pending len = %d, want 3", len(pending))
		}
		for i, m := range pending {
			if m.Version != i+1 {
				t.Fatalf("pending[%d].Version = %d, want %d (list order preserved)", i, m.Version, i+1)
			}
		}
		applied, err := svc.Applied(ctx, testMigrations())
		if err != nil {
			t.Fatalf("Applied = %v", err)
		}
		if len(applied) != 0 {
			t.Fatalf("Applied len = %d, want 0", len(applied))
		}
	})

	t.Run("partial applied", func(t *testing.T) {
		svc := New(fakeLedger{versions: []int{1, 2}}, fakeRunner{})
		pending, err := svc.Pending(ctx, testMigrations())
		if err != nil {
			t.Fatalf("Pending = %v", err)
		}
		if len(pending) != 1 || pending[0].Version != 3 {
			t.Fatalf("Pending = %v, want [version 3]", pending)
		}
		applied, err := svc.Applied(ctx, testMigrations())
		if err != nil {
			t.Fatalf("Applied = %v", err)
		}
		if len(applied) != 2 || applied[0].Version != 1 || applied[1].Version != 2 {
			t.Fatalf("Applied = %v, want [1 2]", applied)
		}
	})

	t.Run("fully applied none pending", func(t *testing.T) {
		svc := New(fakeLedger{versions: []int{1, 2, 3}}, fakeRunner{})
		pending, err := svc.Pending(ctx, testMigrations())
		if err != nil {
			t.Fatalf("Pending = %v", err)
		}
		if len(pending) != 0 {
			t.Fatalf("Pending len = %d, want 0", len(pending))
		}
		applied, err := svc.Applied(ctx, testMigrations())
		if err != nil {
			t.Fatalf("Applied = %v", err)
		}
		if len(applied) != 3 {
			t.Fatalf("Applied len = %d, want 3", len(applied))
		}
	})

	t.Run("ledger error propagates", func(t *testing.T) {
		boom := errors.New("ledger down")
		svc := New(fakeLedger{err: boom}, fakeRunner{})
		if _, err := svc.Pending(ctx, testMigrations()); !errors.Is(err, boom) {
			t.Fatalf("Pending err = %v, want %v", err, boom)
		}
		if _, err := svc.Applied(ctx, testMigrations()); !errors.Is(err, boom) {
			t.Fatalf("Applied err = %v, want %v", err, boom)
		}
	})
}

// TestRunTriggerDelegation locks the Service.RunTrigger/Run delegation to the
// runner and the error-code passthrough.
func TestRunTriggerDelegation(t *testing.T) {
	ctx := context.Background()

	want := RunView{Status: "queued", ID: 7}
	svc := New(fakeLedger{}, fakeRunner{trigger: want})
	got, err := svc.RunTrigger(ctx)
	if err != nil {
		t.Fatalf("RunTrigger = %v", err)
	}
	if got.ID != 7 || got.Status != "queued" {
		t.Fatalf("RunTrigger = %+v, want %+v", got, want)
	}

	svc = New(fakeLedger{}, fakeRunner{triggerErr: ErrMigrationAlreadyRunning})
	_, err = svc.RunTrigger(ctx)
	if !errors.Is(err, ErrMigrationAlreadyRunning) {
		t.Fatalf("RunTrigger err = %v, want ErrMigrationAlreadyRunning", err)
	}
	if Code(err) != CodeMigrationAlreadyRunning {
		t.Fatalf("Code = %q, want %q", Code(err), CodeMigrationAlreadyRunning)
	}

	svc = New(fakeLedger{}, fakeRunner{run: &want})
	gotRun, err := svc.Run(ctx)
	if err != nil || gotRun == nil || gotRun.ID != 7 {
		t.Fatalf("Run = %+v, %v; want ID 7", gotRun, err)
	}

	svc = New(fakeLedger{}, fakeRunner{run: nil})
	gotRun, err = svc.Run(ctx)
	if err != nil || gotRun != nil {
		t.Fatalf("Run = %+v, %v; want nil", gotRun, err)
	}
}
