package datareplace

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/task"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Service implements DataReplaceTaskService. It owns the data_replace_task /
// data_replace_task_row tables and the read-only preview / fingerprint-gated
// submit / two-phase execute lifecycle. The worker (a future data.replace
// consumer) drives Claim → Execute → MarkDone/Fail; the queue delivery itself is
// the Enqueuer dependency.
type Service struct {
	db      *gorm.DB
	enqueue Enqueuer
	now     func() time.Time

	// Test-only hooks (unexported; production always nil). They reproduce the
	// "phase 1 read → phase 2 recheck" race deterministically (v11 execute's
	// afterScanHook / afterLockHook / afterChunkHook): the call happens between
	// the unlocked page scan and the chunk's FOR UPDATE recheck, so an external
	// write here is necessarily committed before the recheck reads it.
	afterScanHook  func(chunkIndex int)
	afterLockHook  func()
	afterChunkHook func(chunkIndex int)
}

// New returns a Service backed by db and the enqueue dependency. A nil enqueuer
// makes SubmitGeneric/SubmitPlayer fail closed (ErrEnqueueUnavailable) after the
// task row is created, so a submit can never report success while no worker will
// ever execute the queued task (缺依赖绝不返回假成功).
func New(db *gorm.DB, enqueue Enqueuer) *Service {
	return &Service{db: db, enqueue: enqueue, now: time.Now}
}

// identPattern constrains table/field names to plain identifiers. They are
// interpolated into SQL only after this validation (values are always bound as
// parameters), so a hostile table/field can never inject SQL.
var identPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func validIdent(s string) bool { return identPattern.MatchString(s) }

// scannedRow is one matched row read in phase 1 (id + current field value + null
// marker). is_null is carried explicitly so NULL and the empty string are never conflated —
// neither in the fingerprint ('N'/'S' prefix) nor in the execute recheck (a NULL
// is not the same as an empty string).
type scannedRow struct {
	ID     uint64
	Value  string
	IsNull bool
}

// scanResult is the aggregate of a full scan (count + fingerprint + sample).
type scanResult struct {
	count       int
	fingerprint string
	sample      []scannedRow
}

// PreviewGeneric implements POST /admin/data-replace/preview: read-only, changes
// no data; the fingerprint is a sha256 over id + current field content for every
// matched row (so a content change after preview invalidates the fingerprint even
// when the matched id set is unchanged).
func (s *Service) PreviewGeneric(ctx context.Context, table, field, matchMode, search string, filters Filter, isSuper bool) (Preview, error) {
	if err := s.assertTarget(ctx, table, field, isSuper); err != nil {
		return Preview{}, err
	}
	return s.buildPreview(ctx, table, field, parseMatchMode(matchMode), search, filters, isSuper)
}

// PreviewPlayer implements POST /admin/batch-player/preview: fixed player tables,
// exact whole-value match, field limited to flag/server. For target=all the two
// tables are merged into one preview whose fingerprint is the sha256 of the
// per-table fingerprints joined by '|' (v11 previewPlayer).
func (s *Service) PreviewPlayer(ctx context.Context, field, old, target string) (Preview, error) {
	tables := playerTargetTables(target)
	if tables == nil || !isPlayerFieldAllowed(field) {
		return Preview{}, ErrTargetInvalid
	}
	scans := make([]scanResult, len(tables))
	for i, t := range tables {
		sc, err := s.scanAll(ctx, t, field, MatchExact, old, Filter{})
		if err != nil {
			return Preview{}, err
		}
		scans[i] = sc
	}
	if len(scans) == 1 {
		return previewFromScan(tables[0], field, MatchExact, old, scans[0]), nil
	}
	count := 0
	var sample []PreviewSample
	for _, sc := range scans {
		count += sc.count
		for _, r := range sc.sample {
			if len(sample) < SampleSize {
				sample = append(sample, PreviewSample{ID: r.ID, Value: truncateRunes(r.Value, SampleValueChars)})
			}
		}
	}
	return Preview{
		Table:        strings.Join(tables, ","),
		Field:        field,
		MatchMode:    "exact",
		Search:       old,
		MatchedCount: count,
		Fingerprint:  mergedFingerprint(scans),
		Sample:       sample,
	}, nil
}

// SubmitGeneric implements POST /admin/data-replace: recompute the fingerprint
// against the current data and hash_equals-compare it with the client's; a
// mismatch is 409 data_replace_fingerprint_stale and NO task row is created. A
// matching fingerprint registers the task row and enqueues data.replace.
func (s *Service) SubmitGeneric(ctx context.Context, table, field, matchMode, search, replace, fingerprint string, createdBy *uint64, filters Filter, isSuper bool) (TaskView, error) {
	if err := s.assertTarget(ctx, table, field, isSuper); err != nil {
		return TaskView{}, err
	}
	return s.submit(ctx, KindDataReplace, table, field, parseMatchMode(matchMode), search, replace, fingerprint, createdBy, filters, isSuper)
}

// SubmitPlayer implements POST /admin/batch-player: fixed tables, exact
// whole-value match, field limited to flag/server. target=all registers one task
// per table behind a single merged fingerprint check (v11 submitPlayer).
func (s *Service) SubmitPlayer(ctx context.Context, field, old, new, fingerprint string, createdBy *uint64, target string) (TaskView, error) {
	tables := playerTargetTables(target)
	if tables == nil || !isPlayerFieldAllowed(field) {
		return TaskView{}, ErrTargetInvalid
	}
	if len(tables) == 1 {
		return s.submit(ctx, KindBatchPlayer, tables[0], field, MatchExact, old, new, fingerprint, createdBy, Filter{}, false)
	}

	scans := make([]scanResult, len(tables))
	for i, t := range tables {
		sc, err := s.scanAll(ctx, t, field, MatchExact, old, Filter{})
		if err != nil {
			return TaskView{}, err
		}
		scans[i] = sc
	}
	if !fingerprintEqual(mergedFingerprint(scans), fingerprint) {
		return TaskView{}, ErrFingerprintStale
	}
	ids := make([]uint64, 0, len(tables))
	for i, t := range tables {
		id, err := s.register(ctx, KindBatchPlayer, t, field, MatchExact, old, new, scans[i].fingerprint, createdBy, scans[i].count, Filter{})
		if err != nil {
			return TaskView{}, err
		}
		if err := s.enqueueTask(ctx, id); err != nil {
			return TaskView{}, err
		}
		ids = append(ids, id)
	}
	view, err := s.Detail(ctx, ids[0])
	if err != nil {
		return TaskView{}, err
	}
	view.TaskIDs = ids
	return view, nil
}

// Claim performs the worker-side three-state pickup on data_replace_task (v11
// DataReplaceTaskService::claim, identical to BackupTaskService::claim): the
// queued→running condition update admits exactly one ClaimedFresh; a row left
// running is RecoveredFromCrash; anything else is AlreadyFinished.
func (s *Service) Claim(ctx context.Context, id uint64) (task.ClaimOutcome, DataReplaceTask, error) {
	now := s.now()
	res := s.db.WithContext(ctx).Model(&DataReplaceTask{}).
		Where("id = ? AND status = ?", id, StatusQueued).
		Updates(map[string]any{
			"status":     StatusRunning,
			"started_at": now,
			"updated_at": now,
		})
	if res.Error != nil {
		return 0, DataReplaceTask{}, res.Error
	}
	if res.RowsAffected == 1 {
		t, err := s.findTask(ctx, id)
		return task.ClaimedFresh, t, err
	}
	t, err := s.findTask(ctx, id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return task.AlreadyFinished, DataReplaceTask{}, nil
		}
		return 0, DataReplaceTask{}, err
	}
	if t.Status != StatusRunning {
		return task.AlreadyFinished, t, nil
	}
	return task.RecoveredFromCrash, t, nil
}

// Execute implements the two-phase replace (v11 DataReplaceTaskService::execute).
// Phase 1 scans matched rows page-by-page WITHOUT a lock (id > last cursor,
// LIMIT ChunkSize); phase 2 locks each chunk by primary key (WHERE id IN (...)
// FOR UPDATE) and re-checks the current value per row — a row changed since phase
// 1 is skipped and its old_value/current_value are snapshotted, never silently
// overwritten. Each chunk commits independently (partial execution + accurate
// per-row results; no whole-batch rollback), and cumulative progress is
// persisted after each chunk.
func (s *Service) Execute(ctx context.Context, id uint64) (ExecuteResult, error) {
	t, err := s.findTask(ctx, id)
	if err != nil {
		return ExecuteResult{}, err
	}
	table, field := t.TargetTable, t.FieldName
	mode, search, replace := t.MatchMode, t.SearchValue, t.ReplaceValue
	if !validIdent(table) || !validIdent(field) {
		return ExecuteResult{}, ErrTargetInvalid
	}
	filters, err := decodeFilters(t.Filters)
	if err != nil {
		return ExecuteResult{}, err
	}

	total, replaced, skipped := 0, 0, 0
	afterID := uint64(0)
	chunkIndex := 0
	for {
		chunk, err := s.scanPage(ctx, table, field, mode, search, filters, afterID)
		if err != nil {
			return ExecuteResult{}, err
		}
		if len(chunk) == 0 {
			break
		}
		total += len(chunk)
		afterID = chunk[len(chunk)-1].ID

		if s.afterScanHook != nil {
			s.afterScanHook(chunkIndex)
		}

		chunkReplaced, chunkSkipped, err := s.executeChunk(ctx, id, table, field, mode, search, replace, chunk)
		if err != nil {
			return ExecuteResult{}, err
		}
		replaced += chunkReplaced
		skipped += chunkSkipped

		// Persist cumulative progress after the chunk commits (v11: the counts
		// reflect what has actually landed, not only what a full success would
		// have produced).
		if err := s.db.WithContext(ctx).Model(&DataReplaceTask{}).
			Where("id = ?", id).
			Updates(map[string]any{
				"matched_count":  total,
				"replaced_count": replaced,
				"skipped_count":  skipped,
				"updated_at":     s.now(),
			}).Error; err != nil {
			return ExecuteResult{}, err
		}

		if s.afterChunkHook != nil {
			s.afterChunkHook(chunkIndex)
		}
		chunkIndex++
		if len(chunk) != ChunkSize {
			break
		}
	}
	return ExecuteResult{Matched: total, Replaced: replaced, Skipped: skipped}, nil
}

// MarkDone completes a running task with the final counts (v11 markDone,
// condition update WHERE status=running).
func (s *Service) MarkDone(ctx context.Context, id uint64, result ExecuteResult) error {
	now := s.now()
	res := s.db.WithContext(ctx).Model(&DataReplaceTask{}).
		Where("id = ? AND status = ?", id, StatusRunning).
		Updates(map[string]any{
			"status":         StatusDone,
			"matched_count":  result.Matched,
			"replaced_count": result.Replaced,
			"skipped_count":  result.Skipped,
			"finished_at":    now,
			"updated_at":     now,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotRunning
	}
	return nil
}

// MarkFailed fails a queued or running task with the given message (v11
// markFailed, condition update WHERE status IN (queued,running)).
func (s *Service) MarkFailed(ctx context.Context, id uint64, msg string) error {
	now := s.now()
	res := s.db.WithContext(ctx).Model(&DataReplaceTask{}).
		Where("id = ? AND status IN ?", id, []Status{StatusQueued, StatusRunning}).
		Updates(map[string]any{
			"status":        StatusFailed,
			"error_message": msg,
			"finished_at":   now,
			"updated_at":    now,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotRunning
	}
	return nil
}

// Detail returns the task view (v11 detail): counters plus the first SampleSize
// snapshot rows for manual review.
func (s *Service) Detail(ctx context.Context, id uint64) (TaskView, error) {
	t, err := s.findTask(ctx, id)
	if err != nil {
		return TaskView{}, err
	}
	filters, err := decodeFilters(t.Filters)
	if err != nil {
		return TaskView{}, err
	}

	var rowsRaw []DataReplaceTaskRow
	if err := s.db.WithContext(ctx).Where("task_id = ?", id).Order("id").Limit(SampleSize).Find(&rowsRaw).Error; err != nil {
		return TaskView{}, err
	}
	var rowsTotal int64
	if err := s.db.WithContext(ctx).Model(&DataReplaceTaskRow{}).Where("task_id = ?", id).Count(&rowsTotal).Error; err != nil {
		return TaskView{}, err
	}

	kind := "data_replace"
	if t.Kind == KindBatchPlayer {
		kind = "batch_player"
	}
	rows := make([]RowView, 0, len(rowsRaw))
	for _, r := range rowsRaw {
		rows = append(rows, RowView{RowID: r.RowID, Status: r.Status.String(), OldValue: r.OldValue, CurrentValue: r.CurrentValue})
	}

	return TaskView{
		ID:            t.ID,
		Kind:          kind,
		Status:        t.Status.String(),
		Table:         t.TargetTable,
		Field:         t.FieldName,
		MatchMode:     t.MatchMode.String(),
		Search:        t.SearchValue,
		Replace:       t.ReplaceValue,
		Filters:       filtersMap(filters),
		MatchedCount:  t.MatchedCount,
		ReplacedCount: t.ReplacedCount,
		SkippedCount:  t.SkippedCount,
		ErrorMessage:  t.ErrorMessage,
		CreatedBy:     t.CreatedBy,
		CreatedAt:     t.CreatedAt,
		StartedAt:     t.StartedAt,
		FinishedAt:    t.FinishedAt,
		Rows:          rows,
		RowsTotal:     rowsTotal,
		RowsTruncated: rowsTotal > SampleSize,
	}, nil
}

// ListFields implements GET /admin/data-replace/fields: the replaceable
// (table → text fields) whitelist. A super admin may also query any non-self
// table's text columns (issue #835). This is the service-layer data source; the
// HTTP route (V04983) is wired by the integrator.
func (s *Service) ListFields(ctx context.Context, table *string, isSuper bool) ([]TableFields, error) {
	if table != nil && *table != "" {
		if isGenericAllowedTable(*table) {
			return []TableFields{{Table: *table, Fields: whitelistFieldInfos(*table)}}, nil
		}
		if !isSuper || isSelfTable(*table) || !validIdent(*table) {
			return nil, ErrTargetInvalid
		}
		cols, err := s.columnTypes(ctx, *table)
		if err != nil {
			return nil, ErrTargetInvalid
		}
		if _, ok := cols["id"]; !ok {
			return nil, ErrTargetInvalid
		}
		var fields []FieldInfo
		for name, typ := range cols {
			if textTypes[typ] {
				fields = append(fields, FieldInfo{Field: name, Type: typ})
			}
		}
		sort.Slice(fields, func(i, j int) bool { return fields[i].Field < fields[j].Field })
		return []TableFields{{Table: *table, Fields: fields}}, nil
	}

	out := make([]TableFields, 0, len(genericWhitelist))
	for _, name := range genericTables() {
		out = append(out, TableFields{Table: name, Fields: whitelistFieldInfos(name)})
	}
	return out, nil
}

// assertTarget validates the replace target (v11 assertTarget): the whitelist
// admits any holder of data.replace; everything else requires super admin and
// must be a real table with an id column whose field is a text column, and must
// not be a task table.
func (s *Service) assertTarget(ctx context.Context, table, field string, isSuper bool) error {
	if isGenericAllowed(table, field) {
		return nil
	}
	if !isSuper {
		return ErrForbidden
	}
	if isSelfTable(table) || !validIdent(table) || !validIdent(field) {
		return ErrTargetInvalid
	}
	cols, err := s.columnTypes(ctx, table)
	if err != nil {
		return ErrTargetInvalid
	}
	if _, ok := cols["id"]; !ok {
		return ErrTargetInvalid
	}
	typ, ok := cols[field]
	if !ok || !textTypes[typ] {
		return ErrTargetInvalid
	}
	return nil
}

// submit is the shared fingerprint-gated register path (v11 submit): recompute
// the scan, hash_equals-compare the fingerprint, register the task row, enqueue,
// and return the task view.
func (s *Service) submit(ctx context.Context, kind Kind, table, field string, mode MatchMode, search, replace, fingerprint string, createdBy *uint64, filters Filter, isSuper bool) (TaskView, error) {
	filters, err := s.normalizeFilters(filters, isSuper)
	if err != nil {
		return TaskView{}, err
	}
	scan, err := s.scanAll(ctx, table, field, mode, search, filters)
	if err != nil {
		return TaskView{}, err
	}
	if !fingerprintEqual(scan.fingerprint, fingerprint) {
		return TaskView{}, ErrFingerprintStale
	}
	id, err := s.register(ctx, kind, table, field, mode, search, replace, scan.fingerprint, createdBy, scan.count, filters)
	if err != nil {
		return TaskView{}, err
	}
	if err := s.enqueueTask(ctx, id); err != nil {
		return TaskView{}, err
	}
	return s.Detail(ctx, id)
}

// register inserts the queued task row (v11 register) and returns its id.
func (s *Service) register(ctx context.Context, kind Kind, table, field string, mode MatchMode, search, replace, fingerprint string, createdBy *uint64, matched int, filters Filter) (uint64, error) {
	now := s.now()
	var filtersJSON *string
	if !filtersEmpty(filters) {
		b, err := json.Marshal(filters)
		if err != nil {
			return 0, err
		}
		str := string(b)
		filtersJSON = &str
	}
	row := DataReplaceTask{
		Kind:         kind,
		Status:       StatusQueued,
		TargetTable:  table,
		FieldName:    field,
		MatchMode:    mode,
		SearchValue:  search,
		ReplaceValue: replace,
		Filters:      filtersJSON,
		Fingerprint:  fingerprint,
		MatchedCount: int64(matched),
		CreatedBy:    createdBy,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return 0, err
	}
	return row.ID, nil
}

// enqueueTask delivers the data.replace job after the task row committed, fail
// closed: a missing or failing enqueuer marks the task failed (visible, not an
// orphan queued row) and returns an error.
func (s *Service) enqueueTask(ctx context.Context, id uint64) error {
	if s.enqueue == nil {
		_ = s.MarkFailed(ctx, id, "enqueue data.replace failed: enqueuer not wired")
		return ErrEnqueueUnavailable
	}
	if err := s.enqueue(ctx, id); err != nil {
		_ = s.MarkFailed(ctx, id, "enqueue data.replace failed: "+err.Error())
		return fmt.Errorf("datareplace: enqueue task %d: %w", id, err)
	}
	return nil
}

// buildPreview scans and assembles a preview (read-only).
func (s *Service) buildPreview(ctx context.Context, table, field string, mode MatchMode, search string, filters Filter, isSuper bool) (Preview, error) {
	filters, err := s.normalizeFilters(filters, isSuper)
	if err != nil {
		return Preview{}, err
	}
	scan, err := s.scanAll(ctx, table, field, mode, search, filters)
	if err != nil {
		return Preview{}, err
	}
	return previewFromScan(table, field, mode, search, scan), nil
}

// previewFromScan assembles a preview view from a finished scan.
func previewFromScan(table, field string, mode MatchMode, search string, sc scanResult) Preview {
	sample := make([]PreviewSample, 0, len(sc.sample))
	for _, r := range sc.sample {
		sample = append(sample, PreviewSample{ID: r.ID, Value: truncateRunes(r.Value, SampleValueChars)})
	}
	return Preview{
		Table:        table,
		Field:        field,
		MatchMode:    mode.String(),
		Search:       search,
		MatchedCount: sc.count,
		Fingerprint:  sc.fingerprint,
		Sample:       sample,
	}
}

// normalizeFilters validates the filter struct (v11 normalizeFilters minus the
// legacy WHERE parser, which is a not-yet-ported prerequisite).
func (s *Service) normalizeFilters(f Filter, isSuper bool) (Filter, error) {
	if f.IDMin != nil && f.IDMax != nil && *f.IDMin > *f.IDMax {
		return Filter{}, fmt.Errorf("%w: id_min > id_max", ErrValidationFailed)
	}
	if f.Where != "" {
		if !isSuper {
			return Filter{}, ErrForbidden
		}
		return Filter{}, ErrWhereUnsupported
	}
	// type_id/vod_id column existence is checked lazily in scanPage's
	// typeIDCondition (it needs the live table columns), which yields the same
	// 422 validation_failed for a table with neither column.
	return f, nil
}

// scanPage reads the next page of matched rows (id > afterID, ORDER BY id,
// LIMIT ChunkSize) WITHOUT any lock — the locked recheck happens in
// executeChunk by primary key. Preview, submit and execute all use this same
// query so they agree on which rows match (口径一致).
func (s *Service) scanPage(ctx context.Context, table, field string, mode MatchMode, search string, filters Filter, afterID uint64) ([]scannedRow, error) {
	if !validIdent(table) || !validIdent(field) {
		return nil, ErrTargetInvalid
	}

	q := s.db.WithContext(ctx).Table(table).Select("id", field).Where("id > ?", afterID)
	switch mode {
	case MatchExact:
		q = q.Where("`"+field+"` = ?", search)
	default:
		q = q.Where("`"+field+"` LIKE ?", "%"+escapeLike(search)+"%")
	}
	if filters.IDMin != nil {
		q = q.Where("id >= ?", *filters.IDMin)
	}
	if filters.IDMax != nil {
		q = q.Where("id <= ?", *filters.IDMax)
	}
	if filters.TypeID != nil {
		cond, err := s.typeIDCondition(ctx, table, *filters.TypeID)
		if err != nil {
			return nil, err
		}
		q = q.Where(cond.sql, cond.args...)
	}

	rows, err := q.Order("id").Limit(ChunkSize).Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []scannedRow
	for rows.Next() {
		r, err := scanRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// scanAll streams every matched page into a count + incremental sha256
// fingerprint + the first SampleSize sample rows (memory bounded by one page).
func (s *Service) scanAll(ctx context.Context, table, field string, mode MatchMode, search string, filters Filter) (scanResult, error) {
	h := sha256.New()
	count := 0
	var sample []scannedRow
	afterID := uint64(0)
	for {
		page, err := s.scanPage(ctx, table, field, mode, search, filters, afterID)
		if err != nil {
			return scanResult{}, err
		}
		for _, row := range page {
			h.Write([]byte(fingerprintPart(row)))
			if len(sample) < SampleSize {
				sample = append(sample, row)
			}
			afterID = row.ID
		}
		count += len(page)
		if len(page) != ChunkSize {
			break
		}
	}
	return scanResult{count: count, fingerprint: hex.EncodeToString(h.Sum(nil)), sample: sample}, nil
}

// executeChunk is phase 2 for one chunk: lock the chunk's rows by primary key
// only (WHERE id IN (...) FOR UPDATE — no predicate scan), re-check the current
// value per row, replace unchanged rows, and snapshot skipped/replaced rows —
// all in one transaction.
func (s *Service) executeChunk(ctx context.Context, taskID uint64, table, field string, mode MatchMode, search, replace string, chunk []scannedRow) (replaced, skipped int, err error) {
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		ids := make([]uint64, len(chunk))
		for i, r := range chunk {
			ids[i] = r.ID
		}

		rows, err := tx.Table(table).
			Select("id", field).
			Where("id IN ?", ids).
			Order("id").
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Rows()
		if err != nil {
			return err
		}
		defer rows.Close()

		currentByID := make(map[uint64]scannedRow, len(chunk))
		for rows.Next() {
			r, err := scanRow(rows)
			if err != nil {
				return err
			}
			currentByID[r.ID] = r
		}
		if err := rows.Err(); err != nil {
			return err
		}

		if s.afterLockHook != nil {
			s.afterLockHook()
		}

		now := s.now()
		var snapshots []DataReplaceTaskRow
		for _, orig := range chunk {
			cur, exists := currentByID[orig.ID]
			// Row deleted, or the value changed since phase 1 (including a
			// NULL↔empty-string flip): skip, never overwrite with a stale value; record
			// old_value + current_value for manual review.
			if !exists || cur.IsNull != orig.IsNull || cur.Value != orig.Value {
				var curVal *string
				if exists {
					v := cur.Value
					curVal = &v
				}
				snapshots = append(snapshots, DataReplaceTaskRow{
					TaskID:       taskID,
					RowID:        orig.ID,
					Status:       RowSkipped,
					OldValue:     orig.Value,
					CurrentValue: curVal,
					CreatedAt:    now,
				})
				skipped++
				continue
			}

			newValue := replaceFor(mode, search, replace, cur.Value)
			if newValue == cur.Value {
				// Value confirmed unchanged but replace yields the same value
				// (e.g. search==replace): not a drift-skip, not a replace —
				// no UPDATE and not counted (v11 same口径).
				continue
			}
			if err := tx.Exec("UPDATE `"+table+"` SET `"+field+"` = ? WHERE id = ?", newValue, orig.ID).Error; err != nil {
				return err
			}
			snapshots = append(snapshots, DataReplaceTaskRow{
				TaskID:    taskID,
				RowID:     orig.ID,
				Status:    RowReplaced,
				OldValue:  cur.Value,
				CreatedAt: now,
			})
			replaced++
		}

		if len(snapshots) > 0 {
			if err := tx.Create(&snapshots).Error; err != nil {
				return err
			}
		}
		return nil
	})
	return replaced, skipped, err
}

// scanRow scans one "SELECT id, field" row into a scannedRow, distinguishing NULL
// from the empty string via sql.NullString.
func scanRow(rows *sql.Rows) (scannedRow, error) {
	var id uint64
	var val sql.NullString
	if err := rows.Scan(&id, &val); err != nil {
		return scannedRow{}, err
	}
	return scannedRow{ID: id, Value: val.String, IsNull: !val.Valid}, nil
}

// typeIDCondition builds the category filter: `type_id = ?` when the table has a
// type_id column, else `vod_id IN (SELECT id FROM vod WHERE type_id = ?)` when it
// has a vod_id column (play/download source child tables), else a validation
// error.
func (s *Service) typeIDCondition(ctx context.Context, table string, typeID uint64) (sqlCond, error) {
	cols, err := s.columnTypes(ctx, table)
	if err != nil {
		return sqlCond{}, err
	}
	if _, ok := cols["type_id"]; ok {
		return sqlCond{sql: "`type_id` = ?", args: []any{typeID}}, nil
	}
	if _, ok := cols["vod_id"]; ok {
		return sqlCond{sql: "`vod_id` IN (SELECT id FROM `vod` WHERE `type_id` = ?)", args: []any{typeID}}, nil
	}
	return sqlCond{}, fmt.Errorf("%w: table %s has no type_id/vod_id column", ErrValidationFailed, table)
}

// sqlCond is a parameterized WHERE fragment.
type sqlCond struct {
	sql  string
	args []any
}

// columnTypes returns the table's columns mapped to their lower-cased base data
// type (information_schema on MySQL, PRAGMA table_info on SQLite).
func (s *Service) columnTypes(ctx context.Context, table string) (map[string]string, error) {
	if !validIdent(table) {
		return nil, ErrTargetInvalid
	}
	if s.db.Dialector.Name() == "sqlite" {
		var rows []struct {
			Name string `gorm:"column:name"`
			Type string `gorm:"column:type"`
		}
		if err := s.db.WithContext(ctx).Raw("PRAGMA table_info(`" + table + "`)").Scan(&rows).Error; err != nil {
			return nil, err
		}
		out := make(map[string]string, len(rows))
		for _, r := range rows {
			base := strings.ToLower(strings.TrimSpace(strings.SplitN(r.Type, "(", 2)[0]))
			out[r.Name] = base
		}
		return out, nil
	}
	var rows []struct {
		Name string `gorm:"column:COLUMN_NAME"`
		Type string `gorm:"column:DATA_TYPE"`
	}
	err := s.db.WithContext(ctx).Raw(
		"SELECT COLUMN_NAME, DATA_TYPE FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? ORDER BY ORDINAL_POSITION",
		table,
	).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[r.Name] = strings.ToLower(r.Type)
	}
	return out, nil
}

// findTask returns the task row or ErrNotFound.
func (s *Service) findTask(ctx context.Context, id uint64) (DataReplaceTask, error) {
	var t DataReplaceTask
	if err := s.db.WithContext(ctx).First(&t, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return DataReplaceTask{}, ErrNotFound
		}
		return DataReplaceTask{}, err
	}
	return t, nil
}

// decodeFilters decodes the stored JSON filters (nil/empty → zero Filter).
func decodeFilters(raw *string) (Filter, error) {
	if raw == nil || *raw == "" {
		return Filter{}, nil
	}
	var f Filter
	if err := json.Unmarshal([]byte(*raw), &f); err != nil {
		return Filter{}, err
	}
	return f, nil
}

// filtersEmpty reports whether every filter field is unset.
func filtersEmpty(f Filter) bool {
	return f.IDMin == nil && f.IDMax == nil && f.TypeID == nil && f.Where == ""
}

// filtersMap builds the JSON-ish filter view for detail (nulls omitted).
func filtersMap(f Filter) map[string]any {
	if filtersEmpty(f) {
		return nil
	}
	m := map[string]any{}
	if f.IDMin != nil {
		m["id_min"] = *f.IDMin
	}
	if f.IDMax != nil {
		m["id_max"] = *f.IDMax
	}
	if f.TypeID != nil {
		m["type_id"] = *f.TypeID
	}
	if f.Where != "" {
		m["where"] = f.Where
	}
	return m
}

// fingerprintPart encodes one row's fingerprint contribution with length
// prefixes (v11 DataReplaceTaskService::fingerprintPart) so id=1/value=23 and
// id=12/value=3 never collapse to the same bytes; NULL is distinguished from the empty string
// by the 'N'/'S' prefix.
func fingerprintPart(row scannedRow) string {
	idPart := strconv.FormatUint(row.ID, 10)
	var b strings.Builder
	b.WriteString(strconv.Itoa(len(idPart)))
	b.WriteByte(':')
	b.WriteString(idPart)
	if row.IsNull {
		b.WriteByte('N')
	} else {
		b.WriteString("S")
		b.WriteString(strconv.Itoa(len(row.Value)))
		b.WriteByte(':')
		b.WriteString(row.Value)
	}
	return b.String()
}

// mergedFingerprint combines per-table fingerprints for a batch-player
// target=all preview/submit (v11 hash('sha256', implode('|', fingerprints))).
func mergedFingerprint(scans []scanResult) string {
	parts := make([]string, len(scans))
	for i, sc := range scans {
		parts[i] = sc.fingerprint
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:])
}

// fingerprintEqual is a constant-time compare (Go's hash_equals equivalent).
func fingerprintEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// replaceFor computes the replacement value for a confirmed-unchanged row:
// exact → the literal replace value; contains → str_replace (all occurrences).
func replaceFor(mode MatchMode, search, replace, current string) string {
	if mode == MatchExact {
		return replace
	}
	return strings.ReplaceAll(current, search, replace)
}

// escapeLike escapes LIKE wildcards (v11 escapeLike: \ % _).
func escapeLike(value string) string {
	r := strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_")
	return r.Replace(value)
}

// truncateRunes truncates to n runes (v11 mb_substr, issue #253 sample cap).
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// isGenericAllowedTable reports whether table is a generic whitelist table.
func isGenericAllowedTable(table string) bool {
	_, ok := genericWhitelist[table]
	return ok
}

// whitelistFieldInfos lists a whitelist table's fields (type resolved by the
// wiring/adapter layer from information_schema; this slice owns the field list).
func whitelistFieldInfos(table string) []FieldInfo {
	fields := genericWhitelist[table]
	out := make([]FieldInfo, 0, len(fields))
	for _, f := range fields {
		out = append(out, FieldInfo{Field: f})
	}
	return out
}
