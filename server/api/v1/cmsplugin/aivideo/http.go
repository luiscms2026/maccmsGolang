// Package aivideo is the HTTP adapter for the D07 built-in plugin `aivideo`
// (AI 短视频) backend task console and the public cron endpoint (v11
// app/admin/controller/PluginAivideo.php and app/api/controller/PluginAivideo.php,
// reference/raw/routes.tsv 572-582 and 800).
//
// It wraps the already-implemented service/cmsplugin/aivideo AdminService
// (N074) onto the 12 v11 routes, without re-implementing any business rule:
// quota, plugin-enabled gating, cron token comparison and advance idempotency
// all stay in the service — this adapter only parses/validates the wire inputs,
// enforces the v11 permission points, and maps the service's machine codes to
// HTTP statuses.
//
//	GET    /admin/plugins/aivideo/vods            Vods     (aivideo.read)   — 选影片（按 id 或名称搜索）
//	POST   /admin/plugins/aivideo/preview         Preview  (aivideo.create) — 脚本预览（不落库）
//	GET    /admin/plugins/aivideo/tasks           Tasks    (aivideo.read)   — 任务列表
//	POST   /admin/plugins/aivideo/tasks           Store    (aivideo.create) — 新建任务并提交给 MoneyPrinterTurbo
//	POST   /admin/plugins/aivideo/tasks/:id/retry Retry    (aivideo.create) — 重试任务
//	DELETE /admin/plugins/aivideo/tasks/:id       Destroy  (aivideo.delete) — 删除任务
//	POST   /admin/plugins/aivideo/cleanup         Cleanup  (aivideo.delete) — 清理历史任务
//	POST   /admin/plugins/aivideo/advance         Advance  (aivideo.create) — 推进一次任务
//	POST   /admin/plugins/aivideo/ping            Ping     (aivideo.test)   — 测试连接
//	GET    /admin/plugins/aivideo/status          Status   (aivideo.read)   — 影片编辑页入口状态
//	GET    /admin/plugins/aivideo/cron-url        CronURL  (aivideo.create) — 计划任务地址
//	GET    /api/plugins/aivideo/cron              Cron     (public)         — 计划任务地址（推进一次）
//
// Permission points (reference/raw/routes.tsv 572-582, app/admin/route/
// route.php): aivideo.read (vods/tasks/status), aivideo.create
// (preview/store/retry/advance/cron-url), aivideo.delete (destroy/cleanup),
// aivideo.test (ping). They are enforced BEFORE any service call, mirroring
// v11 AdminPermission: a nil Authorizer denies everything (403 forbidden), and
// an authorizer without the point denies (403 forbidden) with no side effect.
//
// Envelope (raw/gva.md 信封口径): the admin endpoints use the admin-side GVA
// envelope (code/data/msg via response.OkWithData / writeError), while the
// public cron keeps the frontend v11-native status/error/message/trace_id
// envelope. The two are never mixed.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitAdminRouter and InitCronRouter expose the
// route groups for mounting and tests.
package aivideo

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	svcaivideo "github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/aivideo"
	"github.com/gin-gonic/gin"
)

// Permission points used by the aivideo routes (v11 routes.tsv 572-582).
// Distinct from the mpt/adminloginbg plugin.read/plugin.update points: v11
// grants aivideo its own four points so that read/create/delete/test can be
// assigned separately.
const (
	ActionRead   = "read"
	ActionCreate = "create"
	ActionDelete = "delete"
	ActionTest   = "test"

	PointRead     = "aivideo.read"
	PointCreate   = "aivideo.create"
	PointDelete   = "aivideo.delete"
	PointTest     = "aivideo.test"
	wildcardPoint = "*"
)

// Authorizer is the minimal authorization boundary the admin endpoints need.
// It reports whether the current request may perform action
// ("read"/"create"/"delete"/"test"). A nil Authorizer denies everything
// (default deny).
type Authorizer interface {
	Authorize(c *gin.Context, action string) bool
}

// PointAuthorizer implements the v11 permission-point semantics for the
// aivideo routes. "*" grants every action; each other action requires its own
// point. It is the dependency-free authorizer used by tests and by wiring that
// has already resolved the current admin's point list.
type PointAuthorizer struct {
	points map[string]struct{}
}

// NewPointAuthorizer builds a PointAuthorizer from the given permission points.
// Empty strings are ignored; the "*" wildcard authorizes every action.
func NewPointAuthorizer(points ...string) *PointAuthorizer {
	p := &PointAuthorizer{points: make(map[string]struct{}, len(points))}
	for _, pt := range points {
		if pt == "" {
			continue
		}
		p.points[pt] = struct{}{}
	}
	return p
}

// Authorize implements Authorizer.
func (p *PointAuthorizer) Authorize(_ *gin.Context, action string) bool {
	if p == nil {
		return false
	}
	if _, ok := p.points[wildcardPoint]; ok {
		return true
	}
	switch action {
	case ActionRead:
		_, ok := p.points[PointRead]
		return ok
	case ActionCreate:
		_, ok := p.points[PointCreate]
		return ok
	case ActionDelete:
		_, ok := p.points[PointDelete]
		return ok
	case ActionTest:
		_, ok := p.points[PointTest]
		return ok
	default:
		return false
	}
}

// AdminResolver resolves the authenticated admin id for the rate-limit subject
// (`a:<adminID>`) and the task `admin_id` column. It mirrors v11
// AdminAuthService::resolveRequestAdmin; the AdminAuth middleware runs upstream
// of these routes. A nil resolver, or an unresolved request, yields adminID 0
// exactly like v11 PluginAivideo::adminId().
type AdminResolver interface {
	ResolveAdmin(c *gin.Context) (adminID int64, ok bool)
}

// Api is the HTTP adapter for the aivideo route family.
type Api struct {
	svc    *svcaivideo.AdminService
	auth   Authorizer
	admins AdminResolver
}

// NewApi builds the adapter over the already-wired AdminService. auth may be
// nil to force default deny (403) on the admin routes; admins may be nil to
// resolve adminID 0 (v11 same). A nil service is a programming error and
// panics immediately — the endpoints are never usable without it.
func NewApi(svc *svcaivideo.AdminService, auth Authorizer, admins AdminResolver) *Api {
	if svc == nil {
		panic("aivideo: nil admin service")
	}
	return &Api{svc: svc, auth: auth, admins: admins}
}

// InitAdminRouter mounts the /admin/plugins/aivideo route family
// (reference/raw/routes.tsv 572-582) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream.
func InitAdminRouter(group *gin.RouterGroup, api *Api) {
	group.GET("plugins/aivideo/vods", api.Vods)
	group.POST("plugins/aivideo/preview", api.Preview)
	group.GET("plugins/aivideo/tasks", api.Tasks)
	group.POST("plugins/aivideo/tasks", api.Store)
	group.POST("plugins/aivideo/tasks/:id/retry", api.Retry)
	group.DELETE("plugins/aivideo/tasks/:id", api.Destroy)
	group.POST("plugins/aivideo/cleanup", api.Cleanup)
	group.POST("plugins/aivideo/advance", api.Advance)
	group.POST("plugins/aivideo/ping", api.Ping)
	group.GET("plugins/aivideo/status", api.Status)
	group.GET("plugins/aivideo/cron-url", api.CronURL)
}

// InitCronRouter mounts GET /api/plugins/aivideo/cron (reference/raw/
// routes.tsv 800) onto the given router group. The caller owns the group
// prefix (/api); this endpoint is public (no auth middleware) and is gated by
// the cron token + IP rate limit inside the service.
func InitCronRouter(group *gin.RouterGroup, api *Api) {
	group.GET("plugins/aivideo/cron", api.Cron)
}

// maxBodyBytes bounds the JSON request body read by the handlers. The real
// payloads are a handful of small scalar fields, so anything near this bound is
// already garbage; the limit exists so a client cannot force an unbounded read.
const maxBodyBytes = 1 << 20 // 1 MiB

// allowed applies the coarse permission-point check for an admin action,
// defaulting to deny when no authorizer is wired.
func (a *Api) allowed(c *gin.Context, action string) bool {
	if a.auth == nil {
		return false
	}
	return a.auth.Authorize(c, action)
}

// adminID resolves the current admin id (0 when unresolved, v11 adminId()).
func (a *Api) adminID(c *gin.Context) int64 {
	if a.admins == nil {
		return 0
	}
	id, ok := a.admins.ResolveAdmin(c)
	if !ok {
		return 0
	}
	return id
}

// ---- admin handlers ----

// Vods handles GET /admin/plugins/aivideo/vods. Coarse point: aivideo.read.
// Query keys are whitelisted to `wd` (unknown key 422); `wd` must be a
// non-empty string of at most 100 runes (422 otherwise), mirroring v11
// PluginAivideo::vods.
func (a *Api) Vods(c *gin.Context) {
	if !a.allowed(c, ActionRead) {
		a.writeError(c, http.StatusForbidden, "forbidden", adminMsgFor("forbidden"))
		return
	}
	if !a.queryKeysAllowed(c, map[string]bool{"wd": true}) {
		a.writeValidation(c)
		return
	}
	wd := c.Query("wd")
	if strings.TrimSpace(wd) == "" || utf8.RuneCountInString(wd) > 100 {
		a.writeValidation(c)
		return
	}
	hits, err := a.svc.Vods(c.Request.Context(), a.adminID(c), wd)
	if err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(gin.H{"items": vodHitViews(hits)}, c)
}

// Preview handles POST /admin/plugins/aivideo/preview. Coarse point:
// aivideo.create. The body whitelist is exactly `vod_id` (unknown key 422),
// a strictly positive integer (422 otherwise); the preview is built by the
// service and never persisted.
func (a *Api) Preview(c *gin.Context) {
	if !a.allowed(c, ActionCreate) {
		a.writeError(c, http.StatusForbidden, "forbidden", adminMsgFor("forbidden"))
		return
	}
	raw, ok := a.decodeObject(c)
	if !ok {
		a.writeValidation(c)
		return
	}
	if !a.onlyKeys(c, raw, map[string]bool{"vod_id": true}) {
		return
	}
	vodID, ok := positiveBodyInt(raw["vod_id"])
	if !ok {
		a.writeValidation(c)
		return
	}
	res, err := a.svc.Preview(c.Request.Context(), a.adminID(c), vodID)
	if err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(res, c)
}

// Tasks handles GET /admin/plugins/aivideo/tasks. Coarse point: aivideo.read.
// Query keys are whitelisted to page/task_id/vod_id (unknown key 422); each
// present value must be a strictly positive integer (422 otherwise), mirroring
// v11 PluginAivideo::tasks. task_id takes precedence over vod_id in the
// service's filter.
func (a *Api) Tasks(c *gin.Context) {
	if !a.allowed(c, ActionRead) {
		a.writeError(c, http.StatusForbidden, "forbidden", adminMsgFor("forbidden"))
		return
	}
	page, taskID, vodID, ok := a.tasksQuery(c)
	if !ok {
		return
	}
	list, err := a.svc.List(c.Request.Context(), a.adminID(c), page, taskID, vodID)
	if err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(list, c)
}

// Store handles POST /admin/plugins/aivideo/tasks. Coarse point:
// aivideo.create. The body whitelist is exactly vod_id/subject/script/terms
// (unknown key 422): vod_id required positive int; subject string <= 1000
// runes; script string <= 5000 runes; terms a string <= 2000 runes or a list
// of <= 50 strings each <= 200 runes (422 otherwise). The service submits the
// task to MoneyPrinterTurbo and returns the new task id.
func (a *Api) Store(c *gin.Context) {
	if !a.allowed(c, ActionCreate) {
		a.writeError(c, http.StatusForbidden, "forbidden", adminMsgFor("forbidden"))
		return
	}
	raw, ok := a.decodeObject(c)
	if !ok {
		a.writeValidation(c)
		return
	}
	if !a.onlyKeys(c, raw, map[string]bool{"vod_id": true, "subject": true, "script": true, "terms": true}) {
		return
	}
	vodID, ok := positiveBodyInt(raw["vod_id"])
	if !ok {
		a.writeValidation(c)
		return
	}
	subject, ok := boundedStringField(raw["subject"], 1000)
	if !ok {
		a.writeValidation(c)
		return
	}
	script, ok := boundedStringField(raw["script"], 5000)
	if !ok {
		a.writeValidation(c)
		return
	}
	terms, ok := parseTerms(raw["terms"])
	if !ok {
		a.writeValidation(c)
		return
	}
	id, err := a.svc.Submit(c.Request.Context(), a.adminID(c), vodID, subject, script, terms)
	if err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(gin.H{"task_id": id}, c)
}

// Retry handles POST /admin/plugins/aivideo/tasks/:id/retry. Coarse point:
// aivideo.create. The task id is a strictly positive path integer (422
// otherwise).
func (a *Api) Retry(c *gin.Context) {
	if !a.allowed(c, ActionCreate) {
		a.writeError(c, http.StatusForbidden, "forbidden", adminMsgFor("forbidden"))
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	taskID, err := a.svc.Retry(c.Request.Context(), a.adminID(c), id)
	if err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(gin.H{"task_id": taskID}, c)
}

// Destroy handles DELETE /admin/plugins/aivideo/tasks/:id. Coarse point:
// aivideo.delete.
func (a *Api) Destroy(c *gin.Context) {
	if !a.allowed(c, ActionDelete) {
		a.writeError(c, http.StatusForbidden, "forbidden", adminMsgFor("forbidden"))
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}
	if err := a.svc.Remove(c.Request.Context(), a.adminID(c), id); err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(gin.H{"message": ""}, c)
}

// Cleanup handles POST /admin/plugins/aivideo/cleanup. Coarse point:
// aivideo.delete. The body whitelist is exactly `days` (unknown key 422), an
// integer or an integer string of at most 6 digits, defaulting to 30; the
// service clamps to 1..365 and caps at 500 rows per call.
func (a *Api) Cleanup(c *gin.Context) {
	if !a.allowed(c, ActionDelete) {
		a.writeError(c, http.StatusForbidden, "forbidden", adminMsgFor("forbidden"))
		return
	}
	raw, ok := a.decodeObject(c)
	if !ok {
		a.writeValidation(c)
		return
	}
	if !a.onlyKeys(c, raw, map[string]bool{"days": true}) {
		return
	}
	days, ok := parseDays(raw["days"])
	if !ok {
		a.writeValidation(c)
		return
	}
	removed, err := a.svc.Cleanup(c.Request.Context(), a.adminID(c), days)
	if err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(gin.H{"removed": removed, "message": fmt.Sprintf("已清理 %d 条记录", removed)}, c)
}

// Advance handles POST /admin/plugins/aivideo/advance. Coarse point:
// aivideo.create. The service returns the round counts {checked, deferred,
// done, failed, pending, busy}.
func (a *Api) Advance(c *gin.Context) {
	if !a.allowed(c, ActionCreate) {
		a.writeError(c, http.StatusForbidden, "forbidden", adminMsgFor("forbidden"))
		return
	}
	counts, err := a.svc.Advance(c.Request.Context(), a.adminID(c))
	if err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(advanceView(counts), c)
}

// Ping handles POST /admin/plugins/aivideo/ping. Coarse point: aivideo.test.
func (a *Api) Ping(c *gin.Context) {
	if !a.allowed(c, ActionTest) {
		a.writeError(c, http.StatusForbidden, "forbidden", adminMsgFor("forbidden"))
		return
	}
	if err := a.svc.Ping(c.Request.Context(), a.adminID(c)); err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(gin.H{"message": "服务连通正常"}, c)
}

// Status handles GET /admin/plugins/aivideo/status. Coarse point:
// aivideo.read. Returns {enabled, configured} for the edit-page entry.
func (a *Api) Status(c *gin.Context) {
	if !a.allowed(c, ActionRead) {
		a.writeError(c, http.StatusForbidden, "forbidden", adminMsgFor("forbidden"))
		return
	}
	res, err := a.svc.Status(c.Request.Context())
	if err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(res, c)
}

// CronURL handles GET /admin/plugins/aivideo/cron-url. Coarse point:
// aivideo.create. Returns {token, path}; path is empty when no cron_token is
// configured.
func (a *Api) CronURL(c *gin.Context) {
	if !a.allowed(c, ActionCreate) {
		a.writeError(c, http.StatusForbidden, "forbidden", adminMsgFor("forbidden"))
		return
	}
	res, err := a.svc.CronURL(c.Request.Context())
	if err != nil {
		a.writeAdminError(c, err)
		return
	}
	response.OkWithData(res, c)
}

// ---- public handler ----

// Cron handles GET /api/plugins/aivideo/cron. It reads the token from the
// `x-mpt-token` header (preferred) or the `token` query parameter, and the
// optional `limit` query (an integer, invalid → 0), then delegates to the
// service: plugin disabled → 404 not_found, quota exceeded → 429, token
// empty/short/mismatch → 403, otherwise advance once → success. The client IP
// is the rate-limit subject (ip:<ip>).
func (a *Api) Cron(c *gin.Context) {
	token := c.GetHeader("x-mpt-token")
	if token == "" {
		token = c.Query("token")
	}
	limit := 0
	if v, present := c.GetQuery("limit"); present {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}
	counts, err := a.svc.Cron(c.Request.Context(), c.ClientIP(), token, limit)
	if err != nil {
		a.writeCronError(c, err)
		return
	}
	a.writeOK(c, advanceView(counts))
}

// ---- wire views ----

// vodHitView is the wire shape of one vod picker hit (v11 searchVods):
// {id, name, year, class}. The service's VodHit has no JSON tags, so the
// adapter maps it to the v11 field names explicitly.
type vodHitView struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Year  int32  `json:"year"`
	Class string `json:"class"`
}

func vodHitViews(hits []svcaivideo.VodHit) []vodHitView {
	out := make([]vodHitView, 0, len(hits))
	for _, h := range hits {
		out = append(out, vodHitView{ID: h.ID, Name: h.Name, Year: h.Year, Class: h.Class})
	}
	return out
}

// advanceCountsView is the wire shape of one advance round (v11 advance()):
// {checked, deferred, done, failed, pending, busy}. The service's
// AdvanceCounts has no JSON tags, so the adapter maps it explicitly.
type advanceCountsView struct {
	Checked  int `json:"checked"`
	Deferred int `json:"deferred"`
	Done     int `json:"done"`
	Failed   int `json:"failed"`
	Pending  int `json:"pending"`
	Busy     int `json:"busy"`
}

func advanceView(c svcaivideo.AdvanceCounts) advanceCountsView {
	return advanceCountsView{
		Checked:  c.Checked,
		Deferred: c.Deferred,
		Done:     c.Done,
		Failed:   c.Failed,
		Pending:  c.Pending,
		Busy:     c.Busy,
	}
}

// ---- body / query parsing ----

var termsSplitRe = regexp.MustCompile("[,，\n]+")

// decodeObject decodes a single JSON object body with numbers preserved as
// json.Number and a trailing second-document check. ok=false means the body was
// not a single JSON object (caller emits 422).
func (a *Api) decodeObject(c *gin.Context) (map[string]any, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	dec := json.NewDecoder(c.Request.Body)
	dec.UseNumber()
	var raw map[string]any
	if err := dec.Decode(&raw); err != nil {
		return nil, false
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, false
	}
	return raw, true
}

// onlyKeys rejects unknown body keys (v11 array_diff_key collapse to 422).
// ok=false means the caller has already emitted 422.
func (a *Api) onlyKeys(c *gin.Context, raw map[string]any, allowed map[string]bool) bool {
	for k := range raw {
		if !allowed[k] {
			a.writeValidation(c)
			return false
		}
	}
	return true
}

// queryKeysAllowed reports whether every present query key is in the allowed
// set (v11 array_diff_key collapse to 422).
func (a *Api) queryKeysAllowed(c *gin.Context, allowed map[string]bool) bool {
	for k := range c.Request.URL.Query() {
		if !allowed[k] {
			return false
		}
	}
	return true
}

// positiveBodyInt accepts a JSON integer or a strict positive digit string
// (v11 positiveInt: FILTER_VALIDATE_INT then >= 1). Rejects floats, bools,
// null, arrays and objects.
func positiveBodyInt(v any) (int64, bool) {
	switch t := v.(type) {
	case json.Number:
		n, err := t.Int64()
		return n, err == nil && n >= 1
	case string:
		n, err := strconv.ParseInt(t, 10, 64)
		return n, err == nil && n >= 1
	default:
		return 0, false
	}
}

// boundedStringField returns the string value of v when it is a string of at
// most max runes, and (0..max] whether v is absent (treated as ""). Any
// non-string value is rejected (v11 store() requires string subject/script).
func boundedStringField(v any, max int) (string, bool) {
	if v == nil {
		return "", true
	}
	s, ok := v.(string)
	if !ok {
		return "", false
	}
	if utf8.RuneCountInString(s) > max {
		return "", false
	}
	return s, true
}

// parseTerms validates and converts the wire `terms` field into the []string
// the service accepts (v11 store(): a string of <= 2000 runes split on
// comma/fullwidth-comma/newline, or a list of <= 50 strings each <= 200
// runes). An absent field yields nil. A non-string/non-list, an oversized
// string, a non-list array or an oversized/invalid element is rejected.
func parseTerms(v any) ([]string, bool) {
	if v == nil {
		return nil, true
	}
	switch t := v.(type) {
	case string:
		if utf8.RuneCountInString(t) > 2000 {
			return nil, false
		}
		return splitTerms(t), true
	case []any:
		if len(t) > 50 {
			return nil, false
		}
		out := make([]string, 0, len(t))
		for _, item := range t {
			s, ok := item.(string)
			if !ok || utf8.RuneCountInString(s) > 200 {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	default:
		return nil, false
	}
}

// splitTerms mirrors v11 create()'s preg_split('/[,，\n]+/u', ...): runs of
// comma / fullwidth-comma / newline are separators; empty parts are dropped.
func splitTerms(s string) []string {
	parts := termsSplitRe.Split(s, -1)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// parseDays validates the cleanup `days` field (v11 cleanup(): an int or an
// integer string of at most 6 digits). Absent → default 30.
func parseDays(v any) (int, bool) {
	if v == nil {
		return 30, true
	}
	switch t := v.(type) {
	case json.Number:
		n, err := t.Int64()
		if err != nil {
			return 0, false
		}
		return int(n), true
	case string:
		if !dayStringRe.MatchString(t) {
			return 0, false
		}
		n, err := strconv.Atoi(t)
		return n, err == nil
	default:
		return 0, false
	}
}

var dayStringRe = regexp.MustCompile(`^-?\d{1,6}$`)

// tasksQuery parses the whitelisted tasks-list query keys (v11
// PluginAivideo::tasks): page/task_id/vod_id, each strictly positive when
// present; defaults 1/0/0. Unknown keys or non-positive values return ok=false
// (the caller has already emitted 422).
func (a *Api) tasksQuery(c *gin.Context) (page, taskID, vodID int, ok bool) {
	if !a.queryKeysAllowed(c, map[string]bool{"page": true, "task_id": true, "vod_id": true}) {
		a.writeValidation(c)
		return 0, 0, 0, false
	}
	page = 1
	var err error
	if page, err = a.positiveIntQuery(c, "page", 1); err != nil {
		a.writeValidation(c)
		return 0, 0, 0, false
	}
	if taskID, err = a.positiveIntQuery(c, "task_id", 0); err != nil {
		a.writeValidation(c)
		return 0, 0, 0, false
	}
	if vodID, err = a.positiveIntQuery(c, "vod_id", 0); err != nil {
		a.writeValidation(c)
		return 0, 0, 0, false
	}
	return page, taskID, vodID, true
}

// positiveIntQuery returns the query value for key when present and > 0, or
// the default when absent; an error means present but not a strictly positive
// integer.
func (a *Api) positiveIntQuery(c *gin.Context, key string, def int) (int, error) {
	raw, present := c.GetQuery(key)
	if !present {
		return def, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return 0, errors.New("aivideo: invalid positive int query")
	}
	return int(n), nil
}

// pathID parses and validates the :id path parameter (strictly positive
// integer), mapping a malformed value to 422 validation_failed.
func (a *Api) pathID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		a.writeValidation(c)
		return 0, false
	}
	return n, true
}

// ---- envelopes ----

// adminCode returns the v11 machine code of a service error. The service's
// Code maps forbidden/not_found/plugin_not_installed/plugin_not_enabled/
// aivideo_failed/too_many_requests/dependency_unavailable; the task-running and
// task-not-found sentinels are v10 code=0 business failures that v11 unwrap()
// turns into aivideo_failed (422), so the adapter folds them into that code.
func adminCode(err error) string {
	if code := svcaivideo.Code(err); code != "" {
		return code
	}
	if errors.Is(err, svcaivideo.ErrTaskRunning) || errors.Is(err, svcaivideo.ErrTaskNotFound) {
		return svcaivideo.CodeFailed
	}
	return ""
}

// httpStatusFor maps a v11 machine code to its HTTP status (v11 ErrorCode.php
// state mapping): forbidden 403, not_found 404, too_many_requests 429,
// dependency_unavailable 503, the rest (plugin_not_installed/plugin_not_enabled/
// aivideo_failed) 422.
func httpStatusFor(code string) int {
	switch code {
	case svcaivideo.CodeForbidden:
		return http.StatusForbidden
	case svcaivideo.CodeNotFound:
		return http.StatusNotFound
	case svcaivideo.CodeTooManyRequests:
		return http.StatusTooManyRequests
	case svcaivideo.CodeDependencyUnavailable:
		return http.StatusServiceUnavailable
	case svcaivideo.CodeNotInstalled, svcaivideo.CodeNotEnabled, svcaivideo.CodeFailed:
		return http.StatusUnprocessableEntity
	default:
		return http.StatusInternalServerError
	}
}

// writeAdminError maps the service machine codes to HTTP statuses and emits the
// GVA code/data/msg envelope. A Retry-After header is set on 429/503, mirroring
// v11 AivideoRateLimiter.
func (a *Api) writeAdminError(c *gin.Context, err error) {
	code := adminCode(err)
	status := httpStatusFor(code)
	setRetryAfter(c, status)
	a.writeError(c, status, codeOrInternal(code), adminMsgFor(codeOrInternal(code)))
}

// writeCronError maps the service machine codes to HTTP statuses and emits the
// frontend status/error/message/trace_id envelope for the public cron endpoint.
func (a *Api) writeCronError(c *gin.Context, err error) {
	code := adminCode(err)
	status := httpStatusFor(code)
	setRetryAfter(c, status)
	a.writeStatusError(c, status, codeOrInternal(code))
}

func codeOrInternal(code string) string {
	if code == "" {
		return "internal_error"
	}
	return code
}

// setRetryAfter sets the Retry-After header on rate-limit (429) and dependency
// (503) responses. The service's limiter does not expose the remaining window,
// so a conservative bound is used (v11 uses the window remainder, >= 1s, for
// 429, and 3s for dependency_unavailable).
func setRetryAfter(c *gin.Context, status int) {
	switch status {
	case http.StatusTooManyRequests:
		c.Header("Retry-After", "60")
	case http.StatusServiceUnavailable:
		c.Header("Retry-After", "3")
	}
}

// writeValidation emits the 422 validation_failed GVA envelope.
func (a *Api) writeValidation(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", adminMsgFor("validation_failed"))
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors cmsadmin.ConfigApi).
func (a *Api) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// traceIDPattern matches a valid trace id: exactly 32 lowercase hex chars,
// mirroring v11 TraceId::PATTERN /\A[0-9a-f]{32}\z/.
var traceIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// traceID returns the request trace id: a valid X-Trace-Id request header is
// reused, otherwise a fresh 32-hex id (16 random bytes) is generated.
func traceID(c *gin.Context) string {
	if v := c.GetHeader("X-Trace-Id"); traceIDPattern.MatchString(v) {
		return v
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// writeOK emits the frontend success envelope
// {"status":"ok","data":…,"trace_id":"…"} with the X-Trace-Id response header.
func (a *Api) writeOK(c *gin.Context, data any) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.JSON(http.StatusOK, gin.H{
		"status":   "ok",
		"data":     data,
		"trace_id": tid,
	})
}

// writeStatusError emits the frontend failure envelope
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"} with a
// correct HTTP status and the X-Trace-Id response header. The message is fixed
// and generic — the underlying error text is never echoed, so no internal
// detail can leak.
func (a *Api) writeStatusError(c *gin.Context, httpStatus int, code string) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.AbortWithStatusJSON(httpStatus, gin.H{
		"status":   "error",
		"error":    code,
		"message":  statusMsgFor(code),
		"trace_id": tid,
	})
}

// adminMsgFor returns the zh-Hans admin-envelope message for a machine code.
func adminMsgFor(code string) string {
	switch code {
	case "forbidden":
		return "权限不足"
	case "not_found":
		return "请求的资源不存在"
	case "plugin_not_installed":
		return "插件未安装"
	case "plugin_not_enabled":
		return "插件未启用"
	case "aivideo_failed":
		return "任务操作失败"
	case "too_many_requests":
		return "请求过于频繁，请稍后再试"
	case "dependency_unavailable":
		return "依赖服务不可用，请稍后再试"
	case "validation_failed":
		return "参数校验失败"
	default:
		return "内部错误"
	}
}

// statusMsgFor returns the zh-Hans frontend-envelope message for a machine
// code, matching v11 app/lang/zh-Hans.php error.* entries. The full i18n layer
// is out of scope for this slice.
func statusMsgFor(code string) string {
	switch code {
	case "forbidden":
		return "无权限访问"
	case "not_found":
		return "请求的资源不存在"
	case "plugin_not_installed":
		return "插件未安装"
	case "plugin_not_enabled":
		return "插件未启用"
	case "aivideo_failed":
		return "任务操作失败"
	case "too_many_requests":
		return "请求过于频繁，请稍后再试"
	case "dependency_unavailable":
		return "依赖服务不可用，请稍后再试"
	case "validation_failed":
		return "参数校验失败"
	default:
		return "服务器内部错误，请稍后再试"
	}
}
