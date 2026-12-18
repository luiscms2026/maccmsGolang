// Package usage is the HTTP adapter for the D17 开放应用用量报表 slice: the
// single GET /admin/open-apps/:id/usage endpoint (v11 OpenApp::usage,
// app/admin/controller/OpenApp.php:91; reference/raw/routes.tsv 481;
// reference/raw/trace.tsv V43220). It is deliberately a sibling of the openapp
// package rather than a method on OpenAppApi, because the usage endpoint maps
// to a different service slice (OpenApiQuotaService, 17-open.md §A3/§C) than
// the credential CRUD the openapp adapter wraps. Keeping them apart lets the
// integrator mount the usage route only when the quota slice is wired, without
// touching the already-implemented InitOpenAppRouter (openapp.go:105 declares
// the endpoint "intentionally absent").
//
// The endpoint contract (v11 OpenApp::usage):
//
//  1. coarse permission point open_app.read — the same point that already
//     declares the GET /admin/open-apps/:id/usage action in
//     permissions.DefaultCatalog (catalog.go:223) — is checked before any
//     service call, so a denied request never reaches the store.
//  2. the app is resolved first (Detail → 404 not_found), so a missing app is
//     404 rather than a misleading empty report.
//  3. `days` is the only allowed query key; absent → UsageDefaultDays (7); a
//     non-digit string or a value outside [UsageMinDays=1, UsageMaxDays=90] →
//     422 validation_failed (v11 OpenApiQuotaService::assertDays /
//     assertNoUnknownKeys).
//  4. quota.UsageReport reads the snapshots (today live via UsageOn, older
//     days via the archive table with live-peek fallback) and each snapshot is
//     mapped to the v11 wire shape {date, used, rejected}.
//
// Like the openapp adapter, this file does not register routes into the global
// router (shared wiring stays with the integrator); InitUsageRouter exposes the
// route group for mounting and tests.
package usage

import (
	"context"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/quota"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapp/credentials"
	"github.com/gin-gonic/gin"
)

// usageAction is the Casbin action for this endpoint, mirroring the
// open_app.read point in permissions.DefaultCatalog (catalog.go:223) and v11
// app/admin/route/route.php:1441.
var usageAction = permissions.Action{Path: "/admin/open-apps/:id/usage", Method: http.MethodGet}

// ActorResolver resolves the current admin's permission set from the request.
// Production wiring supplies the same JWT-claims + Casbin-backed implementation
// the openapp adapter uses; tests supply a synthetic one. A nil set denies
// everything (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// QuotaReader is the narrow slice of the quota service this endpoint needs. A
// concrete *quota.OpenApiQuotaService satisfies it. UsageReport is the
// aggregate entry: it reads today live (via UsageOn) and older days through the
// open_app_quota_daily archive table with a live-peek fallback (17-open.md
// §A3); the handler only maps its []UsageSnapshot to the wire shape.
type QuotaReader interface {
	UsageReport(ctx context.Context, appID uint64, days int) ([]quota.UsageSnapshot, error)
}

// AppDetailReader verifies the app exists before reading usage (v11
// OpenApp::usage calls detail($id) first, so a missing app is 404 rather than
// an empty report). A concrete *credentials.Service satisfies it.
type AppDetailReader interface {
	Detail(ctx context.Context, id uint64) (*credentials.OpenApp, error)
}

// UsageApi is the HTTP adapter for GET /admin/open-apps/:id/usage.
type UsageApi struct {
	quota QuotaReader
	apps  AppDetailReader
	actor ActorResolver
}

// NewUsageApi builds the adapter. quotaSvc, apps and actor are required; a nil
// actor denies every request (default deny), and nil quotaSvc/apps are
// programming errors surfaced as 500 by gin's recovery on first use.
func NewUsageApi(quotaSvc QuotaReader, apps AppDetailReader, actor ActorResolver) *UsageApi {
	return &UsageApi{quota: quotaSvc, apps: apps, actor: actor}
}

// InitUsageRouter mounts the usage endpoint (reference/raw/routes.tsv 481) onto
// the given router group. The caller owns the group prefix (/admin) and the JWT
// + permission middleware upstream, exactly like InitOpenAppRouter in the
// sibling openapp package.
func InitUsageRouter(group *gin.RouterGroup, api *UsageApi) {
	group.GET("open-apps/:id/usage", api.Usage)
}

// usageView is the v11 wire shape of one usage snapshot: {date, used, rejected}
// (v11 OpenApiQuotaService::usageOn return shape).
type usageView struct {
	Date     string `json:"date"`
	Used     int64  `json:"used"`
	Rejected int64  `json:"rejected"`
}

// Usage handles GET /admin/open-apps/:id/usage. The decision order mirrors v11
// OpenApp::usage: coarse permission point → id shape → app existence (404) →
// days validation (422) → UsageReport → wire mapping.
func (a *UsageApi) Usage(c *gin.Context) {
	if !a.authorized(c) {
		return
	}
	id, ok := a.pathID(c)
	if !ok {
		return
	}

	// v11 OpenApp::usage resolves the app first: a missing id is 404, not an
	// empty report (the coarse permission check already ran above, so a denied
	// request never reaches this store call).
	if _, err := a.apps.Detail(c.Request.Context(), id); err != nil {
		a.writeAppError(c, err)
		return
	}

	days, ok := a.usageDays(c)
	if !ok {
		return
	}

	items, err := a.quota.UsageReport(c.Request.Context(), id, days)
	if err != nil {
		a.writeQuotaError(c, err)
		return
	}

	views := make([]usageView, 0, len(items))
	for _, it := range items {
		views = append(views, usageView{Date: it.Date, Used: it.Used, Rejected: it.Rejected})
	}
	response.OkWithData(gin.H{"items": views}, c)
}

// authorized resolves the actor's permission set and applies the coarse
// permission-point check. It runs before any service call, so a denied request
// never reaches the store (权限拒绝不查库). It returns false after writing the
// failure response.
func (a *UsageApi) authorized(c *gin.Context) bool {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return false
	}
	_, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return false
	}
	if set == nil || !set.Allows(usageAction) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return false
	}
	return true
}

// pathID parses and validates the :id path parameter (positive uint64),
// matching the sibling openapp adapter's convention (a non-numeric or zero id
// is 422 validation_failed, not 404).
func (a *UsageApi) pathID(c *gin.Context) (uint64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || n == 0 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	return n, true
}

// usageDays parses the whitelisted `days` query key, mirroring v11
// OpenApiQuotaService::assertNoUnknownKeys + assertDays: only `days` is
// allowed; an absent key → UsageDefaultDays; a present-but-empty value, a
// non-digit string or a value outside [UsageMinDays, UsageMaxDays] → 422
// validation_failed (v11 assertDays rejects a present-but-empty value because
// ctype_digit of an empty string is false, so `?days=` is 422, not the default).
func (a *UsageApi) usageDays(c *gin.Context) (int, bool) {
	q := c.Request.URL.Query()
	for k := range q {
		if k != "days" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, false
		}
	}
	if _, present := q["days"]; !present {
		return quota.UsageDefaultDays, true
	}
	days, ok := parseDigits(c.Query("days"))
	if !ok || days < quota.UsageMinDays || days > quota.UsageMaxDays {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	return days, true
}

// parseDigits mirrors v11 ctype_digit: a non-empty string of ASCII digits only
// (no sign, no whitespace, no decimal point), parsed as an int. It rejects
// "1.5", "-1", "+7", " 7", "" and values that overflow int.
func parseDigits(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return n, true
}

// writeAppError maps the credentials sentinel errors (from the existence
// Detail) to v11 machine codes and HTTP statuses, mirroring the sibling openapp
// adapter's writeServiceError. The message is a fixed generic string; the
// underlying error text is never echoed.
func (a *UsageApi) writeAppError(c *gin.Context, err error) {
	switch credentials.Code(err) {
	case "not_found":
		a.writeError(c, http.StatusNotFound, "not_found", "应用不存在")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeQuotaError maps the quota sentinel errors to v11 machine codes and HTTP
// statuses. UsageReport can only produce ErrValidationFailed (bad days, already
// pre-validated here) or a raw Store/archive error (500); the generic message
// never leaks the underlying error detail.
func (a *UsageApi) writeQuotaError(c *gin.Context, err error) {
	switch quota.Code(err) {
	case quota.CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (same shape as the openapp adapter).
func (a *UsageApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
