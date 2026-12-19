// Package aisearchsync is the HTTP adapter for the D14 站外目录同步 slice
// (v11 app/admin/controller/AiSearchSync.php, POST /admin/ai-search/sync,
// reference/raw/routes.tsv domain 14 V29082). It maps the ext-sync runner onto
// the single admin endpoint:
//
//	POST /admin/ai-search/sync   {provider?}   config.update|config_scope.ai_search
//
// v11 semantics (AiSearchSync.php:30-36):
//
//   - provider must be a string of at most 32 characters (mb_strlen on the
//     untrimmed value); an absent body/provider means "" (run every due
//     provider). A non-string or over-long provider is 422 validation_failed.
//   - ai_search.ext_enabled=false is 422 ai_search_ext_sync_disabled, checked
//     before the runner runs.
//   - success returns the runner result {total, success, msg}.
//
// Permission (config.update|config_scope.ai_search) is enforced BEFORE any
// config read or runner call, mirroring v11 AdminPermission: the adapter uses
// the parent cmsadmin.Authorizer boundary with action "update" on scope
// "ai_search" (wildcard "*" / coarse config.update / scope config_scope.
// ai_search all authorize). A nil authorizer denies everything (403). The
// permission-point catalog entries and route mounting are registered by the
// integrator (shared wiring, out of scope for this package).
//
// The Runner and the ai_search.ext_enabled config read are injected
// interfaces: production wiring connects the ext sync runner (v11
// ExternalSyncRunner::runDueJobs) and the config store; tests supply fakes.
// This adapter never contacts a real external source — the runner is the only
// place that may, and it is injected.
package aisearchsync

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/gin-gonic/gin"
)

// providerMaxRunes mirrors v11 AiSearchSync::sync's mb_strlen($provider) > 32
// bound, applied to the untrimmed value (character count, not byte count).
const providerMaxRunes = 32

// maxBodyBytes bounds the JSON request body. The real payload is an optional
// provider string of at most 32 runes, so anything near this bound is garbage.
const maxBodyBytes = 1 << 20 // 1 MiB

// Result is the v11 ExternalSyncRunner::runDueJobs return shape
// {total, success, msg} (v10 字面量): total due jobs run, success count, and a
// literal message ("ok" / "no due jobs").
type Result struct {
	Total   int    `json:"total"`
	Success int    `json:"success"`
	Msg     string `json:"msg"`
}

// Runner executes the external directory sync for the given provider code
// (v11 ExternalSyncRunner::runDueJobs($providerCode)). An empty provider runs
// every due job. Production wiring connects the ext sync runner; tests supply
// a fake. A non-nil error is a persistence/wiring failure mapped to 500
// internal_error (v11 runDueJobs itself never surfaces a per-job failure as an
// exception — those are logged and counted).
type Runner interface {
	RunDueJobs(ctx context.Context, provider string) (Result, error)
}

// ConfigReader reports the ai_search.ext_enabled gate (v11 ConfigService::get
// ('ai_search')['ext_enabled']). A false result gates the sync with 422
// ai_search_ext_sync_disabled. Production wiring supplies the config/settings
// store; tests supply a fake.
type ConfigReader interface {
	ExtEnabled(ctx context.Context) (bool, error)
}

// Api is the HTTP adapter for POST /admin/ai-search/sync. It holds the injected
// runner, the ext_enabled config gate and the authorization boundary; a nil
// authorizer denies everything (default deny).
type Api struct {
	runner     Runner
	config     ConfigReader
	authorizer cmsadmin.Authorizer
}

// NewApi builds the adapter. authorizer may be nil to force default deny (403);
// a nil runner or config reader is a programming error and fails closed with
// 500 internal_error on use (the adapter is never usable without them).
func NewApi(runner Runner, config ConfigReader, authorizer cmsadmin.Authorizer) *Api {
	return &Api{runner: runner, config: config, authorizer: authorizer}
}

// InitAiSearchSyncRouter mounts POST /admin/ai-search/sync (reference/raw/
// routes.tsv domain 14 V29082) onto the given router group. The caller owns
// the group prefix (/admin) and the JWT + permission middleware upstream.
func InitAiSearchSyncRouter(group *gin.RouterGroup, api *Api) {
	group.POST("ai-search/sync", api.Sync)
}

// Sync handles POST /admin/ai-search/sync (v11 AiSearchSync::sync): authorize
// (config.update|config_scope.ai_search), validate the optional provider
// (non-string or over-long → 422 validation_failed), gate on
// ai_search.ext_enabled (false → 422 ai_search_ext_sync_disabled), then run the
// injected runner exactly once and return its {total, success, msg}.
func (a *Api) Sync(c *gin.Context) {
	if !a.allowed(c) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	provider, ok := a.bind(c)
	if !ok {
		return
	}
	if a.config == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	enabled, err := a.config.ExtEnabled(c.Request.Context())
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if !enabled {
		a.writeError(c, http.StatusUnprocessableEntity, "ai_search_ext_sync_disabled", "请先在 AI 搜索配置中启用外部数据源平台")
		return
	}
	if a.runner == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	res, err := a.runner.RunDueJobs(c.Request.Context(), strings.TrimSpace(provider))
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	response.OkWithData(res, c)
}

// allowed resolves the authorization boundary with action "update" on scope
// "ai_search" (v11 route spec config.update|config_scope.ai_search), defaulting
// to deny when no authorizer is wired.
func (a *Api) allowed(c *gin.Context) bool {
	if a.authorizer == nil {
		return false
	}
	return a.authorizer.Authorize(c, cmsadmin.ActionUpdate, "ai_search")
}

// bind reads and validates the request body. provider is optional: an empty
// body or an absent key yields "" (run all due providers). An explicit null, a
// non-string value, a non-object body, or a string longer than 32 runes is 422
// validation_failed (v11 checks mb_strlen on the untrimmed value). The returned
// value is the untrimmed provider; the handler trims it before the runner call
// (v11 runDueJobs(trim($provider))).
func (a *Api) bind(c *gin.Context) (string, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	data, err := c.GetRawData()
	if err != nil {
		a.invalid(c)
		return "", false
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return "", true
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		a.invalid(c)
		return "", false
	}
	v, present := raw["provider"]
	if !present {
		return "", true
	}
	if isJSONNull(v) {
		a.invalid(c)
		return "", false
	}
	var provider string
	if err := json.Unmarshal(v, &provider); err != nil {
		a.invalid(c)
		return "", false
	}
	if utf8.RuneCountInString(provider) > providerMaxRunes {
		a.invalid(c)
		return "", false
	}
	return provider, true
}

// invalid writes the 422 validation_failed envelope.
func (a *Api) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status (mirrors cmsadmin.ConfigApi
// and the sibling cmsadmin adapters).
func (a *Api) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}
