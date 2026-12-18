// Package meili is the HTTP adapter for the D04 admin Meili backend-ops slice:
//
//	GET    /admin/meili/status           meili.read   — connectivity + index
//	    status self-check (200 even when Meili is unreachable; the failure is
//	    in-band health.ok=false).
//	POST   /admin/meili/reindex          meili.manage — full reindex under the
//	    cross-process MeiliOperationLock (batch_size optional, 1..5000).
//	GET    /admin/meili/selfcheck        meili.read   — read-only one-click
//	    self-check (wd sample word, truncated to 100 runes).
//	POST   /admin/meili/setup            meili.manage — bootstrap index +
//	    settings (no delete/clear/ingest).
//	POST   /admin/meili/clear            meili.manage — clear the active index
//	    under the lock.
//	GET    /admin/meili/orphan-indexes   meili.read   — list orphan indices in
//	    the site's own naming family.
//	DELETE /admin/meili/orphan-indexes   meili.manage — delete the given orphan
//	    uids (re-validated as still-orphan before delete).
//
// It wires the already-delivered service/search/meiliadmin slice
// (Service.Status/Selfcheck/Setup/Reindex/Clear/ListOrphanIndexes/
// DeleteOrphanIndexes) to gin, mirroring v11 app/admin/controller/Meili.php
// which only does "校验形状 → 调用 MeiliAdminService → 出参". Each handler
// resolves the actor, enforces its permission point BEFORE any service call,
// validates the request shape and maps the service result onto the v11 DTO.
//
// The response envelope is the admin-side GVA envelope (code/data/msg, matching
// api/v1/search/admin and api/v1/ops/audit); the v11 frontend-native
// status/error/message/trace_id envelope is applied by the integration wiring,
// not here. Route registration and the meili.read / meili.manage permission
// points are left to the integrator; InitMeiliRouter exposes the route group
// for mounting and tests.
//
// Error mapping (reference/raw/errors.tsv 71-72, trace.tsv V21615/V21730):
// meili_operation_in_progress → 409, meili_unreachable → 503 (fixed localised
// message, the configured host/port is only ever logged, never echoed),
// validation_failed → 422, not_found → 404. A component is not the whole site:
// the concrete meiliadmin.Service (with its real HTTP client, Valkey lock store
// and seven content-table row source) and the route/permission-point wiring are
// the integrator's job.
package meili

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/meiliadmin"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the meili.read / meili.manage permission points
// (v11 app/admin/route/route.php:649-662). A role holding meili.read carries
// exactly the three GET (path, method) policies; a role holding meili.manage
// carries exactly the four write policies; the super-admin Wildcard authorizes
// all of them via Set.Allows. The integrator registers these same (path,
// method) pairs when seeding the meili.read / meili.manage points. (v11's
// alternative sub-points meili.sync / meili.setup are not part of this
// adapter's contract, which only checks the two coarse points.)
var (
	meiliStatusAction       = permissions.Action{Path: "/admin/meili/status", Method: http.MethodGet}
	meiliSelfcheckAction    = permissions.Action{Path: "/admin/meili/selfcheck", Method: http.MethodGet}
	meiliOrphanListAction   = permissions.Action{Path: "/admin/meili/orphan-indexes", Method: http.MethodGet}
	meiliReindexAction      = permissions.Action{Path: "/admin/meili/reindex", Method: http.MethodPost}
	meiliSetupAction        = permissions.Action{Path: "/admin/meili/setup", Method: http.MethodPost}
	meiliClearAction        = permissions.Action{Path: "/admin/meili/clear", Method: http.MethodPost}
	meiliOrphanDeleteAction = permissions.Action{Path: "/admin/meili/orphan-indexes", Method: http.MethodDelete}
)

// v11 validation bounds (app/common/validate/MeiliReindexValidate.php and
// MeiliOrphanIndexesValidate.php, plus Meili.php selfcheck mb_substr($wd,0,100)).
const (
	selfcheckWdMaxRunes = 100
	orphanUIDMaxLen     = 100
	orphanUIDsMax       = 100
)

// orphanUIDRe matches a Meili index uid: lowercase letters, digits, underscore
// and hyphen (v11 MeiliOrphanIndexesValidate uids.* regex).
var orphanUIDRe = regexp.MustCompile(`^[a-z0-9_-]+$`)

// Machine codes and messages emitted by this adapter (errors.tsv 71-72; the
// 409/503 text is the meiliadmin package's unified localised message so the
// configured host/port can never leak into a response body).
const (
	codeValidationFailed = "validation_failed"
	codeNotFound         = "not_found"
	codeInternalError    = "internal_error"
)

const (
	msgValidationFailed = "参数校验失败"
	msgNotFound         = "资源不存在"
	msgInternalError    = "内部错误"
)

// AdminService is the minimal slice of meiliadmin.Service this adapter needs.
// A concrete *meiliadmin.Service satisfies it; defining the interface here
// keeps the adapter decoupled and lets tests inject a spy for the error paths.
type AdminService interface {
	Status(ctx context.Context) (meiliadmin.StatusResult, error)
	Selfcheck(ctx context.Context, wd string) meiliadmin.SelfcheckResult
	Setup(ctx context.Context) meiliadmin.SetupResult
	Reindex(ctx context.Context, batchSize int) (meiliadmin.ReindexResult, error)
	Clear(ctx context.Context) (meiliadmin.ClearResult, error)
	ListOrphanIndexes(ctx context.Context) ([]meiliadmin.Index, error)
	DeleteOrphanIndexes(ctx context.Context, uids []string) (meiliadmin.DeleteOrphansResult, error)
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything.
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// Api is the HTTP adapter for the /admin/meili route family.
type Api struct {
	svc   AdminService
	actor ActorResolver
}

// NewApi builds the adapter. actor is required: a nil actor forces default
// deny (403). svc may be nil; the corresponding handler then fails closed with
// 500 internal_error on first use (a programming error, never a silent
// success).
func NewApi(svc AdminService, actor ActorResolver) *Api {
	return &Api{svc: svc, actor: actor}
}

// InitMeiliRouter mounts the seven /admin/meili endpoints (reference/raw/
// routes.tsv lines 223-229) onto the given router group. The caller owns the
// group prefix (/admin) and the JWT + permission middleware upstream.
func InitMeiliRouter(group *gin.RouterGroup, api *Api) {
	group.GET("meili/status", api.Status)
	group.POST("meili/reindex", api.Reindex)
	group.GET("meili/selfcheck", api.Selfcheck)
	group.POST("meili/setup", api.Setup)
	group.POST("meili/clear", api.Clear)
	group.GET("meili/orphan-indexes", api.OrphanIndexes)
	group.DELETE("meili/orphan-indexes", api.DestroyOrphanIndexes)
}

// Status handles GET /admin/meili/status: connectivity + index status
// self-check. It is a self-check, so an unreachable Meili is reflected in
// health.ok=false (and null stats/settings/orphan-count) rather than an error;
// only a Valkey failure reading the lock's reindexing flag surfaces a 500.
// Coarse point: meili.read.
func (a *Api) Status(c *gin.Context) {
	if _, ok := a.authorized(c, meiliStatusAction); !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, msgInternalError)
		return
	}
	res, err := a.svc.Status(c.Request.Context())
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toStatusDTO(res), c)
}

// Reindex handles POST /admin/meili/reindex: full reindex under the operation
// lock. batch_size is optional (default 500, bounds 1..5000); an explicit
// out-of-range or non-integer value is 422. Coarse point: meili.manage.
func (a *Api) Reindex(c *gin.Context) {
	if _, ok := a.authorized(c, meiliReindexAction); !ok {
		return
	}
	batchSize, ok := a.reindexBatchSize(c)
	if !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, msgInternalError)
		return
	}
	res, err := a.svc.Reindex(c.Request.Context(), batchSize)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toReindexDTO(res), c)
}

// Selfcheck handles GET /admin/meili/selfcheck?wd=: read-only one-click
// self-check. wd is only a sample word (truncated to 100 runes); it never
// modifies the index and never returns an error. Coarse point: meili.read.
func (a *Api) Selfcheck(c *gin.Context) {
	if _, ok := a.authorized(c, meiliSelfcheckAction); !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, msgInternalError)
		return
	}
	wd := truncateRunes(c.Query("wd"), selfcheckWdMaxRunes)
	response.OkWithData(toSelfcheckDTO(a.svc.Selfcheck(c.Request.Context(), wd)), c)
}

// Setup handles POST /admin/meili/setup: bootstrap index + settings. It never
// deletes, clears or ingests documents and never returns an error — a failure
// stops at that step with ok=false. Coarse point: meili.manage.
func (a *Api) Setup(c *gin.Context) {
	if _, ok := a.authorized(c, meiliSetupAction); !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, msgInternalError)
		return
	}
	response.OkWithData(toSetupDTO(a.svc.Setup(c.Request.Context())), c)
}

// Clear handles POST /admin/meili/clear: clear the active index under the
// operation lock. Coarse point: meili.manage.
func (a *Api) Clear(c *gin.Context) {
	if _, ok := a.authorized(c, meiliClearAction); !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, msgInternalError)
		return
	}
	res, err := a.svc.Clear(c.Request.Context())
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toClearDTO(res), c)
}

// OrphanIndexes handles GET /admin/meili/orphan-indexes: list orphan indices,
// wrapped in the v11 `{items: [...]}` shape. Coarse point: meili.read.
func (a *Api) OrphanIndexes(c *gin.Context) {
	if _, ok := a.authorized(c, meiliOrphanListAction); !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, msgInternalError)
		return
	}
	items, err := a.svc.ListOrphanIndexes(c.Request.Context())
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	out := make([]orphanIndexDTO, 0, len(items))
	for _, it := range items {
		out = append(out, toOrphanIndexDTO(it))
	}
	response.OkWithData(gin.H{"items": out}, c)
}

// DestroyOrphanIndexes handles DELETE /admin/meili/orphan-indexes: delete the
// given orphan uids. The service re-validates every uid (still present AND
// still orphan) before delete and reports skipped uids with a reason; a
// not-yet-deleted-but-missing uid is a skipped not_found, never an HTTP 404.
// Invalid uids shape is 422. Coarse point: meili.manage.
func (a *Api) DestroyOrphanIndexes(c *gin.Context) {
	if _, ok := a.authorized(c, meiliOrphanDeleteAction); !ok {
		return
	}
	uids, ok := a.orphanDeleteBody(c)
	if !ok {
		return
	}
	if a.svc == nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, msgInternalError)
		return
	}
	res, err := a.svc.DeleteOrphanIndexes(c.Request.Context(), uids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toOrphanDeleteDTO(res), c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It returns the set,
// or writes the failure response (401 unauthorized / 403 forbidden) and returns
// ok=false. It runs before any validation and before any service call.
func (a *Api) authorized(c *gin.Context, action permissions.Action) (*permissions.Set, bool) {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return nil, false
	}
	_, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return nil, false
	}
	if set == nil || !set.Allows(action) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return nil, false
	}
	return set, true
}

// reindexBatchSize parses the optional batch_size (default 500, bounds
// 1..5000). An explicit non-integer / out-of-range value is 422
// validation_failed, mirroring v11 MeiliReindexValidate; the meiliadmin
// service-side ResolveBatchSize clamp is a defensive backstop, never the
// adapter's validation.
func (a *Api) reindexBatchSize(c *gin.Context) (int, bool) {
	body, ok := bodyObject(c)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, msgValidationFailed)
		return 0, false
	}
	raw, present := body["batch_size"]
	if !present {
		return meiliadmin.DefaultBatchSize, true
	}
	n, ok := strictInt(raw)
	if !ok || n < meiliadmin.MinBatchSize || n > meiliadmin.MaxBatchSize {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, msgValidationFailed)
		return 0, false
	}
	return int(n), true
}

// orphanDeleteBody parses and validates the DELETE body against
// MeiliOrphanIndexesValidate: uids required, a list of 1..100 strings, each
// non-empty, <= 100 runes, matching ^[a-z0-9_-]+$. Anything else is 422.
func (a *Api) orphanDeleteBody(c *gin.Context) ([]string, bool) {
	body, ok := bodyObject(c)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, msgValidationFailed)
		return nil, false
	}
	raw, present := body["uids"]
	if !present {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, msgValidationFailed)
		return nil, false
	}
	arr, ok := raw.([]any)
	if !ok || len(arr) == 0 || len(arr) > orphanUIDsMax {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, msgValidationFailed)
		return nil, false
	}
	uids := make([]string, 0, len(arr))
	for _, item := range arr {
		s, ok := item.(string)
		if !ok || s == "" || utf8.RuneCountInString(s) > orphanUIDMaxLen || !orphanUIDRe.MatchString(s) {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, msgValidationFailed)
			return nil, false
		}
		uids = append(uids, s)
	}
	return uids, true
}

// bodyObject reads the request body as a JSON object with numbers preserved as
// json.Number (so integer batch_size keeps exactness and strict-JSON-int checks
// can reject floats/strings). An empty body is treated as an empty object (v11
// $this->request->post() returns [] for an empty body). It returns (nil, false)
// for a malformed body or a non-object top level.
func bodyObject(c *gin.Context) (map[string]any, bool) {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		return nil, false
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return map[string]any{}, true
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, false
	}
	return m, true
}

// strictInt parses a JSON value as an exact integer (json.Number). It rejects
// null, strings, booleans, and fractional/exponent numbers (strict JSON int).
func strictInt(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil {
		return 0, false
	}
	return i, true
}

// truncateRunes truncates s to n runes (v11 mb_substr($wd, 0, 100)).
func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// nullableStr renders an empty string as JSON null (v11 MeiliClient listIndexes
// returns primary_key/created_at/updated_at as null when absent).
func nullableStr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// nonNilStrings guarantees a JSON [] rather than null for empty slices.
func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// ——— DTO mapping (v11 wire shapes) ———

// statusDTO is the v11 MeiliAdminService::status shape.
type statusDTO struct {
	Enabled          bool              `json:"enabled"`
	IndexUID         string            `json:"index_uid"`
	Health           healthDTO         `json:"health"`
	Stats            *statsDTO         `json:"stats"`
	OrphanIndexCount *int              `json:"orphan_index_count"`
	Reindexing       bool              `json:"reindexing"`
	SettingsCheck    *settingsCheckDTO `json:"settings_check"`
	APIKey           apiKeyDTO         `json:"api_key"`
}

// healthDTO is the v11 `{ok, message|null}` health shape.
type healthDTO struct {
	OK      bool    `json:"ok"`
	Message *string `json:"message"`
}

type statsDTO struct {
	NumberOfDocuments int  `json:"number_of_documents"`
	IsIndexing        bool `json:"is_indexing"`
}

type settingsCheckDTO struct {
	OK                bool     `json:"ok"`
	MissingFilterable []string `json:"missing_filterable"`
	MissingSearchable []string `json:"missing_searchable"`
}

type apiKeyDTO struct {
	Source string `json:"source"`
	Tail   string `json:"tail"`
}

func toStatusDTO(r meiliadmin.StatusResult) statusDTO {
	return statusDTO{
		Enabled:          r.Enabled,
		IndexUID:         r.IndexUID,
		Health:           toHealthDTO(r.Health),
		Stats:            toStatsDTO(r.Stats),
		OrphanIndexCount: r.OrphanIndexCount,
		Reindexing:       r.Reindexing,
		SettingsCheck:    toSettingsCheckDTO(r.SettingsCheck),
		APIKey:           toAPIKeyDTO(r.APIKey),
	}
}

func toHealthDTO(h meiliadmin.Health) healthDTO {
	var msg *string
	if h.Message != "" {
		m := h.Message
		msg = &m
	}
	return healthDTO{OK: h.OK, Message: msg}
}

func toStatsDTO(s *meiliadmin.Stats) *statsDTO {
	if s == nil {
		return nil
	}
	return &statsDTO{NumberOfDocuments: s.NumberOfDocuments, IsIndexing: s.IsIndexing}
}

func toSettingsCheckDTO(s *meiliadmin.SettingsCheck) *settingsCheckDTO {
	if s == nil {
		return nil
	}
	return &settingsCheckDTO{
		OK:                s.OK,
		MissingFilterable: nonNilStrings(s.MissingFilterable),
		MissingSearchable: nonNilStrings(s.MissingSearchable),
	}
}

func toAPIKeyDTO(k meiliadmin.KeyInfo) apiKeyDTO {
	return apiKeyDTO{Source: k.Source, Tail: k.Tail}
}

// selfcheckDTO is the v11 MeiliAdminService::selfcheck shape.
type selfcheckDTO struct {
	Cfg             selfcheckCfgDTO    `json:"cfg"`
	Health          healthDTO          `json:"health"`
	SettingsCheck   *settingsCheckDTO  `json:"settings_check"`
	IndexStats      indexStatsDTO      `json:"index_stats"`
	ChineseVariants chineseVariantsDTO `json:"chinese_variants"`
	SampleQuery     string             `json:"sample_query"`
	SampleSearch    searchCheckDTO     `json:"sample_search"`
	FilteredSearch  searchCheckDTO     `json:"filtered_search"`
}

type selfcheckCfgDTO struct {
	Enabled      bool   `json:"enabled"`
	Scheme       string `json:"scheme"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	IndexUID     string `json:"index_uid"`
	Timeout      int    `json:"timeout"`
	SSLVerify    bool   `json:"ssl_verify"`
	APIKeySource string `json:"api_key_source"`
}

type indexStatsDTO struct {
	OK                bool   `json:"ok"`
	NumberOfDocuments int    `json:"number_of_documents"`
	IsIndexing        bool   `json:"is_indexing"`
	Error             string `json:"error"`
}

type chineseVariantsDTO struct {
	SampleS2T string `json:"sample_s2t"`
	SampleT2S string `json:"sample_t2s"`
}

// searchCheckDTO is one selfcheck search试跑 outcome. filter is omitempty:
// the v11 sample_search has no filter key while filtered_search always does.
type searchCheckDTO struct {
	OK                 bool           `json:"ok"`
	Filter             string         `json:"filter,omitempty"`
	EstimatedTotalHits int            `json:"estimated_total_hits"`
	Hits               []searchHitDTO `json:"hits"`
	Error              string         `json:"error"`
}

type searchHitDTO struct {
	Mid  int    `json:"mid"`
	Rid  int    `json:"rid"`
	Name string `json:"name"`
}

func toSelfcheckDTO(r meiliadmin.SelfcheckResult) selfcheckDTO {
	return selfcheckDTO{
		Cfg: selfcheckCfgDTO{
			Enabled:      r.Cfg.Enabled,
			Scheme:       r.Cfg.Scheme,
			Host:         r.Cfg.Host,
			Port:         r.Cfg.Port,
			IndexUID:     r.Cfg.IndexUID,
			Timeout:      r.Cfg.Timeout,
			SSLVerify:    r.Cfg.SSLVerify,
			APIKeySource: r.Cfg.APIKeySource,
		},
		Health:          toHealthDTO(r.Health),
		SettingsCheck:   toSettingsCheckDTO(r.SettingsCheck),
		IndexStats:      indexStatsDTO{OK: r.IndexStats.OK, NumberOfDocuments: r.IndexStats.NumberOfDocuments, IsIndexing: r.IndexStats.IsIndexing, Error: r.IndexStats.Error},
		ChineseVariants: chineseVariantsDTO{SampleS2T: r.ChineseVariants.SampleS2T, SampleT2S: r.ChineseVariants.SampleT2S},
		SampleQuery:     r.SampleQuery,
		SampleSearch:    toSearchCheckDTO(r.SampleSearch),
		FilteredSearch:  toSearchCheckDTO(r.FilteredSearch),
	}
}

func toSearchCheckDTO(s meiliadmin.SearchCheck) searchCheckDTO {
	return searchCheckDTO{
		OK:                 s.OK,
		Filter:             s.Filter,
		EstimatedTotalHits: s.EstimatedTotalHits,
		Hits:               toSearchHitsDTO(s.Hits),
		Error:              s.Error,
	}
}

func toSearchHitsDTO(hits []meiliadmin.SearchHit) []searchHitDTO {
	out := make([]searchHitDTO, 0, len(hits))
	for _, h := range hits {
		out = append(out, searchHitDTO{Mid: h.Mid, Rid: h.Rid, Name: h.Name})
	}
	return out
}

// setupDTO is the v11 MeiliAdminService::setup shape. Steps is an object keyed
// by step name (v11 `array<string, array<string, mixed>>`); the disabled case
// keeps steps as an empty JSON array (v11 returns `steps => []`).
type setupDTO struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
	Steps   any    `json:"steps"`
}

func toSetupDTO(r meiliadmin.SetupResult) setupDTO {
	if len(r.Steps) == 0 {
		return setupDTO{OK: r.OK, Message: r.Message, Steps: []any{}}
	}
	steps := make(map[string]any, len(r.Steps))
	for _, s := range r.Steps {
		steps[s.Name] = toSetupStepDTO(s)
	}
	return setupDTO{OK: r.OK, Message: r.Message, Steps: steps}
}

// toSetupStepDTO renders one setup step with exactly the keys its v11 step
// carries (each step has a different key set; zero-valued fields of the
// meiliadmin.SetupStep are omitted rather than serialized as false/0/"").
func toSetupStepDTO(s meiliadmin.SetupStep) map[string]any {
	step := map[string]any{"ok": s.OK}
	switch s.Name {
	case "ensure_index":
		if s.OK {
			step["created"] = s.Created
		} else {
			step["error"] = s.Error
		}
	case "update_settings":
		if s.OK {
			step["task_uid"] = s.TaskUID
		} else {
			step["error"] = s.Error
		}
	case "wait_task":
		step["status"] = s.Status
	case "get_settings":
		if !s.OK {
			step["error"] = s.Error
		}
	case "verify_settings":
		step["missing_filterable"] = nonNilStrings(s.MissingFilterable)
		step["missing_searchable"] = nonNilStrings(s.MissingSearchable)
	case "filter_search_test":
		step["filter"] = s.Filter
		step["estimated_total_hits"] = s.EstimatedTotalHits
		step["hits"] = toSearchHitsDTO(s.Hits)
		step["error"] = s.Error
	}
	return step
}

// reindexDTO is the v11 MeiliAdminService::reindex shape.
type reindexDTO struct {
	IndexUID       string      `json:"index_uid"`
	Interrupted    bool        `json:"interrupted"`
	TotalProcessed int         `json:"total_processed"`
	ElapsedMS      int64       `json:"elapsed_ms"`
	Modules        []moduleDTO `json:"modules"`
}

type moduleDTO struct {
	Table        string  `json:"table"`
	TotalVisible int     `json:"total_visible"`
	Processed    int     `json:"processed"`
	Failed       bool    `json:"failed"`
	Error        *string `json:"error"`
}

func toReindexDTO(r meiliadmin.ReindexResult) reindexDTO {
	modules := make([]moduleDTO, 0, len(r.Modules))
	for _, m := range r.Modules {
		modules = append(modules, moduleDTO{
			Table:        m.Table,
			TotalVisible: m.TotalVisible,
			Processed:    m.Processed,
			Failed:       m.Failed,
			Error:        nullableStr(m.Error),
		})
	}
	return reindexDTO{
		IndexUID:       r.IndexUID,
		Interrupted:    r.Interrupted,
		TotalProcessed: r.TotalProcessed,
		ElapsedMS:      r.ElapsedMS,
		Modules:        modules,
	}
}

// clearDTO is the v11 MeiliAdminService::clear shape.
type clearDTO struct {
	IndexUID string `json:"index_uid"`
	Cleared  bool   `json:"cleared"`
}

func toClearDTO(r meiliadmin.ClearResult) clearDTO {
	return clearDTO{IndexUID: r.IndexUID, Cleared: r.Cleared}
}

// orphanIndexDTO is the v11 listOrphans item shape.
type orphanIndexDTO struct {
	UID        string  `json:"uid"`
	PrimaryKey *string `json:"primary_key"`
	CreatedAt  *string `json:"created_at"`
	UpdatedAt  *string `json:"updated_at"`
}

func toOrphanIndexDTO(i meiliadmin.Index) orphanIndexDTO {
	return orphanIndexDTO{
		UID:        i.UID,
		PrimaryKey: nullableStr(i.PrimaryKey),
		CreatedAt:  nullableStr(i.CreatedAt),
		UpdatedAt:  nullableStr(i.UpdatedAt),
	}
}

// orphanDeleteDTO is the v11 deleteOrphans shape.
type orphanDeleteDTO struct {
	Deleted []string           `json:"deleted"`
	Skipped []skippedOrphanDTO `json:"skipped"`
}

type skippedOrphanDTO struct {
	UID    string `json:"uid"`
	Reason string `json:"reason"`
}

func toOrphanDeleteDTO(r meiliadmin.DeleteOrphansResult) orphanDeleteDTO {
	skipped := make([]skippedOrphanDTO, 0, len(r.Skipped))
	for _, s := range r.Skipped {
		skipped = append(skipped, skippedOrphanDTO{UID: s.UID, Reason: s.Reason})
	}
	return orphanDeleteDTO{Deleted: nonNilStrings(r.Deleted), Skipped: skipped}
}

// writeServiceError maps the meiliadmin service's sentinel errors to v11
// machine codes and HTTP statuses via meiliadmin.Code, then emits the GVA
// code/data/msg envelope. The unified 409/503 text is taken from the fixed
// meiliadmin constants, never from err.Error(), so the configured host/port can
// never leak. not_found is a defensive mapping (the orphan DELETE reports a
// missing uid as a skipped not_found result, not an error; no current service
// error produces it, but the mapping table stays complete per trace.tsv
// V21805's candidate).
func (a *Api) writeServiceError(c *gin.Context, err error) {
	switch meiliadmin.Code(err) {
	case meiliadmin.CodeMeiliOperationInProgress:
		a.writeError(c, http.StatusConflict, meiliadmin.CodeMeiliOperationInProgress, meiliadmin.MessageMeiliOperationInProgress)
	case meiliadmin.CodeMeiliUnreachable:
		a.writeError(c, http.StatusServiceUnavailable, meiliadmin.CodeMeiliUnreachable, meiliadmin.MessageMeiliUnreachable)
	case codeNotFound:
		a.writeError(c, http.StatusNotFound, codeNotFound, msgNotFound)
	default:
		a.writeError(c, http.StatusInternalServerError, codeInternalError, msgInternalError)
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate (mirrors api/v1/search/admin and
// api/v1/ops/audit).
func (a *Api) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
