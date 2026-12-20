package annexprune

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// fakePruner records the days it is called with and returns a fixed count or
// error. It pins the command-body contract (days resolution, delegation and
// error propagation) without depending on the annex service's own prune logic.
type fakePruner struct {
	called []int
	count  int
	err    error
}

func (f *fakePruner) Prune(_ context.Context, days int) (int, error) {
	f.called = append(f.called, days)
	return f.count, f.err
}

func (f *fakePruner) lastDays() int {
	if len(f.called) == 0 {
		return -999
	}
	return f.called[len(f.called)-1]
}

func (f *fakePruner) calls() int { return len(f.called) }

// TestRunExplicitDaysPrunes locks the positive path: an explicit --days is
// validated and delegated to the pruner with that exact window, and the result
// carries the count and days.
func TestRunExplicitDaysPrunes(t *testing.T) {
	ctx := context.Background()
	p := &fakePruner{count: 3}
	c := New(p, func() (int, error) { return 30, nil })

	res, err := c.Run(ctx, "7")
	if err != nil {
		t.Fatalf("Run(\"7\") err = %v, want nil", err)
	}
	if res.Skipped || res.Days != 7 || res.Pruned != 3 {
		t.Fatalf("Run(\"7\") = %+v, want Days=7 Pruned=3 Skipped=false", res)
	}
	if p.calls() != 1 || p.lastDays() != 7 {
		t.Fatalf("pruner calls = %v, want [7]", p.called)
	}
	if want := "已清理 3 个超过 7 天未被引用的孤儿附件"; res.Output() != want {
		t.Fatalf("Output() = %q, want %q", res.Output(), want)
	}
}

// TestRunOmittedDaysUsesConfigDefault locks the schedule path: an empty --days
// resolves the window from the retain-days resolver (config.upload.retain_days).
func TestRunOmittedDaysUsesConfigDefault(t *testing.T) {
	ctx := context.Background()
	p := &fakePruner{count: 5}
	c := New(p, func() (int, error) { return 30, nil })

	res, err := c.Run(ctx, "")
	if err != nil {
		t.Fatalf("Run(\"\") err = %v, want nil", err)
	}
	if res.Skipped || res.Days != 30 || res.Pruned != 5 {
		t.Fatalf("Run(\"\") = %+v, want Days=30 Pruned=5 Skipped=false", res)
	}
	if p.calls() != 1 || p.lastDays() != 30 {
		t.Fatalf("pruner calls = %v, want [30]", p.called)
	}
}

// TestRunDaysZeroSkips locks the --days=0 contract: skip with Skipped=true and
// the pruner is never consulted (no delete, no store access).
func TestRunDaysZeroSkips(t *testing.T) {
	ctx := context.Background()
	p := &fakePruner{count: 1}
	c := New(p, func() (int, error) { return 30, nil })

	res, err := c.Run(ctx, "0")
	if err != nil {
		t.Fatalf("Run(\"0\") err = %v, want nil", err)
	}
	if !res.Skipped || res.Days != 0 || res.Pruned != 0 {
		t.Fatalf("Run(\"0\") = %+v, want Skipped=true Days=0 Pruned=0", res)
	}
	if p.calls() != 0 {
		t.Fatalf("pruner called %d times, want 0 (skipped)", p.calls())
	}
	if want := "保留天数为 0，跳过清理"; res.Output() != want {
		t.Fatalf("Output() = %q, want %q", res.Output(), want)
	}
}

// TestRunOmittedDaysZeroSkips locks the config-derived 0 path: a resolver
// returning 0 also skips without consulting the pruner.
func TestRunOmittedDaysZeroSkips(t *testing.T) {
	ctx := context.Background()
	p := &fakePruner{count: 1}
	c := New(p, func() (int, error) { return 0, nil })

	res, err := c.Run(ctx, "")
	if err != nil {
		t.Fatalf("Run(\"\") err = %v, want nil", err)
	}
	if !res.Skipped || p.calls() != 0 {
		t.Fatalf("Run(\"\") = %+v calls=%d, want skipped with no prune call", res, p.calls())
	}
}

// TestRunExplicitDaysInvalid locks the negative bounds: out-of-range and
// non-integer --days values return ErrInvalidDays (→ non-zero exit code) and
// never call the pruner. The acceptance case 99999 is covered here.
func TestRunExplicitDaysInvalid(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		opt  string
	}{
		{"negative", "-1"},
		{"above_max", "3651"},
		{"acceptance_99999", "99999"},
		{"non_integer", "abc"},
		{"fraction", "1.5"},
		{"whitespace", " 30"},
	}
	for _, cse := range cases {
		t.Run(cse.name, func(t *testing.T) {
			p := &fakePruner{count: 1}
			c := New(p, func() (int, error) { return 30, nil })

			res, err := c.Run(ctx, cse.opt)
			if !errors.Is(err, ErrInvalidDays) {
				t.Fatalf("Run(%q) err = %v, want ErrInvalidDays", cse.opt, err)
			}
			if res != (Result{}) {
				t.Fatalf("Run(%q) res = %+v, want zero Result", cse.opt, res)
			}
			if p.calls() != 0 {
				t.Fatalf("Run(%q) pruner called %d times, want 0", cse.opt, p.calls())
			}
		})
	}
}

// TestRunConfigReadErrorFailsClosed locks the config-failure path: when the
// retain-days resolver errors and --days is omitted, the error is returned
// verbatim and the pruner is never called (no guessed-window prune).
func TestRunConfigReadErrorFailsClosed(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("config table unavailable")
	p := &fakePruner{count: 1}
	c := New(p, func() (int, error) { return 0, boom })

	_, err := c.Run(ctx, "")
	if !errors.Is(err, boom) {
		t.Fatalf("Run(\"\") err = %v, want the config error", err)
	}
	if p.calls() != 0 {
		t.Fatalf("pruner called %d times, want 0", p.calls())
	}
}

// TestRunConfigOutOfRangeFailsClosed locks the defense-in-depth guard: a
// config-derived window outside [0,3650] (e.g. a corrupt negative value) fails
// closed instead of sweeping the whole unreferenced table.
func TestRunConfigOutOfRangeFailsClosed(t *testing.T) {
	ctx := context.Background()
	for _, d := range []int{-1, RetainDaysMax + 1} {
		p := &fakePruner{count: 1}
		c := New(p, func() (int, error) { return d, nil })

		_, err := c.Run(ctx, "")
		if !errors.Is(err, ErrInvalidDays) {
			t.Fatalf("Run(\"\") with config %d err = %v, want ErrInvalidDays", d, err)
		}
		if p.calls() != 0 {
			t.Fatalf("config %d: pruner called %d times, want 0", d, p.calls())
		}
	}
}

// TestRunNilPrunerFailsClosed locks the mis-wiring guard: a nil pruner returns
// ErrMissingPruner instead of panicking.
func TestRunNilPrunerFailsClosed(t *testing.T) {
	ctx := context.Background()
	c := New(nil, func() (int, error) { return 30, nil })

	_, err := c.Run(ctx, "1")
	if !errors.Is(err, ErrMissingPruner) {
		t.Fatalf("Run err = %v, want ErrMissingPruner", err)
	}
}

// TestRunNilRetainDaysFailsClosed locks the other mis-wiring guard: a nil
// retain-days resolver with an omitted --days returns ErrMissingRetainDays.
func TestRunNilRetainDaysFailsClosed(t *testing.T) {
	ctx := context.Background()
	c := New(&fakePruner{}, nil)

	_, err := c.Run(ctx, "")
	if !errors.Is(err, ErrMissingRetainDays) {
		t.Fatalf("Run err = %v, want ErrMissingRetainDays", err)
	}
}

// TestRunPrunerErrorPropagates locks the prune-failure path: the pruner's error
// is returned verbatim (the command never rewrites it into a success).
func TestRunPrunerErrorPropagates(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("object store down")
	p := &fakePruner{err: boom}
	c := New(p, func() (int, error) { return 30, nil })

	_, err := c.Run(ctx, "1")
	if !errors.Is(err, boom) {
		t.Fatalf("Run err = %v, want the prune error", err)
	}
	if p.calls() != 1 {
		t.Fatalf("pruner calls = %d, want 1", p.calls())
	}
}

// TestRunDrivesRealAnnexService is the end-to-end positive/negative example:
// the command delegates to the production annex service (in-memory store +
// object bucket) and only unreferenced old rows are physically removed, while
// referenced and recent rows survive. This proves the handler's Pruner boundary
// is the real annex.Service.Prune, not a fake.
func TestRunDrivesRealAnnexService(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)
	store := annex.NewMemoryStore()
	objects := annex.NewMemoryObjectStore()
	svc := annex.New(store, objects, annex.WithNow(func() time.Time { return now }))

	old := now.Add(-3 * 24 * time.Hour)
	recent := now.Add(-time.Hour)

	unrefOld, err := store.Create(ctx, &annex.Record{
		Disk: "s3", Path: "uploads/uold.txt", Hash: "h1", Size: 1,
		MIME: "text/plain", Ext: "txt", CreatedAt: old,
	})
	if err != nil {
		t.Fatal(err)
	}
	referencedOld, err := store.Create(ctx, &annex.Record{
		Disk: "s3", Path: "uploads/rold.jpg", Hash: "h2", Size: 1,
		MIME: "image/jpeg", Ext: "jpg", MID: annex.MidVod, RID: 1, CreatedAt: old,
	})
	if err != nil {
		t.Fatal(err)
	}
	unrefRecent, err := store.Create(ctx, &annex.Record{
		Disk: "s3", Path: "uploads/urecent.txt", Hash: "h3", Size: 1,
		MIME: "text/plain", Ext: "txt", CreatedAt: recent,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range []*annex.Record{unrefOld, referencedOld, unrefRecent} {
		if err := objects.Put(ctx, rec.Path, []byte(rec.Path), ""); err != nil {
			t.Fatal(err)
		}
	}

	c := New(svc, func() (int, error) { return 30, nil })
	res, err := c.Run(ctx, "1")
	if err != nil {
		t.Fatalf("Run(\"1\") err = %v, want nil", err)
	}
	if res.Skipped || res.Days != 1 || res.Pruned != 1 {
		t.Fatalf("Run(\"1\") = %+v, want Days=1 Pruned=1 Skipped=false", res)
	}

	// Only the unreferenced old row/object are gone; referenced and recent survive.
	if objects.Has(unrefOld.Path) {
		t.Fatalf("unreferenced old object %q still present, want pruned", unrefOld.Path)
	}
	if r, err := store.FindByID(ctx, unrefOld.ID); err != nil || r != nil {
		t.Fatalf("unreferenced old row still present (%v), want pruned", err)
	}
	for _, keep := range []*annex.Record{referencedOld, unrefRecent} {
		if !objects.Has(keep.Path) {
			t.Fatalf("object %q was mis-deleted by the command", keep.Path)
		}
		if r, err := store.FindByID(ctx, keep.ID); err != nil || r == nil {
			t.Fatalf("row %d was mis-deleted by the command (%v)", keep.ID, err)
		}
	}
}

// TestOutputMessagesAreExact pins the v11 command output strings so a drift in
// the recorded run.output text is caught.
func TestOutputMessagesAreExact(t *testing.T) {
	if got := (Result{Skipped: true}).Output(); !strings.Contains(got, "跳过清理") {
		t.Fatalf("skip output = %q", got)
	}
	if got := (Result{Days: 9, Pruned: 4}).Output(); got != "已清理 4 个超过 9 天未被引用的孤儿附件" {
		t.Fatalf("done output = %q", got)
	}
}
