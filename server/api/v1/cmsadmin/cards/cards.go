// Package cards is the HTTP adapter for the D09 后台卡密运营 slice
// (v11 app/admin/controller/Card.php, reference/raw/routes.tsv 378-381). It
// maps the already-implemented service/trade/cards.AdminService
// (BatchCreate/List/ExportCsv/DeleteMany/DeleteAll) to the /admin/cards route
// family:
//
//	POST   /admin/cards        card.manage — batch generation, the one window
//	                            where plaintext passwords are ever returned
//	GET    /admin/cards        card.read   — filtered, paginated list (id DESC)
//	GET    /admin/cards/export card.read   — filtered CSV download (no pagination)
//	DELETE /admin/cards        card.delete — physical delete by ids, or the
//	                            all=true+confirm full-clear branch
//
// The coarse permission points card.manage/read/delete (cards.PermCardManage /
// PermCardRead / PermCardDelete) are enforced here against the actor's Casbin
// permission set BEFORE any service call, mirroring v11 AdminPermission. The
// adapter itself never touches the Store: it only resolves the actor, validates
// the request shape and maps the service's sentinel errors.
//
// The response envelope is the admin-side GVA envelope (code/data/msg, matching
// cmsadmin.ConfigApi and cmsadmin.AdminApi), except the two CSV download paths
// which return the raw v11-format CSV body with a Content-Disposition
// attachment. The v11 frontend-native status/error/message/trace_id envelope is
// applied by the integration wiring, not here (raw/gva.md 信封口径).
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitCardsRouter exposes the route group for
// mounting and tests.
package cards

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	cardsvc "github.com/flipped-aurora/gin-vue-admin/server/service/trade/cards"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the card.* permission points (v11 routes.tsv
// 378-381: card.manage / card.read / card.delete). A role holding a point
// carries exactly these (path, method) policies; the super-admin Wildcard
// authorizes all of them via Set.Allows.
var (
	cardBatchAction  = permissions.Action{Path: "/admin/cards/batch", Method: http.MethodPost}
	cardListAction   = permissions.Action{Path: "/admin/cards", Method: http.MethodGet}
	cardExportAction = permissions.Action{Path: "/admin/cards/export", Method: http.MethodGet}
	cardDeleteAction = permissions.Action{Path: "/admin/cards", Method: http.MethodDelete}
)

// pageMax is v11 Pagination::PAGE_MAX (1e9): page above it is validation_failed,
// which also prevents the (page-1)*per_page offset from overflowing.
const pageMax = 1000000000

// perPageMax is the v11 Pagination per_page upper bound (100).
const perPageMax = 100

// batchCountMax is the v11 AdminCardBatchCreateValidate count upper bound.
const batchCountMax = 1000

// idsMax is the v11 CardIdsValidate ids length upper bound.
const idsMax = 1000

// maxCardID is the v11 CardIdsValidate ids.*.between upper bound
// (card.id integer unsigned, 4294967295).
const maxCardID = 4294967295

// deleteAllConfirm is the v11 Card::DELETE_ALL_CONFIRM exact value required to
// run the destructive full-clear branch.
const deleteAllConfirm = "DELETE_ALL_CARDS"

// wdMax is the v11 CardListValidate wd max length (mb_strlen).
const wdMax = 100

// cardCharsets are the v11 no_charset/pwd_charset enum values.
var cardCharsets = []string{"mixed", "letter", "number"}

// timeValues are the v11 `time` filter enum values.
var timeValues = []string{"latest", "today", "week", "month"}

// listFilterKeys are the GET /admin/cards filter query keys (v11
// Card::listFilterKeys).
var listFilterKeys = map[string]bool{
	"sale_status": true, "use_status": true, "time": true, "wd": true,
}

// listQueryKeys are the GET /admin/cards query keys (filters + pagination).
var listQueryKeys = map[string]bool{
	"sale_status": true, "use_status": true, "time": true, "wd": true,
	"page": true, "per_page": true,
}

// AdminService is the minimal slice of cards.AdminService this adapter needs.
// A concrete *cards.AdminService satisfies it; defining the interface here
// keeps the adapter decoupled from the service's full surface and lets tests
// inject a spy for the error path.
type AdminService interface {
	BatchCreate(ctx context.Context, count int, money string, points int64, noCharset, pwdCharset string) ([]cardsvc.BatchCard, error)
	List(ctx context.Context, filters cardsvc.CardFilters, page, perPage int) ([]cardsvc.AdminCard, int64, error)
	ExportCsv(ctx context.Context, filters cardsvc.CardFilters) (string, error)
	DeleteMany(ctx context.Context, ids []int64) (int64, error)
	DeleteAll(ctx context.Context) (int64, error)
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything.
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// CardsApi is the HTTP adapter for the /admin/cards route family.
type CardsApi struct {
	svc   AdminService
	actor ActorResolver
}

// NewCardsApi builds the adapter. svc and actor are required: a nil actor
// forces default deny (403), and a nil svc is a programming error surfaced as
// 500 on first use.
func NewCardsApi(svc AdminService, actor ActorResolver) *CardsApi {
	return &CardsApi{svc: svc, actor: actor}
}

// InitCardsRouter mounts the /admin/cards route family (reference/raw/
// routes.tsv 378-381) onto the given router group. The caller owns the group
// prefix (/admin) and the JWT + permission middleware upstream.
func InitCardsRouter(group *gin.RouterGroup, api *CardsApi) {
	group.POST("cards/batch", api.Batch)
	group.GET("cards", api.List)
	group.GET("cards/export", api.Export)
	group.DELETE("cards", api.Delete)
}

// batchItemDTO is the wire shape of one generated card in the JSON batch
// response (v11 CardService::batchCreate): no/password/money/points. Password
// is the plaintext — returned exactly once here.
type batchItemDTO struct {
	No       string `json:"no"`
	Password string `json:"password"`
	Money    string `json:"money"`
	Points   int64  `json:"points"`
}

// cardDTO is the wire shape of a list row (v11 CardService::list columns
// id/no/money/points/use_status/sale_status/user_id/used_at/created_at). It
// deliberately carries no password hash — v11 never echoes the stored hash.
type cardDTO struct {
	ID         int64  `json:"id"`
	No         string `json:"no"`
	Money      string `json:"money"`
	Points     int64  `json:"points"`
	UseStatus  int8   `json:"use_status"`
	SaleStatus int8   `json:"sale_status"`
	UserID     uint64 `json:"user_id"`
	UsedAt     string `json:"used_at"`
	CreatedAt  string `json:"created_at"`
}

// toDTO projects a service AdminCard into the wire view.
func toDTO(c cardsvc.AdminCard) cardDTO {
	return cardDTO{
		ID:         c.ID,
		No:         c.No,
		Money:      c.Money,
		Points:     c.Points,
		UseStatus:  c.UseStatus,
		SaleStatus: c.SaleStatus,
		UserID:     c.UserID,
		UsedAt:     c.UsedAt,
		CreatedAt:  c.CreatedAt,
	}
}

// batchInput is the parsed POST /admin/cards/batch body.
type batchInput struct {
	Count      int
	Money      string
	Points     int64
	NoCharset  string
	PwdCharset string
	Format     string
}

// Batch handles POST /admin/cards/batch. Coarse point: card.manage. It
// generates count cards and returns them; format=csv returns the one-time
// plaintext-password CSV attachment, otherwise the JSON items array.
func (a *CardsApi) Batch(c *gin.Context) {
	if _, ok := a.authorized(c, cardBatchAction); !ok {
		return
	}
	in, ok := a.parseBatch(c)
	if !ok {
		return
	}
	created, err := a.svc.BatchCreate(c.Request.Context(), in.Count, in.Money, in.Points, in.NoCharset, in.PwdCharset)
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if in.Format == "csv" {
		a.writeCSV(c, cardsvc.FormatBatchCsv(created), "card_batch_"+time.Now().Format("2006-01-02")+".csv")
		return
	}
	items := make([]batchItemDTO, 0, len(created))
	for _, c := range created {
		items = append(items, batchItemDTO{No: c.No, Password: c.Password, Money: c.Money, Points: c.Points})
	}
	response.OkWithData(gin.H{"items": items}, c)
}

// List handles GET /admin/cards: filtered, paginated (id DESC) with
// {items, pagination:{page, per_page, total, total_pages}} (v11
// ApiResponse::paginated). Coarse point: card.read.
func (a *CardsApi) List(c *gin.Context) {
	if _, ok := a.authorized(c, cardListAction); !ok {
		return
	}
	filters, page, perPage, ok := a.parseListQuery(c)
	if !ok {
		return
	}
	items, total, err := a.svc.List(c.Request.Context(), filters, page, perPage)
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	out := make([]cardDTO, 0, len(items))
	for _, it := range items {
		out = append(out, toDTO(it))
	}
	totalPages := int64(0)
	if perPage > 0 {
		totalPages = (total + int64(perPage) - 1) / int64(perPage)
	}
	response.OkWithData(gin.H{
		"items": out,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       total,
			"total_pages": totalPages,
		},
	}, c)
}

// Export handles GET /admin/cards/export: the same filters as List (no
// page/per_page — export is unpaginated) as a raw CSV attachment. Coarse
// point: card.read.
func (a *CardsApi) Export(c *gin.Context) {
	if _, ok := a.authorized(c, cardExportAction); !ok {
		return
	}
	filters, ok := a.parseExportQuery(c)
	if !ok {
		return
	}
	content, err := a.svc.ExportCsv(c.Request.Context(), filters)
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	a.writeCSV(c, content, "card_"+time.Now().Format("2006-01-02")+".csv")
}

// Delete handles DELETE /admin/cards: physical delete. Two mutually exclusive
// branches (v11 Card::destroyBatch): {ids:[...]} deletes by id (missing ids
// ignored), {all:true,confirm:"DELETE_ALL_CARDS"} clears the whole table.
// Coarse point: card.delete.
func (a *CardsApi) Delete(c *gin.Context) {
	if _, ok := a.authorized(c, cardDeleteAction); !ok {
		return
	}
	isAll, ids, ok := a.parseDelete(c)
	if !ok {
		return
	}
	var (
		deleted int64
		err     error
	)
	if isAll {
		deleted, err = a.svc.DeleteAll(c.Request.Context())
	} else {
		deleted, err = a.svc.DeleteMany(c.Request.Context(), ids)
	}
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	response.OkWithData(gin.H{"deleted": deleted}, c)
}

// authorized resolves the actor (identity + permission set) and applies the
// coarse permission-point check for the endpoint's action. It returns the set,
// or writes the failure response (401 unauthorized / 403 forbidden) and
// returns ok=false. It runs before any validation and before any service call.
func (a *CardsApi) authorized(c *gin.Context, action permissions.Action) (*permissions.Set, bool) {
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

// invalid writes the 422 validation_failed envelope.
func (a *CardsApi) invalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// decodeJSONObject reads the request body as a JSON object with numbers as
// json.Number (so integer ids/points/count keep exactness). It returns
// (nil, false) for a malformed body or a non-object top level.
func decodeJSONObject(c *gin.Context) (map[string]any, bool) {
	dec := json.NewDecoder(c.Request.Body)
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, false
	}
	return m, true
}

// parseBatch validates the POST /admin/cards/batch body against
// AdminCardBatchCreateValidate + the controller's array_diff_key unknown-key
// check: count (int 1..1000), money (number >= 0, rendered as the decimal(12,2)
// string), points (int >= 0) required; no_charset/pwd_charset/format optional
// enum strings (empty = default). Unknown keys are 422.
func (a *CardsApi) parseBatch(c *gin.Context) (batchInput, bool) {
	var in batchInput
	body, ok := decodeJSONObject(c)
	if !ok {
		a.invalid(c)
		return in, false
	}
	allowed := map[string]bool{
		"count": true, "money": true, "points": true,
		"no_charset": true, "pwd_charset": true, "format": true,
	}
	for k := range body {
		if !allowed[k] {
			a.invalid(c)
			return in, false
		}
	}

	raw, present := body["count"]
	if !present {
		a.invalid(c)
		return in, false
	}
	n, ok := int64Field(raw)
	if !ok || n < 1 || n > batchCountMax {
		a.invalid(c)
		return in, false
	}
	in.Count = int(n)

	raw, present = body["money"]
	if !present {
		a.invalid(c)
		return in, false
	}
	m, ok := numberField(raw)
	if !ok || m < 0 {
		a.invalid(c)
		return in, false
	}
	in.Money = formatMoney(m)

	raw, present = body["points"]
	if !present {
		a.invalid(c)
		return in, false
	}
	p, ok := int64Field(raw)
	if !ok || p < 0 {
		a.invalid(c)
		return in, false
	}
	in.Points = p

	in.NoCharset = "mixed"
	if raw, present := body["no_charset"]; present {
		s, ok := stringField(raw)
		if !ok || (s != "" && !inStrings(s, cardCharsets)) {
			a.invalid(c)
			return in, false
		}
		if s != "" {
			in.NoCharset = s
		}
	}

	in.PwdCharset = "mixed"
	if raw, present := body["pwd_charset"]; present {
		s, ok := stringField(raw)
		if !ok || (s != "" && !inStrings(s, cardCharsets)) {
			a.invalid(c)
			return in, false
		}
		if s != "" {
			in.PwdCharset = s
		}
	}

	in.Format = "json"
	if raw, present := body["format"]; present {
		s, ok := stringField(raw)
		if !ok || (s != "" && s != "json" && s != "csv") {
			a.invalid(c)
			return in, false
		}
		if s != "" {
			in.Format = s
		}
	}

	return in, true
}

// parseListQuery validates the GET /admin/cards query string against
// CardListValidate + the controller's unknown-key check and builds the
// CardFilters. Unknown keys, out-of-range status/page/per_page, bad enums and
// over-long wd are 422.
func (a *CardsApi) parseListQuery(c *gin.Context) (cardsvc.CardFilters, int, int, bool) {
	var filters cardsvc.CardFilters
	q := c.Request.URL.Query()
	for k := range q {
		if !listQueryKeys[k] {
			a.invalid(c)
			return filters, 0, 0, false
		}
	}

	if v, present := q["sale_status"]; present {
		n, ok := parseStatus(v)
		if !ok {
			a.invalid(c)
			return filters, 0, 0, false
		}
		n8 := int8(n)
		filters.SaleStatus = &n8
	}
	if v, present := q["use_status"]; present {
		n, ok := parseStatus(v)
		if !ok {
			a.invalid(c)
			return filters, 0, 0, false
		}
		n8 := int8(n)
		filters.UseStatus = &n8
	}
	if v, present := q["time"]; present {
		s := v[0]
		if !inStrings(s, timeValues) {
			a.invalid(c)
			return filters, 0, 0, false
		}
		filters.Time = s
	}
	if v, present := q["wd"]; present {
		s := v[0]
		if utf8.RuneCountInString(s) > wdMax {
			a.invalid(c)
			return filters, 0, 0, false
		}
		filters.Wd = s
	}

	page, perPage := 1, 20
	if v, present := q["page"]; present {
		n, err := strconv.Atoi(v[0])
		if err != nil || n < 1 || n > pageMax {
			a.invalid(c)
			return filters, 0, 0, false
		}
		page = n
	}
	if v, present := q["per_page"]; present {
		n, err := strconv.Atoi(v[0])
		if err != nil || n < 1 || n > perPageMax {
			a.invalid(c)
			return filters, 0, 0, false
		}
		perPage = n
	}

	return filters, page, perPage, true
}

// parseExportQuery validates the GET /admin/cards/export query string (same
// filters, no page/per_page) and builds the CardFilters.
func (a *CardsApi) parseExportQuery(c *gin.Context) (cardsvc.CardFilters, bool) {
	var filters cardsvc.CardFilters
	q := c.Request.URL.Query()
	for k := range q {
		if !listFilterKeys[k] {
			a.invalid(c)
			return filters, false
		}
	}

	if v, present := q["sale_status"]; present {
		n, ok := parseStatus(v)
		if !ok {
			a.invalid(c)
			return filters, false
		}
		n8 := int8(n)
		filters.SaleStatus = &n8
	}
	if v, present := q["use_status"]; present {
		n, ok := parseStatus(v)
		if !ok {
			a.invalid(c)
			return filters, false
		}
		n8 := int8(n)
		filters.UseStatus = &n8
	}
	if v, present := q["time"]; present {
		s := v[0]
		if !inStrings(s, timeValues) {
			a.invalid(c)
			return filters, false
		}
		filters.Time = s
	}
	if v, present := q["wd"]; present {
		s := v[0]
		if utf8.RuneCountInString(s) > wdMax {
			a.invalid(c)
			return filters, false
		}
		filters.Wd = s
	}

	return filters, true
}

// parseDelete validates the DELETE /admin/cards body against the two mutually
// exclusive validators (CardDeleteAllValidate / CardIdsValidate) + the
// controller's array_diff_key checks. It returns isAll=true for the full-clear
// branch, otherwise the validated ids.
func (a *CardsApi) parseDelete(c *gin.Context) (bool, []int64, bool) {
	body, ok := decodeJSONObject(c)
	if !ok {
		a.invalid(c)
		return false, nil, false
	}

	if _, hasAll := body["all"]; hasAll {
		for k := range body {
			if k != "all" && k != "confirm" {
				a.invalid(c)
				return false, nil, false
			}
		}
		b, ok := boolField(body["all"])
		if !ok || !b {
			a.invalid(c)
			return false, nil, false
		}
		s, ok := stringField(body["confirm"])
		if !ok || s != deleteAllConfirm {
			a.invalid(c)
			return false, nil, false
		}
		return true, nil, true
	}

	for k := range body {
		if k != "ids" {
			a.invalid(c)
			return false, nil, false
		}
	}
	raw, present := body["ids"]
	if !present {
		a.invalid(c)
		return false, nil, false
	}
	arr, ok := raw.([]any)
	if !ok || len(arr) < 1 || len(arr) > idsMax {
		a.invalid(c)
		return false, nil, false
	}
	ids := make([]int64, 0, len(arr))
	for _, e := range arr {
		n, ok := int64Field(e)
		if !ok || n < 1 || n > maxCardID {
			a.invalid(c)
			return false, nil, false
		}
		ids = append(ids, n)
	}
	return false, ids, true
}

// parseStatus parses a sale_status/use_status query value: it must be exactly
// 0 or 1 (v11 CardListValidate in:0,1).
func parseStatus(v []string) (int, bool) {
	if len(v) == 0 {
		return 0, false
	}
	n, err := strconv.Atoi(v[0])
	if err != nil || (n != 0 && n != 1) {
		return 0, false
	}
	return n, true
}

// int64Field parses a JSON value as an exact integer (json.Number). ok=false
// when the value is not a JSON number or has a fractional part.
func int64Field(v any) (int64, bool) {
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

// numberField parses a JSON value as a non-string number (json.Number).
func numberField(v any) (float64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := n.Float64()
	if err != nil {
		return 0, false
	}
	return f, true
}

// stringField extracts a JSON string value.
func stringField(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

// boolField extracts a JSON boolean value.
func boolField(v any) (bool, bool) {
	b, ok := v.(bool)
	return b, ok
}

// formatMoney renders money as the fixed two-decimal string v11 stores
// (PHP number_format with 2 decimals and no thousands separator). Money is
// non-negative, so no sign handling is needed.
func formatMoney(v float64) string {
	return fmt.Sprintf("%.2f", v)
}

// inStrings reports whether s is one of list.
func inStrings(s string, list []string) bool {
	for _, x := range list {
		if s == x {
			return true
		}
	}
	return false
}

// writeCSV writes the raw CSV body with the v11 attachment headers
// (Content-Type text/csv, Content-Disposition attachment). The body is emitted
// verbatim (no JSON envelope).
func (a *CardsApi) writeCSV(c *gin.Context, content, filename string) {
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	c.Data(http.StatusOK, "text/csv", []byte(content))
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, so machine code
// and human-readable text stay separate (mirrors cmsadmin.ConfigApi).
func (a *CardsApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
