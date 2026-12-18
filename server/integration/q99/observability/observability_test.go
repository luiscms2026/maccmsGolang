package observability

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/backup"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/engine"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/alert"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/audit"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/ingest"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/metricquery"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/metrics"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/retention"
	"gorm.io/gorm"
)

// annexSchemaDDL is the SQLite-compatible rendering of the v11 `annex` table
// (the production MySQL DDL lives in service/jobs/annex/migrations.go; SQLite
// rejects the MySQL ENGINE/COMMENT/TINYINT UNSIGNED/KEY syntax). The nullable
// hash/mid/rid/created_at columns mirror v11's NULL semantics.
var annexSchemaDDL = []string{
	`CREATE TABLE annex (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		disk TEXT NOT NULL DEFAULT 'oss',
		path TEXT NOT NULL DEFAULT '',
		hash TEXT,
		size INTEGER NOT NULL DEFAULT 0,
		mime TEXT NOT NULL DEFAULT '',
		ext TEXT NOT NULL DEFAULT '',
		original_name TEXT NOT NULL DEFAULT '',
		mid INTEGER,
		rid INTEGER,
		created_at TEXT
	)`,
	`CREATE UNIQUE INDEX uk_hash ON annex (hash)`,
	`CREATE INDEX idx_path ON annex (path)`,
	`CREATE INDEX idx_created ON annex (created_at)`,
	`CREATE INDEX idx_mid_rid ON annex (mid, rid)`,
	`CREATE INDEX idx_mid_created ON annex (mid, created_at)`,
}

func createAnnexSchema(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, s := range annexSchemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create annex schema (%q): %v", s, err)
		}
	}
}

// --- fault 1: worker 中断 (engine) ---

// TestObservabilityWorkerInterruptionConverges is the positive whole-site
// observability convergence for the「worker 中断」fault: a task is claimed
// (queued→running), the worker dies before MarkDone, and the engine watchdog
// (RecoverOverdue) surfaces the stuck run as a visible failure. The failure is
// observed into the alert metric, the alert fires exactly once, then — after
// the fault recovers — handleClear recovers it, and a re-enqueued run proves
// the key is recoverable with no duplicate side effect.
func TestObservabilityWorkerInterruptionConverges(t *testing.T) {
	ctx := context.Background()
	repo := newMemoryEngineRepo()
	eng := engine.New(repo)
	h := newAlertHarness(t, metrics.MetricCustomScheduleTaskFailed, 1)

	const key = "observability:worker"

	// Enqueue then claim: the worker takes the task (queued→running).
	run, err := eng.Enqueue(ctx, key, 0)
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if run.Status != engine.Queued {
		t.Fatalf("Enqueue status = %s, want queued", run.Status)
	}
	claimed, err := eng.Start(ctx, run.ID)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !claimed {
		t.Fatal("Start = false, want true (claim the queued run)")
	}

	// Worker dies: no MarkDone. The run stays running (in-flight), which is the
	// fault to be surfaced, not silently dropped.
	// Watchdog surfaces the stuck run as a visible failure. timeout=0 means
	// "any running run whose StartedAt is not in the future".
	recovered, err := eng.RecoverOverdue(ctx, key, 0)
	if err != nil {
		t.Fatalf("RecoverOverdue: %v", err)
	}
	if len(recovered) != 1 || recovered[0].Status != engine.Failed {
		t.Fatalf("RecoverOverdue = %+v, want exactly one failed run", recovered)
	}

	// Observability wiring (kept out of scope in production): the failure is
	// observed into the task-failure metric the alert rule reads.
	h.reader.increment(metrics.MetricCustomScheduleTaskFailed, "", 1)

	// 失败可见：the stuck run is visible as failed via ListByKey.
	runs, err := eng.ListByKey(ctx, key)
	if err != nil {
		t.Fatalf("ListByKey: %v", err)
	}
	if len(runs) != 1 || runs[0].Status != engine.Failed {
		t.Fatalf("runs = %+v, want exactly one failed run (failure visible)", runs)
	}

	// 失败可见 in the observability write path: the same failure is recorded as
	// an audit row with success=false and an error_code.
	auditCfg := audit.NewMemoryConfigStore()
	auditCfg.Seed(audit.SecurityScope, audit.KeyAdminAuditEnabled, true)
	auditStore := audit.NewMemoryStore()
	rec := audit.NewRecorder(auditCfg, auditStore)
	if ok, err := rec.ShouldRecord(ctx, "POST", "Schedule"); err != nil || !ok {
		t.Fatalf("ShouldRecord = (%v, %v), want (true, nil)", ok, err)
	}
	if err := rec.RecordFromRequest(ctx, audit.RecordRequest{
		Admin:        &audit.AdminIdentity{ID: 1, Username: "ops"},
		Method:       "POST",
		Controller:   "Schedule",
		Action:       "trigger",
		ClientIP:     "203.0.113.9",
		UserAgent:    "Mozilla/5.0 (Windows NT 10.0; Win64; x64)",
		HTTPStatus:   500,
		ResponseBody: []byte(`{"error":"task_failed"}`),
	}); err != nil {
		t.Fatalf("RecordFromRequest: %v", err)
	}
	rows, _, err := auditStore.List(ctx, audit.ListFilter{}, 1, 20)
	if err != nil {
		t.Fatalf("audit List: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("audit rows = %d, want exactly 1", len(rows))
	}
	if rows[0].Success != 0 || rows[0].ErrorCode == nil || *rows[0].ErrorCode != "task_failed" {
		t.Fatalf("audit row = %+v, want success=false error_code=task_failed", rows[0])
	}

	// 告警命中一次 → 恢复后 handleClear → 收敛（无重复告警计数）。
	h.assertTriggerOnceAndConverge(t)

	// 可恢复：a fresh run on the same key completes after the watchdog, so the
	// key recovers with exactly [failed, done] and no duplicate active run.
	run2, err := eng.Enqueue(ctx, key, 0)
	if err != nil {
		t.Fatalf("re-Enqueue: %v", err)
	}
	if ok, err := eng.Start(ctx, run2.ID); err != nil || !ok {
		t.Fatalf("re-Start = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := eng.MarkDone(ctx, run2.ID); err != nil || !ok {
		t.Fatalf("MarkDone = (%v, %v), want (true, nil)", ok, err)
	}
	runs, err = eng.ListByKey(ctx, key)
	if err != nil {
		t.Fatalf("ListByKey after recovery: %v", err)
	}
	if len(runs) != 2 || runs[0].Status != engine.Failed || runs[1].Status != engine.Done {
		t.Fatalf("runs after recovery = %+v, want [failed, done] (recoverable, no duplicate)", runs)
	}
}

// --- fault 2: 合成上游超时 (受控错误码、不放大 5xx) ---

// timeoutLimiter is a synthetic ingest.RateLimiter whose backend has timed out.
// ingest must map ANY limiter failure to ErrTooManyRequests (429), never a 5xx.
type timeoutLimiter struct{}

func (timeoutLimiter) Assert(string, string, int, int) error { return errSyntheticUpstreamTimeout }

// backlogProbe is a synthetic metricquery.BacklogProbe that can fail.
type backlogProbe struct {
	err  error
	data map[string]map[string]int
}

func (p *backlogProbe) Collect(context.Context) (map[string]map[string]int, error) {
	if p.err != nil {
		return nil, p.err
	}
	return p.data, nil
}

// sseCounter is a synthetic metricquery.SseConnectionCounter that can fail.
type sseCounter struct {
	n   int64
	err error
}

func (c *sseCounter) Count(context.Context, int64) (int64, error) {
	if c.err != nil {
		return 0, c.err
	}
	return c.n, nil
}

// TestObservabilityUpstreamTimeoutControlledNotAmplified is the negative for
// the「合成上游超时」fault: a timed-out upstream must surface a controlled
// error code, never a 5xx, and must never be mistaken for a real observation.
//
//   - alert eval: a timeout on the metric read (a plain error, NOT the
//     ErrMetricsUnavailable "Valkey down" branch d15 covers) is contained to the
//     single rule (stat.Errored), never a spurious http_error trigger, never an
//     error return (exit-0 semantics).
//   - ingest: a rate-limiter backend timeout maps to too_many_requests (429).
//   - metricquery: a backlog-probe timeout propagates as a plain error (no
//     fabricated snapshot), and unknown-metric/reversed/over-limit queries map
//     to validation_failed (422) before any store access.
func TestObservabilityUpstreamTimeoutControlledNotAmplified(t *testing.T) {
	t.Run("alert_eval_timeout_no_false_alarm", func(t *testing.T) {
		h := newAlertHarness(t, metrics.MetricHTTPError, 1)
		ctx := context.Background()

		h.reader.setErr(errSyntheticUpstreamTimeout)
		stat := h.eval.EvaluateAll(ctx, alert.SourceMetric)

		if stat.Errored != 1 {
			t.Fatalf("Errored = %d, want 1 (timeout contained to the rule)", stat.Errored)
		}
		if stat.Triggered != 0 || stat.Skipped != 0 {
			t.Fatalf("Stat = %+v, want Triggered=0 Skipped=0 (timeout is not a hit and is not the Valkey-down skip branch)", stat)
		}
		if len(h.store.Events()) != 0 {
			t.Fatalf("events = %d, want 0 (timeout must not fire a spurious alert)", len(h.store.Events()))
		}
		if h.notifier.count() != 0 {
			t.Fatalf("notifications = %d, want 0", h.notifier.count())
		}

		// Clear the fault: the evaluator is back to normal with no residue.
		h.reader.clearErr()
		stat2 := h.eval.EvaluateAll(ctx, alert.SourceMetric)
		if stat2.Errored != 0 || stat2.Triggered != 0 {
			t.Fatalf("after clear Stat = %+v, want Errored=0 Triggered=0", stat2)
		}
	})

	t.Run("ingest_limiter_timeout_maps_429", func(t *testing.T) {
		svc := ingest.New(ingest.Config{RateWindowSec: 60, RateLimitIP: 10}, timeoutLimiter{}, nil)
		_, err := svc.RecordPV(context.Background(), "203.0.113.1",
			"Mozilla/5.0 (Windows NT 10.0; Win64; x64)", ingest.PVRequest{SessionID: "", Route: "/"})
		if err == nil {
			t.Fatal("RecordPV with timed-out limiter = nil error, want a controlled 429")
		}
		if ingest.Code(err) != ingest.CodeTooManyRequests {
			t.Fatalf("RecordPV err code = %q, want too_many_requests (429, not 5xx)", ingest.Code(err))
		}
	})

	t.Run("metricquery_probe_timeout_no_fabricated_snapshot", func(t *testing.T) {
		svc := metricquery.NewMetricQueryService(
			metricquery.NewMemoryStore(),
			&backlogProbe{err: errSyntheticUpstreamTimeout},
			&sseCounter{n: 3},
			metricquery.WithClock(func() time.Time { return fixedNow }),
		)
		_, err := svc.Snapshot(context.Background())
		if err == nil || !errors.Is(err, errSyntheticUpstreamTimeout) {
			t.Fatalf("Snapshot err = %v, want the synthetic upstream timeout (no fabricated snapshot)", err)
		}
	})

	t.Run("metricquery_controlled_codes_422", func(t *testing.T) {
		svc := metricquery.NewMetricQueryService(metricquery.NewMemoryStore(), nil, nil)
		ctx := context.Background()

		// Unknown metric → 422 before store access.
		if _, err := svc.Timeseries(ctx, &metricquery.MetricTimeseriesQuery{
			Metric: "foo", Granularity: "day", From: "2026-12-01", To: "2026-12-02",
		}); metricquery.Code(err) != metricquery.CodeValidationFailed {
			t.Fatalf("unknown metric err = %v (code %q), want validation_failed (422)", err, metricquery.Code(err))
		}
		// Reversed range → 422.
		if _, err := svc.Timeseries(ctx, &metricquery.MetricTimeseriesQuery{
			Metric: metrics.MetricHTTPRequest, Granularity: "hour", From: "2026-12-31", To: "2026-12-01",
		}); metricquery.Code(err) != metricquery.CodeValidationFailed {
			t.Fatalf("reversed range err = %v (code %q), want validation_failed (422)", err, metricquery.Code(err))
		}
		// Over-limit span (minute 5 days > 3-day cap) → 422.
		if _, err := svc.Timeseries(ctx, &metricquery.MetricTimeseriesQuery{
			Metric: metrics.MetricHTTPRequest, Granularity: "minute", From: "2026-12-01", To: "2026-12-05",
		}); metricquery.Code(err) != metricquery.CodeValidationFailed {
			t.Fatalf("over-limit span err = %v (code %q), want validation_failed (422)", err, metricquery.Code(err))
		}
	})
}

// --- fault 3: 对象不可读 (annex / backup) ---

// snapshotProducer is the synthetic BackupProducer whose "read" step first
// reads the prior manifest from the object store (the stand-in for reading an
// existing snapshot/volume), then writes a content-addressed snapshot object.
// An unreadable object surfaces at the read step as a visible task failure.
type snapshotProducer struct {
	objects backup.ObjectStore
	readKey string
}

const manifestKey = "db-backups/manifest.json"

func (p *snapshotProducer) Produce(ctx context.Context, taskID uint64) (backup.MarkDoneExtra, error) {
	// Read step: an unreadable object fails here (the injected fault).
	if _, err := p.objects.Get(ctx, p.readKey); err != nil {
		return backup.MarkDoneExtra{}, fmt.Errorf("read manifest: %w", err)
	}
	data := []byte("snapshot:" + strconv.FormatUint(taskID, 10))
	key := fmt.Sprintf("db-backups/%d.json", taskID)
	if err := p.objects.Put(ctx, key, data); err != nil {
		return backup.MarkDoneExtra{}, fmt.Errorf("put snapshot: %w", err)
	}
	cs, sz := backup.Digest(data)
	return backup.MarkDoneExtra{ObjectKey: key, Checksum: cs, SizeBytes: sz, TableCount: 1, RowCount: 1}, nil
}

func recordingEnqueuer(deliveries *[]string) backup.Enqueuer {
	return func(_ context.Context, queue string, _ []byte) error {
		*deliveries = append(*deliveries, queue)
		return nil
	}
}

// TestObservabilityObjectUnreadableVisibleAndRetryable is the positive/negative
// for the「对象不可读」fault over annex (write path) and backup (task path):
//
//   - annex: an object read failure during the write-and-verify step makes
//     Create fail visibly with no half-written object and no ledger row (no
//     partial side effect); clearing the fault makes the same create retryable.
//   - backup: an object read failure during production makes the task fail
//     visibly (status=failed + error_message), the alert fires once and
//     recovers, and a retry after the fault clears completes with exactly one
//     snapshot object (no duplicate side effect).
func TestObservabilityObjectUnreadableVisibleAndRetryable(t *testing.T) {
	t.Run("annex_read_failure_no_partial_side_effect", testAnnexReadFailureNoPartialSideEffect)
	t.Run("backup_read_failure_task_visible_and_retryable", testBackupReadFailureTaskVisibleAndRetryable)
}

func testAnnexReadFailureNoPartialSideEffect(t *testing.T) {
	db := openSQLite(t, "annex")
	createAnnexSchema(t, db)
	store := annex.NewGormStore(db)
	objects := annex.NewMemoryObjectStore()
	svc := annex.New(store, objects, annex.WithNow(func() time.Time { return fixedNow }))
	ctx := context.Background()

	// Inject the object read failure.
	objects.SetFailGet(errObjectUnreadable)
	_, err := svc.Create(ctx, annex.NewInput{MIME: "text/plain", Ext: "txt", MID: annex.MidVod, RID: 5}, []byte("payload"))
	if err == nil {
		t.Fatal("Create with unreadable object = nil error, want a visible failure")
	}

	// No partial side effect: no ledger row and no object were written.
	if got, _ := store.FindByID(ctx, 1); got != nil {
		t.Fatalf("ledger row after failed create = %+v, want none", got)
	}
	if objects.Count() != 0 {
		t.Fatalf("object store count after failed create = %d, want 0", objects.Count())
	}

	// Retryable: clearing the fault makes the same create succeed, producing
	// exactly one ledger row and one object.
	objects.SetFailGet(nil)
	rec, err := svc.Create(ctx, annex.NewInput{MIME: "text/plain", Ext: "txt", MID: annex.MidVod, RID: 5}, []byte("payload"))
	if err != nil {
		t.Fatalf("retry Create: %v", err)
	}
	if rec == nil || rec.ID == 0 {
		t.Fatal("retry Create returned no row")
	}
	if !objects.Has(rec.Path) {
		t.Fatal("retry Create did not write the object")
	}
	if objects.Count() != 1 {
		t.Fatalf("object store count after retry = %d, want 1", objects.Count())
	}
}

func testBackupReadFailureTaskVisibleAndRetryable(t *testing.T) {
	db := openSQLite(t, "backup")
	if err := db.AutoMigrate(&backup.Task{}); err != nil {
		t.Fatalf("migrate db_backup_task: %v", err)
	}
	objects := backup.NewMemoryObjectStore()
	var deliveries []string
	svc := backup.New(db, objects, recordingEnqueuer(&deliveries), backup.WithNow(func() time.Time { return fixedNow }))
	h := newAlertHarness(t, metrics.MetricCustomScheduleTaskFailed, 1)
	ctx := context.Background()

	// Seed the manifest the producer reads (the "read" step).
	if err := objects.Put(ctx, manifestKey, []byte("manifest-v1")); err != nil {
		t.Fatalf("seed manifest: %v", err)
	}

	// Register + run a backup whose producer reads the object store.
	row, err := svc.RegisterBackup(ctx, nil)
	if err != nil {
		t.Fatalf("RegisterBackup: %v", err)
	}
	producer := &snapshotProducer{objects: objects, readKey: manifestKey}

	// Inject the object read failure → Produce fails → MarkFailed (visible).
	objects.SetFailGet(errObjectUnreadable)
	if err := backup.NewBackupJob(svc, producer).Run(ctx, row.ID); err != nil {
		t.Fatalf("BackupJob.Run (fault) = %v, want nil (failure is recorded on the task row)", err)
	}

	task, err := svc.Detail(ctx, row.ID)
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if task.Status != backup.StatusFailed {
		t.Fatalf("task status = %s, want failed (visible failure)", task.Status)
	}
	if task.ErrorMessage == nil || *task.ErrorMessage == "" {
		t.Fatal("task failure must leave a non-empty error_message")
	}
	// No partial side effect: the failed run wrote no snapshot object.
	if objects.Has("db-backups/1.json") {
		t.Fatal("failed backup wrote a snapshot object, want none")
	}

	// 告警命中一次 → 恢复后 handleClear → 收敛（无重复告警计数）。
	h.reader.increment(metrics.MetricCustomScheduleTaskFailed, "", 1)
	h.assertTriggerOnceAndConverge(t)

	// 可重试：clearing the fault makes a fresh (operator-initiated) backup
	// complete, producing exactly one snapshot object — no duplicate.
	objects.SetFailGet(nil)
	row2, err := svc.RegisterBackup(ctx, nil)
	if err != nil {
		t.Fatalf("retry RegisterBackup: %v", err)
	}
	if err := backup.NewBackupJob(svc, producer).Run(ctx, row2.ID); err != nil {
		t.Fatalf("retry BackupJob.Run: %v", err)
	}
	task2, err := svc.Detail(ctx, row2.ID)
	if err != nil {
		t.Fatalf("retry Detail: %v", err)
	}
	if task2.Status != backup.StatusDone {
		t.Fatalf("retry task status = %s, want done", task2.Status)
	}
	if task2.ObjectKey == nil || !objects.Has(*task2.ObjectKey) {
		t.Fatal("retry backup did not produce a snapshot object")
	}
	// manifest + exactly one snapshot object = 2; the failed run leaked nothing.
	if objects.Count() != 2 {
		t.Fatalf("object store count = %d, want 2 (manifest + one snapshot, no duplicate)", objects.Count())
	}
	if len(deliveries) != 2 || deliveries[0] != backup.QueueBackup || deliveries[1] != backup.QueueBackup {
		t.Fatalf("deliveries = %v, want [db.backup, db.backup]", deliveries)
	}
}

// --- 反例: 通知失败不吞主路径 ---

// TestObservabilityNotifyFailureDoesNotSwallowMainPath is the negative that a
// notification failure never swallows the evaluation's main path: the event
// still fires (Triggered==1), the failure is recorded in notify_result, and the
// recovery still runs to completion.
func TestObservabilityNotifyFailureDoesNotSwallowMainPath(t *testing.T) {
	h := newAlertHarness(t, metrics.MetricHTTPError, 1)
	ctx := context.Background()

	h.notifier.setFail(true)
	h.reader.increment(metrics.MetricHTTPError, "", 1)

	stat := h.eval.EvaluateAll(ctx, alert.SourceMetric)
	if stat.Triggered != 1 {
		t.Fatalf("Triggered = %d, want 1 (notification failure must not swallow the trigger)", stat.Triggered)
	}
	if stat.Notified != 0 {
		t.Fatalf("Notified = %d, want 0 (delivery reported failure)", stat.Notified)
	}
	events := h.store.Events()
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	if !strings.Contains(events[0].NotifyResult, "failed") {
		t.Fatalf("notify_result = %q, want it to record the failed delivery", events[0].NotifyResult)
	}

	// Recovery still runs to completion despite the failed trigger notify.
	h.reader.reset(metrics.MetricHTTPError, "")
	h.eval.EvaluateAll(ctx, alert.SourceMetric)
	h.clock.advance(time.Duration(h.rule.RecoverMinutes)*time.Minute + time.Second)
	statR := h.eval.EvaluateAll(ctx, alert.SourceMetric)
	if statR.Recovered != 1 {
		t.Fatalf("Recovered = %d, want 1 (recovery must not be swallowed by a failed notify)", statR.Recovered)
	}
}

// --- 反例: 重放幂等 (收敛后无重复副作用) ---

// TestObservabilityReplayIdempotent is the negative that replaying is
// idempotent: retention's DELETE+INSERT converges to one cell on replay, and a
// re-evaluation of an already-converged alert state produces no new event or
// notification.
func TestObservabilityReplayIdempotent(t *testing.T) {
	ctx := context.Background()

	// retention: replay the same reference day converges to exactly one cell.
	rstore := retention.NewMemoryStore()
	rstore.Now = func() time.Time { return fixedNow }
	rstore.SeedSession("203.0.113.0", "desktop", "2026-12-18 08:00:00")
	rstore.SeedSession("203.0.113.0", "desktop", "2026-12-19 09:00:00")
	rsvc := retention.New(rstore)

	cell, err := rsvc.ComputeCell(ctx, "2026-12-19", 1)
	if err != nil {
		t.Fatalf("ComputeCell: %v", err)
	}
	if cell.CohortSize != 1 || cell.ReturnedCount != 1 {
		t.Fatalf("cell = %+v, want cohort=1 returned=1", cell)
	}
	cell2, err := rsvc.ComputeCell(ctx, "2026-12-19", 1) // replay
	if err != nil {
		t.Fatalf("replay ComputeCell: %v", err)
	}
	if rstore.CellCount() != 1 {
		t.Fatalf("cells after replay = %d, want 1 (DELETE+INSERT idempotent)", rstore.CellCount())
	}
	if cell2.CohortSize != 1 || cell2.ReturnedCount != 1 {
		t.Fatalf("replay cell = %+v, want stable counts", cell2)
	}

	// alert: replay a converged state adds nothing.
	h := newAlertHarness(t, metrics.MetricHTTPError, 1)
	h.reader.increment(metrics.MetricHTTPError, "", 1)
	h.assertTriggerOnceAndConverge(t)

	stat := h.eval.EvaluateAll(ctx, alert.SourceMetric)
	if stat.Triggered != 0 || stat.Recovered != 0 || stat.Notified != 0 {
		t.Fatalf("replay evaluation Stat = %+v, want all-zero (idempotent)", stat)
	}
	if len(h.store.Events()) != 1 || h.notifier.count() != 2 {
		t.Fatalf("after replay: events=%d notifications=%d, want 1 / 2 (no duplicate side effect)",
			len(h.store.Events()), h.notifier.count())
	}
}
