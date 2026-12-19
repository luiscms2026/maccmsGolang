// Package tagrecount implements the D03 `tag:recount` command body: it
// recalculates every tag's use_count from the actual `content_tag` references,
// mirroring v11 TagRecount (app/common/command/TagRecount.php:20) and
// TagService::recount() (app/common/service/TagService.php:324). use_count is
// only guaranteed accurate after this command runs (v11: it stays an
// approximation maintained solely by the recount command); delete protection
// keys off actual content_tag rows, never use_count.
//
// The recount logic itself lives in the D03 catalog slice
// (service/catalog/tags.Service.Recount) — the single authoritative
// implementation, already unit-tested (tags_test.go) and integration-tested
// against a real SQL store (server/integration/catalogtags, TestD03/G3/
// recount). This package is only the command surface around it: it reuses
// tags.Service/tags.Store/tags.MemoryStore rather than re-deriving the
// zero-out-then-apply recount, the Store interface or an in-memory store — a
// second copy of the same operation would create two sources of truth, which
// the prior review explicitly rejected as duplicate implementation.
//
// v11 core facts reproduced by the wrapped service:
//
//   - The whole pass is one transaction: zero every tag.use_count
//     (`UPDATE tag SET use_count=0 WHERE id>0`), then apply the per-tag_id
//     reference counts computed as `SELECT tag_id, count(*) FROM content_tag
//     GROUP BY tag_id`.
//   - A content_tag reference to a tag_id that no longer exists is ignored
//     (the `UPDATE ... WHERE id=?` affects zero rows), never a phantom tag and
//     never a failure.
//   - The command prints a success line and returns 0. Fail-closed: any
//     persistence error is returned verbatim (never swallowed, never rewritten
//     into a success), and the 16-jobs command layer maps a non-nil error to a
//     non-zero exit code.
//
// Out of scope for this slice (left to other slices / the integrator): the
// production MySQL GORM adapter for `tag` / `content_tag` (service/catalog/
// tags' Store is wired against SQLite in the catalogtags integration slice;
// the MySQL adapter is the integrator's), the CLI command registration, and
// the scheduler registration (`tag:recount` is a v11 CLI command; wiring it
// into the ScheduleRegistry is the integrator's serial assembly, not this
// slice's job).
package tagrecount

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/tags"
)

// SuccessMessage is the command's success output, mirroring v11
// TagRecount::execute (`$output->writeln('<info>标签 use_count 重算完成</info>')`).
// The 16-jobs schedule runner records it verbatim into schedule_run.output.
const SuccessMessage = "标签 use_count 重算完成"

// ErrStoreUnsupported is returned by NewProcessor when the Store has not yet
// been wired (a nil store keeps the fail-closed contract explicit rather than
// silently faking a success).
var ErrStoreUnsupported = errors.New("tagrecount: store not wired")

// Processor is the real `tag:recount` command processor (v11 TagRecount command
// body). Run returns the captured command output plus its status (nil error =
// exit 0 = success), so the 16-jobs schedule runner can record the output into
// schedule_run.output and map a non-nil error to a non-zero exit code
// (fail-closed — a persistence failure is a visible failure, never a silent
// success).
type Processor struct {
	svc *tags.Service
}

// NewProcessor returns a Processor that runs the recount through the existing
// D03 tags service (tags.Service.Recount, the single authoritative
// implementation of use_count recalculation). It returns ErrStoreUnsupported
// when store is nil, so a not-yet-wired command can never report a false
// success. slug is irrelevant to recount (Recount only touches CountReferences
// / SetUseCounts), so the service is built with a nil slug.
func NewProcessor(store tags.Store) (*Processor, error) {
	if store == nil {
		return nil, ErrStoreUnsupported
	}
	return &Processor{svc: tags.New(store, nil)}, nil
}

// Run executes the tag:recount command once, delegating to
// tags.Service.Recount: read the per-tag_id reference counts, then zero every
// tag's use_count and apply the counts. It returns SuccessMessage and nil on
// success; any persistence error is returned verbatim (the command layer maps
// a non-nil error to a non-zero exit code), so the command never reports
// success without the counters actually being written.
func (p *Processor) Run(ctx context.Context) (string, error) {
	if p == nil || p.svc == nil {
		return "", ErrStoreUnsupported
	}
	if err := p.svc.Recount(ctx); err != nil {
		return "", err
	}
	return SuccessMessage, nil
}
