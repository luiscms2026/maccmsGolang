// Package batchapply implements the D02 「vod 写编排执行器」 for the
// production service layer: the recycle/restore conditional updates plus the
// ids-mode batch apply executor that turns a validated batch request into row
// mutations.
//
// It composes the slices that already exist and stay where they are:
//
//   - service/vod/batch: request validation/normalization (batch.Validate),
//     which rejects recycle+set with vod_batch_op_conflict before any row is
//     touched;
//   - service/vod/recycle: the full-batch delete eligibility gate
//     (recycle.AssertDeleteEligible), reused unchanged via
//     service/vod/deletecascade;
//   - service/vod/deletecascade: the physical delete with the split-table
//     cascade and the eligibility check inside one transaction;
//   - service/vod/entity: the vod main-table and split-table GORM models;
//   - service/vod/publish: the status machine precondition codes for the `set`
//     action's status/audit_remark/published_at columns.
//
// The v11 reference is VodService::recycle/restore/delete/batch +
// processBatchChunk (app/common/service/VodService.php:1655,1663,1693,1776,
// 1977). This package owns the orchestration — which sub-slice runs for which
// action, in which order, and how the per-id updated/skipped result is
// assembled — and the conditional updates the production layer was missing
// (the integration/vodstate slice only exercised SQLite orchestration).
//
// Deliberately not wired here (recorded, not faked):
//
//   - filter mode: v11 routes filter batches through ContentBatchTaskService,
//     an async 16-jobs concern, and reports progress via /admin/vods/
//     batch-tasks/{id}. Apply returns CodeFilterAsync; the integrator wires the
//     HTTP adapter to the job runner (16 jobs), not to this executor.
//   - the `replace` batch action (str_replace on fields): a separate slice
//     (the standalone replace-flag endpoint is service/vod/replaceflag). Apply
//     returns CodeReplaceOp.
//   - `set` carrying `tags`: tag name resolution/attach is owned by D03
//     (service/catalog/tags). Apply returns CodeSetTags.
//
// Post-commit side effects (cacheKey->bumpDomain('vod'), Meili sync,
// page-cache invalidation, deleteOwnDiskImages) belong to 04/05/16 and are
// injected by the integrator, exactly as the other vod slices do.
package batchapply

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/batch"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/deletecascade"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/publish"
	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Machine codes produced by this package. The validation/conflict/not-in-
// recycle/precondition codes are re-used from the slices that own them;
// Code resolves the union for callers and tests.
const (
	// CodeValidationFailed is the generic 422 code for malformed action
	// payloads (mirrors v11 ErrorCode::ValidationFailed).
	CodeValidationFailed = "validation_failed"
	// CodeVodTypeInvalid is returned when `set.type_id` names a missing type or
	// a type whose mid != 1 (v11 ErrorCode::VodTypeInvalid).
	CodeVodTypeInvalid = "vod_type_invalid"
	// CodeFilterAsync marks a filter-mode batch: the async 16-jobs path owns it.
	CodeFilterAsync = "vod_batch_filter_async"
	// CodeReplaceOp marks the `replace` batch action, owned by a separate slice.
	CodeReplaceOp = "vod_batch_replace_op"
	// CodeSetTags marks `set.tags`, owned by D03 catalog tag resolution.
	CodeSetTags = "vod_batch_set_tags"
)

// codeError is a structured machine-code failure (HTTP mapping left to the
// adapter). The validation/conflict/precondition codes carried by the reused
// slices use their own error types.
type codeError struct {
	code    string
	message string
}

func (e *codeError) Error() string {
	if e.message != "" {
		return e.code + ": " + e.message
	}
	return e.code
}

func newCodeError(code, msg string) error { return &codeError{code: code, message: msg} }

func errValidation() error { return &codeError{code: CodeValidationFailed} }

// Code returns the machine code for err across every error type this package
// and its reused slices produce: batch.ValidationError (validation_failed,
// vod_batch_op_conflict, ...), the delete-eligibility error
// (vod_not_in_recycle), publish.PreconditionError (vod_reject_remark_required,
// vod_publish_time_required, vod_publish_time_future) and this package's
// codeError. It returns "" for nil or unrelated errors.
func Code(err error) string {
	if err == nil {
		return ""
	}
	if c := batch.ValidationCode(err); c != "" {
		return c
	}
	if c := deletecascade.NotInRecycleCode(err); c != "" {
		return c
	}
	if c := publish.PreconditionCode(err); c != "" {
		return c
	}
	var ce *codeError
	if errors.As(err, &ce) {
		return ce.code
	}
	return ""
}

// Service is the vod write orchestration executor. It owns the recycle/restore
// conditional updates and the ids-mode batch apply dispatch; the physical
// delete cascade is delegated to service/vod/deletecascade.
type Service struct {
	db      *gorm.DB
	now     func() time.Time
	cascade *deletecascade.Service
}

// New builds a Service on the given database handle. Recycle timestamps use
// time.Now; tests in this package may override the unexported now field.
func New(db *gorm.DB) *Service {
	return &Service{db: db, now: time.Now, cascade: deletecascade.New(db)}
}

// Recycle sets recycled_at = now on the non-recycled rows among ids and
// returns the number of rows actually updated (v11 VodService::recycle →
// RecycleBinService::recycle whereNull conditional update). Rows already
// recycled and unknown ids are not counted, so the count is idempotent: a
// second Recycle over the same ids returns 0. The publish dimension
// (status/audit_remark/published_at) is left untouched — the recycle bin is
// orthogonal to the five-state publish machine.
func (s *Service) Recycle(ctx context.Context, ids []int64) (int, error) {
	return s.recycleAt(ctx, ids, s.now())
}

func (s *Service) recycleAt(ctx context.Context, ids []int64, at time.Time) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).Model(&entity.Vod{}).
		Where("id IN ? AND recycled_at IS NULL", ids).
		Update("recycled_at", at)
	if res.Error != nil {
		return 0, res.Error
	}
	return int(res.RowsAffected), nil
}

// Restore clears recycled_at on the recycled rows among ids and returns the
// number of rows actually updated (v11 VodService::restore → RecycleBinService
// whereNotNull conditional update). Rows not recycled and unknown ids are not
// counted, so the count is idempotent. The publish dimension is left untouched.
func (s *Service) Restore(ctx context.Context, ids []int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).Model(&entity.Vod{}).
		Where("id IN ? AND recycled_at IS NOT NULL", ids).
		Update("recycled_at", nil)
	if res.Error != nil {
		return 0, res.Error
	}
	return int(res.RowsAffected), nil
}

// Result mirrors v11 VodService::batch's return shape {matched, updated,
// skipped, skipped_ids}. Matched is the number of target ids; Updated is the
// number of rows actually mutated/deleted; Skipped is Matched-Updated;
// SkippedIDs is the per-id skipped list, capped at 100 like v11. For the
// recycle/restore/delete actions the conditional-update/delete semantics only
// yield counts, so SkippedIDs is empty; for the field/flag actions the
// per-id touched/skipped result is enumerated.
type Result struct {
	Matched    int     `json:"matched"`
	Updated    int     `json:"updated"`
	Skipped    int     `json:"skipped"`
	SkippedIDs []int64 `json:"skipped_ids"`
}

// skippedIDCap mirrors v11 batch()'s array_slice(skipped, 0, 100).
const skippedIDCap = 100

// Apply is the batch apply executor. It validates and normalizes the raw
// request through batch.Validate (so recycle+set is rejected here with
// vod_batch_op_conflict before any row is touched), then for ids mode runs the
// requested actions synchronously. Filter mode is not this executor's job and
// returns CodeFilterAsync.
func (s *Service) Apply(ctx context.Context, req batch.Request) (Result, error) {
	p, err := batch.Validate(req)
	if err != nil {
		return Result{}, err
	}
	if p.Filter != nil {
		return Result{}, newCodeError(CodeFilterAsync, "filter-mode batch runs on the async job path (16 jobs)")
	}

	ids := toInt64(p.IDs)

	switch {
	case p.Recycle:
		return s.applyRecycle(ctx, ids)
	case p.Restore:
		return s.applyRestore(ctx, ids)
	case p.Delete:
		return s.applyDelete(ctx, ids)
	default:
		return s.applyActions(ctx, req, p, ids)
	}
}

func (service *Service) ValidateActions(ctx context.Context, request batch.Request) error {
	parsed, err := batch.Validate(request)
	if err != nil {
		return err
	}
	if parsed.HasReplace {
		return errValidation()
	}
	if parsed.Delete || parsed.Recycle || parsed.Restore {
		return nil
	}
	_, err = service.normalizeActions(ctx, request, parsed)
	return err
}

func toInt64(ids []uint64) []int64 {
	out := make([]int64, len(ids))
	for i, id := range ids {
		out[i] = int64(id)
	}
	return out
}

func (s *Service) applyRecycle(ctx context.Context, ids []int64) (Result, error) {
	n, err := s.Recycle(ctx, ids)
	if err != nil {
		return Result{}, err
	}
	return countResult(len(ids), n), nil
}

func (s *Service) applyRestore(ctx context.Context, ids []int64) (Result, error) {
	n, err := s.Restore(ctx, ids)
	if err != nil {
		return Result{}, err
	}
	return countResult(len(ids), n), nil
}

// applyDelete delegates the whole delete to service/vod/deletecascade, which
// locks the rows, requires the full batch to be in the recycle bin (reusing
// service/vod/recycle.AssertDeleteEligible) and only then cascades the
// split-table deletes and the main-row delete in one transaction. A batch
// containing any non-recycled row is rejected with vod_not_in_recycle and
// nothing is deleted — exactly the counter-acceptance for this slice.
func (s *Service) applyDelete(ctx context.Context, ids []int64) (Result, error) {
	n, err := s.cascade.Delete(ctx, ids)
	if err != nil {
		return Result{}, err
	}
	return countResult(len(ids), n), nil
}

// countResult builds a Result from a matched count and an updated count. The
// per-id skipped list is empty because the conditional-update/delete semantics
// only report counts (v11's own skipped list for these actions is an
// array_diff the chunk already knows; here the caller can derive skipped =
// matched - updated).
func countResult(matched, updated int) Result {
	return Result{Matched: matched, Updated: updated, Skipped: matched - updated}
}

// ==================================================================
// Non-exclusive actions: set / remove_play_flag / remove_down_flag /
// rename_play_flag.
// ==================================================================

// actionPlan is the normalized payload of the non-exclusive actions. Presence
// is already decided by batch.Validate; the values are normalized here because
// batch.Validate deliberately records only presence for these keys.
type actionPlan struct {
	set            *setPlan
	removePlayFlag *string
	removeDownFlag *string
	renamePlayFlag *renamePlan
}

type renamePlan struct {
	from string
	to   string
}

func (s *Service) applyActions(ctx context.Context, req batch.Request, p *batch.Parsed, ids []int64) (Result, error) {
	if p.HasReplace {
		return Result{}, newCodeError(CodeReplaceOp, "batch replace action is a separate slice")
	}

	plan, err := s.normalizeActions(ctx, req, p)
	if err != nil {
		return Result{}, err
	}

	var updated int
	var skipped []int64
	err = s.withDeadlockRetry(func() error {
		return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			// A block that writes split tables (remove/rename flag) locks the
			// main rows first in id order, matching VodService::update's lock
			// order to avoid deadlocks (v11 processBatchChunk).
			if plan.removePlayFlag != nil || plan.removeDownFlag != nil || plan.renamePlayFlag != nil {
				var rows []entity.Vod
				if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
					Where("id IN ?", ids).Order("id").Find(&rows).Error; err != nil {
					return err
				}
			}

			// set: main-table column updates (v11 processBatchChunk).
			if plan.set != nil && len(plan.set.columns) > 0 {
				if err := tx.Model(&entity.Vod{}).
					Where("id IN ?", ids).
					Updates(plan.set.columns).Error; err != nil {
					return err
				}
			}
			if plan.set != nil && plan.set.hitsRandom != nil {
				for _, id := range ids {
					if err := tx.Model(&entity.Vod{}).Where("id = ?", id).
						Update("hits", plan.set.hitsRandom.rand()).Error; err != nil {
						return err
					}
				}
			}

			// v11: a set with columns or hitsRandom "guarantees" every target
			// id is touched; otherwise each id is touched only when a flag op
			// actually changed a row.
			guaranteed := plan.set != nil && (len(plan.set.columns) > 0 || plan.set.hitsRandom != nil)

			updated = 0
			skipped = skipped[:0]
			for _, id := range ids {
				touched := guaranteed
				vodID := uint32(id)
				if plan.removePlayFlag != nil {
					ok, err := s.applyRemoveFlag(tx, vodID, &entity.VodPlaySource{}, &entity.VodPlayURL{}, *plan.removePlayFlag)
					if err != nil {
						return err
					}
					if ok {
						touched = true
					}
				}
				if plan.removeDownFlag != nil {
					ok, err := s.applyRemoveFlag(tx, vodID, &entity.VodDownSource{}, &entity.VodDownURL{}, *plan.removeDownFlag)
					if err != nil {
						return err
					}
					if ok {
						touched = true
					}
				}
				if plan.renamePlayFlag != nil {
					ok, err := s.applyRenamePlayFlag(tx, vodID, plan.renamePlayFlag.from, plan.renamePlayFlag.to)
					if err != nil {
						return err
					}
					if ok {
						touched = true
					}
				}
				if touched {
					updated++
				} else {
					skipped = append(skipped, id)
				}
			}
			return nil
		})
	})
	if err != nil {
		return Result{}, err
	}

	r := Result{Matched: len(ids), Updated: updated, Skipped: len(ids) - updated}
	n := len(skipped)
	if n > skippedIDCap {
		n = skippedIDCap
	}
	r.SkippedIDs = append([]int64(nil), skipped[:n]...)
	return r, nil
}

// normalizeActions decodes and validates the payload of every present
// non-exclusive action from the raw request.
func (s *Service) normalizeActions(ctx context.Context, req batch.Request, p *batch.Parsed) (*actionPlan, error) {
	plan := &actionPlan{}

	if p.HasSet {
		set, err := s.normalizeSet(ctx, req["set"])
		if err != nil {
			return nil, err
		}
		plan.set = set
	}
	if p.HasRemovePlayFlag {
		code, err := requiredPlayCode(req["remove_play_flag"])
		if err != nil {
			return nil, errValidation()
		}
		plan.removePlayFlag = &code
	}
	if p.HasRemoveDownFlag {
		code, err := requiredPlayCode(req["remove_down_flag"])
		if err != nil {
			return nil, errValidation()
		}
		plan.removeDownFlag = &code
	}
	if p.HasRenamePlayFlag {
		rp, err := normalizeRenamePlan(req["rename_play_flag"])
		if err != nil {
			return nil, errValidation()
		}
		plan.renamePlayFlag = rp
	}
	return plan, nil
}

// ==================================================================
// set normalization (v11 normalizeBatchSet).
// ==================================================================

// setPlan is the validated/normalized `set` payload. columns holds the
// main-table column updates; hitsRandom is the optional random-hits range.
type setPlan struct {
	columns    map[string]interface{}
	hitsRandom *hitsRandom
}

type hitsRandom struct {
	min uint32
	max uint32
}

func (h *hitsRandom) rand() uint32 {
	// span = max - min + 1 in uint64 so the full uint32 range (min=0,
	// max=4294967295 → span=2^32) does not overflow uint32 arithmetic.
	span := uint64(h.max) - uint64(h.min) + 1
	return h.min + uint32(rand.Uint64N(span))
}

// allowedSetKeys mirrors v11 ALLOWED_SET_KEYS.
var allowedSetKeys = map[string]struct{}{
	"level": {}, "is_locked": {}, "copyright": {}, "points_play": {}, "points_down": {},
	"type_id": {}, "status": {}, "audit_remark": {}, "published_at": {}, "hits_random": {}, "tags": {},
}

// categoryRow is the minimal `type` row read to validate set.type_id and derive
// type_id_1 (v11 processBatchChunk type lookup). The type table read mirrors
// entity.lockCategory's boundary: it is part of the vod write path.
type categoryRow struct {
	ID  uint16 `gorm:"column:id;primaryKey"`
	Mid uint8  `gorm:"column:mid"`
	Pid uint16 `gorm:"column:pid"`
}

func (categoryRow) TableName() string { return "type" }

func (s *Service) normalizeSet(ctx context.Context, raw json.RawMessage) (*setPlan, error) {
	if raw == nil {
		return nil, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		// A list, scalar or null is rejected (v11 is_array + array_is_list).
		return nil, errValidation()
	}
	for k := range obj {
		if _, ok := allowedSetKeys[k]; !ok {
			return nil, errValidation()
		}
	}

	hasStatus := hasKey(obj, "status")
	hasRemark := hasKey(obj, "audit_remark")
	hasPublishedAt := hasKey(obj, "published_at")
	// v11: audit_remark/published_at may only ride along with status.
	if (hasRemark || hasPublishedAt) && !hasStatus {
		return nil, errValidation()
	}

	columns := map[string]interface{}{}

	if v, ok := obj["level"]; ok {
		u, err := uintInRange(v, 0, 9)
		if err != nil {
			return nil, err
		}
		columns["level"] = u
	}
	if v, ok := obj["is_locked"]; ok {
		u, err := uintInRange(v, 0, 1)
		if err != nil {
			return nil, err
		}
		columns["is_locked"] = u
	}
	if v, ok := obj["copyright"]; ok {
		u, err := uintInRange(v, 0, 1)
		if err != nil {
			return nil, err
		}
		columns["copyright"] = u
	}
	if v, ok := obj["points_play"]; ok {
		u, err := uintInRange(v, 0, 65535)
		if err != nil {
			return nil, err
		}
		columns["points_play"] = u
	}
	if v, ok := obj["points_down"]; ok {
		u, err := uintInRange(v, 0, 65535)
		if err != nil {
			return nil, err
		}
		columns["points_down"] = u
	}

	if v, ok := obj["type_id"]; ok {
		typeID, okID := strictPosInt(v)
		if !okID {
			return nil, errValidation()
		}
		var cat categoryRow
		if err := s.db.WithContext(ctx).Where("id = ?", typeID).First(&cat).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, newCodeError(CodeVodTypeInvalid, "type not found")
			}
			return nil, err
		}
		if cat.Mid != 1 {
			return nil, newCodeError(CodeVodTypeInvalid, "type mid != 1")
		}
		columns["type_id"] = typeID
		columns["type_id_1"] = cat.Pid
	}

	if hasStatus {
		if err := s.normalizeSetStatus(obj, hasRemark, hasPublishedAt, columns); err != nil {
			return nil, err
		}
	}

	var hr *hitsRandom
	if v, ok := obj["hits_random"]; ok {
		h, err := normalizeHitsRandom(v)
		if err != nil {
			return nil, err
		}
		hr = h
	}

	// tags is normalized last (v11 order); it is owned by D03 catalog tag
	// resolution and not wired into this D02 executor.
	if hasKey(obj, "tags") {
		return nil, newCodeError(CodeSetTags, "set.tags resolution is owned by D03 catalog/tags")
	}

	return &setPlan{columns: columns, hitsRandom: hr}, nil
}

// normalizeSetStatus mirrors v11 normalizeBatchSet's status block: status must
// be a uint ≤ 4; rejected (2) requires a non-empty audit_remark; scheduled (4)
// requires a future published_at; the other states clear both columns.
func (s *Service) normalizeSetStatus(obj map[string]json.RawMessage, hasRemark, hasPublishedAt bool, columns map[string]interface{}) error {
	u, ok := strictUint(obj["status"])
	if !ok || u > 4 {
		return errValidation()
	}
	status := int(u)
	columns["status"] = status

	switch status {
	case int(publish.StatusRejected): // 2 驳回
		remark := ""
		if hasRemark {
			var r string
			if err := json.Unmarshal(obj["audit_remark"], &r); err != nil {
				return &publish.PreconditionError{Code: publish.CodeRejectRemarkRequired}
			}
			remark = strings.TrimSpace(r)
		}
		if remark == "" {
			return &publish.PreconditionError{Code: publish.CodeRejectRemarkRequired}
		}
		if utf8.RuneCountInString(remark) > 255 {
			return errValidation()
		}
		columns["audit_remark"] = remark
		columns["published_at"] = nil
	case int(publish.StatusScheduled): // 4 定时
		if !hasPublishedAt {
			return &publish.PreconditionError{Code: publish.CodePublishTimeRequired}
		}
		var str string
		if err := json.Unmarshal(obj["published_at"], &str); err != nil || str == "" {
			return &publish.PreconditionError{Code: publish.CodePublishTimeRequired}
		}
		at, err := parsePublishedAt(str)
		if err != nil {
			return errValidation()
		}
		if !at.After(s.now()) {
			return &publish.PreconditionError{Code: publish.CodePublishTimeFuture}
		}
		columns["audit_remark"] = ""
		columns["published_at"] = at
	default: // 0 待审 / 1 已审 / 3 草稿
		columns["audit_remark"] = ""
		columns["published_at"] = nil
	}
	return nil
}

func normalizeHitsRandom(raw json.RawMessage) (*hitsRandom, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, errValidation()
	}
	for k := range obj {
		if k != "min" && k != "max" {
			return nil, errValidation()
		}
	}
	minRaw, hasMin := obj["min"]
	maxRaw, hasMax := obj["max"]
	if !hasMin || !hasMax {
		return nil, errValidation()
	}
	min, err := uintInRange(minRaw, 0, 4294967295)
	if err != nil {
		return nil, err
	}
	max, err := uintInRange(maxRaw, 0, 4294967295)
	if err != nil {
		return nil, err
	}
	if min > max {
		return nil, errValidation()
	}
	return &hitsRandom{min: uint32(min), max: uint32(max)}, nil
}

// ==================================================================
// Flag actions (v11 applyRemoveFlag / applyRenamePlayFlag).
// ==================================================================

// applyRemoveFlag deletes the whole play/download source line matching flag
// (and its urls) for one vod. It returns true only when a source row was
// actually found and deleted; the remaining sids are deliberately not
// renumbered (v11 阶段 2F correction).
func (s *Service) applyRemoveFlag(tx *gorm.DB, vodID uint32, srcModel, urlModel any, flag string) (bool, error) {
	var src struct {
		ID uint64 `gorm:"column:id"`
	}
	if err := tx.Model(srcModel).
		Select("id").
		Where("vod_id = ? AND flag = ?", vodID, flag).
		First(&src).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	if err := tx.Where("source_id = ?", src.ID).Delete(urlModel).Error; err != nil {
		return false, err
	}
	if err := tx.Where("id = ?", src.ID).Delete(srcModel).Error; err != nil {
		return false, err
	}
	return true, nil
}

// applyRenamePlayFlag renames a play group's flag from → to for one vod
// (v11 issue #796). When the vod already carries a group with flag `to` the
// rename is skipped (avoiding two same-named groups). Returns true only when a
// row was actually changed.
func (s *Service) applyRenamePlayFlag(tx *gorm.DB, vodID uint32, from, to string) (bool, error) {
	var n int64
	if err := tx.Model(&entity.VodPlaySource{}).
		Where("vod_id = ? AND flag = ?", vodID, to).
		Count(&n).Error; err != nil {
		return false, err
	}
	if n > 0 {
		return false, nil
	}
	res := tx.Model(&entity.VodPlaySource{}).
		Where("vod_id = ? AND flag = ?", vodID, from).
		Update("flag", to)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// ==================================================================
// Shared primitives (mirroring v11 ConcernsStrictIntegers / normalizePlayCode).
// ==================================================================

// playCodeRe is v11 normalizePlayCode's final shape check.
var playCodeRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,30}$`)

// requiredPlayCode decodes a required flag code string and normalizes it
// (v11 normalizePlayCode with required=true).
func requiredPlayCode(raw json.RawMessage) (string, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", errors.New("code must be a string")
	}
	return normalizePlayCode(s, true)
}

// normalizePlayCode mirrors v11 normalizePlayCode: trim, reject empty when
// required, append "_" to pure-digit codes, then require
// ^[A-Za-z0-9_-]{1,30}$. Unknown player/play_server codes are intentionally
// allowed.
func normalizePlayCode(s string, required bool) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		if required {
			return "", errors.New("code required")
		}
		return "", nil
	}
	if isDigits(s) {
		s += "_"
	}
	if !playCodeRe.MatchString(s) {
		return "", errors.New("code format invalid")
	}
	return s, nil
}

// normalizeRenamePlan mirrors v11 normalizeRenamePlayFlag: an object whose keys
// are exactly {from,to} (either order), both codes normalized, from != to.
func normalizeRenamePlan(raw json.RawMessage) (*renamePlan, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, errors.New("rename_play_flag must be an object")
	}
	if len(obj) != 2 || !hasKey(obj, "from") || !hasKey(obj, "to") {
		return nil, errors.New("rename_play_flag needs exactly {from,to}")
	}
	from, err := requiredPlayCode(obj["from"])
	if err != nil {
		return nil, err
	}
	to, err := requiredPlayCode(obj["to"])
	if err != nil {
		return nil, err
	}
	if from == to {
		return nil, errors.New("from == to")
	}
	return &renamePlan{from: from, to: to}, nil
}

// strictUint mirrors v11 ConcernsStrictIntegers::strictUint: a JSON integer or
// a pure-digit string without a leading zero (except "0"), non-negative.
func strictUint(raw json.RawMessage) (uint64, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 {
		return 0, false
	}
	switch t[0] {
	case '"':
		var s string
		if err := json.Unmarshal(t, &s); err != nil {
			return 0, false
		}
		if s == "" || !isDigits(s) || (len(s) > 1 && s[0] == '0') {
			return 0, false
		}
		v, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return 0, false
		}
		return v, true
	case '-', '.', 'e', 'E':
		return 0, false
	default:
		if !isDigits(string(t)) {
			return 0, false
		}
		v, err := strconv.ParseUint(string(t), 10, 64)
		if err != nil {
			return 0, false
		}
		return v, true
	}
}

// strictPosInt is strictUint plus strictly positive (v11 strictPosInt).
func strictPosInt(raw json.RawMessage) (uint64, bool) {
	v, ok := strictUint(raw)
	if !ok || v == 0 {
		return 0, false
	}
	return v, true
}

// uintInRange validates a strict uint within [min,max] (v11 uintInRange).
func uintInRange(raw json.RawMessage, min, max uint64) (uint64, error) {
	v, ok := strictUint(raw)
	if !ok || v < min || v > max {
		return 0, errValidation()
	}
	return v, nil
}

// parsePublishedAt accepts the v11 'Y-m-d H:i:s' shape and common ISO forms.
func parsePublishedAt(s string) (time.Time, error) {
	layouts := []string{
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		time.RFC3339,
		"2006-01-02 15:04",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unparseable published_at: %q", s)
}

func hasKey(m map[string]json.RawMessage, key string) bool {
	_, ok := m[key]
	return ok
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// deadlockRetryLimit mirrors v11 DeadlockRetry::RETRY_LIMIT.
const deadlockRetryLimit = 3

// withDeadlockRetry retries work up to deadlockRetryLimit times on an InnoDB
// deadlock (1213) or serialization failure (SQLSTATE 40001), with a small
// attempt-scaled backoff. Mirrors the entity/replaceflag slices.
func (s *Service) withDeadlockRetry(work func() error) error {
	for attempt := 1; ; attempt++ {
		err := work()
		if err == nil || !isDeadlock(err) || attempt >= deadlockRetryLimit {
			return err
		}
		time.Sleep(time.Duration(attempt) * 10 * time.Millisecond)
	}
}

func isDeadlock(err error) bool {
	var me *mysql.MySQLError
	if errors.As(err, &me) {
		return me.Number == 1213
	}
	str := err.Error()
	return strings.Contains(str, "1213") || strings.Contains(str, "40001")
}
