package initialize

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"

	oauthapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/member/oauth"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/invitecode"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/oauth"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type oauthMembers struct{ memberSession }

func (members oauthMembers) ResolveUser(request *gin.Context) (uint32, bool, error) {
	member, err := members.auth.ResolveUser(request.Request.Context(), bearerToken(request))
	if err != nil || member == nil {
		return 0, false, err
	}
	return member.ID, true, nil
}
func (members oauthMembers) IssueOAuthLoginToken(ctx context.Context, uid uint32, ip string) (string, int, error) {
	settings, err := memberSettings(ctx, members.db)
	if err != nil {
		return "", 0, err
	}
	if !settings.Status {
		return "", 0, oauth.ErrRegistrationDisabled
	}
	store := auth.NewGormStore(members.db)
	member, err := store.FindByID(ctx, uid)
	if err != nil {
		return "", 0, err
	}
	if member == nil || member.Status != auth.StatusActive {
		return "", 0, oauth.ErrNotFound
	}
	if err := store.WriteMemberLoginStats(ctx, uid, ip); err != nil {
		return "", 0, err
	}
	return members.Issue(ctx, uid)
}
func oauthSite(ctx context.Context, db *gorm.DB) string {
	var row struct{ Value string }
	if err := db.WithContext(ctx).Table("config").Select("value").Where("scope='site' AND name='url'").Limit(1).Find(&row).Error; err != nil {
		return ""
	}
	var raw string
	if json.Unmarshal([]byte(row.Value), &raw) != nil {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return ""
	}
	return strings.TrimRight(raw, "/")
}
func mountOAuth(group *gin.RouterGroup, session memberSession) {
	database := session.db
	members := oauthMembers{session}
	settings := oauthSettings(database)
	config := func() oauth.Config {
		values, err := settings.Get(context.Background(), "oauth")
		if err != nil {
			return oauth.Config{}
		}
		text := func(key string) string { value, _ := values[key].(string); return value }
		return oauth.Config{GithubClientID: text("github_client_id"), GithubClientSecret: text("github_client_secret"), GiteeClientID: text("gitee_client_id"), GiteeClientSecret: text("gitee_client_secret"), QQClientID: text("qq_client_id"), QQClientSecret: text("qq_client_secret"), QQStatus: values["qq_status"] == true, WeixinClientID: text("weixin_client_id"), WeixinClientSecret: text("weixin_client_secret"), WeixinStatus: values["weixin_status"] == true}
	}
	drivers := oauth.Drivers(config, nil)
	service := oauth.New(oauth.MemberStore{DB: database}, oauth.Deps{
		StateStore: oauthapi.WrapStateStore(oauth.States{Client: global.GVA_REDIS}), Tokens: members,
		OAuthConfig: config,
		UserConfig: func() oauth.UserConfig {
			current, err := memberSettings(context.Background(), database)
			if err != nil {
				current.Status = false
			}
			return oauth.UserConfig{Status: &current.Status, RegOpen: &current.RegOpen}
		},
		InviteCode: memberInvites{invitecode.New(invitecode.NewGormStore(database), invitecode.Deps{})},
		Drivers: func(provider string) (oauth.Driver, error) {
			if oauthSite(context.Background(), database) == "" {
				return nil, oauth.ErrProviderUnsupported
			}
			return drivers(provider)
		},
		RedirectURI: func(provider string) string {
			return oauthSite(context.Background(), database) + "/api/oauth/" + provider + "/callback"
		},
	})
	handler := oauthapi.NewApi(service, members)
	oauthapi.InitRouter(group.Group("", func(request *gin.Context) {
		request.Header("Cache-Control", "no-store")
		request.Header("Referrer-Policy", "no-referrer")
		request.Next()
	}), handler)
}
