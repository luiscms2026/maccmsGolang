package templatepruneversions

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
)

func TestCommandRunSuccess(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	v := seedPack(t, store, testDir, 6, 1)
	cmd := NewCommand(newTestPruner(store, keepOf(3)))

	out, err := cmd.Run(context.Background(), nil)
	if err != nil {
		t.Fatalf("Run err = %v, want nil", err)
	}
	if !strings.Contains(out, "回收 2 个历史版本") {
		t.Fatalf("output = %q, want contains 回收 2 个历史版本", out)
	}
	if m := manifests(t, store, testDir); !equalStrings(m, []string{v[5], v[4], v[3], v[0]}) {
		t.Fatalf("manifests = %v, want [%s %s %s %s]", m, v[5], v[4], v[3], v[0])
	}
	if ExitCode(nil) != 0 {
		t.Fatalf("ExitCode(nil) = %d, want 0", ExitCode(nil))
	}
}

func TestCommandRunFailsClosedOnArgs(t *testing.T) {
	cmd := NewCommand(newTestPruner(storage.NewMemoryObjectStore(), keepOf(3)))

	out, err := cmd.Run(context.Background(), []string{"--days=1"})
	if !errors.Is(err, errUnexpectedArgs) {
		t.Fatalf("Run(--days=1) err = %v, want errUnexpectedArgs", err)
	}
	if out != "" {
		t.Fatalf("output = %q, want empty", out)
	}
}

func TestCommandRunFailsClosedOnPackFailure(t *testing.T) {
	store := storage.NewMemoryObjectStore()
	good := seedPack(t, store, testDir, 6, 6)
	badDir := "s97badpack"
	for i := 1; i <= 6; i++ {
		if err := store.Put(context.Background(), storage.ManifestKey(badDir, seedVersion(i)), []byte("{}")); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Put(context.Background(), storage.CurrentKey(badDir), []byte("not json")); err != nil {
		t.Fatal(err)
	}
	cmd := NewCommand(newTestPruner(store, keepOf(3)))

	out, err := cmd.Run(context.Background(), nil)
	if err == nil {
		t.Fatal("Run err = nil, want non-nil (fail-closed)")
	}
	if !IsFailures(err) {
		t.Fatalf("Run err = %v, want IsFailures", err)
	}
	if !strings.Contains(out, "失败 1 项") {
		t.Fatalf("output = %q, want contains 失败 1 项", out)
	}
	if ExitCode(err) != 1 {
		t.Fatalf("ExitCode = %d, want 1", ExitCode(err))
	}
	// The healthy pack was pruned; the bad pack was left untouched.
	if m := manifests(t, store, testDir); !equalStrings(m, []string{good[5], good[4], good[3]}) {
		t.Fatalf("good pack manifests = %v, want [%s %s %s]", m, good[5], good[4], good[3])
	}
	if n := len(manifests(t, store, badDir)); n != 6 {
		t.Fatalf("bad pack kept = %d, want 6 (untouched)", n)
	}
}

func TestCommandRunFailsClosedOnListFailure(t *testing.T) {
	cmd := NewCommand(newTestPruner(&listFailStore{err: errors.New("s3 down")}, keepOf(3)))

	out, err := cmd.Run(context.Background(), nil)
	if err == nil {
		t.Fatal("Run err = nil, want non-nil (fail-closed)")
	}
	if !strings.Contains(out, "已处理 0 个模板包") || !strings.Contains(out, "失败 1 项") {
		t.Fatalf("output = %q, want contains 已处理 0 个模板包 and 失败 1 项", out)
	}
	if ExitCode(err) != 1 {
		t.Fatalf("ExitCode = %d, want 1", ExitCode(err))
	}
}

func TestCommandNilPrunerFailsClosed(t *testing.T) {
	cmd := NewCommand(nil)
	_, err := cmd.Run(context.Background(), nil)
	if !errors.Is(err, errMissingDependency) {
		t.Fatalf("Run(nil pruner) err = %v, want errMissingDependency", err)
	}
}

func TestExitCodeAndIsFailures(t *testing.T) {
	if ExitCode(nil) != 0 {
		t.Fatalf("ExitCode(nil) = %d, want 0", ExitCode(nil))
	}
	if ExitCode(errUnexpectedArgs) != 1 {
		t.Fatalf("ExitCode(errUnexpectedArgs) = %d, want 1", ExitCode(errUnexpectedArgs))
	}
	if ExitCode(errPruneFailures) != 1 {
		t.Fatalf("ExitCode(errPruneFailures) = %d, want 1", ExitCode(errPruneFailures))
	}
	if !IsFailures(errPruneFailures) {
		t.Fatal("IsFailures(errPruneFailures) = false, want true")
	}
	if IsFailures(errUnexpectedArgs) {
		t.Fatal("IsFailures(errUnexpectedArgs) = true, want false")
	}
}
