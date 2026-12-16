// Package source is the HTTP adapter for the D10 resource-site remote-browse
// slice (10-collect.md A2, reference/raw/routes.tsv 833-841). It mounts the
// four collect.read endpoints that let an admin probe a saved or unsaved
// resource station and browse its remote entries/categories:
//
//	POST /admin/collects/test                    -> CollectSourceClient.FetchPage (format probe)
//	POST /admin/collects/:id/test-connection     -> CollectSourceClient.FetchPage (ac=list) + health record
//	GET  /admin/collects/:id/remote-items        -> CollectSourceClient.FetchBrowsePage
//	GET  /admin/collects/:id/categories          -> CollectSourceClient.FetchCategories
//
// The adapter only maps the already-implemented source slice
// (server/service/collect/source) to HTTP; the transport/SSRF interception and
// 16 MB response cap stay inside that package. Every outbound failure — blocked
// URL, network error, over-size body, or an unparsable response — is unified
// onto the single machine code `collect_source_unreachable` (HTTP 502), exactly
// as v11 Collect::fetchFromSource does. Only a parse failure carries diagnosis
// detail: the credential-masked request URL and the sanitized response prefix
// (the source slice's ParseError), so an appkey never leaks into the response.
//
// POST /admin/collects/test mirrors v11 CollectService::probeInput: the body
// keys are strictly whitelisted (unknown keys and explicit nulls for non-null
// fields are 422), `url` is required, and a submitted `collect_id` (edit mode)
// resolves the stored row so that omitted `appid`/`appkey` fall back to the
// stored values and a `********` appkey placeholder is replaced with the stored
// plaintext — a missing row is 404 before any outbound happens.
//
// test-connection records one health-check result on both success and failure
// (v11 CollectService::recordCheckResult). The recording is expressed as the
// HealthRecorder interface so the adapter never touches the `collect` health
// columns directly: the real 落库 belongs to the sitecheck slice (待联调) and
// is injected here as a placeholder. A nil recorder skips recording and the
// probe still returns.
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitSourceRouter exposes the route group for
// mounting and tests. The coarse collect.read permission-point check runs
// inside every handler against the actor's resolved set (default deny, like
// server/api/v1/schedules); registering the collect.read point into the
// permission catalog and applying JWT middleware upstream stay with the
// integrator.
package source

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/collectcfg"
	collectsource "github.com/flipped-aurora/gin-vue-admin/server/service/collect/source"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the collect.read permission point (v11
// routes.tsv 833-841). A role holding collect.read carries exactly these
// (path, method) policies, and the super-admin Wildcard authorizes all of them
// via Set.Allows.
var (
	collectActionTest        = permissions.Action{Path: "/admin/collects/test", Method: http.MethodPost}
	collectActionTestConn    = permissions.Action{Path: "/admin/collects/:id/test-connection", Method: http.MethodPost}
	collectActionRemoteItems = permissions.Action{Path: "/admin/collects/:id/remote-items", Method: http.MethodGet}
	collectActionCategories  = permissions.Action{Path: "/admin/collects/:id/categories", Method: http.MethodGet}
)

// checkTimeLayout is the v11 datetime string used by the health recording
// (PHP date('Y-m-d H:i:s')).
const checkTimeLayout = "2006-01-02 15:04:05"

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything.
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// CollectStore is the persistence boundary the adapter reads to resolve a saved
// resource-station row (v11 CollectService::findRaw). A *collectcfg.Service's
// store satisfies it in production once the GORM adapter lands.
type CollectStore interface {
	Find(ctx context.Context, id int64) (*collectcfg.Row, error)
}

// LocalType is one local category of the same mid (v11 remoteItems local_types:
// id/name/pid).
type LocalType struct {
	ID   int64
	Name string
	PID  int64
}

// LocalTypeStore lists the local categories sharing the resource station's mid,
// ordered sort asc then id asc (v11 CollectBrowseService::remoteItems).
type LocalTypeStore interface {
	ListByMid(ctx context.Context, mid int) ([]LocalType, error)
}

// CheckError is the v11 CollectCheckError fixed classification word written by
// a failed health check. It is the only value ever written to
// collect.check_error — never the raw upstream error message.
type CheckError string

const (
	// CheckErrorBlocked is the outbound SSRF interception classification.
	CheckErrorBlocked CheckError = "blocked"
	// CheckErrorNetwork is the network/timeout/5xx classification.
	CheckErrorNetwork CheckError = "network"
	// CheckErrorTooLarge is the response-over-size classification.
	CheckErrorTooLarge CheckError = "too_large"
	// CheckErrorParse is the unparsable-response classification.
	CheckErrorParse CheckError = "parse"
)

// HealthRecorder persists one health-check result and returns the persisted
// checked_at datetime ("2006-01-02 15:04:05"), mirroring v11
// CollectService::recordCheckResult. The real implementation belongs to the
// sitecheck slice (待联调); the adapter only calls this placeholder. status is
// collectcfg.CheckStatusOk or CheckStatusFailed; latencyMs must be non-nil for
// Ok and nil for Failed; errKind must be nil for Ok and one of the CheckError
// words for Failed.
type HealthRecorder interface {
	RecordCheckResult(ctx context.Context, id int64, status int, latencyMs *int, errKind *CheckError) (string, error)
}

// SourceApi is the HTTP adapter for the resource-site remote-browse slice.
type SourceApi struct {
	client   *collectsource.CollectSourceClient
	store    CollectStore
	types    LocalTypeStore
	recorder HealthRecorder
	actor    ActorResolver
	now      func() time.Time
}

// NewSourceApi builds the adapter. client is required (it is the outbound
// probe); store is required for the three {id} endpoints; actor is required for
// the default-deny authorization gate. types and recorder are optional: a nil
// types omits local_types in remote-items, and a nil recorder skips the health
// write in test-connection.
func NewSourceApi(client *collectsource.CollectSourceClient, store CollectStore, types LocalTypeStore, recorder HealthRecorder, actor ActorResolver) *SourceApi {
	return &SourceApi{
		client:   client,
		store:    store,
		types:    types,
		recorder: recorder,
		actor:    actor,
		now:      time.Now,
	}
}

// InitSourceRouter mounts the collect remote-browse route family onto the given
// router group. The caller owns the group prefix (/admin) and the JWT +
// collect.read permission middleware upstream. The collect CRUD router's
// `collects/:id` (GET/PUT/DELETE) must not shadow `collects/test`; the v11
// routes pin `:id` to `\d+` for the same reason.
func InitSourceRouter(group *gin.RouterGroup, api *SourceApi) {
	group.POST("collects/test", api.Test)
	group.POST("collects/:id/test-connection", api.TestConnection)
	group.GET("collects/:id/remote-items", api.RemoteItems)
	group.GET("collects/:id/categories", api.Categories)
}

// probeAllowedKeys are the only body keys accepted by POST /admin/collects/test
// (v11 CollectService::probeInput whitelist).
var probeAllowedKeys = []string{"url", "type", "appid", "appkey", "param", "mid", "collect_id"}

// testInput mirrors v11 CollectService::probeInput: the body keys of the
// unsaved-site probe. AppID/AppKey are pointers so an omitted key (fall back to
// the stored row when collect_id is given) and an explicit value stay
// distinguishable. Type nil means auto-detect (JSON then XML); Mid nil defaults
// to vod(1); CollectID is the optional source of the stored appid/appkey and of
// the plaintext behind a `********` appkey placeholder.
type testInput struct {
	URL       string  `json:"url"`
	Type      *int    `json:"type"`
	AppID     *string `json:"appid"`
	AppKey    *string `json:"appkey"`
	Param     string  `json:"param"`
	Mid       *int    `json:"mid"`
	CollectID *int64  `json:"collect_id"`
}

// Test handles POST /admin/collects/test: probe an unsaved resource station and
// return the detected protocol plus the remote totals. Coarse point:
// collect.read. When type is absent/null/0 the probe tries JSON first and falls
// back to XML on a parse failure only; a blocked/network/over-size failure never
// retries and maps straight to 502 (v11 CollectProbeService).
func (a *SourceApi) Test(c *gin.Context) {
	if !a.authorized(c, collectActionTest) {
		return
	}
	var in testInput
	if err := bindProbeJSON(c, &in); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}

	col, err := a.probeInput(c.Request.Context(), &in)
	if err != nil {
		if errors.Is(err, collectcfg.ErrNotFound) {
			a.writeError(c, http.StatusNotFound, "not_found", "资源站不存在")
			return
		}
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}

	typ, total, pageCount, err := a.probe(c.Request.Context(), col)
	if err != nil {
		a.writeUnreachable(c, err)
		return
	}
	response.OkWithData(gin.H{"type": typ, "total": total, "pagecount": pageCount}, c)
}

// probeInput validates the unsaved-site probe body and resolves the connection
// context (v11 CollectService::probeInput). appid/appkey/param are optional;
// when collect_id is present the stored row is loaded first (404 when missing)
// and becomes the fallback for any omitted appid/appkey; the `********` appkey
// placeholder resolves to the stored plaintext and is rejected without a
// collect_id.
func (a *SourceApi) probeInput(ctx context.Context, in *testInput) (collectsource.Collect, error) {
	urlStr, err := validateProbeURL(in.URL)
	if err != nil {
		return collectsource.Collect{}, err
	}

	// type: absent/null/0 -> auto-detect (0 is the sentinel the probe loop
	// expands into [JSON, XML]); 1/2 explicit; anything else 422.
	typ := 0
	if in.Type != nil && *in.Type != 0 {
		if *in.Type != collectsource.TypeJSON && *in.Type != collectsource.TypeXML {
			return collectsource.Collect{}, errValidation
		}
		typ = *in.Type
	}

	mid := collectsource.MidVod
	if in.Mid != nil {
		mid = *in.Mid
	}
	if !isAllowedMid(mid) {
		return collectsource.Collect{}, errValidation
	}

	// collect_id present -> strict positive int + load the stored row (v11
	// findRaw: missing row is 404). The row is the fallback source for omitted
	// appid/appkey and for the `********` appkey round-trip.
	var stored *collectcfg.Row
	if in.CollectID != nil {
		if *in.CollectID <= 0 {
			return collectsource.Collect{}, errValidation
		}
		if a.store == nil {
			return collectsource.Collect{}, collectcfg.ErrNotFound
		}
		row, err := a.store.Find(ctx, *in.CollectID)
		if err != nil {
			return collectsource.Collect{}, err
		}
		stored = row
	}

	// appid: present -> as-is; absent -> stored (or empty).
	appID := ""
	if in.AppID != nil {
		appID = *in.AppID
	} else if stored != nil {
		appID = stored.AppID
	}
	// appkey: present -> as-is; absent -> stored (or empty).
	appKey := ""
	if in.AppKey != nil {
		appKey = *in.AppKey
	} else if stored != nil {
		appKey = stored.AppKey
	}
	// SecretMask round-trip: a masked appkey must resolve through the stored
	// row (which implies collect_id was given and found).
	if appKey == collectcfg.SecretMask {
		if stored == nil {
			return collectsource.Collect{}, errValidation
		}
		appKey = stored.AppKey
	}

	appID, err = validateGuarded(appID, appFieldMax)
	if err != nil {
		return collectsource.Collect{}, err
	}
	appKey, err = validateGuarded(appKey, appFieldMax)
	if err != nil {
		return collectsource.Collect{}, err
	}
	param, err := validateGuarded(in.Param, paramMaxLength)
	if err != nil {
		return collectsource.Collect{}, err
	}

	return collectsource.Collect{
		URL:    urlStr,
		Type:   typ,
		AppID:  appID,
		AppKey: appKey,
		Param:  param,
		Mid:    mid,
	}, nil
}

// probe mirrors v11 CollectProbeService::probe: try each type in order,
// returning the first successful page's protocol + totals. A parse failure
// advances to the next type; a non-parse failure (blocked/network/too-large)
// aborts immediately with the collapsed ErrUnreachable (no detail). If every
// type parses-fails, the last ParseError is returned so the caller can surface
// the masked diagnosis.
func (a *SourceApi) probe(ctx context.Context, col collectsource.Collect) (int, int, int, error) {
	types := []int{col.Type}
	if col.Type == 0 {
		types = []int{collectsource.TypeJSON, collectsource.TypeXML}
	}
	var lastParse *collectsource.ParseError
	for _, typ := range types {
		col.Type = typ
		page, err := a.client.FetchPage(ctx, col, collectsource.PageParams{AC: collectsource.ACList}, 1)
		if err == nil {
			return typ, page.Total, page.PageCount, nil
		}
		var pe *collectsource.ParseError
		if errors.As(err, &pe) {
			lastParse = pe
			continue
		}
		return 0, 0, 0, err
	}
	return 0, 0, 0, lastParse
}

// TestConnection handles POST /admin/collects/:id/test-connection: pull the
// saved station's ac=list first page and record one health-check result on both
// success and failure before returning (v11 Collect::testConnection). Coarse
// point: collect.read. Failure maps to 502 collect_source_unreachable; the
// failure classification is a fixed CheckError word, never the raw message.
func (a *SourceApi) TestConnection(c *gin.Context) {
	if !a.authorized(c, collectActionTestConn) {
		return
	}
	col, row, ok := a.findRaw(c)
	if !ok {
		return
	}

	startedAt := time.Now()
	page, err := a.client.FetchPage(c.Request.Context(), col, collectsource.PageParams{AC: collectsource.ACList}, 1)
	if err != nil {
		kind := classifyCheckError(err)
		if a.recorder != nil {
			if _, rerr := a.recorder.RecordCheckResult(c.Request.Context(), row.ID, collectcfg.CheckStatusFailed, nil, &kind); rerr != nil {
				a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
				return
			}
		}
		a.writeUnreachable(c, err)
		return
	}

	latencyMs := int(time.Since(startedAt).Milliseconds())
	checkedAt := a.now().Format(checkTimeLayout)
	if a.recorder != nil {
		checkedAt, err = a.recorder.RecordCheckResult(c.Request.Context(), row.ID, collectcfg.CheckStatusOk, &latencyMs, nil)
		if err != nil {
			a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
			return
		}
	}

	response.OkWithData(gin.H{
		"total":        page.Total,
		"pagecount":    page.PageCount,
		"check_status": collectcfg.CheckStatusOk,
		"checked_at":   checkedAt,
	}, c)
}

// RemoteItems handles GET /admin/collects/:id/remote-items: browse one remote
// page (pg/t/wd) with the remote categories, the entries annotated with the
// local binding, and the same-mid local categories (v11 Collect::remoteItems /
// CollectBrowseService). Coarse point: collect.read.
func (a *SourceApi) RemoteItems(c *gin.Context) {
	if !a.authorized(c, collectActionRemoteItems) {
		return
	}
	col, row, ok := a.findRaw(c)
	if !ok {
		return
	}

	page, t, wd, ok := a.browseParams(c)
	if !ok {
		return
	}
	browse, err := a.client.FetchBrowsePage(c.Request.Context(), col, collectsource.BrowseParams{T: t, WD: wd}, page)
	if err != nil {
		a.writeUnreachable(c, err)
		return
	}

	binding := row.Binding
	bound := func(remoteTypeID string) *int64 {
		if v, exists := binding[remoteTypeID]; exists {
			n := v
			return &n
		}
		return nil
	}

	categories := make([]categoryView, 0, len(browse.Categories))
	for _, c := range browse.Categories {
		categories = append(categories, categoryView{ID: c.ID, Name: c.Name, TypeID: bound(c.ID)})
	}
	items := make([]browseItemView, 0, len(browse.Items))
	for _, it := range browse.Items {
		items = append(items, browseItemView{
			RemoteID:       it.RemoteID,
			Name:           it.Name,
			RemoteTypeID:   it.RemoteTypeID,
			RemoteTypeName: it.RemoteTypeName,
			Extra:          it.Extra,
			Time:           it.Time,
			BoundTypeID:    bound(it.RemoteTypeID),
		})
	}

	// local_types is always an array (never null), matching v11's array_values
	// decoding even when the local-type store is absent (待联调).
	localTypes := []localTypeView{}
	if a.types != nil {
		lt, lerr := a.types.ListByMid(c.Request.Context(), col.Mid)
		if lerr != nil {
			a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
			return
		}
		localTypes = make([]localTypeView, 0, len(lt))
		for _, t := range lt {
			localTypes = append(localTypes, localTypeView{ID: t.ID, Name: t.Name, PID: t.PID})
		}
	}

	response.OkWithData(gin.H{
		"pagination":  gin.H{"page": browse.Page, "pagecount": browse.PageCount, "total": browse.Total},
		"categories":  categories,
		"items":       items,
		"local_types": localTypes,
	}, c)
}

// Categories handles GET /admin/collects/:id/categories: fetch the remote
// category list with each remote id annotated with the bound local type_id
// (null when unbound), v11 Collect::categories. Coarse point: collect.read.
func (a *SourceApi) Categories(c *gin.Context) {
	if !a.authorized(c, collectActionCategories) {
		return
	}
	col, row, ok := a.findRaw(c)
	if !ok {
		return
	}

	remote, err := a.client.FetchCategories(c.Request.Context(), col)
	if err != nil {
		a.writeUnreachable(c, err)
		return
	}

	binding := row.Binding
	items := make([]categoryView, 0, len(remote))
	for _, c := range remote {
		var typeID *int64
		if v, exists := binding[c.ID]; exists {
			n := v
			typeID = &n
		}
		items = append(items, categoryView{ID: c.ID, Name: c.Name, TypeID: typeID})
	}
	response.OkWithData(gin.H{"items": items}, c)
}

// --- view shapes ---

type categoryView struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	TypeID *int64 `json:"type_id"`
}

type browseItemView struct {
	RemoteID       string `json:"remote_id"`
	Name           string `json:"name"`
	RemoteTypeID   string `json:"remote_type_id"`
	RemoteTypeName string `json:"remote_type_name"`
	Extra          string `json:"extra"`
	Time           string `json:"time"`
	BoundTypeID    *int64 `json:"bound_type_id"`
}

type localTypeView struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	PID  int64  `json:"pid"`
}

// --- helpers ---

// authorized resolves the actor and applies the coarse collect.read point check
// (default deny). It returns true when the actor holds the action, or writes
// the failure response and returns false.
func (a *SourceApi) authorized(c *gin.Context, action permissions.Action) bool {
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

// findRaw parses the :id path parameter and loads the saved row. A non-numeric
// id is 404 (v11 pins `:id` to `\d+`); a missing row is 404 not_found.
func (a *SourceApi) findRaw(c *gin.Context) (collectsource.Collect, *collectcfg.Row, bool) {
	raw := c.Param("id")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		a.writeError(c, http.StatusNotFound, "not_found", "资源站不存在")
		return collectsource.Collect{}, nil, false
	}
	if a.store == nil {
		a.writeError(c, http.StatusNotFound, "not_found", "资源站不存在")
		return collectsource.Collect{}, nil, false
	}
	row, err := a.store.Find(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, collectcfg.ErrNotFound) {
			a.writeError(c, http.StatusNotFound, "not_found", "资源站不存在")
			return collectsource.Collect{}, nil, false
		}
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return collectsource.Collect{}, nil, false
	}
	return toSourceCollect(row), row, true
}

// browseParams reads and validates the pg/t/wd query params of remote-items
// (v11 CollectBrowseService::remoteItems). pg is strictPosInt, t is the remote
// type id (digit/word, not all zeros), wd is a keyword without Cc control chars.
func (a *SourceApi) browseParams(c *gin.Context) (page int, t, wd string, ok bool) {
	page = 1
	if raw := c.Query("pg"); raw != "" {
		n, valid := strictPosIntStr(raw)
		if !valid {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, "", "", false
		}
		page = n
	}
	if raw := c.Query("t"); raw != "" {
		if !remoteTypeIDRe.MatchString(raw) || strings.Trim(raw, "0") == "" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, "", "", false
		}
		t = raw
	}
	if raw := c.Query("wd"); raw != "" {
		if utf8.RuneCountInString(raw) > maxWDLength || hasCcChar(raw) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, "", "", false
		}
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			wd = trimmed
		}
	}
	return page, t, wd, true
}

// toSourceCollect maps the persisted collect row to the connection context the
// source client needs.
func toSourceCollect(row *collectcfg.Row) collectsource.Collect {
	return collectsource.Collect{
		URL:    row.URL,
		Type:   row.Type,
		AppID:  row.AppID,
		AppKey: row.AppKey,
		Param:  row.Param,
		Mid:    row.Mid,
	}
}

// classifyCheckError maps a source-slice error to the v11 fixed classification
// word. The source slice collapses blocked/network/too-large onto the single
// ErrUnreachable sentinel before it reaches this adapter, so the adapter can
// only distinguish parse from the collapsed remainder; the remainder is
// classified as "network" here. The full four-way split needs the
// transport-boundary error and belongs to the sitecheck slice; this placeholder
// classification only exercises the health-recording callback contract.
func classifyCheckError(err error) CheckError {
	var pe *collectsource.ParseError
	if errors.As(err, &pe) {
		return CheckErrorParse
	}
	return CheckErrorNetwork
}

// writeUnreachable maps an outbound/parse failure to 502
// collect_source_unreachable. Only a parse failure carries diagnosis detail:
// the already-masked URL and the sanitized response prefix (never the raw
// appkey); every other failure stays cause-agnostic (v11 issue #226).
func (a *SourceApi) writeUnreachable(c *gin.Context, err error) {
	data := gin.H{"error": collectsource.CodeUnreachable}
	msg := "资源站不可达"
	var pe *collectsource.ParseError
	if errors.As(err, &pe) {
		data["reason"] = pe.Reason
		data["url"] = pe.URL
		data["response"] = pe.Snippet
		msg = pe.Error()
	}
	c.AbortWithStatusJSON(http.StatusBadGateway, response.Response{
		Code: response.ERROR,
		Data: data,
		Msg:  msg,
	})
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status.
func (a *SourceApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// --- input validation (mirrors v11 CollectService/CollectBrowseService) ---

var errValidation = errors.New("source: validation_failed")

const (
	appFieldMax    = 60
	paramMaxLength = 255
	urlMaxLength   = 255
	maxWDLength    = 100
)

// isAllowedMid mirrors collectcfg.AllowedMids.
func isAllowedMid(mid int) bool {
	for _, a := range collectcfg.AllowedMids {
		if a == mid {
			return true
		}
	}
	return false
}

// remoteTypeIDRe mirrors v11 CollectRunOverrides::normalizeRemoteTypeId (the
// all-zero guard is applied separately via strings.Trim).
var remoteTypeIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)

// validateProbeURL mirrors v11 CollectService::assertUrl for the unsaved probe:
// absolute http(s), trimmed, bounded, without format/control characters or
// whitespace.
func validateProbeURL(value string) (string, error) {
	v := strings.TrimSpace(value)
	if v == "" {
		return "", errValidation
	}
	if utf8.RuneCountInString(v) > urlMaxLength {
		return "", errValidation
	}
	if hasFormatChar(v) || strings.IndexFunc(v, unicode.IsSpace) >= 0 {
		return "", errValidation
	}
	u, err := url.Parse(v)
	if err != nil {
		return "", errValidation
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errValidation
	}
	return v, nil
}

// validateGuarded mirrors v11 assertGuardedString: trim, cap rune length, and
// reject format/control characters.
func validateGuarded(value string, maxLen int) (string, error) {
	v := strings.TrimSpace(value)
	if utf8.RuneCountInString(v) > maxLen || hasFormatChar(v) {
		return "", errValidation
	}
	return v, nil
}

// hasFormatChar mirrors v11 FormatCharGuard::hasDisallowedChar: ASCII control
// chars (0x00-0x1F) + DEL (0x7F), Unicode line/paragraph separators
// (U+2028/U+2029), and every Cf format char except ZWNJ (U+200C), ZWJ (U+200D)
// and soft hyphen (U+00AD).
func hasFormatChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == '\u2028' || r == '\u2029' {
			return true
		}
		if unicode.Is(unicode.Cf, r) {
			switch r {
			case '\u200C', '\u200D', '\u00AD':
				// explicitly allowed format chars
			default:
				return true
			}
		}
	}
	return false
}

// hasCcChar mirrors v11 `\p{Cc}` (used by CollectBrowseService for wd): C0
// controls (U+0000-U+001F), DEL (U+007F) and C1 controls (U+0080-U+009F).
func hasCcChar(s string) bool {
	for _, r := range s {
		if (r >= 0x00 && r <= 0x1F) || (r >= 0x7F && r <= 0x9F) {
			return true
		}
	}
	return false
}

// strictPosIntStr mirrors v11 strictPosInt for query strings: a digit-only
// string without a leading zero (except "0") whose value is > 0. Rejects "0",
// "00", "01", "+1", "-1", "1.5", "1e3", etc.
func strictPosIntStr(s string) (int, bool) {
	if s == "" || !strictDigits(s) {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// strictDigits reports whether s is a digit-only string without a leading zero
// (except the single "0"), mirroring v11 ctype_digit + leading-zero guard.
func strictDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s == "0" || s[0] != '0'
}

// --- JSON body binding ---

// bindProbeJSON reads the request body once, rejects any top-level key not in
// the v11 probeInput whitelist, rejects an explicit JSON null for every field
// except `type` (null = auto-detect), and decodes into dst.
func bindProbeJSON(c *gin.Context, dst *testInput) error {
	data, err := c.GetRawData()
	if err != nil {
		return err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	for k := range raw {
		if !isProbeKey(k) {
			return &unknownKeyError{key: k}
		}
		if k == "type" {
			continue
		}
		if isJSONNull(raw[k]) {
			return &nullValueError{key: k}
		}
	}
	return json.Unmarshal(data, dst)
}

// isProbeKey reports whether k is one of the probeInput whitelist keys.
func isProbeKey(k string) bool {
	for _, a := range probeAllowedKeys {
		if k == a {
			return true
		}
	}
	return false
}

// isJSONNull reports whether raw is the JSON literal null (optionally with
// surrounding whitespace).
func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// nullValueError marks an explicit JSON null for a non-nullable key; the caller
// maps it to validation_failed (v11 array_key_exists + strict type checks).
type nullValueError struct{ key string }

func (e *nullValueError) Error() string { return "source: null value for key " + e.key }

// unknownKeyError marks a probeInput whitelist failure; the caller maps it to
// validation_failed (422).
type unknownKeyError struct{ key string }

func (e *unknownKeyError) Error() string { return "source: unknown key " + e.key }
