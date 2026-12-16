package annextool

import (
	"context"
	"crypto/subtle"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// The three ledger tools (v11 AnnexToolService::TYPE_*).
const (
	TypeVerify = "verify"
	TypeInit   = "init"
	TypeScan   = "scan"
)

// Tool tuning constants (v11 AnnexToolService).
const (
	toolChunkSize         = 500
	toolInitMaxCandidates = 10000
	toolScanListBatch     = 1000
	toolScanMaxObjects    = 100000
)

// scanPrefixes are the object-store prefixes the scan tool enumerates.
var scanPrefixes = []string{"upload/", "uploads/"}

// relativeUploadPathRe mirrors v11 RELATIVE_UPLOAD_PATH: a bare path under one
// of the two upload trees, no whitespace/quotes/angle/question/hash/backslash
// or control characters.
var relativeUploadPathRe = regexp.MustCompile(`^uploads?/[^\s"'<>?#\\\x00-\x1f]+$`)

// imgSrcRe extracts <img src="..."> from a content body (v11
// candidatePathsInRow).
var imgSrcRe = regexp.MustCompile(`(?i)<img\b[^>]*\bsrc=["']([^"']+)["']`)

// AnnexToolService owns the three ledger tools (verify/init/scan) and the
// batch delete. It is self-contained: the ledger, object bucket, storage probe,
// content tables and tool state-machine tables are all injected interfaces.
type AnnexToolService struct {
	ledger      Ledger
	objects     annex.ObjectStore
	probe       StorageProbe
	content     ContentStore
	store       ToolStore
	now         func() time.Time
	defaultDisk string
	diskURL     annex.DiskBaseURL

	chunkSize         int
	initMaxCandidates int
	scanListBatch     int
	scanMaxObjects    int
}

// ToolOption configures an AnnexToolService.
type ToolOption func(*AnnexToolService)

// WithToolNow injects the clock (default time.Now).
func WithToolNow(fn func() time.Time) ToolOption {
	return func(s *AnnexToolService) { s.now = fn }
}

// WithDefaultDisk injects the default object-storage disk used by init/scan and
// the ping probe (default annex.DefaultDisk).
func WithDefaultDisk(disk string) ToolOption {
	return func(s *AnnexToolService) { s.defaultDisk = disk }
}

// WithToolDiskBaseURL injects the disk public-prefix resolver used by the init
// tool to recognize own-disk full URLs (default: no public prefix).
func WithToolDiskBaseURL(fn annex.DiskBaseURL) ToolOption {
	return func(s *AnnexToolService) { s.diskURL = fn }
}

// WithToolChunkSize injects the execute-phase id-cursor page size (default
// toolChunkSize=500). Tests use a small value to exercise multi-page cursor
// iteration without seeding hundreds of rows.
func WithToolChunkSize(n int) ToolOption {
	return func(s *AnnexToolService) { s.chunkSize = n }
}

// NewToolService returns an AnnexToolService over the given dependencies.
func NewToolService(ledger Ledger, objects annex.ObjectStore, probe StorageProbe, content ContentStore, store ToolStore, opts ...ToolOption) *AnnexToolService {
	s := &AnnexToolService{
		ledger:            ledger,
		objects:           objects,
		probe:             probe,
		content:           content,
		store:             store,
		now:               time.Now,
		defaultDisk:       annex.DefaultDisk,
		diskURL:           func(string) string { return "" },
		chunkSize:         toolChunkSize,
		initMaxCandidates: toolInitMaxCandidates,
		scanListBatch:     toolScanListBatch,
		scanMaxObjects:    toolScanMaxObjects,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// validToolType reports whether typ is one of the three tools.
func validToolType(typ string) bool {
	return typ == TypeVerify || typ == TypeInit || typ == TypeScan
}

// TriggerPreview registers a queued preview task (v11 triggerPreview): validate
// the type, ping storage (422 on unreachable), enforce the global single-flight
// (422 annex_tool_already_running), then insert a queued task row. The worker
// claims it and calls RunPreview + CompletePreview.
func (s *AnnexToolService) TriggerPreview(ctx context.Context, typ string, requestedBy int64) (TaskView, error) {
	if !validToolType(typ) {
		return TaskView{}, ErrValidation
	}
	if err := s.pingStorage(ctx); err != nil {
		return TaskView{}, err
	}
	if err := s.assertNoneRunning(ctx); err != nil {
		return TaskView{}, err
	}
	return s.store.CreateTask(ctx, typ, requestedBy, s.now())
}

// PreviewDetail returns a preview task plus its first rows (v11 previewDetail).
func (s *AnnexToolService) PreviewDetail(ctx context.Context, id int64) (TaskView, error) {
	return s.store.TaskDetail(ctx, id)
}

// ClaimPreview claims a queued preview task (v11 claimPreview).
func (s *AnnexToolService) ClaimPreview(ctx context.Context, id int64) (ClaimOutcome, error) {
	return s.store.ClaimTask(ctx, id, s.now())
}

// RestartPreview refreshes a running preview task's started_at (v11
// restartPreviewAfterCrash).
func (s *AnnexToolService) RestartPreview(ctx context.Context, id int64) error {
	return s.store.RestartTask(ctx, id, s.now())
}

// MarkPreviewFailed marks a preview task failed (v11 markPreviewFailed).
func (s *AnnexToolService) MarkPreviewFailed(ctx context.Context, id int64, msg string) error {
	return s.store.MarkTaskFailed(ctx, id, msg, s.now())
}

// RunPreview computes a preview's candidate rows purely (no persistence, no
// mutation of annex/content/storage — only reads). type dispatches to verify/
// init/scan.
func (s *AnnexToolService) RunPreview(ctx context.Context, typ string) (PreviewResult, error) {
	switch typ {
	case TypeVerify:
		return s.runVerifyPreview(ctx)
	case TypeInit:
		return s.runInitPreview(ctx)
	case TypeScan:
		return s.runScanPreview(ctx)
	default:
		return PreviewResult{}, ErrValidation
	}
}

// CompletePreview persists the preview's candidate rows and confirm fingerprint
// and marks the task done (v11 completePreview). It writes only the task/row
// tables.
func (s *AnnexToolService) CompletePreview(ctx context.Context, id int64, rows []CandidateRow, truncated bool) (string, error) {
	return s.store.CompleteTask(ctx, id, rows, truncated, s.now())
}

// SubmitExecution registers a queued execution for a done preview (v11
// submitExecution): the preview must be done with a fingerprint, the submitted
// fingerprint must match (409 annex_tool_fingerprint_stale), storage must be
// reachable and no task may be running.
func (s *AnnexToolService) SubmitExecution(ctx context.Context, typ string, taskID int64, fingerprint string, createdBy int64) (ExecView, error) {
	if !validToolType(typ) {
		return ExecView{}, ErrValidation
	}
	task, err := s.store.TaskDetail(ctx, taskID)
	if err != nil {
		return ExecView{}, err
	}
	if task.Type != typ {
		return ExecView{}, ErrNotFound
	}
	if task.Status != StatusDone || task.ConfirmFingerprint == "" {
		return ExecView{}, ErrPreviewNotDone
	}
	if !hashEquals(task.ConfirmFingerprint, fingerprint) {
		return ExecView{}, ErrFingerprintStale
	}
	if err := s.pingStorage(ctx); err != nil {
		return ExecView{}, err
	}
	if err := s.assertNoneRunning(ctx); err != nil {
		return ExecView{}, err
	}
	total := 0
	if task.CandidateCount != nil {
		total = int(*task.CandidateCount)
	}
	return s.store.CreateExecution(ctx, typ, taskID, fingerprint, total, createdBy, s.now())
}

// ExecutionDetail returns an execution row (v11 executionDetail).
func (s *AnnexToolService) ExecutionDetail(ctx context.Context, id int64) (ExecView, error) {
	return s.store.ExecutionDetail(ctx, id)
}

// ClaimExecution claims a queued execution (v11 claimExecution).
func (s *AnnexToolService) ClaimExecution(ctx context.Context, id int64) (ClaimOutcome, error) {
	return s.store.ClaimExecution(ctx, id, s.now())
}

// RestartExecution refreshes a running execution's started_at.
func (s *AnnexToolService) RestartExecution(ctx context.Context, id int64) error {
	return s.store.RestartExecution(ctx, id, s.now())
}

// MarkExecutionDone marks a running execution done with final counters (v11
// markExecutionDone).
func (s *AnnexToolService) MarkExecutionDone(ctx context.Context, id int64, result ExecResult) error {
	return s.store.MarkExecutionDone(ctx, id, result.Processed, result.Skipped, s.now())
}

// MarkExecutionFailed marks a queued/running execution failed (v11
// markExecutionFailed).
func (s *AnnexToolService) MarkExecutionFailed(ctx context.Context, id int64, msg string) error {
	return s.store.MarkExecutionFailed(ctx, id, msg, s.now())
}

// Execute runs an execution's candidate rows by id cursor, persisting the
// per-chunk progress (v11 execute). The candidate rows are streamed page by
// page via ExecutionRowsPage (id strictly increasing), never loaded in full,
// and each chunk is re-checked before mutating. verify deletes still-missing
// annex rows; init/scan re-check existence then insert the missing ledger rows.
func (s *AnnexToolService) Execute(ctx context.Context, id int64) (ExecResult, error) {
	exec, err := s.store.ExecutionDetail(ctx, id)
	if err != nil {
		return ExecResult{}, err
	}

	processed, skipped := 0, 0
	var afterID int64
	for {
		chunk, hasMore, err := s.store.ExecutionRowsPage(ctx, exec.TaskID, afterID, s.chunkSize)
		if err != nil {
			return ExecResult{}, err
		}
		if len(chunk) == 0 {
			break
		}
		var cp, cs int
		if exec.Type == TypeVerify {
			cp, cs, err = s.executeVerifyChunk(ctx, chunk)
		} else {
			cp, cs, err = s.executeInsertChunk(ctx, chunk, exec.Type == TypeInit)
		}
		if err != nil {
			return ExecResult{}, err
		}
		processed += cp
		skipped += cs
		if err := s.store.UpdateExecutionProgress(ctx, id, processed, skipped, s.now()); err != nil {
			return ExecResult{}, err
		}
		if !hasMore {
			break
		}
		afterID = chunk[len(chunk)-1].ID
	}
	return ExecResult{Processed: processed, Skipped: skipped}, nil
}

// runVerifyPreview lists every annex row whose object no longer exists (v11
// runVerifyPreview). It reads only.
func (s *AnnexToolService) runVerifyPreview(ctx context.Context) (PreviewResult, error) {
	rows, err := s.ledger.ListAll(ctx)
	if err != nil {
		return PreviewResult{}, err
	}
	var candidates []CandidateRow
	for _, r := range rows {
		exists, err := s.probe.Exists(ctx, r.Disk, r.Path)
		if err != nil {
			return PreviewResult{}, err
		}
		if !exists {
			aid := r.ID
			candidates = append(candidates, CandidateRow{AnnexID: &aid, Disk: r.Disk, Path: r.Path})
		}
	}
	return PreviewResult{Rows: candidates}, nil
}

// runInitPreview scans the content tables for own-storage paths missing from
// the ledger (v11 runInitPreview). It reads only.
func (s *AnnexToolService) runInitPreview(ctx context.Context) (PreviewResult, error) {
	existing, err := s.ledger.Paths(ctx)
	if err != nil {
		return PreviewResult{}, err
	}
	seen := map[string]struct{}{}
	diskURL := s.diskURL(s.defaultDisk)

	var rows []CandidateRow
	truncated := false
scan:
	for _, spec := range initScanTables {
		contentRows, err := s.content.Rows(ctx, spec.table)
		if err != nil {
			return PreviewResult{}, err
		}
		for _, cr := range contentRows {
			for _, p := range candidatePathsInRow(cr, spec, diskURL) {
				if _, ok := existing[p]; ok {
					continue
				}
				if _, ok := seen[p]; ok {
					continue
				}
				seen[p] = struct{}{}
				rows = append(rows, CandidateRow{Disk: s.defaultDisk, Path: p})
				if len(rows) >= s.initMaxCandidates {
					truncated = true
					break scan
				}
			}
		}
	}
	return PreviewResult{Rows: rows, Truncated: truncated}, nil
}

// runScanPreview lists the two upload-tree prefixes and collects objects the
// ledger does not know (v11 runScanPreview). It reads only.
func (s *AnnexToolService) runScanPreview(ctx context.Context) (PreviewResult, error) {
	existing, err := s.ledger.Paths(ctx)
	if err != nil {
		return PreviewResult{}, err
	}
	var rows []CandidateRow
	truncated := false
	scanned := 0
scan:
	for _, prefix := range scanPrefixes {
		token := ""
		for {
			page, err := s.probe.List(ctx, s.defaultDisk, prefix, token, s.scanListBatch)
			if err != nil {
				return PreviewResult{}, err
			}
			for _, k := range page.Keys {
				scanned++
				if _, ok := existing[k.Path]; !ok {
					rows = append(rows, CandidateRow{Disk: s.defaultDisk, Path: k.Path})
				}
				if scanned >= s.scanMaxObjects {
					truncated = true
					break scan
				}
			}
			token = page.NextToken
			if token == "" {
				break
			}
		}
	}
	return PreviewResult{Rows: rows, Truncated: truncated}, nil
}

// executeVerifyChunk re-confirms each row's object is still missing before
// deleting the annex row (v11 executeVerifyChunk). A row whose object was
// restored after preview is skipped.
func (s *AnnexToolService) executeVerifyChunk(ctx context.Context, chunk []CandidateRow) (int, int, error) {
	processed, skipped := 0, 0
	for _, row := range chunk {
		exists, err := s.probe.Exists(ctx, row.Disk, row.Path)
		if err != nil {
			return 0, 0, err
		}
		if exists {
			skipped++
			continue
		}
		if row.AnnexID == nil {
			skipped++
			continue
		}
		if err := s.ledger.Delete(ctx, *row.AnnexID); err != nil {
			return 0, 0, err
		}
		processed++
	}
	return processed, skipped, nil
}

// executeInsertChunk re-confirms the object still exists and no ledger row
// exists before inserting (v11 executeInsertChunk). init (fromContent) rows are
// written with mid=LegacyUpload(37)/rid=0; scan rows with mid=null (MidNone).
func (s *AnnexToolService) executeInsertChunk(ctx context.Context, chunk []CandidateRow, fromContent bool) (int, int, error) {
	processed, skipped := 0, 0
	for _, row := range chunk {
		disk, path := row.Disk, row.Path

		exists, err := s.ledger.ExistsDiskPath(ctx, disk, path)
		if err != nil {
			return 0, 0, err
		}
		if exists {
			skipped++
			continue
		}
		size, ok, err := s.probe.Size(ctx, disk, path)
		if err != nil {
			return 0, 0, err
		}
		if !ok {
			skipped++
			continue
		}
		mime, mimeErr := s.probe.Mime(ctx, disk, path)
		if mimeErr != nil {
			// v11: 取不到 MIME 不影响补登，留空即可 — a mime probe failure must
			// not abort the whole execute phase.
			mime = ""
		}
		var mid int32
		if fromContent {
			mid = annex.MidLegacyUpload
		} else {
			mid = annex.MidNone
		}
		rec := &annex.Record{
			Disk:         disk,
			Path:         path,
			Hash:         "",
			Size:         size,
			MIME:         mime,
			Ext:          strings.ToLower(pathExt(path)),
			OriginalName: "",
			MID:          mid,
			RID:          0,
			CreatedAt:    s.now(),
		}
		if _, err := s.ledger.Create(ctx, rec); err != nil {
			return 0, 0, err
		}
		processed++
	}
	return processed, skipped, nil
}

// pingStorage does the minimal storage reachability probe before a trigger
// (v11 pingStorage): list at most 1 object on the default disk.
func (s *AnnexToolService) pingStorage(ctx context.Context) error {
	_, err := s.probe.List(ctx, s.defaultDisk, "", "", 1)
	return err
}

// assertNoneRunning enforces the global single-flight across all three tools
// (v11 assertNoneRunning): any queued/running task or execution blocks.
func (s *AnnexToolService) assertNoneRunning(ctx context.Context) error {
	active, err := s.store.HasActive(ctx)
	if err != nil {
		return err
	}
	if active {
		return ErrToolAlreadyRunning
	}
	return nil
}

// candidatePathsInRow extracts own-storage paths from one content row's pic
// fields and <img> sources.
func candidatePathsInRow(cr ContentRow, spec initScanSpec, diskURL string) []string {
	var paths []string
	for _, field := range spec.pics {
		if p, ok := ownStoragePath(cr.Pics[field], false, diskURL); ok {
			paths = append(paths, p)
		}
	}
	if spec.content {
		for _, src := range imgSrcs(cr.Content) {
			if p, ok := ownStoragePath(src, true, diskURL); ok {
				paths = append(paths, p)
			}
		}
	}
	return paths
}

// imgSrcs returns the <img src="..."> sources in a content body, in order.
func imgSrcs(content string) []string {
	matches := imgSrcRe.FindAllStringSubmatch(content, -1)
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		out = append(out, m[1])
	}
	return out
}

// ownStoragePath maps a field value to an own-storage object key, or
// (ok=false) when it is not one (v11 ownStoragePath): full own-disk URL is
// stripped to its key; otherwise a bare upload-tree relative path is accepted,
// and in content a leading "/upload" is tolerated.
func ownStoragePath(value string, inContent bool, diskURL string) (string, bool) {
	value = strings.TrimSpace(value)
	if own, ok := ownDiskPath(value, diskURL); ok {
		if own == "" {
			return "", false
		}
		return own, true
	}
	path := value
	if inContent && strings.HasPrefix(value, "/upload") {
		path = value[1:]
	}
	if !relativeUploadPathRe.MatchString(path) {
		return "", false
	}
	for _, seg := range strings.Split(path, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
	}
	return path, true
}

// ownDiskPath returns the object key for an own-disk full URL (v11
// DiskImageCleaner::ownDiskPath), or (ok=false) when value is not on this
// disk's public prefix.
func ownDiskPath(value, prefix string) (string, bool) {
	if prefix == "" || !strings.HasPrefix(value, prefix) {
		return "", false
	}
	return strings.TrimLeft(value[len(prefix):], "/"), true
}

// pathExt returns the lowercase extension of an object path (pathinfo
// PATHINFO_EXTENSION), or "" when there is none.
func pathExt(path string) string {
	base := path
	if idx := strings.LastIndex(base, "/"); idx >= 0 {
		base = base[idx+1:]
	}
	idx := strings.LastIndex(base, ".")
	if idx <= 0 || idx == len(base)-1 {
		return ""
	}
	return base[idx+1:]
}

// hashEquals is a constant-time string comparison (v11 hash_equals).
func hashEquals(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// dedupeInt64 returns the unique values in order of first appearance.
func dedupeInt64(in []int64) []int64 {
	seen := make(map[int64]struct{}, len(in))
	out := make([]int64, 0, len(in))
	for _, v := range in {
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

// dedupeStrings returns the unique values in order of first appearance.
func dedupeStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

// sortedRecordIDs returns the record ids in ascending order.
func sortedRecordIDs(rows map[int64]annex.Record) []int64 {
	ids := make([]int64, 0, len(rows))
	for id := range rows {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}
