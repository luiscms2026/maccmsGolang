package pagewire

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/aichatpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/commentpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/gbookpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/userpage"
)

func (resolver *contentResolver) community(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	settings := resolver.settings
	scope := visibility.From(ctx)
	prefix := langPrefix(site, route)
	page := &resolve.Page{Template: site.Template + "/" + strings.ReplaceAll(route.Kind, "/", "_"), NoStore: true, Canonical: prefix + "/" + route.Kind, Data: resolve.PageData{SiteName: settings.SiteName}}
	data := &page.Data
	switch route.Kind {
	case "user", "user/index", "user/info", "user/login":
		if req.Path != "/"+route.Kind || !scope.MemberEnabled {
			return reject(404)
		}
		page.Robots = "noindex,nofollow"
		page.Canonical = ""
		if route.Kind == "user/login" {
			if scope.UserID != 0 {
				return resolve.Result{Kind: resolve.KindRedirect, Location: "/user"}, nil
			}
			page.Title = "登录"
			break
		}
		if scope.UserID == 0 {
			if route.Kind == "user" || route.Kind == "user/index" {
				page.Title = "会员中心"
				page.Template = site.Template + "/user_index"
				break
			}
			return resolve.Result{Kind: resolve.KindRedirect, Location: "/user/login"}, nil
		}
		members := userpage.New(resolver.db, userpage.Config{SiteName: settings.SiteName, DefaultLang: settings.DefaultLang})
		profile, err := members.Profile(ctx, route.Lang, userpage.Identity{UserID: int64(scope.UserID), Authenticated: true})
		if errors.Is(err, userpage.ErrNotFound) {
			return reject(404)
		}
		if err != nil {
			return resolve.Result{}, err
		}
		member := profile.Profile
		data.Member = &resolve.Member{ID: member.ID, Name: member.Name, NickName: member.NickName, Points: member.Points}
		page.Title = "会员中心"
		if route.Kind == "user/info" {
			page.Title = "个人资料"
		} else {
			page.Template = site.Template + "/user_index"

		}
	case "ai-chat":
		chat, err := aichatpage.New(aichatpage.Config{SiteName: settings.SiteName, DefaultLang: settings.DefaultLang, EnabledLangs: settings.Langs}).Page(ctx, route.Lang)
		if err != nil {
			return resolve.Result{}, err
		}
		page.Title = "AI 对话"
		page.Template = site.Template + "/ai_chat"
		config := chat.AiChat
		data.Chat = &resolve.Chat{APIURL: config.ApiURL, CaptchaURL: config.CaptchaURL, VerifyURL: config.VerifyURL, LoginURL: config.LoginURL, SearchURL: config.SearchURL, MaxChars: config.MaxChars}
	case "gbook", "comment":
		query := url.Values(req.Query)
		rid, err := strconv.Atoi(query.Get("rid"))
		if (err != nil && query.Get("rid") != "") || rid < 0 || rid > 2147483647 {
			return reject(404)
		}
		number := pageFromQuery(req)
		data.Page = number
		discussion := &resolve.Discussion{Rid: rid}
		data.Discussion = discussion
		if route.Kind == "gbook" {
			if !settings.GbookEnabled {
				return reject(404)
			}
			page.Title = "留言板"
			if rid > 0 {
				page.Canonical += "?rid=" + strconv.Itoa(rid)
			}
			config := gbookpage.Config{SiteName: settings.SiteName, DefaultLang: settings.DefaultLang, EnabledLangs: settings.Langs, Status: true, Audit: settings.GbookAudit, Login: settings.GbookLogin, Verify: settings.GbookVerify, Timespan: settings.GbookTimespan, MaxLen: settings.GbookMaxLen}
			book, err := gbookpage.New(resolver.db, config).List(ctx, route.Lang, rid, number, settings.GbookSize)
			if err != nil {
				return resolve.Result{}, err
			}
			discussion.Login, discussion.Verify, discussion.Audit, discussion.Timespan, discussion.MaxLen = config.Login, config.Verify, config.Audit, config.Timespan, config.MaxLen
			for _, entry := range book.Items {
				discussion.Messages = append(discussion.Messages, resolve.Message{ID: entry.ID, Name: entry.Name, Content: entry.Content, Reply: entry.Reply, CreatedAt: entry.CreatedAt})
			}
			data.TotalPages, data.Total = book.Pagination.TotalPages, book.Pagination.Total
		} else {
			mid, err := strconv.Atoi(query.Get("mid"))
			table := map[int]string{1: "vod", 2: "art", 12: "manga"}[mid]
			if err != nil || table == "" || rid == 0 || !settings.CommentEnabled {
				return reject(404)
			}
			var count int64
			visible := visibility.Exclude(resolver.db.WithContext(ctx).Table(table), "type_id", scope.PublicIDs())
			if err := visible.Where("status=1 AND recycled_at IS NULL AND id=?", rid).Count(&count).Error; err != nil {
				return resolve.Result{}, err
			}
			if count == 0 {
				return reject(404)
			}
			page.Title = "评论"
			page.Canonical += fmt.Sprintf("?mid=%d&rid=%d", mid, rid)
			discussion.Mid = mid
			config := commentpage.Config{SiteName: settings.SiteName, DefaultLang: settings.DefaultLang, EnabledLangs: settings.Langs}
			comments, err := commentpage.New(resolver.db, config).List(ctx, route.Lang, mid, rid, number, settings.CommentSize)
			if err != nil {
				return resolve.Result{}, err
			}
			for _, entry := range comments.Items {
				discussion.Messages = append(discussion.Messages, resolve.Message{ID: entry.ID, Name: entry.Name, Content: entry.Content, CreatedAt: entry.CreatedAt})
			}
			data.TotalPages, data.Total = comments.Pagination.TotalPages, comments.Pagination.Total
		}
		if number > 1 {
			data.Prev = seo.PagedCanonical(page.Canonical, number-1)
		}
		if number < data.TotalPages {
			data.Next = seo.PagedCanonical(page.Canonical, number+1)
		}
		page.Canonical = seo.PagedCanonical(page.Canonical, number)
	}
	return resolve.Result{Kind: resolve.KindMiss, NoStore: true, Page: page}, nil
}
