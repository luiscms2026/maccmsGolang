// Package runs is the HTTP adapter for the D10 collect-run lifecycle slice
// (v11 app/admin/controller/CollectRun.php, reference/raw/routes.tsv 288–293).
// It maps the already-implemented lifecycle state machine
// (server/service/collect/run — start/cancel/resume/resumable) to the
// /admin route family:
//
//	GET  /admin/collects/:id/runs      ListRuns  (collect.read)
//	POST /admin/collects/:id/runs      Start     (collect.run)
//	GET  /admin/collect-runs/resumable Resumable (collect.read)
//	GET  /admin/collect-runs/:runId    Detail    (collect.read)
//	POST /admin/collect-runs/:runId/cancel Cancel (collect.run)
//	POST /admin/collect-runs/:runId/resume Resume (collect.run)
//
// The four state-changing/lifecycle actions are delegated verbatim to
// run.Service: Start (trigger=admin), Cancel, Resume and Resumable. The
// state-machine violations are passed through as 422 with the v11 machine
// codes collect_run_already_active / collect_run_not_cancellable /
// collect_run_not_resumable; a missing collect or run is 404 not_found and an
// invalid start body is 422 validation_failed.
//
// run.Service deliberately leaves run history/detail to the integrator (see the
// server/service/collect/run package doc: "the run list/detail HTTP formatting
// … left to the integrator"), so this adapter reads those two read-only
// endpoints through a small Store boundary instead. The queue dispatch
// (FetchJob) after start/resume is likewise the integrator's concern and is not
// performed here — the next page computed by Resume is dropped, exactly like
// v11 (the HTTP response is only the run detail).
//
// Authorization defaults to deny: a nil ActorResolver rejects every request,
// and an actor without the matching Casbin action is refused before any service
// or store call. The coarse points collect.read / collect.run are the
// integrator's catalog concern (they are not registered in
// permissions.DefaultCatalog); this adapter only pins the six concrete
// (path, method) actions those points must expand to.
//
// Route-parameter naming: the collect run routes mount `collects/:id/runs`
// with the SAME wildcard name `:id` that the already-shipped collect CRUD
// (collects) and remote-browse (source) adapters use for `/admin/collects/:id`
// and `/admin/collects/:id/…`. Gin's radix tree only permits one wildcard name
// per path segment, so a divergent `:collectId` here would panic on integration
// mount. The v11 route name (`:collectId`, routes.tsv 288) is therefore
// normalized to `:id` for the shared `collects` segment; the `collect-runs/:runId`
// prefix is unique to this adapter and keeps `:runId`.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitRunsRouter exposes the route group for
// mounting and tests.
package runs

import (
	"context"
	"net/http"
	"regexp"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/run"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the collect-run permission points (v11
// routes.tsv 288–293). collect.read expands to the three GET actions;
// collect.run expands to the three POST actions. A role holding one of those
// points carries exactly these (path, method) policies; the super-admin
// Wildcard authorizes all of them via Set.Allows. The collect-scoped actions
// use `:id` (not v11's `:collectId`) to stay consistent with the collect CRUD
// and remote-browse adapters sharing the same `/admin/collects/:id` prefix.
var (
	collectActionListRuns  = permissions.Action{Path: "/admin/collects/:id/runs", Method: http.MethodGet}
	collectActionStartRun  = permissions.Action{Path: "/admin/collects/:id/runs", Method: http.MethodPost}
	collectActionResumable = permissions.Action{Path: "/admin/collect-runs/resumable", Method: http.MethodGet}
	collectActionShowRun   = permissions.Action{Path: "/admin/collect-runs/:runId", Method: http.MethodGet}
	collectActionCancelRun = permissions.Action{Path: "/admin/collect-runs/:runId/cancel", Method: http.MethodPost}
	collectActionResumeRun = permissions.Action{Path: "/admin/collect-runs/:runId/resume", Method: http.MethodPost}
)

// pageMax is v11 Pagination::PAGE_MAX (1e9). ListRuns rejects any page above
// it as validation_failed, which also keeps (page-1)*per_page from overflowing.
const pageMax = 1000000000

// perPageMax is v11 Pagination's per_page upper bound.
const perPageMax = 100

// timeLayout is the v11 datetime string used for collect_run.created_at /
// updated_at (PHP date('Y-m-d H:i:s')).
const timeLayout = "2006-01-02 15:04:05"

// ActorResolver resolves the current admin's permission set from the request.
// Production wiring supplies a JWT-claims + Casbin-backed implementation; tests
// supply a synthetic one. A nil set denies everything (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// Service is the minimal collect-run lifecycle slice the adapter needs for the
// four state-machine actions. A concrete *run.Service satisfies it (asserted
// below).
type Service interface {
	Start(ctx context.Context, collectID int64, raw run.StartParams, trigger run.Trigger) (*run.Run, error)
	Cancel(ctx context.Context, runID int64) (*run.Run, error)
	Resume(ctx context.Context, runID int64) (*run.Run, int, error)
	Resumable(ctx context.Context) ([]run.Item, error)
}

// Store is the read boundary for run history/detail. The lifecycle run.Service
// deliberately leaves list/detail to the integrator (run.go package doc), so
// the adapter reads those two read-only endpoints through this interface
// without touching the state machine. The integrator implements it against the
// collect_run table; tests use an in-memory store. A missing run is reported as
// run.ErrNotFound (mapped to 404 not_found).
type Store interface {
	List(ctx context.Context, collectID int64, page, perPage int) ([]run.Run, int, error)
	Detail(ctx context.Context, runID int64) (*run.Run, error)
}

// RunsApi is the HTTP adapter for the collect-run route family.
type RunsApi struct {
	svc   Service
	store Store
	actor ActorResolver
}

// NewRunsApi builds the adapter. svc, store and actor are required: a nil actor
// denies every request (default deny), and a nil svc/store is a programming
// error surfaced as 500 on first use.
func NewRunsApi(svc Service, store Store, actor ActorResolver) *RunsApi {
	return &RunsApi{svc: svc, store: store, actor: actor}
}

// InitRunsRouter mounts the collect-run route family (reference/raw/routes.tsv
// 288–293) onto the given router group. The caller owns the group prefix
// (/admin) and the JWT + permission middleware upstream.
func InitRunsRouter(group *gin.RouterGroup, api *RunsApi) {
	group.GET("collects/:id/runs", api.ListRuns)
	group.POST("collects/:id/runs", api.Start)
	group.GET("collect-runs/resumable", api.Resumable)
	group.GET("collect-runs/:runId", api.Detail)
	group.POST("collect-runs/:runId/cancel", api.Cancel)
	group.POST("collect-runs/:runId/resume", api.Resume)
}

// runView is the wire shape of a collect_run row (v11
// CollectRunService::format). status is the machine name (queued/running/done/
// failed/cancelled), last_error is masked (CredentialMask, issue #1368) and
// null when empty, and times are formatted as v11 datetime strings.
type runView struct {
	ID           int64      `json:"id"`
	CollectID    int64      `json:"collect_id"`
	Status       string     `json:"status"`
	Param        run.Params `json:"param"`
	CurrentPage  int        `json:"current_page"`
	TotalPages   int        `json:"total_pages"`
	SuccessCount int        `json:"success_count"`
	SkippedCount int        `json:"skipped_count"`
	FailedCount  int        `json:"failed_count"`
	LastError    *string    `json:"last_error"`
	CreatedAt    string     `json:"created_at"`
	UpdatedAt    string     `json:"updated_at"`
}

// resumableView is one resumable entry: the run detail plus collect_name (v11
// CollectRunService::resumable: format($row) + ['collect_name' => …]).
type resumableView struct {
	runView
	CollectName string `json:"collect_name"`
}

// ListRuns handles GET /admin/collects/:id/runs: the paginated run history for
// one collect, newest first. Coarse point: collect.read.
func (a *RunsApi) ListRuns(c *gin.Context) {
	if !a.authorized(c, collectActionListRuns) {
		return
	}
	collectID, ok := a.collectID(c)
	if !ok {
		return
	}
	page, perPage, ok := a.pageParams(c)
	if !ok {
		return
	}
	if a.store == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	items, total, err := a.store.List(c.Request.Context(), collectID, page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	views := make([]runView, 0, len(items))
	for i := range items {
		views = append(views, formatRun(&items[i]))
	}
	totalPages := 0
	if perPage > 0 {
		totalPages = (total + perPage - 1) / perPage
	}
	response.OkWithData(gin.H{
		"items": views,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       total,
			"total_pages": totalPages,
		},
	}, c)
}

// Start handles POST /admin/collects/:id/runs: start a run for the given
// collect (trigger=admin). Coarse point: collect.run. The body is
// {ac,h?,ids?,start_page?} (v11 normalizeStartParams); auto_bind and the
// per-run ingest overrides are accepted but ignored — they belong to the
// type-sync side effect and the ingest slice, both left to the integrator.
func (a *RunsApi) Start(c *gin.Context) {
	if !a.authorized(c, collectActionStartRun) {
		return
	}
	collectID, ok := a.collectID(c)
	if !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	var raw run.StartParams
	if err := c.ShouldBindJSON(&raw); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	r, err := a.svc.Start(c.Request.Context(), collectID, raw, run.TriggerAdmin)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(formatRun(r), c)
}

// Resumable handles GET /admin/collect-runs/resumable: the latest failed/
// cancelled run per collect (v11 resumable, issue #774). Coarse point:
// collect.read.
func (a *RunsApi) Resumable(c *gin.Context) {
	if !a.authorized(c, collectActionResumable) {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	items, err := a.svc.Resumable(c.Request.Context())
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	views := make([]resumableView, 0, len(items))
	for i := range items {
		views = append(views, resumableView{
			runView:     formatRun(&items[i].Run),
			CollectName: items[i].CollectName,
		})
	}
	response.OkWithData(gin.H{"items": views}, c)
}

// Detail handles GET /admin/collect-runs/:runId (masked last_error). Coarse
// point: collect.read.
func (a *RunsApi) Detail(c *gin.Context) {
	if !a.authorized(c, collectActionShowRun) {
		return
	}
	runID, ok := a.runID(c)
	if !ok {
		return
	}
	if a.store == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	r, err := a.store.Detail(c.Request.Context(), runID)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	// A nil run with a nil error violates the Store contract (missing rows are
	// run.ErrNotFound), but must not surface as a 200 empty object; treat it as
	// missing.
	if r == nil {
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
		return
	}
	response.OkWithData(formatRun(r), c)
}

// Cancel handles POST /admin/collect-runs/:runId/cancel. Coarse point:
// collect.run. A terminal run is 422 collect_run_not_cancellable.
func (a *RunsApi) Cancel(c *gin.Context) {
	if !a.authorized(c, collectActionCancelRun) {
		return
	}
	runID, ok := a.runID(c)
	if !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	r, err := a.svc.Cancel(c.Request.Context(), runID)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(formatRun(r), c)
}

// Resume handles POST /admin/collect-runs/:runId/resume. Coarse point:
// collect.run. A queued/running/done run is 422 collect_run_not_resumable. The
// next-page value returned by the service is the queue dispatcher's concern and
// is not part of the response (v11 returns only the run detail).
func (a *RunsApi) Resume(c *gin.Context) {
	if !a.authorized(c, collectActionResumeRun) {
		return
	}
	runID, ok := a.runID(c)
	if !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	r, _, err := a.svc.Resume(c.Request.Context(), runID)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(formatRun(r), c)
}

// authorized resolves the actor's permission set and applies the coarse
// permission-point check. It runs before any service/store call, so a denied
// request never reaches the store (权限拒绝不查库). It returns false after
// writing the failure response.
func (a *RunsApi) authorized(c *gin.Context, action permissions.Action) bool {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return false
	}
	_, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return false
	}
	if set == nil || !set.Allows(action) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return false
	}
	return true
}

// collectID parses and validates the :id path parameter of the collect-scoped
// run routes. v11 pins the route to `\d+` and start() then findOrFail()s the
// collect row, so a non-numeric or non-positive id is 404 not_found (never
// 422), exactly like server/api/v1/collect/source findRaw.
func (a *RunsApi) collectID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
		return 0, false
	}
	return n, true
}

// runID parses and validates the :runId path parameter. v11 pins the route to
// `\d+` and the service then findOrFail()s the run row, so a non-numeric or
// non-positive id is 404 not_found (never 422).
func (a *RunsApi) runID(c *gin.Context) (int64, bool) {
	raw := c.Param("runId")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
		return 0, false
	}
	return n, true
}

// pageParams parses the optional page/per_page query params (defaults 1/20),
// mirroring v11 Pagination: page in [1, pageMax], per_page in [1,100]; anything
// else is validation_failed.
func (a *RunsApi) pageParams(c *gin.Context) (int, int, bool) {
	page, perPage := 1, 20
	if v := c.Query("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > pageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, 0, false
		}
		page = n
	}
	if v := c.Query("per_page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > perPageMax {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, 0, false
		}
		perPage = n
	}
	return page, perPage, true
}

// writeServiceError maps the run sentinel errors to v11 machine codes and HTTP
// statuses. The message is a fixed generic string — the underlying error text
// is never echoed, so no internal detail leaks into the response or logs.
func (a *RunsApi) writeServiceError(c *gin.Context, err error) {
	switch run.Code(err) {
	case run.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	case run.CodeNotFound:
		a.writeError(c, http.StatusNotFound, "not_found", "资源不存在")
	case run.CodeAlreadyActive:
		a.writeError(c, http.StatusUnprocessableEntity, "collect_run_already_active", "采集运行已在进行中")
	case run.CodeNotCancellable:
		a.writeError(c, http.StatusUnprocessableEntity, "collect_run_not_cancellable", "当前状态不可取消")
	case run.CodeNotResumable:
		a.writeError(c, http.StatusUnprocessableEntity, "collect_run_not_resumable", "当前状态不可续采")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate.
func (a *RunsApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// formatRun projects a lifecycle Run into the v11 wire view (status name,
// masked last_error, datetime strings).
func formatRun(r *run.Run) runView {
	if r == nil {
		return runView{}
	}
	return runView{
		ID:           r.ID,
		CollectID:    r.CollectID,
		Status:       r.Status.String(),
		Param:        r.Param,
		CurrentPage:  r.CurrentPage,
		TotalPages:   r.TotalPages,
		SuccessCount: r.SuccessCount,
		SkippedCount: r.SkippedCount,
		FailedCount:  r.FailedCount,
		LastError:    maskLastError(r.LastError),
		CreatedAt:    r.CreatedAt.Format(timeLayout),
		UpdatedAt:    r.UpdatedAt.Format(timeLayout),
	}
}

// maskLastError mirrors v11 format(): null when empty, else CredentialMask on
// the stored message (issue #1368 — old rows may carry plaintext appkey).
func maskLastError(s string) *string {
	if s == "" {
		return nil
	}
	masked := maskCredentials(s)
	return &masked
}

// The two CredentialMask::mask regexes, ported byte-for-byte from
// server/service/collect/source/safehttp.go (which keeps them unexported). This
// package may only write within api/v1/collect/runs/, so the two patterns are
// duplicated here rather than shared via an exported helper; a later refactor
// should hoist them into a shared package to avoid drift.
// Go's RE2 has no lookbehind, so the userinfo `://` is captured and re-emitted.
var (
	userinfoRe    = regexp.MustCompile(`://[^/@?#\s]*@`)
	secretParamRe = regexp.MustCompile(`(?i)([?&])([^=&#\s]*(?:key|secret|token|pass|pwd|sign|auth)[^=&#\s]*)=[^&#\s]*`)
)

// maskCredentials masks `scheme://user:pass@` userinfo and secret-query values
// (parameter names containing key/secret/token/pass/pwd/sign/auth) in a
// diagnostic string, matching v11 CredentialMask::mask.
func maskCredentials(text string) string {
	text = userinfoRe.ReplaceAllString(text, "://***@")
	return secretParamRe.ReplaceAllString(text, "${1}${2}=***")
}

// compile-time contract check: the concrete lifecycle service satisfies the
// adapter's Service slice.
var _ Service = (*run.Service)(nil)
