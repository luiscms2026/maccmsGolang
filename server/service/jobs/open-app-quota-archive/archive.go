// Package openappquotaarchive implements the D17 `open-app-quota:archive`
// command handler (v11 app/common/command/OpenAppQuotaArchive.php): the
// schedule/CLI command layer that resolves the `--days` option, executes the
// archive through the already-delivered D17 command body
// (service/openapp/logging.QuotaArchiver), and renders the v11 output /
// exit-code contract.
//
// Core facts reproduced from v11:
//
//   - `--days` is optional. When omitted the command uses
//     `config.open_app.quota_archive_days` (default 2 — the margin
//     corresponding to the Valkey quota key TTL). This package exposes
//     ResolveDays for the omitted-option resolution and the explicit-option
//     validation; the integrator reads the actual config value and passes it as
//     `raw == ""` → 2 (or its configured default) the same way v11 does in
//     OpenAppQuotaArchive::execute.
//   - An explicit `--days` must be an integer in [1, 31]; a non-integer, zero,
//     a negative value or a value over 31 is a visible failure (non-nil error →
//     exit code 1). Unlike the prune command (where 0 = skip), 0 is invalid
//     here: `days <= 0` would make the archive offset loop run zero times and
//     "succeed" while archiving nothing — a silent no-op the exit code must
//     never hide.
//   - Otherwise it snapshots the live Valkey usage into `open_app_quota_daily`
//     for every current open_app id across the last `days` calendar days
//     (inclusive of today) via INSERT ... ON DUPLICATE KEY UPDATE (idempotent
//     overwrite, never accumulation) and prints the row count.
//
// The actual archive is owned by service/openapp/logging.QuotaArchiver (the D17
// command body, already delivered and independently reviewed under S21701);
// this package deliberately reuses it rather than duplicating the archive SQL,
// so there is a single source of truth for the (app_id, date) upsert and the
// Ymd window derivation. The only thing this command layer adds is option
// resolution and output rendering, which QuotaArchiver explicitly left to the
// command layer.
//
// Out of scope for this slice (left to the integrator's serial wiring, shared
// files not writable by this task): the schedule command registration (the
// `open_app_quota_archive` key → `open-app-quota:archive` command entry in
// service/jobs/schedule/registry.go), the scheduleCommandRunner dispatch case
// in initialize/schedule_worker.go that maps the key to this handler (resolving
// --days from config and mapping a non-nil Run error to exit code 1), and the
// production UsageSource adapter (the quota slice's OpenApiQuotaService.UsageOn
// adapted to logging.UsageSource). None of those files is writable by this
// package's task.
package openappquotaarchive

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/openapp/logging"
	"gorm.io/gorm"
)

// Archive-day bounds and default, re-exported from the D17 command body so the
// command layer and its caller (the schedule dispatch) share one set of values.
const (
	// DefaultDays is the archive days used when --days is omitted (v11
	// config.open_app.quota_archive_days default 2).
	DefaultDays = logging.QuotaArchiveDaysDefault
	// MinDays is the inclusive lower bound for an explicit --days.
	MinDays = logging.QuotaArchiveDaysMin
	// MaxDays is the inclusive upper bound for an explicit --days.
	MaxDays = logging.QuotaArchiveDaysMax
)

// ErrInvalidDays is returned by ResolveDays when the --days option is not an
// integer in [1, 31]. The caller maps a non-nil error to exit code 1 (v11
// prints "--days 必须是 1-31 之间的整数" and returns 1).
var ErrInvalidDays = errors.New("open-app-quota:archive: --days 必须是 1-31 之间的整数")

// Handler is the open-app-quota:archive command handler. It owns no SQL of its
// own: the archive runs inside service/openapp/logging.QuotaArchiver; this layer
// resolves --days and renders the command output.
type Handler struct {
	archiver *logging.QuotaArchiver
}

// NewHandler returns a Handler backed by db (the open_app /
// open_app_quota_daily connection) and usage (the live Valkey quota counter
// peek). A nil db or usage is not rejected here — Run surfaces it as a visible
// failure (QuotaArchiver fails closed on a nil dependency instead of panicking
// or fabricating success).
func NewHandler(db *gorm.DB, usage logging.UsageSource) *Handler {
	return &Handler{archiver: logging.NewQuotaArchiver(db, usage)}
}

// ResolveDays resolves the effective archive days from the raw --days option
// value, mirroring v11 OpenAppQuotaArchive::execute:
//
//   - raw == "" (option omitted): DefaultDays (2). The integrator may instead
//     pass the configured open_app.quota_archive_days here; this method only
//     implements the omitted-option default.
//   - otherwise: raw must parse as a base-10 integer in [MinDays, MaxDays];
//     a non-integer, zero, negative or over-large value returns ErrInvalidDays
//     (the caller maps it to exit code 1).
//
// Whitespace around the value is tolerated (the CLI value is expected to be
// bare, but a stray space must not turn a valid value into a failure).
func ResolveDays(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return DefaultDays, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < MinDays || n > MaxDays {
		return 0, ErrInvalidDays
	}
	return n, nil
}

// Run executes the archive for the given days and returns the rendered command
// output (v11's <info> line). A non-nil error is a visible failure the caller
// maps to exit code 1 — it never fabricates success.
//
//   - days in [MinDays, MaxDays]: snapshots the live usage into
//     open_app_quota_daily for every current open_app id across the last `days`
//     calendar days (inclusive of today) and renders
//     "已归档 D 天 x A 个应用，共 R 行".
//   - days out of range: QuotaArchiver returns its ErrInvalidDays, propagated
//     verbatim.
//   - nil db / nil usage / DB error / usage read error: propagated verbatim
//     (fail-closed), never rewritten into a success or a zero result.
//
// Run is safe to call with a days value produced by ResolveDays; it re-validates
// the bounds through QuotaArchiver so a directly-constructed out-of-range days
// also fails closed.
func (h *Handler) Run(ctx context.Context, days int) (string, error) {
	res, err := h.archiver.Archive(ctx, days)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("已归档 %d 天 x %d 个应用，共 %d 行", res.Days, res.Apps, res.Rows), nil
}
