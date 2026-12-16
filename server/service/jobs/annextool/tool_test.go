package annextool

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// runToolPreview drives the full preview worker sequence (trigger → claim →
// run → complete) and returns the done task detail.
func runToolPreview(t *testing.T, svc *AnnexToolService, typ string) TaskView {
	t.Helper()
	tv, err := svc.TriggerPreview(testCtx(), typ, 1)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := svc.ClaimPreview(testCtx(), tv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if outcome != ClaimedFresh {
		t.Fatalf("claim preview = %v, want ClaimedFresh", outcome)
	}
	pr, err := svc.RunPreview(testCtx(), typ)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CompletePreview(testCtx(), tv.ID, pr.Rows, pr.Truncated); err != nil {
		t.Fatal(err)
	}
	detail, err := svc.PreviewDetail(testCtx(), tv.ID)
	if err != nil {
		t.Fatal(err)
	}
	return detail
}

// runToolExecution drives the full execution worker sequence and returns the
// done execution detail.
func runToolExecution(t *testing.T, svc *AnnexToolService, typ string, taskID int64, fingerprint string) ExecView {
	t.Helper()
	ev, err := svc.SubmitExecution(testCtx(), typ, taskID, fingerprint, 1)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := svc.ClaimExecution(testCtx(), ev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if outcome != ClaimedFresh {
		t.Fatalf("claim execution = %v, want ClaimedFresh", outcome)
	}
	res, err := svc.Execute(testCtx(), ev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.MarkExecutionDone(testCtx(), ev.ID, res); err != nil {
		t.Fatal(err)
	}
	detail, err := svc.ExecutionDetail(testCtx(), ev.ID)
	if err != nil {
		t.Fatal(err)
	}
	return detail
}

func TestVerifyPreviewListsMissingAndIsReadOnly(t *testing.T) {
	ledger, objects, probe, _, _, svc := newToolFixture()

	missing := seedAnnex(ledger, annex.Record{
		Disk: "s3", Path: "uploads/missing.gif", Hash: "h1", Size: 1, MIME: "image/gif", Ext: "gif", CreatedAt: fixedNow,
	})
	healthy := seedAnnex(ledger, annex.Record{
		Disk: "s3", Path: "uploads/healthy.gif", Hash: "h2", Size: 1, MIME: "image/gif", Ext: "gif", CreatedAt: fixedNow,
	})
	probe.Put("s3", healthy.Path, 100)

	before := ledger.RowCount()

	detail := runToolPreview(t, svc, TypeVerify)
	if detail.Status != StatusDone {
		t.Fatalf("status = %v, want done", detail.Status)
	}
	if detail.CandidateCount == nil || *detail.CandidateCount != 1 {
		t.Fatalf("candidate_count = %v, want 1", detail.CandidateCount)
	}
	if len(detail.Rows) != 1 || detail.Rows[0].AnnexID == nil || *detail.Rows[0].AnnexID != missing.ID {
		t.Fatalf("rows = %+v, want the missing row", detail.Rows)
	}
	if detail.ConfirmFingerprint == "" {
		t.Fatal("confirm_fingerprint is empty")
	}

	// Preview is read-only: the annex ledger and object bucket are untouched.
	if ledger.RowCount() != before {
		t.Fatalf("ledger rows changed from %d to %d during preview", before, ledger.RowCount())
	}
	if objects.Count() != 0 {
		t.Fatalf("object bucket changed during preview: %d objects", objects.Count())
	}
	if r, _ := ledger.FindByID(testCtx(), missing.ID); r == nil {
		t.Fatal("missing row was deleted during preview")
	}
}

func TestVerifyExecuteDeletesStillMissingSkipsRestored(t *testing.T) {
	ledger, _, probe, _, _, svc := newToolFixture()

	stillMissing := seedAnnex(ledger, annex.Record{
		Disk: "s3", Path: "uploads/still.gif", Hash: "h1", Size: 1, MIME: "image/gif", Ext: "gif", CreatedAt: fixedNow,
	})
	restored := seedAnnex(ledger, annex.Record{
		Disk: "s3", Path: "uploads/restored.gif", Hash: "h2", Size: 1, MIME: "image/gif", Ext: "gif", CreatedAt: fixedNow,
	})

	detail := runToolPreview(t, svc, TypeVerify)
	if detail.CandidateCount == nil || *detail.CandidateCount != 2 {
		t.Fatalf("candidate_count = %v, want 2", detail.CandidateCount)
	}

	// Restore one object between preview and execute: the execute must re-check
	// and skip the restored row.
	probe.Put("s3", restored.Path, 100)

	exec := runToolExecution(t, svc, TypeVerify, detail.ID, detail.ConfirmFingerprint)
	if exec.ProcessedCount == nil || *exec.ProcessedCount != 1 {
		t.Fatalf("processed = %v, want 1", exec.ProcessedCount)
	}
	if exec.SkippedCount == nil || *exec.SkippedCount != 1 {
		t.Fatalf("skipped = %v, want 1", exec.SkippedCount)
	}

	if r, _ := ledger.FindByID(testCtx(), stillMissing.ID); r != nil {
		t.Fatal("still-missing row should be deleted")
	}
	if r, _ := ledger.FindByID(testCtx(), restored.ID); r == nil {
		t.Fatal("restored row should be kept")
	}
}

func TestVerifyExecuteFingerprintStale(t *testing.T) {
	_, _, _, _, _, svc := newToolFixture()
	detail := runToolPreview(t, svc, TypeVerify)

	_, err := svc.SubmitExecution(testCtx(), TypeVerify, detail.ID, strings.Repeat("a", 64), 1)
	if !errors.Is(err, ErrFingerprintStale) {
		t.Fatalf("SubmitExecution err = %v, want ErrFingerprintStale", err)
	}
}

func TestVerifyExecutePreviewNotDone(t *testing.T) {
	_, _, _, _, store, svc := newToolFixture()
	store.SeedTask(10, TaskView{Type: TypeVerify, Status: StatusQueued})

	_, err := svc.SubmitExecution(testCtx(), TypeVerify, 10, strings.Repeat("a", 64), 1)
	if !errors.Is(err, ErrPreviewNotDone) {
		t.Fatalf("SubmitExecution err = %v, want ErrPreviewNotDone", err)
	}
}

func TestToolGlobalSingleFlight(t *testing.T) {
	_, _, _, _, store, svc := newToolFixture()
	// An already-running task (any tool) blocks a new trigger.
	store.SeedTask(1, TaskView{Type: TypeScan, Status: StatusRunning})

	_, err := svc.TriggerPreview(testCtx(), TypeVerify, 1)
	if !errors.Is(err, ErrToolAlreadyRunning) {
		t.Fatalf("TriggerPreview err = %v, want ErrToolAlreadyRunning", err)
	}
	if store.TaskCount() != 1 {
		t.Fatalf("task count = %d, want 1 (no new task created)", store.TaskCount())
	}
}

func TestToolStorageUnreachable(t *testing.T) {
	_, _, probe, _, _, svc := newToolFixture()
	probe.SetUnreachable(true)

	_, err := svc.TriggerPreview(testCtx(), TypeVerify, 1)
	if !errors.Is(err, ErrStorageUnreachable) {
		t.Fatalf("TriggerPreview err = %v, want ErrStorageUnreachable", err)
	}
}

func TestInitPreviewAndExecute(t *testing.T) {
	ledger, _, probe, content, _, svc := newToolFixture()

	referencedPath := "uploads/referenced.gif"
	deletedPath := "uploads/deleted.gif"
	content.Seed("vod", 1, map[string]string{"pic": referencedPath}, `<img src="/`+deletedPath+`">`)
	probe.Put("s3", referencedPath, 200)
	// deletedPath deliberately not in the probe: object removed after preview.

	detail := runToolPreview(t, svc, TypeInit)
	if detail.CandidateCount == nil || *detail.CandidateCount != 2 {
		t.Fatalf("candidate_count = %v, want 2", detail.CandidateCount)
	}

	exec := runToolExecution(t, svc, TypeInit, detail.ID, detail.ConfirmFingerprint)
	if exec.ProcessedCount == nil || *exec.ProcessedCount != 1 {
		t.Fatalf("processed = %v, want 1", exec.ProcessedCount)
	}
	if exec.SkippedCount == nil || *exec.SkippedCount != 1 {
		t.Fatalf("skipped = %v, want 1", exec.SkippedCount)
	}

	// The referenced path is back-filled with mid=LegacyUpload(37)/rid=0.
	rec, err := ledger.FindByID(testCtx(), 1)
	if err != nil || rec == nil {
		t.Fatalf("back-filled row missing: %v", err)
	}
	if rec.Path != referencedPath || rec.MID != annex.MidLegacyUpload || rec.RID != 0 || rec.Size != 200 {
		t.Fatalf("back-filled row = %+v, want path=%q mid=37 rid=0 size=200", rec, referencedPath)
	}
	// The deleted-path candidate was skipped (no row).
	if exists, _ := ledger.ExistsDiskPath(testCtx(), "s3", deletedPath); exists {
		t.Fatal("deleted-path row should not exist")
	}
}

func TestInitPreviewDedupesExistingAndSeen(t *testing.T) {
	ledger, _, probe, content, _, svc := newToolFixture()

	path := "uploads/known.gif"
	// Already in the ledger → excluded from candidates.
	seedAnnex(ledger, annex.Record{
		Disk: "s3", Path: path, Hash: "", Size: 1, MIME: "image/gif", Ext: "gif", CreatedAt: fixedNow,
	})
	// Referenced from two content rows → still only one candidate (seen dedupe).
	content.Seed("vod", 1, map[string]string{"pic": path}, "")
	content.Seed("art", 2, map[string]string{"pic": path}, "")
	probe.Put("s3", path, 100)

	detail := runToolPreview(t, svc, TypeInit)
	if detail.CandidateCount != nil && *detail.CandidateCount != 0 {
		t.Fatalf("candidate_count = %v, want 0 (path already in ledger)", detail.CandidateCount)
	}
}

func TestInitExecuteSwallowsMimeFailure(t *testing.T) {
	ledger, _, probe, content, _, svc := newToolFixture()

	path := "uploads/nomime.gif"
	content.Seed("vod", 1, map[string]string{"pic": path}, "")
	probe.Put("s3", path, 200)
	probe.SetMimeFail(errors.New("head failed"))

	detail := runToolPreview(t, svc, TypeInit)
	if detail.CandidateCount == nil || *detail.CandidateCount != 1 {
		t.Fatalf("candidate_count = %v, want 1", detail.CandidateCount)
	}

	// The mime probe failure must not abort the whole execute: the row is still
	// back-filled with an empty mime (v11 leaves mime blank on failure).
	exec := runToolExecution(t, svc, TypeInit, detail.ID, detail.ConfirmFingerprint)
	if exec.ProcessedCount == nil || *exec.ProcessedCount != 1 {
		t.Fatalf("processed = %v, want 1 (mime failure swallowed)", exec.ProcessedCount)
	}
	rec, err := ledger.FindByID(testCtx(), 1)
	if err != nil || rec == nil {
		t.Fatalf("back-filled row missing: %v", err)
	}
	if rec.MIME != "" || rec.Path != path || rec.MID != annex.MidLegacyUpload {
		t.Fatalf("back-filled row = %+v, want path=%q mid=37 mime empty", rec, path)
	}
}

func TestScanPreviewAndExecute(t *testing.T) {
	ledger, _, probe, _, _, svc := newToolFixture()

	knownPath := "uploads/known.gif"
	unknownOld := "upload/old.jpg"
	unknownNew := "uploads/new.jpg"
	seedAnnex(ledger, annex.Record{
		Disk: "s3", Path: knownPath, Hash: "", Size: 1, MIME: "image/gif", Ext: "gif", CreatedAt: fixedNow,
	})
	probe.Put("s3", knownPath, 100)
	probe.Put("s3", unknownOld, 100)
	probe.Put("s3", unknownNew, 100)
	probe.Put("s3", "other/x.jpg", 100) // outside upload trees, excluded

	detail := runToolPreview(t, svc, TypeScan)
	if detail.CandidateCount == nil || *detail.CandidateCount != 2 {
		t.Fatalf("candidate_count = %v, want 2", detail.CandidateCount)
	}
	paths := map[string]bool{}
	for _, r := range detail.Rows {
		paths[r.Path] = true
	}
	if !paths[unknownOld] || !paths[unknownNew] {
		t.Fatalf("candidate paths = %v, want the two unknown upload-tree objects", paths)
	}

	exec := runToolExecution(t, svc, TypeScan, detail.ID, detail.ConfirmFingerprint)
	if exec.ProcessedCount == nil || *exec.ProcessedCount != 2 {
		t.Fatalf("processed = %v, want 2", exec.ProcessedCount)
	}

	// Scan rows are inserted with mid=null (MidNone).
	rec, err := ledger.FindByID(testCtx(), 2)
	if err != nil || rec == nil || rec.MID != annex.MidNone {
		t.Fatalf("scan row = %+v (%v), want mid=0", rec, err)
	}
}

func TestOwnStoragePath(t *testing.T) {
	cases := []struct {
		name      string
		value     string
		inContent bool
		diskURL   string
		want      string
		ok        bool
	}{
		{"bare relative", "uploads/a.jpg", false, "", "uploads/a.jpg", true},
		{"upload relative", "upload/a.jpg", false, "", "upload/a.jpg", true},
		{"content leading slash", "/uploads/a.jpg", true, "", "uploads/a.jpg", true},
		{"full own url", "http://cdn.test/uploads/a.jpg", false, "http://cdn.test/", "uploads/a.jpg", true},
		{"full other url", "http://other.test/x.jpg", false, "http://cdn.test/", "", false},
		{"external url no prefix", "http://x.test/a.jpg", false, "", "", false},
		{"dotdot", "uploads/../etc.jpg", false, "", "", false},
		{"other prefix", "backup/a.jpg", false, "", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := ownStoragePath(c.value, c.inContent, c.diskURL)
			if got != c.want || ok != c.ok {
				t.Fatalf("ownStoragePath(%q, %v, %q) = (%q, %v), want (%q, %v)", c.value, c.inContent, c.diskURL, got, ok, c.want, c.ok)
			}
		})
	}
}

// cursorCall records one ExecutionRowsPage invocation.
type cursorCall struct {
	afterID int64
	limit   int
}

// recordingToolStore wraps a ToolStore and records every ExecutionRowsPage call
// so a test can assert the execute phase really streams by id cursor.
type recordingToolStore struct {
	ToolStore
	calls []cursorCall
}

func (r *recordingToolStore) ExecutionRowsPage(ctx context.Context, taskID int64, afterID int64, limit int) ([]CandidateRow, bool, error) {
	r.calls = append(r.calls, cursorCall{afterID: afterID, limit: limit})
	return r.ToolStore.ExecutionRowsPage(ctx, taskID, afterID, limit)
}

func TestExecuteStreamsByIDCursor(t *testing.T) {
	ledger := NewMemoryLedger()
	objects := annex.NewMemoryObjectStore()
	probe := NewMemoryProbe()
	content := NewMemoryContentStore()
	base := NewMemoryToolStore()
	rec := &recordingToolStore{ToolStore: base}
	svc := NewToolService(ledger, objects, probe, content, rec,
		WithToolNow(fixedClock()),
		WithDefaultDisk("s3"),
		WithToolDiskBaseURL(func(string) string { return "" }),
		WithToolChunkSize(2),
	)

	// Three missing objects: with chunkSize=2 the execute must make two id-cursor
	// pages, never one full load.
	for _, p := range []string{"uploads/a.gif", "uploads/b.gif", "uploads/c.gif"} {
		seedAnnex(ledger, annex.Record{
			Disk: "s3", Path: p, Hash: "h", Size: 1, MIME: "image/gif", Ext: "gif", CreatedAt: fixedNow,
		})
	}

	detail := runToolPreview(t, svc, TypeVerify)
	if detail.CandidateCount == nil || *detail.CandidateCount != 3 {
		t.Fatalf("candidate_count = %v, want 3", detail.CandidateCount)
	}

	exec := runToolExecution(t, svc, TypeVerify, detail.ID, detail.ConfirmFingerprint)
	if exec.ProcessedCount == nil || *exec.ProcessedCount != 3 {
		t.Fatalf("processed = %v, want 3", exec.ProcessedCount)
	}
	if ledger.RowCount() != 0 {
		t.Fatalf("ledger rows = %d, want 0 (all deleted)", ledger.RowCount())
	}

	// Two cursor pages: first afterID=0, second afterID = last id of page 1.
	if len(rec.calls) != 2 {
		t.Fatalf("ExecutionRowsPage calls = %d, want 2 (id-cursor pages of 2)", len(rec.calls))
	}
	if rec.calls[0].afterID != 0 || rec.calls[0].limit != 2 {
		t.Fatalf("first cursor call = %+v, want afterID=0 limit=2", rec.calls[0])
	}
	if rec.calls[1].afterID <= 0 || rec.calls[1].limit != 2 {
		t.Fatalf("second cursor call = %+v, want afterID>0 limit=2", rec.calls[1])
	}
}
