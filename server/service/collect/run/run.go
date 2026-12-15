// Package run implements the D10 collect-run lifecycle slice: the v11
// CollectRunService::start / cancel / resume / resumable state machine over the
// `collect_run` table, together with the start-time param normalization and the
// paramsSignature dedupe that make "same source + same params" concurrency safe
// (collect_run_already_active, HTTP 422) while still allowing same-source runs
// with different params to proceed in parallel (issue #775, domain G01).
//
// start mirrors the v11 parent-row-lock order: it locks the `collect` parent
// row (SELECT ... FOR UPDATE) before reading that collect's active runs, so two
// concurrent start requests for the same collect_id serialize on the parent row
// and the second one necessarily sees the first's freshly-inserted run.
// `current_page` is the last fully-processed page: a fresh run is created with
// `current_page = start_page - 1` and resume re-dispatches from
// `current_page + 1`. `cancel` only applies to queued|running
// (collect_run_not_cancellable otherwise); `resume` only to failed|cancelled
// (collect_run_not_resumable otherwise).
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Repository interface so a later GORM adapter can plug the
// `collect` / `collect_run` tables without editing this package; tests run
// against a synthetic in-memory repository. No database, network or real
// content is touched. The progress-callback slice (service/collect/progress) is
// reused for terminal-state protection: once a run reaches
// done/failed/cancelled, a late CompletePage / MarkFailed /
// RecordTransientError is a no-op and never rewinds it.
//
// Out of scope here and left to the integrator: the FetchJob/IngestJob queue
// dispatch after start/resume, the per-run ingest overrides (v11
// CollectRunOverrides: t / wd / opt / filter / filter_from / sync_pic_opt —
// deferred to the ingest slice and therefore not part of the param snapshot or
// signature here), the auto_bind side effect (v11
// CollectTypeSyncService::autoBindSilently before the start transaction), the
// run list/detail HTTP formatting (status-name mapping and last_error
// CredentialMask), the DeadlockRetry + row-lock transaction wrapper, and the
// run watchdog (v11 CollectDispatchDue). These belong to the GORM adapter and
// the HTTP/queue wiring, not to this pure state machine.
package run

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"time"
	"unicode"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/progress"
)

// Trigger is the param.trigger value written into the start snapshot. It tells
// the ingest job whether to space page fetches (admin) or not (schedule); it is
// stripped from ParamsSignature so an admin start and a schedule start of the
// same params are still the same "run shape" for dedupe (v11 paramsSignature:
// unset($params['trigger'])).
type Trigger string

// The two v11 CollectRunService trigger constants.
const (
	// TriggerAdmin is the admin-initiated run: pages are spaced by
	// collect.page_interval_seconds (issue #593).
	TriggerAdmin Trigger = "admin"
	// TriggerSchedule is the scheduler-initiated run: pages are not spaced.
	TriggerSchedule Trigger = "schedule"
)

// The three v11 AC modes (CollectRunService::AC_MODES).
const (
	ACModeAll   = "all"
	ACModeHours = "hours"
	ACModeIDs   = "ids"
)

// ResumableMax is the v11 RESUMABLE_MAX: the resumable list caps at 50 runs
// (at most one per collect, see Resumable).
const ResumableMax = 50

// Params is the normalized collect_run.param snapshot written by start (v11
// normalizeStartParams): ac (all/hours/ids), h (ac=hours only), ids (ac=ids
// only, order irrelevant), start_page (default 1), and trigger. The per-run
// ingest overrides are deferred to the ingest slice and therefore absent here.
type Params struct {
	AC        string   `json:"ac"`
	H         *int     `json:"h"`
	IDs       []string `json:"ids"`
	StartPage int      `json:"start_page"`
	Trigger   string   `json:"trigger,omitempty"`
}

// StartParams is the raw start request (v11 normalizeStartParams input). Field
// presence is expressed with pointers so the service can distinguish "absent"
// (use the default) from "present but invalid". ids keeps the v11 mixed
// int|string shape: positive integers are stringified, non-empty strings are
// kept verbatim.
type StartParams struct {
	AC        string `json:"ac"`
	H         *int   `json:"h"`
	IDs       []any  `json:"ids"`
	StartPage *int   `json:"start_page"`
}

// Normalize validates and normalizes raw start params (v11
// normalizeStartParams). ac must be one of all/hours/ids; ac=hours requires a
// positive h; ac=ids requires a non-empty list of positive integers or
// non-blank ids; start_page defaults to 1 and must be a positive integer when
// present. Any violation is ErrValidationFailed (validation_failed, HTTP 422).
func Normalize(p StartParams) (Params, error) {
	out := Params{AC: p.AC, StartPage: 1, IDs: []string{}}

	switch p.AC {
	case ACModeAll:
		// h and ids are unused for ac=all; leave h=nil and ids=[].
	case ACModeHours:
		if p.H == nil || *p.H <= 0 {
			return Params{}, ErrValidationFailed
		}
		h := *p.H
		out.H = &h
	case ACModeIDs:
		if len(p.IDs) == 0 {
			return Params{}, ErrValidationFailed
		}
		ids := make([]string, 0, len(p.IDs))
		for _, id := range p.IDs {
			s, ok := stringifyID(id)
			if !ok {
				return Params{}, ErrValidationFailed
			}
			ids = append(ids, s)
		}
		out.IDs = ids
	default:
		return Params{}, ErrValidationFailed
	}

	if p.StartPage != nil {
		if *p.StartPage <= 0 {
			return Params{}, ErrValidationFailed
		}
		out.StartPage = *p.StartPage
	}

	return out, nil
}

// stringifyID converts one v11 ids element to its canonical string form. A
// positive integer (Go int/int64, or a JSON float64 with no fraction) is
// accepted and stringified; a non-empty string is accepted only when it has no
// whitespace, separator, control char or BOM (v11
// `\A[^\s,\p{Z}\p{Cc}\x{FEFF}]+\z`). Anything else is rejected.
func stringifyID(v any) (string, bool) {
	switch id := v.(type) {
	case int:
		if id <= 0 {
			return "", false
		}
		return strconv.Itoa(id), true
	case int64:
		if id <= 0 {
			return "", false
		}
		return strconv.FormatInt(id, 10), true
	case float64:
		if id != float64(int64(id)) || id <= 0 {
			return "", false
		}
		return strconv.FormatInt(int64(id), 10), true
	case string:
		if id == "" {
			return "", false
		}
		for _, r := range id {
			if unicode.IsSpace(r) || unicode.IsControl(r) || r == ',' || r == '\uFEFF' {
				return "", false
			}
		}
		return id, true
	default:
		return "", false
	}
}

// paramsSignatureShape is the canonical JSON shape of ParamsSignature (v11
// paramsSignature): trigger stripped, defaults filled (h=null, ids=[],
// start_page=1), ids stringified and sorted, and keys in a fixed deterministic
// order (the struct field order IS the JSON key order), so two equal params
// always produce byte-identical JSON.
type paramsSignatureShape struct {
	AC        string   `json:"ac"`
	H         *int     `json:"h"`
	IDs       []string `json:"ids"`
	StartPage int      `json:"start_page"`
}

// ParamsSignature returns the comparison signature of p (v11
// CollectRunService::paramsSignature): trigger is ignored, missing defaults are
// filled, and ids are stringified and sorted so their order does not matter.
// Two starts are duplicates iff their signatures are equal.
func ParamsSignature(p Params) string {
	ids := append([]string(nil), p.IDs...)
	sort.Strings(ids)
	if ids == nil {
		ids = []string{}
	}
	startPage := p.StartPage
	if startPage == 0 {
		startPage = 1
	}
	b, _ := json.Marshal(paramsSignatureShape{AC: p.AC, H: p.H, IDs: ids, StartPage: startPage})
	return string(b)
}

// ActiveRun is one active (queued|running) run of a collect, passed to the
// start/resume decide callback for the same-params dedupe check.
type ActiveRun struct {
	ID    int64
	Param Params
}

// ResumeView is the locked snapshot handed to the resume decide callback.
type ResumeView struct {
	Status      progress.Status
	Param       Params
	CurrentPage int
	// Active is the collect's OTHER active runs (excluding the run being
	// resumed), for the same-params dedupe check (v11 assertNoSameParamsActive
	// with excludeRunId).
	Active []ActiveRun
}

// Run is the collect_run row view the lifecycle slice returns. The v11
// status-name mapping and last_error masking are the HTTP adapter's formatting
// concern and are deliberately not modeled here (Status is progress.Status, the
// same type the progress slice uses).
type Run struct {
	ID           int64
	CollectID    int64
	Status       progress.Status
	Param        Params
	CurrentPage  int
	TotalPages   int
	SuccessCount int
	SkippedCount int
	FailedCount  int
	LastError    string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// Item is one resumable run (v11 resumable(): the run detail plus collect_name).
type Item struct {
	Run
	CollectName string
}

// Repository is the persistence boundary for the collect-run lifecycle. The
// integrator implements it against the `collect` and `collect_run` tables
// (with the v11 DeadlockRetry + row-lock transaction wrapper); tests use an
// in-memory implementation. Each Transact* method owns its transaction and the
// row lock(s) described in v11, and runs the caller's decide callback while the
// lock is held so the service's business decisions and the adapter's writes are
// atomic.
type Repository interface {
	// TransactStart runs the v11 start() transaction. The adapter must lock the
	// collect parent row (SELECT ... FOR UPDATE) and verify it exists
	// (ErrNotFound otherwise) before invoking decide with the collect's active
	// runs (status queued|running), still holding the lock — this is what makes
	// concurrent starts for the same collect_id serialize. decide returns the
	// run to insert (status=running, current_page=start_page-1, zero counters)
	// or an error (the transaction rolls back). A non-nil run is inserted with
	// a fresh id and timestamps and then returned.
	TransactStart(ctx context.Context, collectID int64, decide func(active []ActiveRun) (*Run, error)) (*Run, error)

	// TransactCancel runs the v11 cancel() transaction: lock the run row, verify
	// it exists (ErrNotFound otherwise), then call decide with its status.
	// decide returns true to flip status to cancelled, or an error. The updated
	// run is returned.
	TransactCancel(ctx context.Context, runID int64, decide func(status progress.Status) (bool, error)) (*Run, error)

	// TransactResume runs the v11 resume() transaction: read the run to learn
	// its collect_id, lock the collect parent row (SELECT ... FOR UPDATE), then
	// (re-)lock the run row — the same collect-then-run order as start — and
	// verify existence (ErrNotFound otherwise) before calling decide with the
	// run's status/param/current_page plus the collect's OTHER active runs.
	// decide returns the next page to fetch (current_page+1) or an error. On
	// success the adapter flips status to running and clears last_error, then
	// returns the updated run and the next page.
	TransactResume(ctx context.Context, runID int64, decide func(v ResumeView) (int, error)) (*Run, int, error)

	// Resumable returns the latest run per collect (max id) whose status is
	// failed|cancelled, each with its collect name, ordered by run id
	// descending and limited to max (v11 resumable / RESUMABLE_MAX). A collect
	// whose latest run is active/done is excluded: a newer run supersedes an
	// older interrupted one.
	Resumable(ctx context.Context, max int) ([]Item, error)
}

// Machine codes carried by this package's errors. They match the v11 ErrorCode
// strings so the HTTP adapter can map them 1:1 to status responses.
const (
	CodeValidationFailed = "validation_failed"
	CodeNotFound         = "not_found"
	CodeAlreadyActive    = "collect_run_already_active"
	CodeNotCancellable   = "collect_run_not_cancellable"
	CodeNotResumable     = "collect_run_not_resumable"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed = errors.New("run: validation_failed")
	ErrNotFound         = errors.New("run: not_found")
	ErrAlreadyActive    = errors.New("run: collect_run_already_active")
	ErrNotCancellable   = errors.New("run: collect_run_not_cancellable")
	ErrNotResumable     = errors.New("run: collect_run_not_resumable")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrAlreadyActive):
		return CodeAlreadyActive
	case errors.Is(err, ErrNotCancellable):
		return CodeNotCancellable
	case errors.Is(err, ErrNotResumable):
		return CodeNotResumable
	default:
		return ""
	}
}
