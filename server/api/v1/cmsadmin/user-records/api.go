package userrecords

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the user_record.* permission points (v11
// reference/raw/routes.tsv 247-248). A role holding a point carries exactly
// these (path, method) policies, and the super-admin Wildcard authorizes both
// via Set.Allows.
var (
	recordListAction   = permissions.Action{Path: "/admin/user-records", Method: http.MethodGet}
	recordDeleteAction = permissions.Action{Path: "/admin/user-records", Method: http.MethodDelete}
)

// RecordsService is the minimal slice of the admin user-record service this
// adapter needs. A concrete *Service satisfies it; defining the interface here
// keeps the adapter decoupled and lets tests inject a spy for the error path.
type RecordsService interface {
	List(ctx context.Context, f Filter) (ListResult, error)
	Delete(ctx context.Context, ids []int64) (int64, error)
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// UserRecordsApi is the HTTP adapter for the /admin/user-records route family.
type UserRecordsApi struct {
	svc   RecordsService
	actor ActorResolver
}

// NewUserRecordsApi builds the adapter. svc and actor are required: a nil
// actor forces default deny (403) and a nil service is a programming error.
func NewUserRecordsApi(svc RecordsService, actor ActorResolver) *UserRecordsApi {
	return &UserRecordsApi{svc: svc, actor: actor}
}

// InitUserRecordsRouter mounts the /admin/user-records route family
// (reference/raw/routes.tsv 247-248) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream.
func InitUserRecordsRouter(group *gin.RouterGroup, api *UserRecordsApi) {
	group.GET("user-records", api.List)
	group.DELETE("user-records", api.Delete)
}

// List handles GET /admin/user-records: cross-user paginated list with the v11
// filter set (mid / type / user_id / from / to / page / per_page), ordered id
// DESC, enriched with user_name + title. Coarse point: user_record.read.
func (a *UserRecordsApi) List(c *gin.Context) {
	if !a.authorized(c, recordListAction) {
		return
	}
	f, ok := a.parseListQuery(c)
	if !ok {
		return
	}
	res, err := a.svc.List(c.Request.Context(), f)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	out := make([]Item, 0, len(res.Items))
	out = append(out, res.Items...)
	totalPages := int64(0)
	if f.PerPage > 0 {
		totalPages = (res.Total + int64(f.PerPage) - 1) / int64(f.PerPage)
	}
	response.OkWithData(gin.H{
		"items": out,
		"pagination": gin.H{
			"page":        f.Page,
			"per_page":    f.PerPage,
			"total":       res.Total,
			"total_pages": totalPages,
		},
	}, c)
}

// Delete handles DELETE /admin/user-records: batch physical delete of the
// given ids, returning the count actually deleted. Coarse point:
// user_record.delete.
func (a *UserRecordsApi) Delete(c *gin.Context) {
	if !a.authorized(c, recordDeleteAction) {
		return
	}
	ids, ok := a.parseDeleteIDs(c)
	if !ok {
		return
	}
	deleted, err := a.svc.Delete(c.Request.Context(), ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": deleted}, c)
}

// parseListQuery reads and validates the GET query string. Unknown keys and any
// non-strict / out-of-range value are 422 validation_failed (v11
// assertNoUnknownKeys + AdminUserRecordsListValidate + Pagination). from/to
// empty strings mean "not set" (v11 drops empty from/to values); the
// from/to pairing + 90-day range rules live in the service.
func (a *UserRecordsApi) parseListQuery(c *gin.Context) (Filter, bool) {
	f := Filter{Page: 1, PerPage: 20}
	raw := c.Request.URL.Query()
	for k := range raw {
		switch k {
		case "mid", "type", "user_id", "from", "to", "page", "per_page":
		default:
			a.invalid(c)
			return f, false
		}
	}

	if v, present := raw["mid"]; present {
		n, ok := parseQueryUint(v)
		if !ok || n > math.MaxUint8 {
			a.invalid(c)
			return f, false
		}
		m := uint8(n)
		f.Mid = &m
	}
	if v, present := raw["type"]; present {
		n, ok := parseQueryUint(v)
		if !ok || n > math.MaxUint8 {
			a.invalid(c)
			return f, false
		}
		t := uint8(n)
		f.Type = &t
	}
	if v, present := raw["user_id"]; present {
		n, ok := parseQueryUint(v)
		if !ok || n > math.MaxUint32 {
			a.invalid(c)
			return f, false
		}
		u := uint32(n)
		f.UserID = &u
	}

	if v, present := raw["from"]; present {
		s, ok := singleQuery(v)
		if !ok {
			a.invalid(c)
			return f, false
		}
		if s != "" {
			if _, ok := parseAdminDate(s); !ok {
				a.invalid(c)
				return f, false
			}
			f.From = s
		}
	}
	if v, present := raw["to"]; present {
		s, ok := singleQuery(v)
		if !ok {
			a.invalid(c)
			return f, false
		}
		if s != "" {
			if _, ok := parseAdminDate(s); !ok {
				a.invalid(c)
				return f, false
			}
			f.To = s
		}
	}

	if v, present := raw["page"]; present {
		n, ok := parseQueryUint(v)
		if !ok || n < 1 || n > pageMax {
			a.invalid(c)
			return f, false
		}
		f.Page = int(n)
	}
	if v, present := raw["per_page"]; present {
		n, ok := parseQueryUint(v)
		if !ok || n < 1 || n > perPageMax {
			a.invalid(c)
			return f, false
		}
		f.PerPage = int(n)
	}
	return f, true
}

// parseDeleteIDs reads and validates the DELETE body `{ids: int[]}` (v11
// UserRecordIdsValidate + ConcernsStrictIntegers.isList): ids must be present,
// a JSON list (not an object/null/string), 1..1000 items, each a strict
// positive integer fitting int64. Unknown body keys are ignored (Think validate
// validates only the ids field). String-form ids ("5") are rejected — JSON has
// a number type and the sibling cmsadmin slices accept JSON numbers only.
// Returns ok=false on any violation (422).
func (a *UserRecordsApi) parseDeleteIDs(c *gin.Context) ([]int64, bool) {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		a.invalid(c)
		return nil, false
	}

	var obj map[string]json.RawMessage
	if err := json.Unmarshal(body, &obj); err != nil {
		a.invalid(c)
		return nil, false
	}
	raw, ok := obj["ids"]
	if !ok {
		a.invalid(c)
		return nil, false
	}

	// Must be a JSON array (list), rejecting object/null/string/number forms.
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		a.invalid(c)
		return nil, false
	}

	var rawIDs []json.RawMessage
	if err := json.Unmarshal(trimmed, &rawIDs); err != nil {
		a.invalid(c)
		return nil, false
	}
	if len(rawIDs) == 0 || len(rawIDs) > idsMax {
		a.invalid(c)
		return nil, false
	}

	ids := make([]int64, 0, len(rawIDs))
	for _, rawID := range rawIDs {
		// Each element must be a JSON number: start with a digit (rejects
		// strings/objects/arrays/negatives/null). ParseInt then rejects any
		// fraction ("1.5") or exponent ("1e3") and the range check rejects 0.
		s := strings.TrimSpace(string(rawID))
		if s == "" || s[0] < '0' || s[0] > '9' {
			a.invalid(c)
			return nil, false
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n <= 0 {
			a.invalid(c)
			return nil, false
		}
		ids = append(ids, n)
	}
	return ids, true
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It writes the
// failure response (401 unauthorized / 403 forbidden) and returns ok=false
// before any validation or service access.
func (a *UserRecordsApi) authorized(c *gin.Context, action permissions.Action) bool {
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

// writeServiceError maps the service sentinel errors to v11 machine codes and
// HTTP statuses: validation_failed → 422; anything else → 500 internal_error.
func (a *UserRecordsApi) writeServiceError(c *gin.Context, err error) {
	switch Code(err) {
	case CodeValidationFailed:
		a.writeError(c, http.StatusUnprocessableEntity, CodeValidationFailed, "参数校验失败")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// invalid writes the 422 validation_failed envelope.
func (a *UserRecordsApi) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, CodeValidationFailed, "参数校验失败")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors cmsadmin.ConfigApi and the
// roles/arts/websites/user-groups slices).
func (a *UserRecordsApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// parseQueryUint parses a query value as a strict non-negative integer,
// requiring exactly one value (v11 strict_uint; the HTTP adapter rejects empty
// and leading-zero forms, matching the sibling cmsadmin slices).
func parseQueryUint(v []string) (uint64, bool) {
	if len(v) != 1 {
		return 0, false
	}
	return parseStrictUint(v[0])
}

// singleQuery returns the single query value for a key; more than one value is
// ambiguous and rejected.
func singleQuery(v []string) (string, bool) {
	if len(v) != 1 {
		return "", false
	}
	return v[0], true
}
