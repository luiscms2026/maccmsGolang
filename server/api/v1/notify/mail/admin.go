package mail

import (
	"context"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	mailsvc "github.com/flipped-aurora/gin-vue-admin/server/service/notify/mail"
	"github.com/gin-gonic/gin"
)

// mailActionList is the canonical Casbin action for GET /admin/mail-logs,
// mirroring the mail.read permission point (v11 app/admin/route/route.php:1088,
// reference/raw/routes.tsv:371). A role holding mail.read carries exactly this
// (path, method) policy; the super-admin Wildcard authorizes it via Set.Allows.
var mailActionList = permissions.Action{Path: "/admin/mail-logs", Method: http.MethodGet}

// Single-field shape bounds mirroring v11 MailLogAdminListValidate
// (target:max:120, scene:max:20, per_page between 1..100; page egt:1). The
// from/to cross-field rule (paired, ≤90 days) stays in the service's
// AdminListLogs.
const (
	targetMaxRunes = 120
	sceneMaxRunes  = 20
	perPageMax     = 100
)

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// AdminLogLister is the minimal slice of mailsvc.Service this admin adapter
// needs. A concrete *mailsvc.Service satisfies it.
type AdminLogLister interface {
	AdminListLogs(ctx context.Context, q mailsvc.AdminListQuery) (*mailsvc.PageResult, error)
}

// AdminDeps holds the injected dependencies for the admin Api. The service may
// be nil (500 on use); actor may be nil (default deny → 403).
type AdminDeps struct {
	// Logs is the read-only ledger slice (mail.Service.AdminListLogs). nil →
	// 500 on use.
	Logs AdminLogLister
	// Actor resolves the admin identity + permission set. nil → 403.
	Actor ActorResolver
}

// MailAdminApi is the HTTP adapter for GET /admin/mail-logs.
type MailAdminApi struct {
	logs  AdminLogLister
	actor ActorResolver
}

// NewMailAdminApi builds the adapter.
func NewMailAdminApi(d AdminDeps) *MailAdminApi {
	return &MailAdminApi{logs: d.Logs, actor: d.Actor}
}

// InitMailAdminRouter mounts the admin mail endpoints onto the given router
// group (reference/raw/routes.tsv:371, trace.tsv V35115). The caller owns the
// /admin group prefix and the JWT + permission middleware upstream; this
// adapter applies the coarse mail.read point via its ActorResolver.
func InitMailAdminRouter(group *gin.RouterGroup, api *MailAdminApi) {
	group.GET("mail-logs", api.ListLogs)
}

// logRowDTO is the wire shape of one msg ledger row (v11
// MailService::formatLogRow: id/user_id/type/scene/status/target/content/
// created_at). It deliberately omits msg.code (the sha256 hash) — no credential
// or code material reaches the response.
type logRowDTO struct {
	ID        int64   `json:"id"`
	UserID    int64   `json:"user_id"`
	Type      int     `json:"type"`
	Scene     string  `json:"scene"`
	Status    int     `json:"status"`
	Target    string  `json:"target"`
	Content   string  `json:"content"`
	CreatedAt *string `json:"created_at"`
}

func toLogRowDTO(r mailsvc.LogRow) logRowDTO {
	return logRowDTO{
		ID:        r.ID,
		UserID:    r.UserID,
		Type:      r.Type,
		Scene:     r.Scene,
		Status:    r.Status,
		Target:    r.Target,
		Content:   r.Content,
		CreatedAt: formatTimePtr(r.CreatedAt),
	}
}

func formatTimePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(mailsvc.TimeLayout)
	return &s
}

// ListLogs handles GET /admin/mail-logs: enforce the mail.read point, validate
// the whitelisted query shape, delegate to the service, and render the
// paginated ledger. The order mirrors v11: permission → shape → service.
func (a *MailAdminApi) ListLogs(c *gin.Context) {
	if _, _, ok := a.authorized(c, mailActionList); !ok {
		return
	}

	q, ok := a.listQuery(c)
	if !ok {
		return
	}

	if a.logs == nil {
		a.writeAdminError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}

	res, err := a.logs.AdminListLogs(c.Request.Context(), q)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}

	items := make([]logRowDTO, 0, len(res.Items))
	for _, it := range res.Items {
		items = append(items, toLogRowDTO(it))
	}
	totalPages := int64(0)
	if res.PerPage > 0 {
		totalPages = (res.Total + int64(res.PerPage) - 1) / int64(res.PerPage)
	}
	response.OkWithData(gin.H{
		"items": items,
		"pagination": gin.H{
			"page":        res.Page,
			"per_page":    res.PerPage,
			"total":       res.Total,
			"total_pages": totalPages,
		},
	}, c)
}

// authorized resolves the actor and applies the coarse permission-point check
// before any validation and any store access. It returns the actor id and set,
// or writes 401/403 and returns ok=false.
func (a *MailAdminApi) authorized(c *gin.Context, action permissions.Action) (uint, *permissions.Set, bool) {
	if a.actor == nil {
		a.writeAdminError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, nil, false
	}
	id, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeAdminError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return 0, nil, false
	}
	if set == nil || !set.Allows(action) {
		a.writeAdminError(c, http.StatusForbidden, "forbidden", "权限不足")
		return 0, nil, false
	}
	return id, set, true
}

// listQuery parses and validates the whitelisted query keys
// (target/scene/type/status/from/to/page/per_page), mirroring v11
// MailLogAdminListValidate + MailLog's array_diff_key unknown-key guard. Any
// unknown key, or a present-but-invalid value, is 422 validation_failed. The
// from/to cross-field rule (paired, ≤90 days) is left to the service.
func (a *MailAdminApi) listQuery(c *gin.Context) (mailsvc.AdminListQuery, bool) {
	q := mailsvc.AdminListQuery{Page: 1, PerPage: mailsvc.DefaultPerPage}

	for key := range c.Request.URL.Query() {
		switch key {
		case "target", "scene", "type", "status", "from", "to", "page", "per_page":
		default:
			a.writeAdminError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return q, false
		}
	}

	if v, present := c.GetQuery("target"); present {
		if utf8.RuneCountInString(v) > targetMaxRunes {
			a.writeAdminError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return q, false
		}
		q.Target = v
	}
	if v, present := c.GetQuery("scene"); present {
		if utf8.RuneCountInString(v) > sceneMaxRunes {
			a.writeAdminError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return q, false
		}
		q.Scene = v
	}
	if v, present := c.GetQuery("type"); present {
		n, err := strconv.Atoi(v)
		if err != nil || (n != 0 && n != 1) {
			a.writeAdminError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return q, false
		}
		t := n
		q.Type = &t
	}
	if v, present := c.GetQuery("status"); present {
		n, err := strconv.Atoi(v)
		if err != nil || (n != 0 && n != 1) {
			a.writeAdminError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return q, false
		}
		s := n
		q.Status = &s
	}
	if v, present := c.GetQuery("from"); present {
		q.From = v
	}
	if v, present := c.GetQuery("to"); present {
		q.To = v
	}
	if v, present := c.GetQuery("page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			a.writeAdminError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return q, false
		}
		q.Page = n
	}
	if v, present := c.GetQuery("per_page"); present {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > perPageMax {
			a.writeAdminError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return q, false
		}
		q.PerPage = n
	}
	return q, true
}

// writeServiceError maps a mail sentinel error to a v11 machine code and HTTP
// status via the service's Code/HTTPStatus; an unknown error is 500
// internal_error with no leak.
func (a *MailAdminApi) writeServiceError(c *gin.Context, err error) {
	if code := mailsvc.Code(err); code != "" {
		a.writeAdminError(c, mailsvc.HTTPStatus(err), code, adminMsgForCode(code))
		return
	}
	a.writeAdminError(c, http.StatusInternalServerError, "internal_error", "内部错误")
}

// adminMsgForCode returns the zh-Hans message for a machine code.
func adminMsgForCode(code string) string {
	switch code {
	case "validation_failed":
		return "参数校验失败"
	case "mail_not_configured":
		return "未配置邮箱发送服务"
	case "forbidden":
		return "权限不足"
	case "unauthorized":
		return "未登录或身份无效"
	default:
		return "内部错误"
	}
}

// writeAdminError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status (mirrors
// cmsadmin/vod admin adapters).
func (a *MailAdminApi) writeAdminError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
