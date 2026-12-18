package live

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/category"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/channelwrite"
	"github.com/gin-gonic/gin"
)

// ChannelWriter is the live-channel write slice this adapter needs
// (create/update/delete/batch). A concrete *channelwrite.Service satisfies it.
type ChannelWriter interface {
	Create(ctx context.Context, p channelwrite.Patch) (*channelwrite.Detail, error)
	Update(ctx context.Context, id uint32, p channelwrite.Patch) (*channelwrite.Detail, error)
	Delete(ctx context.Context, ids []uint32) (int, error)
	Batch(ctx context.Context, ids []uint32, set channelwrite.BatchSet) (channelwrite.BatchResult, error)
}

// CategoryWriter is the live-category write slice this adapter needs
// (create/update/delete). A concrete *category.Service satisfies it. The read
// half (list/detail) is served by CategoryReader instead, because category.Service's
// own Detail/List carry no created_at/updated_at (the v11 contract requires both).
type CategoryWriter interface {
	Create(ctx context.Context, p category.Patch) (*category.Category, error)
	Update(ctx context.Context, id uint32, p category.Patch) (*category.Category, error)
	Delete(ctx context.Context, id uint32) (int, error)
}

// ChannelReader is the admin read slice for live channels (v11
// LiveService::list/detail): a paginated list of every channel (including
// disabled — the admin list has no status filter) and a full detail with
// hits*/hits_at/created_at/updated_at + urls + i18n. GormChannelReader is the
// production implementation (reader.go).
type ChannelReader interface {
	List(ctx context.Context, f AdminListFilter, page, perPage int) ([]AdminChannelListItem, int, error)
	Detail(ctx context.Context, id uint32) (*AdminChannel, error)
}

// CategoryReader is the admin read slice for live categories (v11
// LiveCategoryService::list/detail), returning the full 8-key shape including
// created_at/updated_at. GormCategoryReader is the production implementation
// (reader.go).
type CategoryReader interface {
	List(ctx context.Context, page, perPage int) ([]AdminCategory, int, error)
	Detail(ctx context.Context, id uint32) (*AdminCategory, error)
}

// AdminListFilter is the normalized GET /admin/lives filter (v11
// LiveListFilter): cate_id/status/wd, each nil when absent.
type AdminListFilter struct {
	CateID *uint32
	Status *uint8
	Wd     *string
}

// AdminChannelListItem is the admin list-item shape (v11 LiveService::
// formatListItem): identity, category, display fields, the four hit counters
// and updated_at — deliberately no sub/blurb/urls/content.
type AdminChannelListItem struct {
	ID        uint32  `json:"id"`
	CateID    uint32  `json:"cate_id"`
	Name      string  `json:"name"`
	En        string  `json:"en"`
	Status    uint8   `json:"status"`
	Sort      uint32  `json:"sort"`
	Level     uint8   `json:"level"`
	IsLocked  uint8   `json:"is_locked"`
	Pic       string  `json:"pic"`
	Hits      uint32  `json:"hits"`
	HitsDay   uint32  `json:"hits_day"`
	HitsWeek  uint32  `json:"hits_week"`
	HitsMonth uint32  `json:"hits_month"`
	UpdatedAt *string `json:"updated_at"`
}

// AdminChannelURL is one live_url row in the admin detail output (v11
// LiveService::detail's urls mapping: sort, quality, protocol, url).
type AdminChannelURL struct {
	Sort     int    `json:"sort"`
	Quality  string `json:"quality"`
	Protocol string `json:"protocol"`
	URL      string `json:"url"`
}

// AdminChannelI18n is one live_i18n translation in the admin detail output
// (v11 ContentI18nRepository::format over the name/sub/blurb/content whitelist).
type AdminChannelI18n struct {
	Name    string `json:"name"`
	Sub     string `json:"sub"`
	Blurb   string `json:"blurb"`
	Content string `json:"content"`
}

// AdminChannel is the admin detail shape (v11 LiveService::format + urls +
// i18n, OpenAPI `Live` schema). hits_at/created_at/updated_at are nullable
// strings (nil → JSON null) matching the `[string, "null"]` contract; the
// content column is a nullable TEXT read back as "" when NULL.
type AdminChannel struct {
	ID        uint32                      `json:"id"`
	CateID    uint32                      `json:"cate_id"`
	Name      string                      `json:"name"`
	Sub       string                      `json:"sub"`
	En        string                      `json:"en"`
	Pic       string                      `json:"pic"`
	Status    uint8                       `json:"status"`
	IsLocked  uint8                       `json:"is_locked"`
	Sort      uint32                      `json:"sort"`
	Level     uint8                       `json:"level"`
	Hits      uint32                      `json:"hits"`
	HitsDay   uint32                      `json:"hits_day"`
	HitsWeek  uint32                      `json:"hits_week"`
	HitsMonth uint32                      `json:"hits_month"`
	Blurb     string                      `json:"blurb"`
	Content   string                      `json:"content"`
	HitsAt    *string                     `json:"hits_at"`
	CreatedAt *string                     `json:"created_at"`
	UpdatedAt *string                     `json:"updated_at"`
	URLs      []AdminChannelURL           `json:"urls"`
	I18n      map[string]AdminChannelI18n `json:"i18n"`
}

// AdminCategory is the admin live-category shape (v11
// LiveCategoryService::format, OpenAPI `LiveCategory` schema): the eight keys
// id/name/en/pic/sort/status/created_at/updated_at.
type AdminCategory struct {
	ID        uint32  `json:"id"`
	Name      string  `json:"name"`
	En        string  `json:"en"`
	Pic       string  `json:"pic"`
	Sort      uint32  `json:"sort"`
	Status    uint8   `json:"status"`
	CreatedAt *string `json:"created_at"`
	UpdatedAt *string `json:"updated_at"`
}

// AdminApi is the HTTP adapter for the /admin/lives and /admin/live-categories
// route families.
type AdminApi struct {
	writer    ChannelWriter
	cat       CategoryWriter
	reader    ChannelReader
	catReader CategoryReader
	actor     ActorResolver
}

// NewAdminApi builds the adapter. writer/cat/reader/catReader are all required
// (a nil one is a programming error, panicking here exactly like the
// vod/admin and openapp/cards adapters do for their core services). actor may
// be nil to deny every request (default deny).
func NewAdminApi(writer ChannelWriter, cat CategoryWriter, reader ChannelReader, catReader CategoryReader, actor ActorResolver) *AdminApi {
	if writer == nil || cat == nil || reader == nil || catReader == nil {
		panic("live: nil service (writer/cat/reader/catReader are all required)")
	}
	return &AdminApi{writer: writer, cat: cat, reader: reader, catReader: catReader, actor: actor}
}

// InitAdminLiveRouter mounts the /admin/lives route family (reference/raw/
// routes.tsv 215–220) onto the given router group. The caller owns the group
// prefix (/admin) and the JWT + permission middleware upstream. Static
// sub-paths are declared before the :id param route so gin's static-over-param
// precedence is explicit.
func InitAdminLiveRouter(group *gin.RouterGroup, api *AdminApi) {
	group.GET("lives", api.ListChannels)
	group.POST("lives", api.CreateChannel)
	group.POST("lives/batch", api.BatchChannels)
	group.GET("lives/:id", api.DetailChannel)
	group.PUT("lives/:id", api.UpdateChannel)
	group.DELETE("lives", api.DeleteChannels)
}

// InitAdminLiveCategoryRouter mounts the /admin/live-categories route family
// (reference/raw/routes.tsv 210–214).
func InitAdminLiveCategoryRouter(group *gin.RouterGroup, api *AdminApi) {
	group.GET("live-categories", api.ListCategories)
	group.POST("live-categories", api.CreateCategory)
	group.GET("live-categories/:id", api.DetailCategory)
	group.PUT("live-categories/:id", api.UpdateCategory)
	group.DELETE("live-categories/:id", api.DeleteCategory)
}

// ==================================================================
// Admin channel endpoints.
// ==================================================================

// ListChannels handles GET /admin/lives. Coarse point: live.read. The query is
// page/per_page (LiveListValidate) plus the cate_id/status/wd filter
// (LiveListFilter); any other query key is 422. The admin list has no
// visibility filter — disabled channels are returned (v11 applyFilter only
// applies an explicit status filter).
func (a *AdminApi) ListChannels(c *gin.Context) {
	if !a.authorized(c, liveListAction) {
		return
	}
	filter, page, perPage, ok := a.listChannelsQuery(c)
	if !ok {
		return
	}
	items, total, err := a.reader.List(c.Request.Context(), filter, page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       total,
			"total_pages": totalPages(total, perPage),
		},
	}, c)
}

// CreateChannel handles POST /admin/lives. Coarse point: live.create. The body
// is the strict channel write DTO (channelwrite.Decode); the service re-runs
// every domain rule (cate_id required on create, urls protocol/scheme whitelist,
// i18n whitelist). The response is the full read-back detail (v11 save() →
// detail()), so hits*/hits_at/created_at/updated_at are present.
func (a *AdminApi) CreateChannel(c *gin.Context) {
	if !a.authorized(c, liveCreateAction) {
		return
	}
	full, ok := a.writeChannel(c, nil)
	if !ok {
		return
	}
	response.OkWithData(full, c)
}

// DetailChannel handles GET /admin/lives/:id. Coarse point: live.read. It is
// the admin read slice (no status filter — a disabled channel is still
// returned); a missing id is 404.
func (a *AdminApi) DetailChannel(c *gin.Context) {
	if !a.authorized(c, liveDetailAction) {
		return
	}
	id, ok := parsePathID(c, a)
	if !ok {
		return
	}
	detail, err := a.reader.Detail(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(detail, c)
}

// UpdateChannel handles PUT /admin/lives/:id. Coarse point: live.update. The
// body is the strict channel write DTO; a missing id is 404 (the service checks
// existence before merging). The response is the full read-back detail.
func (a *AdminApi) UpdateChannel(c *gin.Context) {
	if !a.authorized(c, liveUpdateAction) {
		return
	}
	id, ok := parsePathID(c, a)
	if !ok {
		return
	}
	full, ok := a.writeChannel(c, &id)
	if !ok {
		return
	}
	response.OkWithData(full, c)
}

// DeleteChannels handles DELETE /admin/lives. Coarse point: live.delete. The
// body is {ids:[...]} (LiveIdsValidate: non-empty list, ≤1000, each a strict
// positive integer); missing ids are ignored and the response carries the
// number actually deleted.
func (a *AdminApi) DeleteChannels(c *gin.Context) {
	if !a.authorized(c, liveDeleteAction) {
		return
	}
	ids, ok := a.decodeDeleteIDs(c)
	if !ok {
		return
	}
	deleted, err := a.writer.Delete(c.Request.Context(), ids)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"deleted": deleted}, c)
}

// BatchChannels handles POST /admin/lives/batch. Coarse point: live.update. The
// body is {ids, set} (channelwrite.DecodeBatch); set columns are
// status/is_locked/sort/cate_id. The response is {matched, updated, skipped,
// skipped_ids} (v11 LiveService::batch).
func (a *AdminApi) BatchChannels(c *gin.Context) {
	if !a.authorized(c, liveBatchAction) {
		return
	}
	raw, ok := readRawObject(c)
	if !ok {
		a.invalid(c)
		return
	}
	ids, set, err := channelwrite.DecodeBatch(raw)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	result, err := a.writer.Batch(c.Request.Context(), ids, set)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{
		"matched":     result.Matched,
		"updated":     result.Updated,
		"skipped":     0,
		"skipped_ids": []uint32{},
	}, c)
}

// ==================================================================
// Admin category endpoints.
// ==================================================================

// ListCategories handles GET /admin/live-categories: paginated (sort ASC, id
// ASC) with {items, pagination}. Coarse point: live_category.read.
func (a *AdminApi) ListCategories(c *gin.Context) {
	if !a.authorized(c, liveCatListAction) {
		return
	}
	page, perPage, ok := a.paginationQuery(c)
	if !ok {
		return
	}
	items, total, err := a.catReader.List(c.Request.Context(), page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       total,
			"total_pages": totalPages(total, perPage),
		},
	}, c)
}

// CreateCategory handles POST /admin/live-categories. Coarse point:
// live_category.create. The body is the strict category write DTO
// (category.Decode); name is required, en falls back to the injected slug. The
// response is the full read-back detail (created_at/updated_at included).
func (a *AdminApi) CreateCategory(c *gin.Context) {
	if !a.authorized(c, liveCatCreateAction) {
		return
	}
	full, ok := a.writeCategory(c, nil)
	if !ok {
		return
	}
	response.OkWithData(full, c)
}

// DetailCategory handles GET /admin/live-categories/:id. Coarse point:
// live_category.read. A missing id is 404.
func (a *AdminApi) DetailCategory(c *gin.Context) {
	if !a.authorized(c, liveCatDetailAction) {
		return
	}
	id, ok := parsePathID(c, a)
	if !ok {
		return
	}
	cat, err := a.catReader.Detail(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(cat, c)
}

// UpdateCategory handles PUT /admin/live-categories/:id. Coarse point:
// live_category.update. A missing id is 404.
func (a *AdminApi) UpdateCategory(c *gin.Context) {
	if !a.authorized(c, liveCatUpdateAction) {
		return
	}
	id, ok := parsePathID(c, a)
	if !ok {
		return
	}
	full, ok := a.writeCategory(c, &id)
	if !ok {
		return
	}
	response.OkWithData(full, c)
}

// DeleteCategory handles DELETE /admin/live-categories/:id. Coarse point:
// live_category.delete. It physically deletes the category and moves its
// channels to cate_id=0, returning the moved count; a missing id is 404.
func (a *AdminApi) DeleteCategory(c *gin.Context) {
	if !a.authorized(c, liveCatDeleteAction) {
		return
	}
	id, ok := parsePathID(c, a)
	if !ok {
		return
	}
	moved, err := a.cat.Delete(c.Request.Context(), id)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(gin.H{"moved": moved}, c)
}

// ==================================================================
// Binding helpers.
// ==================================================================

// writeChannel reads the raw request body, decodes it with channelwrite.Decode
// (strict unknown-key + shape validation), calls Create (id==nil) or Update,
// then reads back the full contract detail through the reader (v11 save() →
// detail()). The returned AdminChannel always carries hits*/hits_at/
// created_at/updated_at.
func (a *AdminApi) writeChannel(c *gin.Context, id *uint32) (*AdminChannel, bool) {
	raw, ok := readRawObject(c)
	if !ok {
		a.invalid(c)
		return nil, false
	}
	p, err := channelwrite.Decode(raw)
	if err != nil {
		a.writeServiceError(c, err)
		return nil, false
	}

	var liveID uint32
	if id == nil {
		detail, err := a.writer.Create(c.Request.Context(), p)
		if err != nil {
			a.writeServiceError(c, err)
			return nil, false
		}
		liveID = detail.Channel.ID
	} else {
		liveID = *id
		if _, err := a.writer.Update(c.Request.Context(), *id, p); err != nil {
			a.writeServiceError(c, err)
			return nil, false
		}
	}

	full, err := a.reader.Detail(c.Request.Context(), liveID)
	if err != nil {
		a.writeServiceError(c, err)
		return nil, false
	}
	return full, true
}

// writeCategory reads the raw request body, decodes it with category.Decode,
// calls Create (id==nil) or Update, then reads back the full contract detail
// through the category reader (v11 save() → detail()).
func (a *AdminApi) writeCategory(c *gin.Context, id *uint32) (*AdminCategory, bool) {
	raw, ok := readRawObject(c)
	if !ok {
		a.invalid(c)
		return nil, false
	}
	p, err := category.Decode(raw)
	if err != nil {
		a.writeServiceError(c, err)
		return nil, false
	}

	var catID uint32
	if id == nil {
		created, err := a.cat.Create(c.Request.Context(), p)
		if err != nil {
			a.writeServiceError(c, err)
			return nil, false
		}
		catID = created.ID
	} else {
		catID = *id
		if _, err := a.cat.Update(c.Request.Context(), *id, p); err != nil {
			a.writeServiceError(c, err)
			return nil, false
		}
	}

	full, err := a.catReader.Detail(c.Request.Context(), catID)
	if err != nil {
		a.writeServiceError(c, err)
		return nil, false
	}
	return full, true
}

// decodeDeleteIDs reads the DELETE /admin/lives body {ids:[...]} and validates
// it with the LiveIdsValidate rules (only the ids key, a non-empty list ≤1000,
// each a strict positive uint32). Any other key, a non-list ids, or an invalid
// element is 422.
func (a *AdminApi) decodeDeleteIDs(c *gin.Context) ([]uint32, bool) {
	raw, ok := readRawObject(c)
	if !ok {
		a.invalid(c)
		return nil, false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		a.invalid(c)
		return nil, false
	}
	for k := range obj {
		if k != "ids" {
			a.invalid(c)
			return nil, false
		}
	}
	idsRaw, present := obj["ids"]
	if !present || isJSONNull(idsRaw) {
		a.invalid(c)
		return nil, false
	}
	ids, err := decodeIDs(idsRaw)
	if err != nil {
		a.invalid(c)
		return nil, false
	}
	return ids, true
}

// decodeIDs mirrors v11 LiveIdsValidate::ids: a JSON list of 1..1000 strict
// positive integers within [1, 4294967295]. A native non-negative JSON integer
// or a digit-only JSON string without a leading zero qualifies (the same shape
// channelwrite.DecodeBatch accepts).
func decodeIDs(raw json.RawMessage) ([]uint32, error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '[' {
		return nil, errValidation
	}
	var items []json.RawMessage
	if err := json.Unmarshal(t, &items); err != nil {
		return nil, errValidation
	}
	if len(items) == 0 || len(items) > channelwrite.MaxBatchIDs {
		return nil, errValidation
	}
	ids := make([]uint32, len(items))
	for i, item := range items {
		v, ok := strictPosUint32(item)
		if !ok {
			return nil, errValidation
		}
		ids[i] = v
	}
	return ids, nil
}

// strictPosUint32 mirrors v11 ConcernsStrictIntegers::strictPosInt: a native
// non-negative JSON integer (bare digit sequence) or a digit-only JSON string
// without a leading zero, strictly > 0 and ≤ 4294967295.
func strictPosUint32(raw json.RawMessage) (uint32, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 {
		return 0, false
	}
	var s string
	switch t[0] {
	case '"':
		if err := json.Unmarshal(t, &s); err != nil {
			return 0, false
		}
	default:
		if !isDigits(t) {
			return 0, false
		}
		s = string(t)
	}
	if s == "" || s == "0" || (len(s) > 1 && s[0] == '0') {
		return 0, false
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil || n == 0 || n > channelwrite.MaxID {
		return 0, false
	}
	return uint32(n), true
}

// listChannelsQuery parses GET /admin/lives query into the filter + page/
// per_page. Allowed keys are page/per_page (LiveListValidate) plus
// cate_id/status/wd (LiveListFilter); any other key is 422 (v11
// Live::index unsets page/per_page then LiveListFilter::fromArray rejects
// unknown keys).
func (a *AdminApi) listChannelsQuery(c *gin.Context) (AdminListFilter, int, int, bool) {
	filter, ok := a.filterQuery(c)
	if !ok {
		return AdminListFilter{}, 0, 0, false
	}
	page, perPage, ok := a.paginationQuery(c)
	if !ok {
		return AdminListFilter{}, 0, 0, false
	}
	return filter, page, perPage, true
}

// filterQuery parses the cate_id/status/wd filter (v11 LiveListFilter::fromArray).
// Query values arrive as strings; cate_id/status use the strict-uint rule
// (digit-only, no leading zero unless "0"), wd is trimmed, ≤100 runes and free
// of format/control chars. page/per_page are skipped here (validated by
// paginationQuery); any other key is 422.
func (a *AdminApi) filterQuery(c *gin.Context) (AdminListFilter, bool) {
	q := c.Request.URL.Query()
	var f AdminListFilter
	for k, vs := range q {
		if len(vs) == 0 {
			continue
		}
		v := vs[0]
		switch k {
		case "page", "per_page":
			// handled by paginationQuery; not a filter key.
		case "cate_id":
			n, ok := strictUintQuery(v, channelwrite.MaxID)
			if !ok {
				a.invalid(c)
				return AdminListFilter{}, false
			}
			cid := n
			f.CateID = &cid
		case "status":
			n, ok := strictUintQuery(v, 1)
			if !ok {
				a.invalid(c)
				return AdminListFilter{}, false
			}
			st := uint8(n)
			f.Status = &st
		case "wd":
			wd := strings.Trim(v, " \t\n\r\x00\v")
			if utf8.RuneCountInString(wd) > 100 || hasDisallowedChar(wd) {
				a.invalid(c)
				return AdminListFilter{}, false
			}
			f.Wd = &wd
		default:
			a.invalid(c)
			return AdminListFilter{}, false
		}
	}
	return f, true
}

// strictUintQuery mirrors v11 LiveListFilter::isStrictUint for a query-string
// value: non-empty, every byte an ASCII digit, no leading zero unless the whole
// value is "0", and within [0, max]. (PHP's isStrictUint accepts an int, but
// GET query values are always strings here.)
func strictUintQuery(v string, max uint32) (uint32, bool) {
	if v == "" || !isDigitString(v) {
		return 0, false
	}
	if v != "0" && v[0] == '0' {
		return 0, false
	}
	n, err := strconv.ParseUint(v, 10, 64)
	if err != nil || n > uint64(max) {
		return 0, false
	}
	return uint32(n), true
}

// paginationQuery parses page/per_page with the LiveListValidate /
// LiveCategoryListValidate bounds.
func (a *AdminApi) paginationQuery(c *gin.Context) (int, int, bool) {
	page, perPage := defaultPage, defaultPerPage
	if raw, present := c.GetQuery("page"); present {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > pageMax {
			a.invalid(c)
			return 0, 0, false
		}
		page = n
	}
	if raw, present := c.GetQuery("per_page"); present {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > perPageMax {
			a.invalid(c)
			return 0, 0, false
		}
		perPage = n
	}
	return page, perPage, true
}

// writeServiceError maps a reused-service/reader error to a v11 machine code
// and HTTP status for the admin endpoints. The write/category slices carry
// their own machine codes; the readers return the adapter's own ErrChannelNotFound/
// ErrCategoryNotFound sentinels. Any other error (storage failure, programming
// error) falls through to 500.
func (a *AdminApi) writeServiceError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrChannelNotFound), errors.Is(err, ErrCategoryNotFound):
		a.writeAdminError(c, http.StatusNotFound, codeNotFound, adminMessageForCode(codeNotFound))
		return
	}
	if code := channelwrite.Code(err); code != "" {
		status := http.StatusUnprocessableEntity
		if code == channelwrite.CodeNotFound {
			status = http.StatusNotFound
		}
		a.writeAdminError(c, status, code, adminMessageForCode(code))
		return
	}
	if code := category.Code(err); code != "" {
		status := http.StatusUnprocessableEntity
		if code == category.CodeNotFound {
			status = http.StatusNotFound
		}
		a.writeAdminError(c, status, code, adminMessageForCode(code))
		return
	}
	a.writeAdminError(c, http.StatusInternalServerError, codeInternalError, adminMessageForCode(codeInternalError))
}

// invalid writes the 422 validation_failed envelope (adapter-level request-shape
// failures the service never sees).
func (a *AdminApi) invalid(c *gin.Context) {
	a.writeAdminError(c, http.StatusUnprocessableEntity, codeValidationFailed, adminMessageForCode(codeValidationFailed))
}

// readRawObject reads the request body exactly once and returns the raw bytes.
func readRawObject(c *gin.Context) (json.RawMessage, bool) {
	data, err := c.GetRawData()
	if err != nil {
		return nil, false
	}
	return json.RawMessage(data), true
}

// isJSONNull reports whether raw is the JSON literal null.
func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// isDigits reports whether raw is a non-empty ASCII digit sequence.
func isDigits(raw []byte) bool {
	if len(raw) == 0 {
		return false
	}
	for _, b := range raw {
		if b < '0' || b > '9' {
			return false
		}
	}
	return true
}

// isDigitString reports whether s is non-empty and every byte is an ASCII digit.
func isDigitString(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
