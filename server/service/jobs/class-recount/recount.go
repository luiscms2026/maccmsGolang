// Package classrecount implements the D03 `class:recount` command body: it
// recalculates every extended-class (`class`) row's `use_count` from the actual
// `content_class` references, mirroring v11 ClassRecount
// (app/common/command/ClassRecount.php:20) and KlassService::recount()
// (app/common/service/KlassService.php:231). `use_count` is only guaranteed
// accurate after this command runs (v11: it stays an approximation maintained
// solely by the recount command, exactly like tag:recount); delete protection
// keys off actual `content_class` rows, never use_count.
//
// v11 core facts reproduced:
//
//   - The whole pass is one transaction: zero every class.use_count
//     (`UPDATE class SET use_count=0 WHERE id>0`), then apply the per-class_id
//     reference counts computed as `SELECT class_id, count(*) FROM
//     content_class GROUP BY class_id`.
//   - A content_class reference to a class_id that no longer exists is ignored
//     (the `UPDATE ... WHERE id=?` affects zero rows), never a phantom class and
//     never a failure.
//   - The command prints a success line and returns 0. Fail-closed: any
//     persistence error is returned verbatim (never swallowed, never rewritten
//     into a success), and the 16-jobs command layer maps a non-nil error to a
//     non-zero exit code.
//
// The package is self-contained: persistence is expressed through the Store
// interface so a later GORM adapter can plug the real `class` / `content_class`
// tables without editing this package. Tests run against an in-memory store
// with synthetic values only; no database, cache, network or real data is
// involved.
//
// Out of scope for this slice (left to other slices / the integrator): the
// production GORM adapter for `class` / `content_class`, the CLI command
// registration, and the scheduler registration (`class:recount` is a v11
// command; wiring it into the ScheduleRegistry is the integrator's serial
// assembly, not this slice's job).
package classrecount

import (
	"context"
	"errors"
)

// Class is the minimal `class` row view the recount slice needs: the identity
// (id) and the maintained counter (use_count), plus name/mid for a faithful
// model and readable tests. It mirrors the columns of the v11 migration
// (database/migrations/20260910000003_create_taxonomy_tables.php:73):
// class(id, name, mid, use_count, created_at).
type Class struct {
	ID   int32  // class.id (integer identity)
	Name string // class.name
	Mid  int8   // class.mid (tinyinteger, module owner; 0 = generic)
	// UseCount is class.use_count, the counter this command recalculates.
	UseCount int32
}

// Result summarizes one recount pass. Both fields describe the content_class
// GROUP BY result (the reference side); an orphan class_id (one with no
// matching class row) is still part of that result even though its count is
// not applied to any class, mirroring v11's GROUP BY before the per-id UPDATE.
type Result struct {
	// Classes is the number of distinct class_id values present in
	// content_class.
	Classes int
	// References is the total number of content_class rows counted.
	References int
}

// ErrStoreUnsupported is returned by Store adapters that have not yet been
// wired (a placeholder keeps the fail-closed contract explicit rather than
// silently faking a success).
var ErrStoreUnsupported = errors.New("classrecount: store not wired")

// Store is the persistence boundary for the recount slice. The integrator
// implements it against the `class`/`content_class` tables; MemoryStore backs
// tests and local development. The two methods are deliberately separate so
// the service can reproduce the v11 ordering — read the GROUP BY counts first,
// then zero-and-apply — and the GORM adapter can wrap the zero-and-apply in a
// single transaction (v11 Db::transaction) without re-deriving the order.
type Store interface {
	// CountReferences returns the number of content_class rows per class_id,
	// omitting class ids with zero references (the GROUP BY class_id result of
	// v11 recount). The returned map is owned by the caller.
	CountReferences(ctx context.Context) (map[int32]int32, error)

	// SetUseCounts zeroes every class's use_count, then writes each entry in
	// counts to its class (mirroring v11 recount's zero-out-then-apply order).
	// Class ids absent from counts stay 0; counts entries whose id no longer
	// exists are ignored (matching v11 UPDATE affecting zero rows). The
	// implementation owns the transaction so the zero and the apply are atomic.
	SetUseCounts(ctx context.Context, counts map[int32]int32) error
}

// Recounter implements the D03 class:recount command body.
type Recounter struct {
	store Store
}

// New returns a Recounter backed by store.
func New(store Store) *Recounter {
	return &Recounter{store: store}
}

// Recount recalculates every class's use_count from content_class references,
// mirroring v11 KlassService::recount() / `php think class:recount`: read the
// per-class_id reference counts, then zero every class's use_count and apply
// the counts. use_count is only guaranteed accurate after this call; orphan
// references (a content_class.class_id with no matching class row) are ignored.
//
// Fail-closed: a nil store or a persistence error is returned to the caller
// (the command layer maps a non-nil error to a non-zero exit code) — this
// command never reports success without the counters actually being written.
func (r *Recounter) Recount(ctx context.Context) (Result, error) {
	if r == nil || r.store == nil {
		return Result{}, ErrStoreUnsupported
	}

	counts, err := r.store.CountReferences(ctx)
	if err != nil {
		return Result{}, err
	}

	if err := r.store.SetUseCounts(ctx, counts); err != nil {
		return Result{}, err
	}

	res := Result{Classes: len(counts)}
	for _, n := range counts {
		res.References += int(n)
	}
	return res, nil
}
