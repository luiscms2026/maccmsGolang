package annextool

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	jobsannextool "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annextool"
	"github.com/gin-gonic/gin"
)

// The image.localize canonical Casbin actions (v11 routes.tsv 598-600,
// app/admin/route/route.php:1806-1813). All three endpoints share the single
// image.localize point.
var (
	localizeActionTrigger = permissions.Action{Path: "/admin/images/localize", Method: http.MethodPost}
	localizeActionIndex   = permissions.Action{Path: "/admin/images/localize", Method: http.MethodGet}
	localizeActionShow    = permissions.Action{Path: "/admin/images/localize/:id", Method: http.MethodGet}
)

// localizeFields are the accepted field literals (v11 in:pic,content).
var localizeFields = map[string]bool{"pic": true, "content": true}

// localizeScopes are the accepted scope literals (v11 in:all,date).
var localizeScopes = map[string]bool{"all": true, "date": true}

// localizeModes are the accepted mode literals (v11
// in:skip_failed,skip_today_failed,retry_failed,all).
var localizeModes = map[string]bool{
	"all":               true,
	"skip_failed":       true,
	"skip_today_failed": true,
	"retry_failed":      true,
}

// LocalizeService is the minimal slice of *jobsannextool.LocalizeService this
// adapter needs. A concrete *jobsannextool.LocalizeService satisfies it.
type LocalizeService interface {
	Trigger(ctx context.Context, mid int32, field, scope, date, mode string, requestedBy int64) (jobsannextool.LocalizeView, error)
	Detail(ctx context.Context, id int64) (jobsannextool.LocalizeView, error)
	List(ctx context.Context, page, perPage int) ([]jobsannextool.LocalizeView, int64, error)
}

// LocalizeApi is the HTTP adapter for the /admin/images/localize route family.
type LocalizeApi struct {
	svc   LocalizeService
	actor ActorResolver
}

// NewLocalizeApi builds the adapter. svc and actor are required; a nil actor
// denies every request (default deny).
func NewLocalizeApi(svc LocalizeService, actor ActorResolver) *LocalizeApi {
	return &LocalizeApi{svc: svc, actor: actor}
}

// InitLocalizeRouter mounts the /admin/images/localize route family
// (reference/raw/routes.tsv 598-600) onto the given router group. The caller
// owns the group prefix (/admin) and the JWT + permission middleware upstream.
func InitLocalizeRouter(group *gin.RouterGroup, api *LocalizeApi) {
	group.POST("images/localize", api.Localize)
	group.GET("images/localize", api.LocalizeIndex)
	group.GET("images/localize/:id", api.LocalizeShow)
}

// localizeView is the wire shape of an image_localize_task row (v11
// ImageLocalizeService::format). requested_by is deliberately NOT exposed —
// v11 format() omits it. date mirrors the scope_date column; counters are null
// until the worker sets them.
type localizeView struct {
	ID            int64   `json:"id"`
	Status        string  `json:"status"`
	MID           int32   `json:"mid"`
	Field         string  `json:"field"`
	Scope         string  `json:"scope"`
	Date          *string `json:"date"`
	Mode          string  `json:"mode"`
	Total         *int    `json:"total"`
	Processed     *int    `json:"processed"`
	Succeeded     *int    `json:"succeeded"`
	Failed        *int    `json:"failed"`
	SkippedImages *int    `json:"skipped_images"`
	ErrorMessage  *string `json:"error_message"`
	CreatedAt     string  `json:"created_at"`
	StartedAt     *string `json:"started_at"`
	FinishedAt    *string `json:"finished_at"`
}

func toLocalizeView(v jobsannextool.LocalizeView) localizeView {
	return localizeView{
		ID:            v.ID,
		Status:        v.Status.String(),
		MID:           v.MID,
		Field:         v.Field,
		Scope:         v.Scope,
		Date:          v.Date,
		Mode:          v.Mode,
		Total:         v.Total,
		Processed:     v.Processed,
		Succeeded:     v.Succeeded,
		Failed:        v.Failed,
		SkippedImages: v.SkippedImages,
		ErrorMessage:  emptyToNull(v.ErrorMessage),
		CreatedAt:     fmtTime(v.CreatedAt),
		StartedAt:     fmtTimePtr(v.StartedAt),
		FinishedAt:    fmtTimePtr(v.FinishedAt),
	}
}

// Localize handles POST /admin/images/localize: register an async localize task
// (the real download runs on the image.localize queue). Coarse point:
// image.localize. The service enforces the mid whitelist and the single-flight;
// a bad mid or shape is 422 validation_failed, a running task is 422
// image_localize_already_running. 201 on success.
func (a *LocalizeApi) Localize(c *gin.Context) {
	actorID, ok := authorize(a.actor, c, localizeActionTrigger)
	if !ok {
		return
	}
	mid, field, scope, date, mode, ok := bindLocalize(c)
	if !ok {
		return
	}
	view, err := a.svc.Trigger(c.Request.Context(), mid, field, scope, date, mode, int64(actorID))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusCreated, response.Response{Code: response.SUCCESS, Data: toLocalizeView(view), Msg: "成功"})
}

// LocalizeIndex handles GET /admin/images/localize: paginated localize-task list
// (id descending). Coarse point: image.localize.
func (a *LocalizeApi) LocalizeIndex(c *gin.Context) {
	if _, ok := authorize(a.actor, c, localizeActionIndex); !ok {
		return
	}
	page, perPage, ok := listQuery(c)
	if !ok {
		return
	}
	rows, total, err := a.svc.List(c.Request.Context(), page, perPage)
	if err != nil {
		writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	items := make([]localizeView, 0, len(rows))
	for _, r := range rows {
		items = append(items, toLocalizeView(r))
	}
	totalPages := 0
	if perPage > 0 {
		totalPages = (int(total) + perPage - 1) / perPage
	}
	response.OkWithData(gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        page,
			"per_page":    perPage,
			"total":       total,
			"total_pages": totalPages,
		},
	}, c)
}

// LocalizeShow handles GET /admin/images/localize/:id: task detail/progress.
// Coarse point: image.localize.
func (a *LocalizeApi) LocalizeShow(c *gin.Context) {
	if _, ok := authorize(a.actor, c, localizeActionShow); !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	view, err := a.svc.Detail(c.Request.Context(), id)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	response.OkWithData(toLocalizeView(view), c)
}

// bindLocalize parses the POST /admin/images/localize body per
// AdminImageLocalizeValidate: mid (positive int), field (pic|content), scope
// (all|date), mode (one of four) are required; date is required when
// scope=date and must be a valid YYYY-MM-DD date (the semantic mid whitelist
// check lives in the service). Any other shape is 422 validation_failed.
func bindLocalize(c *gin.Context) (mid int32, field, scope, date, mode string, ok bool) {
	body, ok := readBody(c)
	if !ok {
		return 0, "", "", "", "", false
	}
	mid64, ok := requiredPositiveInt(c, body, "mid")
	if !ok {
		return 0, "", "", "", "", false
	}
	mid = int32(mid64)
	if field, ok = requiredString(c, body, "field", localizeFields); !ok {
		return 0, "", "", "", "", false
	}
	if scope, ok = requiredString(c, body, "scope", localizeScopes); !ok {
		return 0, "", "", "", "", false
	}
	if mode, ok = requiredString(c, body, "mode", localizeModes); !ok {
		return 0, "", "", "", "", false
	}
	if date, ok = optionalString(c, body, "date"); !ok {
		return 0, "", "", "", "", false
	}
	if scope == "date" && date == "" {
		writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, "", "", "", "", false
	}
	if date != "" && !validDate(date) {
		writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, "", "", "", "", false
	}
	return mid, field, scope, date, mode, true
}

// validDate reports whether s is a valid YYYY-MM-DD date (v11 date rule, but
// pinned to the exact format the service compares against DATE(updated_at)).
func validDate(s string) bool {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return false
	}
	return t.Format("2006-01-02") == s
}

// listQuery parses the page/per_page query params with v11 Pagination bounds
// (page in [1, 1e9], per_page in [1, 100]); defaults 1/20. Out-of-bound or
// non-integer values are 422 validation_failed.
func listQuery(c *gin.Context) (int, int, bool) {
	page, perPage := 1, 20
	if v := c.Query("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000000000 {
			writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, 0, false
		}
		page = n
	}
	if v := c.Query("per_page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return 0, 0, false
		}
		perPage = n
	}
	return page, perPage, true
}
