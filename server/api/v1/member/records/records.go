// Package records is the HTTP adapter for the D08 frontend member record
// endpoints (v11 app/api/controller/UserRecord.php,
// app/common/service/UserRecordService.php, reference/raw/routes.tsv 715–720):
//
//	POST   /api/user/records              Create (upsert, V24330)
//	GET    /api/user/records              List (V24442)
//	DELETE /api/user/records              Clear by type (V24502)
//	DELETE /api/user/records/:id          Delete single (V24688)
//	GET    /api/user/read-chapters        ReadChapters (V24553)
//	GET    /api/user/play-history-preview PlayHistoryPreview (V24611)
//
// The business rules (the uk_user_obj atomic upsert, the position>duration
// clamp, the touch monotonic counter, the per-type/mid whitelists, the
// mid:rid merge) all live in the already-implemented service slices
// server/service/member/recordwrite (Upsert, write types 2/3/4) and
// server/service/member/recordread (List/ListPlayMerged/ReadChapters/Delete/
// Clear). This adapter only performs the v11 controller-level duties: resolve
// the authenticated member identity (bearerAuth, 401 for a guest), shape
// validate the request (strict integers, per-key ranges, unknown-query-key
// rejection), then map the service's sentinel errors to the v11 machine codes
// (validation_failed→422, not_found→404, unknown→internal_error→500).
//
// Every endpoint is bearerAuth (v11 route-level UserAuth middleware). The
// identity is resolved before any request parsing, so a guest is rejected 401
// without ever touching the store — the same ordering the v11 route middleware
// guarantees. The frontend envelope mirrors v11 ApiResponse:
//
//	success  {"status":"ok","data":…,"trace_id":"…"}          (200)
//	paginated {"status":"ok","data":{"items":[…],"pagination":{…}},"trace_id":"…"} (200)
//	deleted  (empty body)                                      (204)
//	failure  {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"}
//
// Out of scope here (recorded, not wired — component ≠ whole site): the write
// rate limit (Valkey fixed window 120/60s, v11 assertWriteRateLimit), the vod
// download paywall/forbidden check for type=5 (ContentUnlockService), the
// browse (type=1) and download (type=5) write paths (v11 recordBrowse /
// recordClientDownload, which the generic upsert routes away from — they are
// owned by other slices and are not yet in the Go service layer, so a POST of
// type=1/5 currently surfaces validation_failed 422 from recordwrite's
// ErrNotWritable), the dynamic-stream/task-progress side effects on a new
// favourite, and the production GORM/Valkey adapters. This file does not
// register routes into the global router (shared wiring stays with the
// integrator); InitRouter exposes the route group for mounting and tests.
//
// Two recorded differences from v11 (see the r18 records adapter notes):
//   - POST /api/user/records omits the `id` field: recordwrite.Row (the write
//     boundary) deliberately does not carry the DB auto-increment id, so the
//     adapter cannot emit it; v11 format() includes id after a post-insert
//     SELECT. The read paths (List, play-history-preview group_ids) do carry id.
//   - DELETE /api/user/records/{id} maps a missing/non-owned id to 204 (not
//     v11's 404): recordread.Service.Delete is idempotent and discards the
//     affected-row count, so the adapter cannot distinguish "deleted one" from
//     "was already absent". The recordread slice documents this 204 contract.
package records

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"

	recordread "github.com/flipped-aurora/gin-vue-admin/server/service/member/recordread"
	svcrecords "github.com/flipped-aurora/gin-vue-admin/server/service/member/records"
	recordwrite "github.com/flipped-aurora/gin-vue-admin/server/service/member/recordwrite"
	"github.com/gin-gonic/gin"
)

// dateTimeLayout is v11 date('Y-m-d H:i:s'), the created_at wire shape.
const dateTimeLayout = "2006-01-02 15:04:05"

// Column width bounds and pagination limits (v11 UserRecord*Validate +
// Pagination). mid/sid/nid are tinyint/smallint unsigned columns; rid,
// position and duration are int unsigned (max 4294967295).
const (
	maxMID      = 255
	maxSID      = 255
	maxNID      = 65535
	maxUint32   = 4294967295
	pageMax     = 1000000000 // v11 Pagination::PAGE_MAX
	perPageMax  = 100        // v11 Pagination per_page upper bound
	defaultPage = 1
	// playPreviewPerPageDefault is the v11 playHistoryPreview default per_page
	// (3, the sidebar preview size), distinct from the list default (20).
	playPreviewPerPageDefault = 3
)

// maxBodyBytes bounds the JSON request body read by Create. The real payload is
// seven small scalar integers, so anything near this bound is already garbage.
const maxBodyBytes = 1 << 20 // 1 MiB

// UserResolver resolves the authenticated member identity for the request,
// mirroring v11 UserAuthService::resolveRequestUser for a bearer-auth endpoint.
// A valid member session yields (userID, true); an absent, malformed or expired
// token, or a pending/banned member, yields (0, false) — which this adapter
// maps to 401 unauthenticated. The concrete resolver (member token store +
// three-state re-check, auth.Service.ResolveUser) is wired by the integrator;
// member auth is a separate model from the admin JWT.
type UserResolver interface {
	ResolveUser(c *gin.Context) (userID uint32, ok bool)
}

// WriteService is the minimal slice of recordwrite.Service this adapter needs.
// A concrete *recordwrite.Service satisfies it.
type WriteService interface {
	Upsert(ctx context.Context, in recordwrite.Write) (recordwrite.Row, error)
}

// ReadService is the minimal slice of recordread.Service this adapter needs.
// A concrete *recordread.Service satisfies it.
type ReadService interface {
	List(ctx context.Context, q recordread.ListQuery) (recordread.Page, error)
	ListPlayMerged(ctx context.Context, userID uint32, mid *uint8, page, perPage int) (recordread.PlayMergedPage, error)
	ReadChapters(ctx context.Context, q recordread.ReadChaptersQuery) (recordread.ReadChaptersResult, error)
	Delete(ctx context.Context, userID uint32, id int64) error
	Clear(ctx context.Context, q recordread.ClearQuery) error
}

// Api is the HTTP adapter for the six member record endpoints. It holds the
// write service (POST), the read service (GET/DELETE) and the identity
// resolver; a nil resolver denies every request (401), and a nil write/read
// service fails its endpoints closed (500) instead of silently succeeding.
type Api struct {
	write WriteService
	read  ReadService
	users UserResolver
}

// NewApi builds the adapter. users may be nil to deny every request (401).
func NewApi(write WriteService, read ReadService, users UserResolver) *Api {
	return &Api{write: write, read: read, users: users}
}

// InitRouter mounts the six endpoints onto the given router group. The caller
// owns the group prefix (normally /api) and any upstream middleware (the bearer
// token extraction + member resolution is the integrator's wiring); this
// adapter performs the resolution through its UserResolver, never by parsing
// the Authorization header itself.
func InitRouter(group *gin.RouterGroup, api *Api) {
	user := group.Group("user")
	user.POST("records", api.Create)
	user.GET("records", api.List)
	user.GET("play-history-preview", api.PlayHistoryPreview)
	user.GET("read-chapters", api.ReadChapters)
	user.DELETE("records/:id", api.Delete)
	user.DELETE("records", api.Clear)
}

// --- wire views ---

// recordView is the read-side wire shape (v11 UserRecordItem): id plus the
// public fields. Percent and Finished are already derived by the read service.
type recordView struct {
	ID        int64  `json:"id"`
	Mid       uint8  `json:"mid"`
	Type      uint8  `json:"type"`
	Rid       uint32 `json:"rid"`
	Sid       uint8  `json:"sid"`
	Nid       uint16 `json:"nid"`
	Position  uint32 `json:"position"`
	Duration  uint32 `json:"duration"`
	Percent   uint8  `json:"percent"`
	Finished  bool   `json:"finished"`
	CreatedAt string `json:"created_at"`
}

// writeView is the POST response shape: the formatted record without `id`,
// because recordwrite.Row (the write boundary) does not carry the DB
// auto-increment id (see package doc).
type writeView struct {
	Mid       uint8  `json:"mid"`
	Type      uint8  `json:"type"`
	Rid       uint32 `json:"rid"`
	Sid       uint8  `json:"sid"`
	Nid       uint16 `json:"nid"`
	Position  uint32 `json:"position"`
	Duration  uint32 `json:"duration"`
	Percent   uint8  `json:"percent"`
	Finished  bool   `json:"finished"`
	CreatedAt string `json:"created_at"`
}

// playPreviewItem is one play-history-preview group: the display record plus
// the group's full id list (v11 unset()s episode_watched in the controller).
type playPreviewItem struct {
	recordView
	GroupIDs []int64 `json:"group_ids"`
}

// readChaptersView is the read-chapters answer (v11 readChapters()).
type readChaptersView struct {
	Mid          uint8    `json:"mid"`
	Rid          uint32   `json:"rid"`
	Sid          uint8    `json:"sid"`
	ReadChapters []uint16 `json:"read_chapters"`
	ReadCount    int      `json:"read_count"`
	LastChapter  uint16   `json:"last_chapter"`
	LastReadAt   *string  `json:"last_read_at"`
}

func recordViewFromItem(it recordread.Item) recordView {
	return recordView{
		ID:        it.ID,
		Mid:       it.Mid,
		Type:      it.Type,
		Rid:       it.Rid,
		Sid:       it.Sid,
		Nid:       it.Nid,
		Position:  it.Position,
		Duration:  it.Duration,
		Percent:   it.Percent,
		Finished:  it.Finished,
		CreatedAt: it.CreatedAt.Format(dateTimeLayout),
	}
}

func writeViewFromRow(row recordwrite.Row) writeView {
	return writeView{
		Mid:       row.Key.MID,
		Type:      row.Key.Type,
		Rid:       row.Key.RID,
		Sid:       row.Key.SID,
		Nid:       row.Key.NID,
		Position:  row.Position,
		Duration:  row.Duration,
		Percent:   percentOf(row.Key.MID, row.Key.Type, row.Position, row.Duration),
		Finished:  finishedOf(row.Key.MID, row.Key.Type, row.Position, row.Duration),
		CreatedAt: row.CreatedAt.Format(dateTimeLayout),
	}
}

// percentOf is v11 format()'s percent: duration>0 ? min(100, position*100/
// duration) : 0 (replicated from recordread's unexported helper).
func percentOf(mid, typ uint8, position, duration uint32) uint8 {
	if duration == 0 {
		return 0
	}
	p := int64(position) * 100 / int64(duration)
	if p > 100 {
		return 100
	}
	return uint8(p)
}

// finishedOf is the v11 "已看完" rule: only a vod play row with duration>0 and
// position*100 >= duration*95 (>= 95%).
func finishedOf(mid, typ uint8, position, duration uint32) bool {
	return mid == svcrecords.MIDVod && typ == svcrecords.TypePlay &&
		duration > 0 && int64(position)*100 >= int64(duration)*95
}

// --- Create (POST /api/user/records) ---

// writePayload mirrors v11 UserRecordUpsertValidate + UserRecordWriteRequest.
// Every field is pointer-typed so an absent key (nil) and an explicit value are
// distinguishable; position/duration presence drives the recordwrite
// progressOmitted preservation rule.
type writePayload struct {
	Mid      *strictUint `json:"mid"`
	Type     *strictUint `json:"type"`
	Rid      *strictUint `json:"rid"`
	Sid      *strictUint `json:"sid"`
	Nid      *strictUint `json:"nid"`
	Position *strictUint `json:"position"`
	Duration *strictUint `json:"duration"`
}

// Create handles POST /api/user/records. It resolves the member (401 when a
// guest), binds and validates the body (strict integers, per-key ranges, a
// required mid/type/rid, and a type restricted to the 1–5 whitelist), then
// delegates the atomic upsert to the write service and maps its sentinels.
func (a *Api) Create(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}

	p, ok := a.bindWritePayload(c)
	if !ok {
		return
	}

	mid, typ, rid, sid, nid, position, duration, positionSet, durationSet, ok := a.validateWritePayload(c, p)
	if !ok {
		return
	}

	if a.write == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	row, err := a.write.Upsert(c.Request.Context(), recordwrite.Write{
		UserID:      userID,
		MID:         mid,
		Type:        typ,
		RID:         rid,
		SID:         sid,
		NID:         nid,
		Position:    position,
		Duration:    duration,
		PositionSet: positionSet,
		DurationSet: durationSet,
	})
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	a.writeOK(c, writeViewFromRow(row))
}

// validateWritePayload applies the v11 UserRecordUpsertValidate shape rules
// this adapter owns: mid (required, 1..255), type (required, 1..5), rid
// (required, 1..4294967295), sid (0..255), nid (0..65535), position/duration
// (0..4294967295). The type→mid combination and existence rules are the write
// service's concern (recordwrite reuses records.NormalizeKey).
func (a *Api) validateWritePayload(c *gin.Context, p writePayload) (mid, typ uint8, rid uint32, sid uint8, nid uint16, position, duration uint32, positionSet, durationSet, ok bool) {
	if p.Mid == nil || p.Mid.n < 1 || p.Mid.n > maxMID {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return 0, 0, 0, 0, 0, 0, 0, false, false, false
	}
	if p.Type == nil || p.Type.n < 1 || p.Type.n > 5 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return 0, 0, 0, 0, 0, 0, 0, false, false, false
	}
	if p.Rid == nil || p.Rid.n < 1 || p.Rid.n > maxUint32 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return 0, 0, 0, 0, 0, 0, 0, false, false, false
	}
	if p.Sid != nil && p.Sid.n > maxSID {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return 0, 0, 0, 0, 0, 0, 0, false, false, false
	}
	if p.Nid != nil && p.Nid.n > maxNID {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return 0, 0, 0, 0, 0, 0, 0, false, false, false
	}
	if p.Position != nil && p.Position.n > maxUint32 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return 0, 0, 0, 0, 0, 0, 0, false, false, false
	}
	if p.Duration != nil && p.Duration.n > maxUint32 {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return 0, 0, 0, 0, 0, 0, 0, false, false, false
	}

	mid = uint8(p.Mid.n)
	typ = uint8(p.Type.n)
	rid = uint32(p.Rid.n)
	if p.Sid != nil {
		sid = uint8(p.Sid.n)
	}
	if p.Nid != nil {
		nid = uint16(p.Nid.n)
	}
	if p.Position != nil {
		position = uint32(p.Position.n)
		positionSet = true
	}
	if p.Duration != nil {
		duration = uint32(p.Duration.n)
		durationSet = true
	}
	return mid, typ, rid, sid, nid, position, duration, positionSet, durationSet, true
}

// bindWritePayload reads the body once (bounded), rejects an explicit JSON null
// for any known key (v11 strict_uint rejects null), then decodes. Unknown
// top-level keys are ignored (v11 upsert() does not assertNoUnknownKeys —
// unlike list/clear).
func (a *Api) bindWritePayload(c *gin.Context) (writePayload, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	data, err := c.GetRawData()
	if err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return writePayload{}, false
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return writePayload{}, false
	}
	for k, v := range raw {
		if !isWriteKey(k) {
			continue
		}
		if isJSONNull(v) {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
			return writePayload{}, false
		}
	}

	var p writePayload
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&p); err != nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return writePayload{}, false
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return writePayload{}, false
	}
	return p, true
}

func isWriteKey(k string) bool {
	switch k {
	case "mid", "type", "rid", "sid", "nid", "position", "duration":
		return true
	default:
		return false
	}
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// --- List (GET /api/user/records) ---

func (a *Api) List(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}
	if !a.rejectUnknownQueryKeys(c, "mid", "type", "rid", "page", "per_page", "hide_finished") {
		return
	}

	var q recordread.ListQuery
	q.UserID = userID

	midV, midP, midOK := a.intQuery(c, "mid", 1, maxMID)
	if !midOK {
		return
	}
	typeV, typeP, typeOK := a.intQuery(c, "type", 1, 5)
	if !typeOK {
		return
	}
	ridV, ridP, ridOK := a.intQuery(c, "rid", 1, maxUint32)
	if !ridOK {
		return
	}
	pageV, _, pageOK := a.intQuery(c, "page", 1, pageMax)
	if !pageOK {
		return
	}
	perV, _, perOK := a.intQuery(c, "per_page", 1, perPageMax)
	if !perOK {
		return
	}
	if v, present := c.GetQuery("hide_finished"); present {
		if v != "0" && v != "1" {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
			return
		}
		q.HideFinished = v == "1"
	}

	if midP {
		m := uint8(midV)
		q.Mid = &m
	}
	if typeP {
		t := uint8(typeV)
		q.Type = &t
	}
	if ridP {
		r := uint32(ridV)
		q.Rid = &r
	}
	q.Page = int(pageV)
	q.PerPage = int(perV)

	if a.read == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	result, err := a.read.List(c.Request.Context(), q)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	items := make([]recordView, 0, len(result.Items))
	for i := range result.Items {
		items = append(items, recordViewFromItem(result.Items[i]))
	}
	totalPages := int64(0)
	if result.PerPage > 0 {
		totalPages = (result.Total + int64(result.PerPage) - 1) / int64(result.PerPage)
	}
	a.writeOK(c, gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        result.Page,
			"per_page":    result.PerPage,
			"total":       result.Total,
			"total_pages": totalPages,
		},
	})
}

// --- Clear (DELETE /api/user/records) ---

func (a *Api) Clear(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}
	if !a.rejectUnknownQueryKeys(c, "mid", "type") {
		return
	}

	typeV, typeP, typeOK := a.intQuery(c, "type", 1, 5)
	if !typeOK {
		return
	}
	if !typeP {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}
	q := recordread.ClearQuery{UserID: userID, Type: uint8(typeV)}

	if midV, midP, midOK := a.intQuery(c, "mid", 1, maxMID); !midOK {
		return
	} else if midP {
		m := uint8(midV)
		q.Mid = &m
	}

	if a.read == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	if err := a.read.Clear(c.Request.Context(), q); err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeNoContent(c)
}

// --- Delete (DELETE /api/user/records/:id) ---

func (a *Api) Delete(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}

	raw := c.Param("id")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		// v11 routes the id as an int path parameter; a non-numeric or
		// non-positive id does not address any row and maps to 404.
		a.writeError(c, http.StatusNotFound, "not_found")
		return
	}

	if a.read == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	if err := a.read.Delete(c.Request.Context(), userID, id); err != nil {
		a.writeServiceError(c, err)
		return
	}
	a.writeNoContent(c)
}

// --- ReadChapters (GET /api/user/read-chapters) ---

func (a *Api) ReadChapters(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}
	if !a.rejectUnknownQueryKeys(c, "mid", "rid", "sid") {
		return
	}

	midV, midP, midOK := a.intQuery(c, "mid", 1, maxMID)
	if !midOK {
		return
	}
	if !midP {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}
	ridV, ridP, ridOK := a.intQuery(c, "rid", 1, maxUint32)
	if !ridOK {
		return
	}
	if !ridP {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return
	}
	sidV, _, sidOK := a.intQuery(c, "sid", 0, maxSID)
	if !sidOK {
		return
	}

	if a.read == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	result, err := a.read.ReadChapters(c.Request.Context(), recordread.ReadChaptersQuery{
		UserID: userID,
		Mid:    uint8(midV),
		Rid:    uint32(ridV),
		Sid:    uint8(sidV),
	})
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	view := readChaptersView{
		Mid:          result.Mid,
		Rid:          result.Rid,
		Sid:          result.Sid,
		ReadChapters: result.ReadChapters,
		ReadCount:    result.ReadCount,
		LastChapter:  result.LastChapter,
	}
	if view.ReadChapters == nil {
		view.ReadChapters = []uint16{}
	}
	if result.LastReadAt != nil {
		s := result.LastReadAt.Format(dateTimeLayout)
		view.LastReadAt = &s
	}
	a.writeOK(c, view)
}

// --- PlayHistoryPreview (GET /api/user/play-history-preview) ---

func (a *Api) PlayHistoryPreview(c *gin.Context) {
	userID, ok := a.resolveUser(c)
	if !ok {
		return
	}
	if !a.rejectUnknownQueryKeys(c, "mid", "page", "per_page") {
		return
	}

	midV, midP, midOK := a.intQuery(c, "mid", 1, maxMID)
	if !midOK {
		return
	}
	pageV, _, pageOK := a.intQuery(c, "page", 1, pageMax)
	if !pageOK {
		return
	}
	perV, perP, perOK := a.intQuery(c, "per_page", 1, perPageMax)
	if !perOK {
		return
	}

	var midFilter *uint8
	if midP {
		m := uint8(midV)
		midFilter = &m
	}
	page := defaultPage
	if pageV > 0 {
		page = int(pageV)
	}
	perPage := playPreviewPerPageDefault
	if perP {
		perPage = int(perV)
	}

	if a.read == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error")
		return
	}
	result, err := a.read.ListPlayMerged(c.Request.Context(), userID, midFilter, page, perPage)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	items := make([]playPreviewItem, 0, len(result.Items))
	for _, it := range result.Items {
		gids := it.GroupIDs
		if gids == nil {
			gids = []int64{}
		}
		items = append(items, playPreviewItem{
			recordView: recordViewFromItem(it.Item),
			GroupIDs:   gids,
		})
	}
	a.writeOK(c, gin.H{
		"items":    items,
		"total":    result.Total,
		"page":     result.Page,
		"per_page": result.PerPage,
	})
}

// --- shared helpers ---

// resolveUser resolves the member identity and enforces bearerAuth. It returns
// false after writing the 401 failure response for a guest (absent/invalid/
// expired token or a pending/banned member) or a nil resolver (default deny).
func (a *Api) resolveUser(c *gin.Context) (uint32, bool) {
	if a.users == nil {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return 0, false
	}
	userID, ok := a.users.ResolveUser(c)
	if !ok || userID == 0 {
		a.writeError(c, http.StatusUnauthorized, "unauthenticated")
		return 0, false
	}
	return userID, true
}

// rejectUnknownQueryKeys rejects any query key not in allowed (v11
// assertNoUnknownKeys on list/clear/read-chapters). It returns false after
// writing the 422 response.
func (a *Api) rejectUnknownQueryKeys(c *gin.Context, allowed ...string) bool {
	for k := range c.Request.URL.Query() {
		known := false
		for _, want := range allowed {
			if k == want {
				known = true
				break
			}
		}
		if !known {
			a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
			return false
		}
	}
	return true
}

// intQuery reads an optional integer query parameter. present reports whether
// the key was supplied; ok is false after writing the 422 response for a
// non-integer or out-of-range value (v11 think-validate `integer` + range).
func (a *Api) intQuery(c *gin.Context, name string, min, max int64) (value int64, present, ok bool) {
	v, present := c.GetQuery(name)
	if !present {
		return 0, false, true
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < min || n > max {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed")
		return 0, true, false
	}
	return n, true, true
}

// writeServiceError maps the write/read sentinel errors to v11 machine codes
// and HTTP statuses. The underlying error text is never echoed.
func (a *Api) writeServiceError(c *gin.Context, err error) {
	if code := recordwrite.Code(err); code != "" {
		a.writeError(c, statusFor(code), code)
		return
	}
	if code := recordread.Code(err); code != "" {
		a.writeError(c, statusFor(code), code)
		return
	}
	a.writeError(c, http.StatusInternalServerError, "internal_error")
}

// strictUint decodes the v11 strictUint shape (ConcernsStrictIntegers): a
// non-negative JSON integer, or a digit-only string without a leading zero
// (except "0"). Floats, booleans, nulls, negatives, exponents and strings like
// "01"/"1.5"/"1e3" are all rejected. The range/domain checks happen later.
type strictUint struct {
	n int64
}

var errInvalidUint = errors.New("records: invalid strict uint")

func (u *strictUint) UnmarshalJSON(data []byte) error {
	t := bytes.TrimSpace(data)
	if bytes.Equal(t, []byte("null")) {
		return errInvalidUint
	}
	var i int64
	if err := json.Unmarshal(t, &i); err == nil {
		if i < 0 {
			return errInvalidUint
		}
		u.n = i
		return nil
	}
	var s string
	if err := json.Unmarshal(t, &s); err == nil {
		if !strictDigits(s) {
			return errInvalidUint
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 0 {
			return errInvalidUint
		}
		u.n = n
		return nil
	}
	return errInvalidUint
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

// traceIDRe matches a valid trace id: exactly 32 lowercase hex chars (v11
// TraceId::PATTERN).
var traceIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// traceID returns the request trace id: a valid X-Trace-Id request header is
// reused, otherwise a fresh 32-hex id is generated (v11 TraceId::resolve).
func traceID(c *gin.Context) string {
	if v := c.GetHeader("X-Trace-Id"); traceIDRe.MatchString(v) {
		return v
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// statusFor maps a v11 machine code to its HTTP status (errors.tsv).
func statusFor(code string) int {
	switch code {
	case "validation_failed":
		return http.StatusUnprocessableEntity
	case "not_found":
		return http.StatusNotFound
	case "forbidden":
		return http.StatusForbidden
	case "too_many_requests":
		return http.StatusTooManyRequests
	default:
		return http.StatusInternalServerError
	}
}

// messageFor returns the zh-Hans (first language) message for a machine code,
// matching v11 app/lang/zh-Hans.php error.* entries.
func messageFor(code string) string {
	switch code {
	case "validation_failed":
		return "参数校验失败"
	case "unauthenticated":
		return "请先登录"
	case "forbidden":
		return "没有权限执行此操作"
	case "not_found":
		return "请求的资源不存在"
	case "too_many_requests":
		return "请求过于频繁，请稍后再试"
	case "internal_error":
		return "服务器内部错误，请稍后再试"
	default:
		return "内部错误"
	}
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

// writeNoContent emits a 204 No Content response (no body, per v11
// ApiResponse::noContent) with the X-Trace-Id response header.
func (a *Api) writeNoContent(c *gin.Context) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.Status(http.StatusNoContent)
}

// writeError emits the frontend failure envelope
// {"status":"error","error":"<code>","message":"<本地化>","trace_id":"…"} with a
// correct HTTP status and the X-Trace-Id response header. The message is fixed
// and generic — the underlying error text is never echoed.
func (a *Api) writeError(c *gin.Context, httpStatus int, code string) {
	tid := traceID(c)
	c.Header("X-Trace-Id", tid)
	c.AbortWithStatusJSON(httpStatus, gin.H{
		"status":   "error",
		"error":    code,
		"message":  messageFor(code),
		"trace_id": tid,
	})
}
