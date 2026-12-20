// Package userexpirevip implements the `user:expire-vip` command handler
// (v11 app/common/command/UserExpireVip.php → UserExpireVipService::run,
// app/common/service/UserExpireVipService.php). It is the real scheduled-job
// processor for the domain-08 「VIP 到期」 data-hygiene cleanup: delete the
// stale `user_group_map` rows of paid groups (group_id > 2) whose owning
// user's `vip_end_at` is NULL or not in the future.
//
// The command is pure data hygiene and idempotent: the read-time effective
// group decision already happens in UserAccessService::effectiveGroupIds and
// never depends on this cleanup, so a second run after a successful pass
// deletes nothing (returns 0) and never errors.
//
// This package is a thin command adapter. The selection/deletion rules live in
// the already-delivered member/groups slice
// (service/member/groups.Service.ExpireVIP + GormStore over the real
// `user` / `user_group_map` tables); this package reuses them rather than
// reimplementing them. It only adds the command-level contract:
//
//   - New(db) builds the handler over a *gorm.DB (production: the real MySQL
//     connection; tests: a synthetic SQLite schema).
//   - Run executes one idempotent pass and returns the deleted row count.
//   - Fail-closed: a nil database, or any storage error, is returned as an
//     error — never reported as a successful (even zero-row) pass.
//   - Summary renders the v11 command output ("已清理 N 条过期映射").
//
// Registration into the schedule runner (initialize/schedule_worker.go's
// scheduleCommandRunner dispatch) is the integrator's serial wiring, out of
// scope for this package — this package only provides the real handler the
// integrator dispatches to.
package userexpirevip

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/groups"
	"gorm.io/gorm"
)

// errDBNotWired is the fail-closed precondition for a handler built without a
// database. Run must never panic on a nil *gorm.DB nor report a false success.
var errDBNotWired = errors.New("user-expire-vip: database not wired (missing dependency)")

// Service is the `user:expire-vip` command handler. It wraps the member/groups
// expire-vip storage slice (groups.Service.ExpireVIP) over a real GORM store.
type Service struct {
	db  *gorm.DB
	now func() time.Time
}

// New returns a Service backed by db. db is the production database connection
// (or a synthetic SQLite handle in tests); nil is allowed at construction and
// fails closed at Run, so callers may wire the handler before the database is
// ready without risking a panic later.
func New(db *gorm.DB) *Service {
	return &Service{db: db, now: time.Now}
}

// Result is one expire-vip pass outcome.
type Result struct {
	// Deleted is the number of stale paid-group mapping rows physically deleted
	// (v11 UserExpireVipService::run return value). 0 is a legitimate success
	// (nothing expired) and is distinct from an error.
	Deleted int64
}

// Summary renders the command output as v11 UserExpireVip::execute prints it
// (without the console `<info>` tags): "已清理 N 条过期映射". The schedule.run
// worker records this text into run.output.
func (r Result) Summary() string {
	return fmt.Sprintf("已清理 %d 条过期映射", r.Deleted)
}

// Run executes one idempotent cleanup pass and returns the deleted row count.
// It fails closed: a nil database is a precondition error, and any storage
// error (real SQL failure, dropped table, etc.) is returned as an error —
// never converted into a successful zero-row result. A returned error means
// the caller must report failure, never success.
func (s *Service) Run(ctx context.Context) (Result, error) {
	if s.db == nil {
		return Result{}, errDBNotWired
	}
	now := s.now
	if now == nil {
		now = time.Now
	}

	store := groups.NewGormStore(s.db)
	n, err := groups.New(store).ExpireVIP(ctx, now())
	if err != nil {
		return Result{}, err
	}
	return Result{Deleted: n}, nil
}
