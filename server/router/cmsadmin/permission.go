package cmsadmin

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	cmsadminapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// errNoIdentity is returned by claimsActor.Resolve when the request carries no
// admin identity (the JWTAuth middleware did not run or set claims). The admin
// adapter maps a Resolve error to 401, so a mis-wired mount fails closed
// (unauthenticated) rather than falling through to a target read.
var errNoIdentity = errors.New("cmsadmin: no admin identity in request")

// casbinRuleSource reads an authority's permission set from the real GVA Casbin
// storage — the casbin_rule table (v0=role id, v1=path, v2=method). It is the
// single real source for both the admin ActorResolver and the config Authorizer.
// permissions.FromCasbinInfos preserves the D01 super-admin wildcard ("*","*"),
// so a super-admin's set keeps Set.IsWildcard() == true.
//
// It satisfies both cmsgrant.Resolver (integration/cmsgrant) and
// cmsadminapi.RoleSetResolver, so it is reused for the grant-subset and
// target-subset checks instead of introducing a second policy source.
type casbinRuleSource struct{ db *gorm.DB }

// SetOf resolves a role id to its Casbin permission set.
func (s casbinRuleSource) SetOf(ctx context.Context, roleID uint) (*permissions.Set, error) {
	type row struct {
		V1 string
		V2 string
	}
	var rows []row
	if err := s.db.WithContext(ctx).Table("casbin_rule").
		Select("v1, v2").
		Where("ptype = ? AND v0 = ?", "p", strconv.FormatUint(uint64(roleID), 10)).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	infos := make([]request.CasbinInfo, 0, len(rows))
	for _, r := range rows {
		infos = append(infos, request.CasbinInfo{Path: r.V1, Method: r.V2})
	}
	return permissions.FromCasbinInfos(infos), nil
}

// claimsActor implements cmsadminapi.ActorResolver using the real D01 identity
// chain: the actor id and authority come from the JWT claims set by
// middleware.JWTAuth (utils.GetUserID / utils.GetUserAuthorityId), and the
// permission set is read from the real casbin_rule policies. A request without
// JWTAuth claims resolves to id 0 and is denied fail-closed.
type claimsActor struct{ src casbinRuleSource }

// Resolve implements cmsadminapi.ActorResolver.
func (a claimsActor) Resolve(c *gin.Context) (uint, *permissions.Set, error) {
	id := utils.GetUserID(c)
	if id == 0 {
		return 0, nil, errNoIdentity
	}
	set, err := a.src.SetOf(c.Request.Context(), utils.GetUserAuthorityId(c))
	if err != nil {
		return 0, nil, err
	}
	return id, set, nil
}

// casbinAuthorizer implements cmsadminapi.Authorizer for the config routes:
// config.read / config.update (coarse) and config_scope.<scope> (fine), with
// the super-admin wildcard honored. It reads the same real Casbin policies as
// the admin resolver and applies GVA's keyMatch2 semantics (plus the wildcard)
// via permissions.Set.AllowsRequest, so the coarse point /admin/config/:scope
// authorizes any concrete scope while a fine config_scope.mail authorizes only
// the mail scope.
type casbinAuthorizer struct{ src casbinRuleSource }

// Authorize implements cmsadminapi.Authorizer.
func (a casbinAuthorizer) Authorize(c *gin.Context, action, scope string) bool {
	set, err := a.src.SetOf(c.Request.Context(), utils.GetUserAuthorityId(c))
	if err != nil || set == nil {
		return false
	}
	method := http.MethodGet
	if action == cmsadminapi.ActionUpdate {
		method = http.MethodPut
	}
	return set.AllowsRequest("/admin/config/"+scope, method)
}
