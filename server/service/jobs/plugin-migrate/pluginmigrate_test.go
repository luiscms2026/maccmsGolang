package pluginmigrate

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// svc builds a Service over the memory doubles. registered are the code-level
// known slugs; installed are the built-in rows with status>=1; versions is the
// per-slug migration catalog fed to the MemoryMigrator.
func svc(registered []string, installed []string, versions map[string][]int64) (*Service, *MemoryMigrator) {
	mig := NewMemoryMigrator(versions)
	return New(NewMemoryRegistry(registered...), NewMemoryStore(installed...), mig), mig
}

func TestMigrateAllAppliesPending(t *testing.T) {
	s, mig := svc(
		[]string{"adminloginbg", "mpt", "socialws"},
		[]string{"adminloginbg", "mpt", "socialws"},
		map[string][]int64{"adminloginbg": {20260922000201}, "mpt": {20260922000401, 20260922000402}},
	)

	res, err := s.Migrate(context.Background(), "")
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if len(res) != 3 {
		t.Fatalf("results = %d, want 3 (three installed plugins)", len(res))
	}
	// All three are processed; socialws (no migrations) reports done with no versions.
	for _, r := range res {
		if r.State != StateDone {
			t.Errorf("plugin %s state = %s, want done", r.Slug, r.State)
		}
	}
	if got := mig.Applied("mpt"); len(got) != 2 {
		t.Errorf("mpt applied = %v, want 2 versions", got)
	}
	if got := mig.Applied("socialws"); len(got) != 0 {
		t.Errorf("socialws applied = %v, want none (no migrations)", got)
	}

	// Re-run is idempotent: no version applied again.
	res2, err := s.Migrate(context.Background(), "")
	if err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	for _, r := range res2 {
		if len(r.Versions) != 0 {
			t.Errorf("second migrate %s applied %v, want empty (idempotent)", r.Slug, r.Versions)
		}
	}
}

func TestMigrateFailureIsolation(t *testing.T) {
	s, mig := svc(
		[]string{"adminloginbg", "mpt"},
		[]string{"adminloginbg", "mpt"},
		map[string][]int64{"adminloginbg": {1}, "mpt": {2}},
	)
	mig.FailMigrateUp("adminloginbg", errors.New("boom"))

	res, err := s.Migrate(context.Background(), "")
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	// adminloginbg failed, mpt still ran.
	bySlug := map[string]Result{}
	for _, r := range res {
		bySlug[r.Slug] = r
	}
	if bySlug["adminloginbg"].State != StateFailed {
		t.Errorf("adminloginbg state = %s, want failed", bySlug["adminloginbg"].State)
	}
	if bySlug["mpt"].State != StateDone || len(bySlug["mpt"].Versions) != 1 {
		t.Errorf("mpt = %+v, want done with 1 version (fault isolation)", bySlug["mpt"])
	}

	// The run must exit non-zero (fail-closed, no false success).
	code, out := s.Run(context.Background(), "", false)
	if code != 1 {
		t.Errorf("Run exit = %d, want 1 (a migration failed); output:\n%s", code, out)
	}
	if !strings.Contains(out, "adminloginbg：迁移失败：boom") {
		t.Errorf("output missing failed plugin line:\n%s", out)
	}
}

func TestMigrateSlugValidation(t *testing.T) {
	ctx := context.Background()

	// Unregistered slug → ErrSlugNotRegistered.
	s, _ := svc([]string{"mpt"}, []string{"mpt"}, map[string][]int64{"mpt": {1}})
	_, err := s.Migrate(ctx, "nope")
	if !IsSlugNotRegistered(err) {
		t.Fatalf("Migrate(unregistered) err = %v, want ErrSlugNotRegistered", err)
	}
	if code, _ := s.Run(ctx, "nope", false); code != 1 {
		t.Errorf("Run(unregistered) exit = %d, want 1", code)
	}

	// Registered but not installed → ErrSlugNotInstalled.
	s2, _ := svc([]string{"mpt"}, []string{}, map[string][]int64{"mpt": {1}})
	_, err = s2.Migrate(ctx, "mpt")
	if !IsSlugNotInstalled(err) {
		t.Fatalf("Migrate(not installed) err = %v, want ErrSlugNotInstalled", err)
	}
	if code, _ := s2.Run(ctx, "mpt", false); code != 1 {
		t.Errorf("Run(not installed) exit = %d, want 1", code)
	}
}

func TestMigrateSpecifiedSlugOnly(t *testing.T) {
	s, mig := svc(
		[]string{"adminloginbg", "mpt"},
		[]string{"adminloginbg", "mpt"},
		map[string][]int64{"adminloginbg": {1}, "mpt": {2}},
	)
	res, err := s.Migrate(context.Background(), "mpt")
	if err != nil {
		t.Fatalf("Migrate(mpt): %v", err)
	}
	if len(res) != 1 || res[0].Slug != "mpt" {
		t.Fatalf("results = %+v, want only mpt", res)
	}
	if len(mig.Applied("adminloginbg")) != 0 {
		t.Errorf("adminloginbg should not have been migrated when mpt specified")
	}
	if len(mig.Applied("mpt")) != 1 {
		t.Errorf("mpt should have been migrated")
	}
}

func TestSkipUnregisteredInstalledSlug(t *testing.T) {
	// "demo" is installed in the ledger but no longer registered in code.
	s, mig := svc(
		[]string{"mpt"},
		[]string{"demo", "mpt"},
		map[string][]int64{"mpt": {2}},
	)
	res, err := s.Migrate(context.Background(), "")
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	var demo, mpt Result
	for _, r := range res {
		if r.Slug == "demo" {
			demo = r
		}
		if r.Slug == "mpt" {
			mpt = r
		}
	}
	if demo.State != StateSkipped {
		t.Errorf("demo state = %s, want skipped", demo.State)
	}
	if mpt.State != StateDone {
		t.Errorf("mpt state = %s, want done", mpt.State)
	}
	if len(mig.Applied("demo")) != 0 {
		t.Errorf("demo must not be migrated (skipped)")
	}

	// A skipped plugin never fails the run.
	code, out := s.Run(context.Background(), "", false)
	if code != 0 {
		t.Errorf("Run exit = %d, want 0 (skip is not a failure); output:\n%s", code, out)
	}
	if !strings.Contains(out, "demo：代码里没有注册这个插件，跳过") {
		t.Errorf("output missing skip line:\n%s", out)
	}
}

func TestRunNoInstalledPlugins(t *testing.T) {
	s, _ := svc([]string{"mpt"}, []string{}, map[string][]int64{"mpt": {1}})
	code, out := s.Run(context.Background(), "", false)
	if code != 0 {
		t.Errorf("Run exit = %d, want 0", code)
	}
	if !strings.Contains(out, "没有已安装的内置插件") {
		t.Errorf("output = %q, want the v11 empty message", out)
	}
}

func TestCheckPendingExitOne(t *testing.T) {
	s, _ := svc(
		[]string{"mpt"},
		[]string{"mpt"},
		map[string][]int64{"mpt": {20260922000401, 20260922000402}},
	)
	// Nothing applied yet → both pending.
	res, err := s.Check(context.Background(), "")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(res) != 1 || len(res[0].Versions) != 2 {
		t.Fatalf("check results = %+v, want mpt with 2 pending", res)
	}
	code, out := s.Run(context.Background(), "", true)
	if code != 1 {
		t.Errorf("Run(check, pending) exit = %d, want 1; output:\n%s", code, out)
	}
	if !strings.Contains(out, "mpt：待执行 2 条") {
		t.Errorf("output missing pending line:\n%s", out)
	}
}

func TestCheckNoPendingExitZero(t *testing.T) {
	s, mig := svc(
		[]string{"mpt"},
		[]string{"mpt"},
		map[string][]int64{"mpt": {20260922000401, 20260922000402}},
	)
	// Apply everything, then check.
	if _, err := mig.MigrateUp(context.Background(), "mpt"); err != nil {
		t.Fatalf("pre-apply: %v", err)
	}
	code, out := s.Run(context.Background(), "", true)
	if code != 0 {
		t.Errorf("Run(check, none pending) exit = %d, want 0; output:\n%s", code, out)
	}
	if !strings.Contains(out, "mpt：无待执行迁移") {
		t.Errorf("output missing no-pending line:\n%s", out)
	}
}

func TestCheckDoesNotApply(t *testing.T) {
	s, mig := svc(
		[]string{"mpt"},
		[]string{"mpt"},
		map[string][]int64{"mpt": {20260922000401}},
	)
	if _, err := s.Check(context.Background(), ""); err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(mig.Applied("mpt")) != 0 {
		t.Errorf("check must be read-only; mpt applied = %v", mig.Applied("mpt"))
	}
}

func TestMissingDependencyFailsClosed(t *testing.T) {
	ctx := context.Background()
	// A nil migrator must fail closed, never panic or report success.
	s := New(NewMemoryRegistry("mpt"), NewMemoryStore("mpt"), nil)
	if _, err := s.Migrate(ctx, ""); err == nil {
		t.Fatal("Migrate with nil migrator = nil error, want fail-closed error")
	}
	if code, _ := s.Run(ctx, "", false); code != 1 {
		t.Errorf("Run with nil migrator exit = %d, want 1", code)
	}

	// A nil registry must fail closed too.
	s2 := New(nil, NewMemoryStore("mpt"), NewMemoryMigrator(map[string][]int64{"mpt": {1}}))
	if _, err := s2.Migrate(ctx, ""); err == nil {
		t.Fatal("Migrate with nil registry = nil error, want fail-closed error")
	}
}

// TestD07 is the D07 domain entry for the plugin:migrate command slice. It
// aggregates the command's acceptance cases (positive and negative) so
// `go test -run '^TestD07$'` runs real cases (no zero-test pass).
func TestD07(t *testing.T) {
	t.Run("G_migrate_applies_pending_idempotently", TestMigrateAllAppliesPending)
	t.Run("G_migrate_failure_isolation_fail_closed", TestMigrateFailureIsolation)
	t.Run("G_migrate_slug_validation", TestMigrateSlugValidation)
	t.Run("G_migrate_specified_slug_only", TestMigrateSpecifiedSlugOnly)
	t.Run("G_skip_unregistered_installed_slug", TestSkipUnregisteredInstalledSlug)
	t.Run("G_run_no_installed_plugins", TestRunNoInstalledPlugins)
	t.Run("G_check_pending_exit_one", TestCheckPendingExitOne)
	t.Run("G_check_no_pending_exit_zero", TestCheckNoPendingExitZero)
	t.Run("G_check_does_not_apply", TestCheckDoesNotApply)
	t.Run("G_missing_dependency_fails_closed", TestMissingDependencyFailsClosed)
}
