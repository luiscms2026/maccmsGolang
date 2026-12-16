package annextool

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// PreviewResult is the output of a read-only preview computation (v11
// runPreview return shape): the candidate rows plus a truncated flag.
type PreviewResult struct {
	Rows      []CandidateRow
	Truncated bool
}

// ExecResult is the output of an execution run (v11 execute return shape).
type ExecResult struct {
	Processed int
	Skipped   int
}

// DeletedRow is one successfully batch-deleted row (v11 batchDelete deleted[]).
type DeletedRow struct {
	ID   int64
	Path string
}

// InUseRow is one row refused for a real reference without force (v11
// batchDelete in_use[]).
type InUseRow struct {
	ID   int64
	Path string
	MID  int32
	RID  int64 // 0 = null (v11 rid is null when unset)
}

// BatchNotFound echoes the ids/paths that matched no ledger row (v11
// batchDelete not_found).
type BatchNotFound struct {
	IDs   []int64
	Paths []string
}

// BatchDeleteResult is the v11 batchDelete return shape.
type BatchDeleteResult struct {
	Deleted  []DeletedRow
	InUse    []InUseRow
	NotFound BatchNotFound
}

// BatchDelete deletes annex rows by id and/or path (v11
// AnnexService::batchDelete): ids and paths are de-duplicated, rows are
// resolved by id and by path (a path matches only rows that exist), missing
// ids/paths are echoed in NotFound. The reference guard is whole-batch
// (task acceptance "未回收引用整批拒绝且不删"): unless force, if ANY resolved
// row has a real reference (mid set and not LegacyUpload=37) the entire batch
// is refused with annex.ErrInUse and nothing is deleted — no object, no ledger
// row — so a mixed batch can never be partially applied. The refused rows are
// echoed in InUse for the caller. Each deletion (once the guard passes)
// removes the object first, then the ledger row (v11 deleteRow ordering).
func (s *AnnexToolService) BatchDelete(ctx context.Context, ids []int64, paths []string, force bool) (BatchDeleteResult, error) {
	ids = dedupeInt64(ids)
	paths = dedupeStrings(paths)

	rows := make(map[int64]annex.Record)
	if len(ids) > 0 {
		found, err := s.ledger.ListByIDs(ctx, ids)
		if err != nil {
			return BatchDeleteResult{}, err
		}
		for _, r := range found {
			rows[r.ID] = r
		}
	}
	foundPaths := make(map[string]struct{})
	if len(paths) > 0 {
		found, err := s.ledger.ListByPaths(ctx, paths)
		if err != nil {
			return BatchDeleteResult{}, err
		}
		for _, r := range found {
			rows[r.ID] = r
			foundPaths[r.Path] = struct{}{}
		}
	}

	result := BatchDeleteResult{InUse: []InUseRow{}, Deleted: []DeletedRow{}}
	for _, id := range ids {
		if _, ok := rows[id]; !ok {
			result.NotFound.IDs = append(result.NotFound.IDs, id)
		}
	}
	for _, p := range paths {
		if _, ok := foundPaths[p]; !ok {
			result.NotFound.Paths = append(result.NotFound.Paths, p)
		}
	}

	// Whole-batch reference guard runs before any deletion so a mixed batch is
	// never partially applied.
	if !force {
		for _, id := range sortedRecordIDs(rows) {
			row := rows[id]
			if row.HasRealReference() {
				result.InUse = append(result.InUse, InUseRow{ID: id, Path: row.Path, MID: row.MID, RID: row.RID})
			}
		}
		if len(result.InUse) > 0 {
			return result, annex.ErrInUse
		}
	}

	for _, id := range sortedRecordIDs(rows) {
		row := rows[id]
		if err := s.objects.Delete(ctx, row.Path); err != nil {
			return result, err
		}
		if err := s.ledger.Delete(ctx, id); err != nil {
			return result, err
		}
		result.Deleted = append(result.Deleted, DeletedRow{ID: id, Path: row.Path})
	}
	return result, nil
}
