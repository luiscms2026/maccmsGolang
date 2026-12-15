package config

import (
	"context"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/gin-gonic/gin"
)

// HTTP permission points used by GET/PUT /admin/plugins/:slug/config
// (v11 route.php: GET plugin.read, PUT plugin.update|plugin.config).
const (
	ActionRead   = "read"
	ActionUpdate = "update"

	PointRead   = "plugin.read"
	PointUpdate = "plugin.update"
	PointConfig = "plugin.config"

	wildcardPoint = "*"
)

// Authorizer is the minimal authorization boundary the HTTP adapter needs. A
// nil Authorizer denies everything (default deny).
type Authorizer interface {
	Authorize(c *gin.Context, action string) bool
}

// PointAuthorizer implements the v11 permission-point semantics for the plugin
// config routes. "*" grants every action.
type PointAuthorizer struct {
	points map[string]struct{}
}

// NewPointAuthorizer builds a PointAuthorizer from the given permission points.
func NewPointAuthorizer(points ...string) *PointAuthorizer {
	p := &PointAuthorizer{points: make(map[string]struct{}, len(points))}
	for _, pt := range points {
		if pt == "" {
			continue
		}
		p.points[pt] = struct{}{}
	}
	return p
}

func (p *PointAuthorizer) has(point string) bool {
	if p == nil {
		return false
	}
	_, ok := p.points[point]
	return ok
}

// Authorize implements Authorizer.
func (p *PointAuthorizer) Authorize(_ *gin.Context, action string) bool {
	if p == nil {
		return false
	}
	if p.has(wildcardPoint) {
		return true
	}
	switch action {
	case ActionRead:
		return p.has(PointRead)
	case ActionUpdate:
		return p.has(PointUpdate) || p.has(PointConfig)
	default:
		return false
	}
}

// ConfigService is the minimal service slice the HTTP adapter needs; *Service
// satisfies it.
type ConfigService interface {
	GetConfig(ctx context.Context, slug string) (Config, error)
	UpdateConfig(ctx context.Context, slug string, patch map[string]any) (Config, error)
}

// API is the HTTP adapter for GET/PUT /admin/plugins/:slug/config. It does not
// register routes or touch shared wiring; mounting stays with the integrator.
type API struct {
	svc  ConfigService
	auth Authorizer
}

// NewAPI builds the config HTTP adapter. A nil authorizer denies all requests.
func NewAPI(svc ConfigService, auth Authorizer) *API {
	return &API{svc: svc, auth: auth}
}

type optionView struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type fieldView struct {
	Key        string       `json:"key"`
	Type       FieldType    `json:"type"`
	Label      string       `json:"label"`
	Help       string       `json:"help"`
	Required   bool         `json:"required"`
	Default    any          `json:"default"`
	Min        *int64       `json:"min"`
	Max        *int64       `json:"max"`
	MaxLength  *int         `json:"max_length"`
	Options    []optionView `json:"options"`
	Secret     bool         `json:"secret"`
	Mid        *int64       `json:"mid,omitempty"`
	Multiple   bool         `json:"multiple,omitempty"`
	Group      string       `json:"group,omitempty"`
	Pair       string       `json:"pair,omitempty"`
	MaxItems   int          `json:"max_items,omitempty"`
	ItemMaxLen int          `json:"item_max_len,omitempty"`
}

type showView struct {
	Values map[string]any `json:"values"`
	Schema []fieldView    `json:"schema"`
}

func describeFields(fields []Field) []fieldView {
	out := make([]fieldView, 0, len(fields))
	for _, f := range fields {
		label := f.Label
		if label == "" {
			label = f.Key
		}
		v := fieldView{
			Key:        f.Key,
			Type:       f.Type,
			Label:      label,
			Help:       f.Help,
			Required:   f.Required,
			Default:    f.Default,
			Options:    []optionView{},
			Secret:     f.Secret,
			Group:      f.Group,
			Pair:       f.Pair,
			MaxItems:   f.MaxItems,
			ItemMaxLen: f.ItemMaxLen,
		}
		intLike := f.Type == TypeInt || f.Type == TypeTypeID
		if intLike {
			v.Min = f.Min
			v.Max = f.Max
		} else if f.MaxLen > 0 {
			maxLen := f.MaxLen
			v.MaxLength = &maxLen
		}
		if f.Type == TypeEnum {
			for _, opt := range f.Options {
				optLabel := opt
				if l, ok := f.OptionLabels[opt]; ok && l != "" {
					optLabel = l
				}
				v.Options = append(v.Options, optionView{Value: opt, Label: optLabel})
			}
		}
		if f.Type == TypeTypeID {
			mid := f.Mid
			if mid == 0 {
				mid = 1
			}
			v.Mid = &mid
			if f.Multiple {
				v.Multiple = true
			}
		}
		out = append(out, v)
	}
	return out
}

func (a *API) allowed(c *gin.Context, action string) bool {
	if a.auth == nil {
		return false
	}
	return a.auth.Authorize(c, action)
}

// GetConfig handles GET /admin/plugins/:slug/config and returns the masked
// values plus the field schema.
func (a *API) GetConfig(c *gin.Context) {
	slug := c.Param("slug")
	if !a.allowed(c, ActionRead) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	cfg, err := a.svc.GetConfig(c.Request.Context(), slug)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(showView{Values: cfg.Values, Schema: describeFields(cfg.Fields)}, c)
}

// UpdateConfig handles PUT /admin/plugins/:slug/config and applies a partial
// patch. A secret mask placeholder is treated as unchanged; only declared
// fields are accepted; a successful save invalidates the default-site cache.
func (a *API) UpdateConfig(c *gin.Context) {
	slug := c.Param("slug")
	if !a.allowed(c, ActionUpdate) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	var patch map[string]any
	if err := c.ShouldBindJSON(&patch); err != nil || patch == nil {
		a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}
	cfg, err := a.svc.UpdateConfig(c.Request.Context(), slug, patch)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	// v11 ConfigService::update returns the admin-masked scope values.
	response.OkWithData(cfg.Values, c)
}

func (a *API) writeServiceError(c *gin.Context, err error) {
	switch Code(err) {
	case CodeNotFound:
		a.writeError(c, http.StatusNotFound, CodeNotFound, "插件不存在")
	case CodeValidation:
		a.writeError(c, http.StatusUnprocessableEntity, CodeValidation, "参数校验失败")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

func (a *API) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}
