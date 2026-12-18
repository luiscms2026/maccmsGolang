// Package dedupestore is the production persistence adapter for the D02
// 「同名去重物理删除」 slice (POST /admin/vods/dedupe): it binds dedupe.Store to
// the real `vod` table and its seven split tables.
//
// The dedupe slice owns the retain validation, the name grouping and the
// keep/delete decision; persistence sits behind dedupe.Store, whose only in-tree
// implementation is dedupe.MemoryStore (tests/local dev). This package supplies
// the missing GORM adapter:
//
//   - ActiveRows — SELECT id, name FROM vod WHERE recycled_at IS NULL ORDER BY
//     id. Recycled rows never participate in grouping and are excluded here, the
//     exact v11 DuplicateNameCleaner `whereNull('recycled_at')` projection.
//   - DeleteCascade — the v11 recycle-then-delete choreography: for each chunk
//     of at most 1000 ids (v11 DuplicateNameCleaner::CHUNK) it first recycles
//     the doomed rows via service/vod/batchapply.Recycle (the conditional
//     `recycled_at = now WHERE id IN ? AND recycled_at IS NULL` update, reused
//     unchanged), then physically deletes them via
//     service/vod/deletecascade.Delete, which locks the rows, requires the whole
//     batch to be in the recycle bin (vod_not_in_recycle otherwise — the G02
//     gate) and removes the split tables in v11's fixed order before the main
//     row. The delete is retried on InnoDB deadlock like v11 VodService::delete.
//
// Because the doomed ids are always active (non-recycled) rows, the recycle step
// is what turns them into "recycle-bin rows" and lets deletecascade's
// recycle-only gate pass; the retained row and every other active row are never
// passed in, so they stay untouched. The net observable effect is exactly v11's:
// doomed rows physically deleted with their split tables cleared, the retained
// row intact.
//
// Deliberately not wired here (recorded, not faked): the post-commit side
// effects (cacheKey->bumpDomain('vod'), Meili sync, page-cache invalidation,
// deleteOwnDiskImages) belong to the 04/05/16 domains, and the D03 catalog
// association rows (`content_tag`/`content_class`, mid=1 rid=vodId) are owned by
// D03/catalog and have no Go model package yet — both are left to the
// integrator, exactly as the deletecascade slice already notes.
package dedupestore

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/batchapply"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/dedupe"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/deletecascade"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

// chunkSize mirrors v11 DuplicateNameCleaner::CHUNK: recycle/delete are applied
// in batches of at most 1000 ids so a very large duplicate set does not build
// one enormous lock set or transaction.
const chunkSize = 1000

// GormStore adapts dedupe.Store to a *gorm.DB over the vod table and its split
// tables. It reuses service/vod/batchapply for the recycle conditional update
// and service/vod/deletecascade for the physical cascade; it owns no schema and
// performs no cache/index/hook side effects.
type GormStore struct {
	db      *gorm.DB
	apply   *batchapply.Service
	cascade *deletecascade.Service
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{
		db:      db,
		apply:   batchapply.New(db),
		cascade: deletecascade.New(db),
	}
}

// Compile-time assertion that GormStore satisfies dedupe.Store.
var _ dedupe.Store = (*GormStore)(nil)

// ActiveRows implements dedupe.Store: it returns the non-recycled vod rows
// (recycled_at IS NULL), id-ascending, as the minimal {id, name} shape the
// dedupe decision needs. Recycled rows are excluded here and therefore never
// participate in name grouping.
func (s *GormStore) ActiveRows(ctx context.Context) ([]dedupe.ActiveRow, error) {
	var rows []entity.Vod
	if err := s.db.WithContext(ctx).
		Model(&entity.Vod{}).
		Select("id", "name").
		Where("recycled_at IS NULL").
		Order("id").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]dedupe.ActiveRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, dedupe.ActiveRow{ID: r.ID, Name: r.Name})
	}
	return out, nil
}

// DeleteCascade implements dedupe.Store: it physically deletes the given vod ids
// and their split-table children, returning the number of main-table rows
// actually deleted. Unknown ids match no row and are ignored. The recycle step
// is idempotent (the conditional update only touches rows still active), so a
// replayed call over already-recycled ids still deletes them exactly once.
func (s *GormStore) DeleteCascade(ctx context.Context, ids []uint32) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	ids64 := toInt64(ids)

	total := 0
	for len(ids64) > 0 {
		n := chunkSize
		if len(ids64) < n {
			n = len(ids64)
		}
		chunk := ids64[:n]
		ids64 = ids64[n:]

		// v11 DuplicateNameCleaner recycles the doomed ids and then calls the
		// normal delete cascade; recycle is a plain conditional update with no
		// deadlock retry of its own.
		if _, err := s.apply.Recycle(ctx, chunk); err != nil {
			return total, err
		}

		// Physical delete via the cascade (locks rows, requires the batch to be
		// in the recycle bin, deletes split tables in fixed order then the main
		// row). Retried on InnoDB deadlock like v11 VodService::delete.
		var removed int
		err := s.withDeadlockRetry(func() error {
			var err error
			removed, err = s.cascade.Delete(ctx, chunk)
			return err
		})
		if err != nil {
			return total, err
		}
		total += removed
		// Deliberately no "removed == 0 → break": this loop walks a fixed id
		// slice (not a re-querying while(true) loop), so it always terminates.
		// A chunk that removes zero rows — a leading unknown-id chunk, or a
		// replayed call over already-deleted ids — must not abort the remaining
		// chunks, otherwise valid ids in later chunks would be silently skipped
		// and the call would still report success. v11's no-progress break lives
		// in its re-querying loop and has no equivalent here.
	}
	return total, nil
}

// toInt64 widens the vod ids to the int64 the recycle/delete slices take (the
// vod.id column is integer unsigned, so uint32→int64 is lossless).
func toInt64(ids []uint32) []int64 {
	out := make([]int64, len(ids))
	for i, id := range ids {
		out[i] = int64(id)
	}
	return out
}

// deadlockRetryLimit mirrors v11 DeadlockRetry::RETRY_LIMIT.
const deadlockRetryLimit = 3

// withDeadlockRetry retries work up to deadlockRetryLimit times on an InnoDB
// deadlock (1213) or serialization failure (SQLSTATE 40001), with a small
// attempt-scaled backoff. Mirrors the entity/batchapply/replaceflag slices.
func (s *GormStore) withDeadlockRetry(work func() error) error {
	for attempt := 1; ; attempt++ {
		err := work()
		if err == nil || !isDeadlock(err) || attempt >= deadlockRetryLimit {
			return err
		}
		time.Sleep(time.Duration(attempt) * 10 * time.Millisecond)
	}
}

// isDeadlock reports whether err is a MySQL 1213 deadlock or 40001
// serialization failure. Mirrors the entity/batchapply/replaceflag slices.
func isDeadlock(err error) bool {
	var me *mysql.MySQLError
	if errors.As(err, &me) {
		return me.Number == 1213
	}
	s := err.Error()
	return strings.Contains(s, "1213") || strings.Contains(s, "40001")
}
