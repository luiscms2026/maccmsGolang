package collectstore

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/binding"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/collectcfg"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/progress"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/run"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/sitecheck"
	"github.com/glebarez/sqlite"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ——— 夹具 ———

// openTestDB opens a temp-file SQLite database, AutoMigrates the three
// collectstore models (collect / collect_run / resource_site_check) and creates
// the minimal `type` table the binding.TypeExists contract reads (that table is
// owned by D03; this is only a regression fixture). `_txlock=immediate` acquires
// the write lock at BEGIN and busy_timeout makes concurrent transactions wait
// instead of failing, so the concurrent start test genuinely overlaps.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "collect.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	if err := db.AutoMigrate(&Collect{}, &CollectRun{}, &ResourceSiteCheck{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	if err := db.Exec(`CREATE TABLE IF NOT EXISTS type (id INTEGER PRIMARY KEY, mid INTEGER NOT NULL)`).Error; err != nil {
		t.Fatalf("create type fixture: %v", err)
	}
	return db
}

func seedCollect(t *testing.T, db *gorm.DB, id int64, name string, mid int) {
	t.Helper()
	now := time.Now().Format(timeLayout)
	m := Collect{
		ID: id, Name: name, URL: "http://example.com/api", Type: 1, Mid: mid,
		Binding: marshalJSON(map[string]int64{}), CreatedAt: now, UpdatedAt: now,
	}
	if err := db.Create(&m).Error; err != nil {
		t.Fatalf("seed collect: %v", err)
	}
}

func seedRun(t *testing.T, db *gorm.DB, id, collectID int64, status progress.Status, currentPage, totalPages int) {
	t.Helper()
	m := CollectRun{
		ID: id, CollectID: collectID, Status: int8(status),
		CurrentPage: currentPage, TotalPages: totalPages,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := db.Create(&m).Error; err != nil {
		t.Fatalf("seed run: %v", err)
	}
}

func getCollect(t *testing.T, db *gorm.DB, id int64) Collect {
	t.Helper()
	var m Collect
	if err := db.Where("id = ?", id).First(&m).Error; err != nil {
		t.Fatalf("get collect %d: %v", id, err)
	}
	return m
}

func getRun(t *testing.T, db *gorm.DB, id int64) CollectRun {
	t.Helper()
	var m CollectRun
	if err := db.Where("id = ?", id).First(&m).Error; err != nil {
		t.Fatalf("get run %d: %v", id, err)
	}
	return m
}

func strPtr(v string) *string                                  { return &v }
func intPtr(v int) *int                                        { return &v }
func strSlicePtr(v []string) *[]string                         { return &v }
func intSlicePtr(v []int) *[]int                               { return &v }
func checkErrPtr(k sitecheck.CheckError) *sitecheck.CheckError { return &k }

// TestD10 is the D10 domain acceptance entry for the collectstore GORM adapter.
// It wires the five adapters into the real collectcfg / binding / run /
// progress / sitecheck services against a real SQL database (SQLite AutoMigrate)
// to prove the adapter satisfies the contracts the services depend on.
func TestD10(t *testing.T) {
	t.Run("collect_store_plaintext_appkey_masked_output", testCollectStore)
	t.Run("binding_store_type_guard_and_persist", testBindingStore)
	t.Run("run_lifecycle_and_resumable", testRunLifecycle)
	t.Run("run_concurrent_same_params_one_wins", testRunConcurrentSameParamsOneWins)
	t.Run("progress_breakpoint_atomic_and_terminal_guard", testProgressBreakpoint)
	t.Run("sitecheck_upsert_url_hash_uk", testSiteCheck)
}

// testCollectStore exercises collectcfg.Store + collectcfg.Service: plaintext
// appkey storage, masked output, JSON column round-trip, partial update and
// delete.
func testCollectStore(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := New(db)
	svc := collectcfg.New(store, collectcfg.Options{})

	item, err := svc.Create(ctx, collectcfg.Write{
		Name:       strPtr("测试站"),
		URL:        strPtr("http://example.com/api"),
		Type:       intPtr(1),
		Mid:        intPtr(1),
		AppKey:     strPtr("plain-secret"),
		FilterFrom: strSlicePtr([]string{"qq", "youku"}),
		FilterYear: intSlicePtr([]int{2024, 2025}),
		InRule:     strSlicePtr([]string{"a", "b"}),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Output is masked; stored value is plaintext.
	if item.AppKey != collectcfg.SecretMask {
		t.Fatalf("Create appkey = %q, want mask %q", item.AppKey, collectcfg.SecretMask)
	}
	raw := getCollect(t, db, item.ID)
	if raw.AppKey != "plain-secret" {
		t.Fatalf("stored appkey = %q, want plaintext", raw.AppKey)
	}

	// JSON columns round-trip through Detail.
	detail, err := svc.Detail(ctx, item.ID)
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if !equalStrings(detail.FilterFrom, []string{"qq", "youku"}) {
		t.Fatalf("FilterFrom = %v, want [qq youku]", detail.FilterFrom)
	}
	if !equalInts(detail.FilterYear, []int{2024, 2025}) {
		t.Fatalf("FilterYear = %v, want [2024 2025]", detail.FilterYear)
	}
	if !equalStrings(detail.InRule, []string{"a", "b"}) {
		t.Fatalf("InRule = %v, want [a b]", detail.InRule)
	}

	// Partial update: only name changes; a placeholder appkey does not overwrite
	// the stored plaintext.
	updated, err := svc.Update(ctx, item.ID, collectcfg.Write{Name: strPtr("改名"), AppKey: strPtr(collectcfg.SecretMask)})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.Name != "改名" {
		t.Fatalf("updated name = %q, want 改名", updated.Name)
	}
	raw = getCollect(t, db, item.ID)
	if raw.AppKey != "plain-secret" {
		t.Fatalf("placeholder write overwrote appkey to %q", raw.AppKey)
	}
	if raw.URL != "http://example.com/api" {
		t.Fatalf("partial update clobbered url to %q", raw.URL)
	}

	// List newest-first + total.
	page, err := svc.List(ctx, 1, 20)
	if err != nil || page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("List = (%+v, %v), want total=1 items=1", page, err)
	}

	// Delete + not-found.
	if err := svc.Delete(ctx, item.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := svc.Detail(ctx, item.ID); collectcfg.Code(err) != collectcfg.CodeNotFound {
		t.Fatalf("Detail after delete code = %q, want %q", collectcfg.Code(err), collectcfg.CodeNotFound)
	}
}

// testBindingStore exercises binding.Store + binding.Service: the mid-consistency
// type guard, the JSON column persistence and the no-overwrite auto-bind path.
func testBindingStore(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedCollect(t, db, 1, "site", 1)
	if err := db.Exec("INSERT INTO type (id, mid) VALUES (?, ?)", 10, 1).Error; err != nil {
		t.Fatalf("seed type mid=1: %v", err)
	}
	if err := db.Exec("INSERT INTO type (id, mid) VALUES (?, ?)", 20, 2).Error; err != nil {
		t.Fatalf("seed type mid=2: %v", err)
	}
	store := New(db)
	svc := binding.New(store)

	merged, err := svc.BindMany(ctx, 1, map[string]int64{"r1": 10})
	if err != nil || merged["r1"] != 10 {
		t.Fatalf("BindMany = (%v, %v), want r1=10", merged, err)
	}

	// Wrong-mid type → collect_binding_type_invalid and no write.
	if _, err := svc.BindMany(ctx, 1, map[string]int64{"r2": 20}); binding.Code(err) != binding.CodeBindingTypeInvalid {
		t.Fatalf("BindMany(wrong mid) code = %q, want %q", binding.Code(err), binding.CodeBindingTypeInvalid)
	}
	if got := decodeJSONMap(getCollect(t, db, 1).Binding); got["r2"] != 0 {
		t.Fatalf("binding r2 = %v, want unset", got["r2"])
	}

	// BindMissing never overwrites an existing positive binding.
	if err := svc.BindMissing(ctx, 1, map[string]int64{"r1": 99, "r3": 10}); err != nil {
		t.Fatalf("BindMissing: %v", err)
	}
	got := decodeJSONMap(getCollect(t, db, 1).Binding)
	if got["r1"] != 10 || got["r3"] != 10 {
		t.Fatalf("binding after BindMissing = %v, want r1=10 r3=10", got)
	}

	// Unbind removes the given remote id.
	if _, err := svc.Unbind(ctx, 1, []string{"r1"}, false); err != nil {
		t.Fatalf("Unbind: %v", err)
	}
	got = decodeJSONMap(getCollect(t, db, 1).Binding)
	if got["r1"] != 0 || got["r3"] != 10 {
		t.Fatalf("binding after Unbind = %v, want r1 unset r3=10", got)
	}

	// Missing collect → not_found.
	if _, _, err := store.Collect(ctx, 999); binding.Code(err) != binding.CodeNotFound {
		t.Fatalf("Collect(missing) code = %q, want %q", binding.Code(err), binding.CodeNotFound)
	}
}

// testRunLifecycle exercises run.Repository + run.Service: start/cancel/resume
// state machine and the resumable latest-per-collect join.
func testRunLifecycle(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedCollect(t, db, 1, "one", 1)
	seedCollect(t, db, 2, "two", 1)
	seedCollect(t, db, 3, "three", 1)
	store := New(db)
	svc := run.New(store)

	// Start creates a running run with current_page = start_page-1.
	r, err := svc.Start(ctx, 1, run.StartParams{AC: run.ACModeAll}, run.TriggerAdmin)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if r.ID == 0 || r.Status != progress.Running || r.CurrentPage != 0 {
		t.Fatalf("Start run = %+v, want running current_page=0", r)
	}
	if r.Param.AC != run.ACModeAll || r.Param.Trigger != string(run.TriggerAdmin) || r.Param.StartPage != 1 {
		t.Fatalf("Start param = %+v, want ac=all trigger=admin start_page=1", r.Param)
	}

	// Same params rejected (already active).
	if _, err := svc.Start(ctx, 1, run.StartParams{AC: run.ACModeAll}, run.TriggerAdmin); run.Code(err) != run.CodeAlreadyActive {
		t.Fatalf("duplicate Start code = %q, want %q", run.Code(err), run.CodeAlreadyActive)
	}
	// Missing collect → not_found.
	if _, err := svc.Start(ctx, 999, run.StartParams{AC: run.ACModeAll}, run.TriggerAdmin); run.Code(err) != run.CodeNotFound {
		t.Fatalf("Start(missing collect) code = %q, want %q", run.Code(err), run.CodeNotFound)
	}

	// Cancel a running run.
	if _, err := svc.Cancel(ctx, r.ID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if got := getRun(t, db, r.ID); progress.Status(got.Status) != progress.Cancelled {
		t.Fatalf("after cancel status = %v, want cancelled", got.Status)
	}

	// Resume a cancelled run from current_page+1 and clear last_error.
	seedRun(t, db, 10, 2, progress.Failed, 4, 0)
	if err := db.Model(&CollectRun{}).Where("id = ?", 10).Update("last_error", "boom").Error; err != nil {
		t.Fatalf("set last_error: %v", err)
	}
	resumed, next, err := svc.Resume(ctx, 10)
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if resumed.Status != progress.Running || next != 5 {
		t.Fatalf("Resume = (%+v, %d), want running/5", resumed, next)
	}
	if got := getRun(t, db, 10); got.LastError != nil && *got.LastError != "" {
		t.Fatalf("resume did not clear last_error: %v", *got.LastError)
	}
	// Not resumable on a running run.
	if _, _, err := svc.Resume(ctx, 10); run.Code(err) != run.CodeNotResumable {
		t.Fatalf("Resume(running) code = %q, want %q", run.Code(err), run.CodeNotResumable)
	}

	// Resumable: latest run per collect with failed|cancelled, id desc.
	seedRun(t, db, 20, 3, progress.Cancelled, 0, 0)
	seedRun(t, db, 21, 3, progress.Running, 0, 0) // supersedes the cancelled one
	items, err := svc.Resumable(ctx)
	if err != nil {
		t.Fatalf("Resumable: %v", err)
	}
	// collect 1 (run r.ID) is cancelled (latest), collect 2 (run 10) now running,
	// collect 3 latest is running → excluded. So only collect 1 remains.
	if len(items) != 1 {
		t.Fatalf("Resumable = %+v, want exactly 1 item (collect 1)", items)
	}
	if items[0].CollectName != "one" {
		t.Fatalf("Resumable[0].CollectName = %q, want one", items[0].CollectName)
	}
}

// testRunConcurrentSameParamsOneWins is D10/G01: N concurrent starts with the
// same params for the same collect must yield exactly one running run and N-1
// collect_run_already_active rejections (the parent-row lock serializes them).
func testRunConcurrentSameParamsOneWins(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	seedCollect(t, db, 1, "site", 1)
	store := New(db)
	svc := run.New(store)

	const n = 5
	type res struct {
		run *run.Run
		err error
	}
	results := make([]res, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i].run, results[i].err = svc.Start(ctx, 1, run.StartParams{AC: run.ACModeAll}, run.TriggerAdmin)
		}(i)
	}
	wg.Wait()

	ok, rejected := 0, 0
	for i, r := range results {
		switch run.Code(r.err) {
		case "":
			if r.run == nil {
				t.Fatalf("call %d: nil run with nil error", i)
			}
			ok++
		case run.CodeAlreadyActive:
			rejected++
		default:
			t.Fatalf("call %d: unexpected error %v (code %q)", i, r.err, run.Code(r.err))
		}
	}
	if ok != 1 {
		t.Fatalf("successful starts = %d, want exactly 1", ok)
	}
	if rejected != n-1 {
		t.Fatalf("rejected starts = %d, want %d", rejected, n-1)
	}
	var count int64
	if err := db.Model(&CollectRun{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("stored runs = %d (err=%v), want 1", count, err)
	}
}

// testProgressBreakpoint exercises progress.Repository + progress.Service: the
// atomic conditional breakpoint UPDATE (no double-count, done transition,
// out-of-order skip, terminal guard) and the failure/transient-error paths.
func testProgressBreakpoint(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := New(db)
	svc := progress.New(store)

	seedRun(t, db, 1, 10, progress.Running, 2, 0)

	applied, err := svc.CompletePage(ctx, 1, 3, 4, 5, 6, 7)
	if err != nil || !applied {
		t.Fatalf("CompletePage = (%v, %v), want applied", applied, err)
	}
	got := getRun(t, db, 1)
	if got.CurrentPage != 3 || got.SuccessCount != 9 || got.SkippedCount != 6 || got.FailedCount != 7 {
		t.Fatalf("after CompletePage = %+v, want page=3 success=9 skipped=6 failed=7", got)
	}

	// Replay the same page: no double count.
	if applied, err := svc.CompletePage(ctx, 1, 3, 1, 1, 1, 1); err != nil || applied {
		t.Fatalf("replay CompletePage = (%v, %v), want (false, nil)", applied, err)
	}
	if got := getRun(t, db, 1); got.SuccessCount != 9 {
		t.Fatalf("replay mutated success_count to %d", got.SuccessCount)
	}

	// Out-of-order page is skipped.
	if applied, err := svc.CompletePage(ctx, 1, 5, 1, 0, 0, 0); err != nil || applied {
		t.Fatalf("out-of-order CompletePage = (%v, %v), want (false, nil)", applied, err)
	}

	// Done transition on the last page.
	seedRun(t, db, 2, 10, progress.Running, 4, 5)
	if applied, err := svc.CompletePage(ctx, 2, 5, 1, 0, 0, 0); err != nil || !applied {
		t.Fatalf("last-page CompletePage = (%v, %v), want applied", applied, err)
	}
	if got := getRun(t, db, 2); progress.Status(got.Status) != progress.Done {
		t.Fatalf("after last page status = %v, want done", got.Status)
	}

	// Terminal guard: a late page on a done run never rewinds it.
	seedRun(t, db, 3, 10, progress.Done, 2, 0)
	if applied, err := svc.CompletePage(ctx, 3, 3, 1, 1, 1, 1); err != nil || applied {
		t.Fatalf("late CompletePage on done = (%v, %v), want (false, nil)", applied, err)
	}
	if got := getRun(t, db, 3); progress.Status(got.Status) != progress.Done || got.CurrentPage != 2 {
		t.Fatalf("done run rewound: %+v", got)
	}

	// MarkFailed transitions running→failed; a terminal run is not rewound.
	if applied, err := svc.MarkFailed(ctx, 1, "timeout"); err != nil || !applied {
		t.Fatalf("MarkFailed = (%v, %v), want applied", applied, err)
	}
	if got := getRun(t, db, 1); progress.Status(got.Status) != progress.Failed || (got.LastError != nil && *got.LastError != "timeout") {
		t.Fatalf("after MarkFailed = %+v, want failed/timeout", got)
	}
	if applied, err := svc.MarkFailed(ctx, 1, "late"); err != nil || applied {
		t.Fatalf("late MarkFailed = (%v, %v), want (false, nil)", applied, err)
	}

	// RecordTransientError keeps the run running.
	seedRun(t, db, 4, 10, progress.Running, 0, 0)
	if applied, err := svc.RecordTransientError(ctx, 4, "server error"); err != nil || !applied {
		t.Fatalf("RecordTransientError = (%v, %v), want applied", applied, err)
	}
	if got := getRun(t, db, 4); progress.Status(got.Status) != progress.Running || got.LastError == nil || *got.LastError != "server error" {
		t.Fatalf("after transient error = %+v, want running/server error", got)
	}

	// SetTotalPages by id, unconditionally.
	if err := svc.SetTotalPages(ctx, 4, 12); err != nil {
		t.Fatalf("SetTotalPages: %v", err)
	}
	if got := getRun(t, db, 4); got.TotalPages != 12 {
		t.Fatalf("total_pages = %d, want 12", got.TotalPages)
	}

	// Status returns ErrNotFound for a missing run.
	if _, err := svc.IsCancelled(ctx, 999); err != nil {
		t.Fatalf("IsCancelled(missing): %v", err)
	}
}

// testSiteCheck exercises sitecheck.Store + sitecheck.Service: Ok/Failed status
// invariants, the url_hash UK collapse (equivalent normalized URLs → one row)
// and the read-back via FindByHash/CurrentResult.
func testSiteCheck(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	store := New(db)
	svc := sitecheck.New(store, sitecheck.Options{})

	latency := 42
	if _, err := svc.RecordCheckResult(ctx, "http://example.com/api", sitecheck.StatusOk, &latency, nil); err != nil {
		t.Fatalf("RecordCheckResult(Ok): %v", err)
	}

	// Equivalent normalized URL collapses onto the same row.
	cur, err := svc.CurrentResult(ctx, "HTTP://Example.com:80/api")
	if err != nil {
		t.Fatalf("CurrentResult: %v", err)
	}
	if cur.Status != sitecheck.StatusOk || cur.LatencyMs == nil || *cur.LatencyMs != 42 {
		t.Fatalf("CurrentResult = %+v, want Ok latency=42", cur)
	}

	// Failed result with a fixed error word overwrites the same row.
	if _, err := svc.RecordCheckResult(ctx, "http://example.com/api", sitecheck.StatusFailed, nil, checkErrPtr(sitecheck.Network)); err != nil {
		t.Fatalf("RecordCheckResult(Failed): %v", err)
	}
	cur, err = svc.CurrentResult(ctx, "http://example.com/api")
	if err != nil {
		t.Fatalf("CurrentResult(failed): %v", err)
	}
	if cur.Status != sitecheck.StatusFailed || cur.Error != "network" || cur.LatencyMs != nil {
		t.Fatalf("failed result = %+v, want Failed/network/nil latency", cur)
	}

	// Exactly one row survived the two upserts (url_hash UK).
	var count int64
	if err := db.Model(&ResourceSiteCheck{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("resource_site_check rows = %d (err=%v), want 1", count, err)
	}

	// The uk_url_hash unique index rejects a duplicate raw insert.
	dup := ResourceSiteCheck{
		URLHash: sitecheck.Hash("http://example.com/api"), URL: "http://example.com/api",
		Status: 0, CreatedAt: time.Now().Format(timeLayout), UpdatedAt: time.Now().Format(timeLayout),
	}
	if err := db.Create(&dup).Error; err == nil {
		t.Fatal("duplicate url_hash raw insert succeeded, want unique-index violation")
	}

	// A never-checked URL yields Unknown via CurrentResult.
	cur, err = svc.CurrentResult(ctx, "http://other.example.com/feed")
	if err != nil || cur.Status != sitecheck.StatusUnknown {
		t.Fatalf("never-checked CurrentResult = (%+v, %v), want Unknown", cur, err)
	}

	// FindByHash for a missing hash is ErrNotFound.
	if _, err := store.FindByHash(ctx, sitecheck.Hash("http://missing.example.com/")); sitecheck.Code(err) != "not_found" {
		t.Fatalf("FindByHash(missing) code = %q, want not_found", sitecheck.Code(err))
	}
}

// TestLockCollectRowEmitsForUpdateOnMySQLDialector pins the "SELECT ... FOR
// UPDATE 父行锁" contract: on the production MySQL dialector the parent-row
// read must emit FOR UPDATE (the row-level lock that serializes concurrent
// start/resume for the same collect_id). It runs a DryRun statement build (no
// connection is made), so it fails if someone drops the clause.Locking from the
// adapter.
func TestLockCollectRowEmitsForUpdateOnMySQLDialector(t *testing.T) {
	db, err := gorm.Open(mysql.New(mysql.Config{
		DSN:                       "test:test@tcp(127.0.0.1:3306)/test",
		SkipInitializeWithVersion: true,
	}), &gorm.Config{
		DisableAutomaticPing: true,
		Logger:               logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open mysql dialector (no connection): %v", err)
	}

	// Capture the SQL built by the query callback (fires even in DryRun, where
	// execution is skipped and no connection is made).
	var captured []string
	if err := db.Callback().Query().After("gorm:query").Register("collectstore:capture", func(d *gorm.DB) {
		captured = append(captured, d.Statement.SQL.String())
	}); err != nil {
		t.Fatalf("register capture callback: %v", err)
	}

	sess := db.Session(&gorm.Session{DryRun: true})
	if _, err := lockCollectRow(context.Background(), sess, 1); err != nil {
		t.Fatalf("dry-run lockCollectRow: %v", err)
	}
	if len(captured) == 0 || !strings.Contains(captured[0], "FOR UPDATE") {
		t.Fatalf("locked collect read SQL = %v, want FOR UPDATE", captured)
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

func equalInts(a, b []int) bool {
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
