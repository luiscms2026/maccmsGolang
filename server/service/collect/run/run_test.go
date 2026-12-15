package run

import (
	"context"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/progress"
)

// memStore is the synthetic in-memory persistence for the run lifecycle. It
// implements both run.Repository and progress.Repository over one shared map of
// runs, so the lifecycle tests and the "reuse the progress slice" terminal-
// protection tests drive the same state. A single mutex stands in for v11's
// row-level FOR UPDATE serialization: each Transact* holds it across the
// read+decide+write, so concurrent starts for the same collect serialize
// exactly like the v11 parent-row lock.
type memStore struct {
	mu       sync.Mutex
	nextID   int64
	collects map[int64]string // collect id -> name
	runs     map[int64]*Run
}

func newMemStore() *memStore {
	return &memStore{nextID: 1, collects: map[int64]string{}, runs: map[int64]*Run{}}
}

// seedCollect registers a collect row (name is used by Resumable).
func (m *memStore) seedCollect(id int64, name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.collects[id] = name
}

// seedRun inserts a run with an explicit id/status/param (and optional
// current_page) so tests can drive exact states.
func (m *memStore) seedRun(r Run) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := r
	if cp.ID >= m.nextID {
		m.nextID = cp.ID + 1
	}
	m.runs[r.ID] = &cp
}

// get reads a stored run (test helper; not part of either interface).
func (m *memStore) get(runID int64) Run {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.runs[runID]; ok {
		return *cloneRun(r)
	}
	return Run{}
}

// count returns the number of stored runs (test helper).
func (m *memStore) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.runs)
}

// --- run.Repository ---

func (m *memStore) TransactStart(_ context.Context, collectID int64, decide func([]ActiveRun) (*Run, error)) (*Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.collects[collectID]; !ok {
		return nil, ErrNotFound
	}
	var active []ActiveRun
	for _, r := range m.runs {
		if r.CollectID == collectID && (r.Status == progress.Queued || r.Status == progress.Running) {
			active = append(active, ActiveRun{ID: r.ID, Param: cloneParams(r.Param)})
		}
	}
	run, err := decide(active)
	if err != nil {
		return nil, err
	}
	if run == nil {
		return nil, nil
	}
	run.ID = m.nextID
	m.nextID++
	now := time.Now()
	if run.CreatedAt.IsZero() {
		run.CreatedAt = now
	}
	if run.UpdatedAt.IsZero() {
		run.UpdatedAt = now
	}
	m.runs[run.ID] = run
	return cloneRun(run), nil
}

func (m *memStore) TransactCancel(_ context.Context, runID int64, decide func(progress.Status) (bool, error)) (*Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[runID]
	if !ok {
		return nil, ErrNotFound
	}
	cancel, err := decide(r.Status)
	if err != nil {
		return nil, err
	}
	if cancel {
		r.Status = progress.Cancelled
		r.UpdatedAt = time.Now()
	}
	return cloneRun(r), nil
}

func (m *memStore) TransactResume(_ context.Context, runID int64, decide func(ResumeView) (int, error)) (*Run, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[runID]
	if !ok {
		return nil, 0, ErrNotFound
	}
	if _, ok := m.collects[r.CollectID]; !ok {
		return nil, 0, ErrNotFound
	}
	var active []ActiveRun
	for _, other := range m.runs {
		if other.ID != runID && other.CollectID == r.CollectID &&
			(other.Status == progress.Queued || other.Status == progress.Running) {
			active = append(active, ActiveRun{ID: other.ID, Param: cloneParams(other.Param)})
		}
	}
	next, err := decide(ResumeView{
		Status:      r.Status,
		Param:       cloneParams(r.Param),
		CurrentPage: r.CurrentPage,
		Active:      active,
	})
	if err != nil {
		return nil, 0, err
	}
	r.Status = progress.Running
	r.LastError = ""
	r.UpdatedAt = time.Now()
	return cloneRun(r), next, nil
}

func (m *memStore) Resumable(_ context.Context, max int) ([]Item, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	latest := map[int64]int64{} // collect id -> max run id
	for id, r := range m.runs {
		if cur, ok := latest[r.CollectID]; !ok || id > cur {
			latest[r.CollectID] = id
		}
	}
	var ids []int64
	for _, id := range latest {
		if r := m.runs[id]; r.Status == progress.Failed || r.Status == progress.Cancelled {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] > ids[j] })
	if len(ids) > max {
		ids = ids[:max]
	}
	items := make([]Item, 0, len(ids))
	for _, id := range ids {
		r := m.runs[id]
		items = append(items, Item{Run: *cloneRun(r), CollectName: m.collects[r.CollectID]})
	}
	return items, nil
}

// --- progress.Repository (reused verbatim for the terminal-protection test) ---

func (m *memStore) CompletePage(_ context.Context, runID int64, page, inserted, updated, skipped, failed int) (bool, progress.Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[runID]
	if !ok || r.Status != progress.Running || r.CurrentPage != page-1 {
		if ok {
			return false, r.Status, nil
		}
		return false, 0, nil
	}
	r.CurrentPage = page
	r.SuccessCount += inserted + updated
	r.SkippedCount += skipped
	r.FailedCount += failed
	if r.TotalPages > 0 && r.TotalPages <= page {
		r.Status = progress.Done
	} else {
		r.Status = progress.Running
	}
	r.UpdatedAt = time.Now()
	return true, r.Status, nil
}

func (m *memStore) MarkFailed(_ context.Context, runID int64, message string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[runID]
	if !ok || r.Status != progress.Running {
		return false, nil
	}
	r.Status = progress.Failed
	r.LastError = message
	r.UpdatedAt = time.Now()
	return true, nil
}

func (m *memStore) RecordTransientError(_ context.Context, runID int64, message string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[runID]
	if !ok || r.Status != progress.Running {
		return false, nil
	}
	r.LastError = message
	r.UpdatedAt = time.Now()
	return true, nil
}

func (m *memStore) SetTotalPages(_ context.Context, runID int64, totalPages int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.runs[runID]; ok {
		r.TotalPages = totalPages
		r.UpdatedAt = time.Now()
	}
	return nil
}

func (m *memStore) Status(_ context.Context, runID int64) (progress.Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[runID]
	if !ok {
		return 0, progress.ErrNotFound
	}
	return r.Status, nil
}

// compile-time contract checks.
var (
	_ Repository          = (*memStore)(nil)
	_ progress.Repository = (*memStore)(nil)
)

func cloneRun(r *Run) *Run {
	if r == nil {
		return nil
	}
	cp := *r
	cp.Param = cloneParams(r.Param)
	return &cp
}

func cloneParams(p Params) Params {
	p.IDs = append([]string(nil), p.IDs...)
	if p.H != nil {
		h := *p.H
		p.H = &h
	}
	return p
}

func intPtr(v int) *int { return &v }

// --- tests ---

func TestNormalize(t *testing.T) {
	cases := []struct {
		name    string
		in      StartParams
		want    Params
		wantErr bool
	}{
		{
			name: "all default start_page",
			in:   StartParams{AC: ACModeAll},
			want: Params{AC: ACModeAll, IDs: []string{}, StartPage: 1},
		},
		{
			name: "all explicit start_page",
			in:   StartParams{AC: ACModeAll, StartPage: intPtr(3)},
			want: Params{AC: ACModeAll, IDs: []string{}, StartPage: 3},
		},
		{
			name: "hours with h",
			in:   StartParams{AC: ACModeHours, H: intPtr(24)},
			want: Params{AC: ACModeHours, H: intPtr(24), IDs: []string{}, StartPage: 1},
		},
		{
			name: "ids stringified and kept",
			in:   StartParams{AC: ACModeIDs, IDs: []any{1, int64(2), "abc", float64(3)}},
			want: Params{AC: ACModeIDs, IDs: []string{"1", "2", "abc", "3"}, StartPage: 1},
		},
		{name: "empty ac", in: StartParams{}, wantErr: true},
		{name: "bad ac", in: StartParams{AC: "bogus"}, wantErr: true},
		{name: "hours missing h", in: StartParams{AC: ACModeHours}, wantErr: true},
		{name: "hours non-positive h", in: StartParams{AC: ACModeHours, H: intPtr(0)}, wantErr: true},
		{name: "ids empty", in: StartParams{AC: ACModeIDs, IDs: []any{}}, wantErr: true},
		{name: "ids blank string", in: StartParams{AC: ACModeIDs, IDs: []any{"a b"}}, wantErr: true},
		{name: "ids non-positive int", in: StartParams{AC: ACModeIDs, IDs: []any{0}}, wantErr: true},
		{name: "start_page non-positive", in: StartParams{AC: ACModeAll, StartPage: intPtr(0)}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Normalize(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("Normalize(%+v) = %+v, want error", tc.in, got)
				}
				if Code(err) != CodeValidationFailed {
					t.Fatalf("Normalize() code = %q, want %q", Code(err), CodeValidationFailed)
				}
				return
			}
			if err != nil {
				t.Fatalf("Normalize(%+v) error = %v", tc.in, err)
			}
			if got.AC != tc.want.AC || got.StartPage != tc.want.StartPage {
				t.Fatalf("Normalize() = %+v, want %+v", got, tc.want)
			}
			if tc.want.H == nil && got.H != nil || tc.want.H != nil && (got.H == nil || *got.H != *tc.want.H) {
				t.Fatalf("Normalize() H = %v, want %v", got.H, tc.want.H)
			}
			if !equalStrings(got.IDs, tc.want.IDs) {
				t.Fatalf("Normalize() IDs = %v, want %v", got.IDs, tc.want.IDs)
			}
		})
	}
}

func TestParamsSignature(t *testing.T) {
	all := Params{AC: ACModeAll, StartPage: 1}
	if ParamsSignature(all) != ParamsSignature(Params{AC: ACModeAll, StartPage: 1, Trigger: "admin"}) {
		t.Fatal("trigger must be stripped from the signature")
	}
	// Missing defaults fill the same way as explicit defaults.
	if ParamsSignature(Params{AC: ACModeAll}) != ParamsSignature(Params{AC: ACModeAll, StartPage: 1, IDs: []string{}, H: nil}) {
		t.Fatal("defaults (h=null, ids=[], start_page=1) must normalize to the same signature")
	}
	// ids order is irrelevant.
	if ParamsSignature(Params{AC: ACModeIDs, IDs: []string{"b", "a"}, StartPage: 1}) !=
		ParamsSignature(Params{AC: ACModeIDs, IDs: []string{"a", "b"}, StartPage: 1}) {
		t.Fatal("ids order must not affect the signature")
	}
	// Different ac / h / start_page must differ.
	if ParamsSignature(Params{AC: ACModeAll}) == ParamsSignature(Params{AC: ACModeHours, H: intPtr(24)}) {
		t.Fatal("different ac must yield different signatures")
	}
	if ParamsSignature(Params{AC: ACModeHours, H: intPtr(24)}) == ParamsSignature(Params{AC: ACModeHours, H: intPtr(48)}) {
		t.Fatal("different h must yield different signatures")
	}
	if ParamsSignature(Params{AC: ACModeAll, StartPage: 1}) == ParamsSignature(Params{AC: ACModeAll, StartPage: 2}) {
		t.Fatal("different start_page must yield different signatures")
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestStartCreatesRunningRun(t *testing.T) {
	st := newMemStore()
	st.seedCollect(1, "site")
	svc := New(st)

	run, err := svc.Start(context.Background(), 1, StartParams{AC: ACModeAll}, TriggerAdmin)
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if run.ID == 0 || run.Status != progress.Running {
		t.Fatalf("Start() run = %+v, want non-zero id and running", run)
	}
	if run.CurrentPage != 0 {
		t.Fatalf("current_page = %d, want 0 (= start_page 1 - 1)", run.CurrentPage)
	}
	if run.Param.AC != ACModeAll || run.Param.Trigger != "admin" || run.Param.StartPage != 1 {
		t.Fatalf("param snapshot = %+v, want ac=all trigger=admin start_page=1", run.Param)
	}
	if st.count() != 1 {
		t.Fatalf("stored runs = %d, want 1", st.count())
	}
}

func TestStartMissingCollect(t *testing.T) {
	svc := New(newMemStore())
	if _, err := svc.Start(context.Background(), 999, StartParams{AC: ACModeAll}, TriggerAdmin); Code(err) != CodeNotFound {
		t.Fatalf("Start(missing collect) code = %q, want %q (err=%v)", Code(err), CodeNotFound, err)
	}
}

// TestStartSameParamsConcurrentOneWins is D10/G01: two concurrent starts with
// identical params for the same collect must yield exactly one running run and
// one collect_run_already_active (422) rejection.
func TestStartSameParamsConcurrentOneWins(t *testing.T) {
	st := newMemStore()
	st.seedCollect(1, "site")
	svc := New(st)

	const n = 5
	results := make([]struct {
		run *Run
		err error
	}, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i].run, results[i].err = svc.Start(context.Background(), 1, StartParams{AC: ACModeAll}, TriggerAdmin)
		}(i)
	}
	wg.Wait()

	ok, rejected := 0, 0
	for i, r := range results {
		switch Code(r.err) {
		case "":
			if r.run == nil {
				t.Fatalf("call %d: nil run with nil error", i)
			}
			ok++
		case CodeAlreadyActive:
			rejected++
		default:
			t.Fatalf("call %d: unexpected error %v (code %q)", i, r.err, Code(r.err))
		}
	}
	if ok != 1 {
		t.Fatalf("successful starts = %d, want exactly 1", ok)
	}
	if rejected != n-1 {
		t.Fatalf("rejected starts = %d, want %d", rejected, n-1)
	}
	if st.count() != 1 {
		t.Fatalf("stored runs = %d, want exactly 1", st.count())
	}
}

// TestStartDifferentACParallel is D10/G01: different params (ac=all vs
// ac=hours,h=24) for the same source may run in parallel.
func TestStartDifferentACParallel(t *testing.T) {
	st := newMemStore()
	st.seedCollect(1, "site")
	svc := New(st)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	runs := make([]*Run, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		runs[0], errs[0] = svc.Start(context.Background(), 1, StartParams{AC: ACModeAll}, TriggerAdmin)
	}()
	go func() {
		defer wg.Done()
		runs[1], errs[1] = svc.Start(context.Background(), 1, StartParams{AC: ACModeHours, H: intPtr(24)}, TriggerSchedule)
	}()
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("parallel start %d error = %v", i, err)
		}
		if runs[i] == nil || runs[i].Status != progress.Running {
			t.Fatalf("parallel start %d run = %+v, want running", i, runs[i])
		}
	}
	if st.count() != 2 {
		t.Fatalf("stored runs = %d, want 2 (different params run in parallel)", st.count())
	}
}

// TestStartSameParamsSequentialRejects verifies the non-concurrent duplicate:
// a second start with the same params while the first is still running is
// rejected too (issue #775: identical params are never allowed to double-run).
func TestStartSameParamsSequentialRejects(t *testing.T) {
	st := newMemStore()
	st.seedCollect(1, "site")
	svc := New(st)

	if _, err := svc.Start(context.Background(), 1, StartParams{AC: ACModeAll}, TriggerAdmin); err != nil {
		t.Fatalf("first Start() error = %v", err)
	}
	_, err := svc.Start(context.Background(), 1, StartParams{AC: ACModeAll}, TriggerAdmin)
	if Code(err) != CodeAlreadyActive {
		t.Fatalf("second Start() code = %q, want %q (err=%v)", Code(err), CodeAlreadyActive, err)
	}
	if st.count() != 1 {
		t.Fatalf("stored runs = %d, want 1", st.count())
	}
}

func TestCancelStateMachine(t *testing.T) {
	ctx := context.Background()

	t.Run("queued cancellable", func(t *testing.T) {
		st := newMemStore()
		st.seedCollect(1, "site")
		st.seedRun(Run{ID: 1, CollectID: 1, Status: progress.Queued})
		svc := New(st)
		run, err := svc.Cancel(ctx, 1)
		if err != nil {
			t.Fatalf("Cancel(queued) error = %v", err)
		}
		if run.Status != progress.Cancelled {
			t.Fatalf("Cancel(queued) status = %v, want cancelled", run.Status)
		}
	})

	t.Run("running cancellable", func(t *testing.T) {
		st := newMemStore()
		st.seedCollect(1, "site")
		st.seedRun(Run{ID: 1, CollectID: 1, Status: progress.Running})
		svc := New(st)
		run, err := svc.Cancel(ctx, 1)
		if err != nil || run.Status != progress.Cancelled {
			t.Fatalf("Cancel(running) = (%v, %v), want cancelled", run, err)
		}
	})

	for _, stt := range []progress.Status{progress.Done, progress.Failed, progress.Cancelled} {
		t.Run(stt.String()+" not cancellable", func(t *testing.T) {
			st := newMemStore()
			st.seedCollect(1, "site")
			st.seedRun(Run{ID: 1, CollectID: 1, Status: stt})
			svc := New(st)
			_, err := svc.Cancel(ctx, 1)
			if Code(err) != CodeNotCancellable {
				t.Fatalf("Cancel(%s) code = %q, want %q (err=%v)", stt, Code(err), CodeNotCancellable, err)
			}
			if got := st.get(1); got.Status != stt {
				t.Fatalf("Cancel(%s) mutated status to %v", stt, got.Status)
			}
		})
	}

	t.Run("missing not found", func(t *testing.T) {
		svc := New(newMemStore())
		if _, err := svc.Cancel(ctx, 999); Code(err) != CodeNotFound {
			t.Fatalf("Cancel(missing) code = %q, want %q", Code(err), CodeNotFound)
		}
	})
}

func TestResumeStateMachine(t *testing.T) {
	ctx := context.Background()

	t.Run("failed resumes from current_page+1", func(t *testing.T) {
		st := newMemStore()
		st.seedCollect(1, "site")
		st.seedRun(Run{ID: 1, CollectID: 1, Status: progress.Failed, CurrentPage: 2, LastError: "boom", Param: Params{AC: ACModeAll, StartPage: 1}})
		svc := New(st)
		run, next, err := svc.Resume(ctx, 1)
		if err != nil {
			t.Fatalf("Resume(failed) error = %v", err)
		}
		if run.Status != progress.Running || run.LastError != "" {
			t.Fatalf("Resume(failed) run = %+v, want running and cleared last_error", run)
		}
		if next != 3 {
			t.Fatalf("next page = %d, want 3 (current_page 2 + 1)", next)
		}
	})

	t.Run("cancelled resumes", func(t *testing.T) {
		st := newMemStore()
		st.seedCollect(1, "site")
		st.seedRun(Run{ID: 1, CollectID: 1, Status: progress.Cancelled, CurrentPage: 5, Param: Params{AC: ACModeAll, StartPage: 1}})
		svc := New(st)
		run, next, err := svc.Resume(ctx, 1)
		if err != nil || run.Status != progress.Running || next != 6 {
			t.Fatalf("Resume(cancelled) = (%+v, %d, %v), want running/6/nil", run, next, err)
		}
	})

	for _, stt := range []progress.Status{progress.Queued, progress.Running, progress.Done} {
		t.Run(stt.String()+" not resumable", func(t *testing.T) {
			st := newMemStore()
			st.seedCollect(1, "site")
			st.seedRun(Run{ID: 1, CollectID: 1, Status: stt, Param: Params{AC: ACModeAll, StartPage: 1}})
			svc := New(st)
			_, _, err := svc.Resume(ctx, 1)
			if Code(err) != CodeNotResumable {
				t.Fatalf("Resume(%s) code = %q, want %q (err=%v)", stt, Code(err), CodeNotResumable, err)
			}
			if got := st.get(1); got.Status != stt {
				t.Fatalf("Resume(%s) mutated status to %v", stt, got.Status)
			}
		})
	}

	t.Run("missing not found", func(t *testing.T) {
		svc := New(newMemStore())
		if _, _, err := svc.Resume(ctx, 999); Code(err) != CodeNotFound {
			t.Fatalf("Resume(missing) code = %q, want %q", Code(err), CodeNotFound)
		}
	})
}

// TestResumeSameParamsActiveRejects verifies resume uses the same
// assertNoSameParamsActive guard (issue #775): a cancelled run with the same
// params as an already-active run must not be resumed.
func TestResumeSameParamsActiveRejects(t *testing.T) {
	st := newMemStore()
	st.seedCollect(1, "site")
	st.seedRun(Run{ID: 1, CollectID: 1, Status: progress.Running, Param: Params{AC: ACModeAll, StartPage: 1}})
	st.seedRun(Run{ID: 2, CollectID: 1, Status: progress.Cancelled, CurrentPage: 3, Param: Params{AC: ACModeAll, StartPage: 1}})
	svc := New(st)

	_, _, err := svc.Resume(context.Background(), 2)
	if Code(err) != CodeAlreadyActive {
		t.Fatalf("Resume(same params active) code = %q, want %q (err=%v)", Code(err), CodeAlreadyActive, err)
	}
	if got := st.get(2); got.Status != progress.Cancelled {
		t.Fatalf("resume mutated cancelled run to %v", got.Status)
	}
}

// TestResumeDifferentParamsParallel verifies a cancelled run with different
// params than the active run may resume in parallel.
func TestResumeDifferentParamsParallel(t *testing.T) {
	st := newMemStore()
	st.seedCollect(1, "site")
	st.seedRun(Run{ID: 1, CollectID: 1, Status: progress.Running, Param: Params{AC: ACModeAll, StartPage: 1}})
	st.seedRun(Run{ID: 2, CollectID: 1, Status: progress.Cancelled, CurrentPage: 3, Param: Params{AC: ACModeHours, H: intPtr(24), StartPage: 1}})
	svc := New(st)

	run, next, err := svc.Resume(context.Background(), 2)
	if err != nil {
		t.Fatalf("Resume(different params) error = %v", err)
	}
	if run.Status != progress.Running || next != 4 {
		t.Fatalf("Resume(different params) = (%+v, %d), want running/4", run, next)
	}
	if st.count() != 2 {
		t.Fatalf("stored runs = %d, want 2", st.count())
	}
}

func TestResumable(t *testing.T) {
	st := newMemStore()
	st.seedCollect(1, "one")
	st.seedCollect(2, "two")
	st.seedCollect(3, "three")

	// collect 1: latest run is failed -> listed.
	st.seedRun(Run{ID: 1, CollectID: 1, Status: progress.Done})
	st.seedRun(Run{ID: 4, CollectID: 1, Status: progress.Failed})
	// collect 2: latest run is running -> NOT listed (supersedes older cancelled).
	st.seedRun(Run{ID: 2, CollectID: 2, Status: progress.Cancelled})
	st.seedRun(Run{ID: 5, CollectID: 2, Status: progress.Running})
	// collect 3: only a cancelled run -> listed.
	st.seedRun(Run{ID: 3, CollectID: 3, Status: progress.Cancelled})

	svc := New(st)
	items, err := svc.Resumable(context.Background())
	if err != nil {
		t.Fatalf("Resumable() error = %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("Resumable() = %+v, want 2 items (collects 1 and 3)", items)
	}
	// Order is by run id desc: collect 3 (id 3) and collect 1 (id 4).
	wantIDs := []int64{4, 3}
	for i, it := range items {
		if it.ID != wantIDs[i] {
			t.Fatalf("Resumable()[%d].ID = %d, want %d (id desc)", i, it.ID, wantIDs[i])
		}
	}
	if items[0].CollectName != "one" || items[1].CollectName != "three" {
		t.Fatalf("Resumable() names = (%q, %q), want (one, three)", items[0].CollectName, items[1].CollectName)
	}
}

// TestLateCallbackDoesNotRewindTerminal is the D10 terminal-protection
// acceptance, exercised by REUSING the progress slice (progress.New over the
// same store): after cancel flips a running run to cancelled, a late
// CompletePage / MarkFailed / RecordTransientError is a no-op and never rewinds
// the terminal state.
func TestLateCallbackDoesNotRewindTerminal(t *testing.T) {
	ctx := context.Background()
	st := newMemStore()
	st.seedCollect(1, "site")
	svc := New(st)
	prog := progress.New(st)

	run, err := svc.Start(ctx, 1, StartParams{AC: ACModeAll}, TriggerAdmin)
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	// Advance one page so a late CompletePage(page=2) would match the
	// current_page=page-1 guard if the status guard were dropped.
	if applied, err := prog.CompletePage(ctx, run.ID, 1, 1, 0, 0, 0); err != nil || !applied {
		t.Fatalf("setup CompletePage = (%v, %v), want applied", applied, err)
	}

	if _, err := svc.Cancel(ctx, run.ID); err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}

	// Late progress callbacks must all be no-ops now.
	if applied, err := prog.CompletePage(ctx, run.ID, 2, 1, 1, 1, 1); err != nil || applied {
		t.Fatalf("late CompletePage = (%v, %v), want (false, nil)", applied, err)
	}
	if applied, err := prog.MarkFailed(ctx, run.ID, "late"); err != nil || applied {
		t.Fatalf("late MarkFailed = (%v, %v), want (false, nil)", applied, err)
	}
	if applied, err := prog.RecordTransientError(ctx, run.ID, "late"); err != nil || applied {
		t.Fatalf("late RecordTransientError = (%v, %v), want (false, nil)", applied, err)
	}

	got := st.get(run.ID)
	if got.Status != progress.Cancelled {
		t.Fatalf("terminal state = %v, want cancelled (late callback must not rewind)", got.Status)
	}
	if got.CurrentPage != 1 || got.SuccessCount != 1 || got.LastError != "" {
		t.Fatalf("run mutated by late callbacks: %+v", got)
	}
}
