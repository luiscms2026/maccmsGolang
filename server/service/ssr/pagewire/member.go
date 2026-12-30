package pagewire

import (
	"context"
	"errors"
	"fmt"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/invitecode"
	"github.com/flipped-aurora/gin-vue-admin/server/service/social/feed"
	"net/url"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"github.com/flipped-aurora/gin-vue-admin/server/service/points/sign"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cardspage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/checkinpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/invitepage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/mallpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/notifypage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/orderpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/tradepage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/userdynamicspage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/usergrouppage"
)

func oauthRedirect(route resolve.Route, request resolve.Request) (resolve.Result, error) {
	if request.Path != route.ID {
		return reject(404)
	}
	query := url.Values(request.Query)
	provider := query.Get("type")
	if suffix, found := strings.CutPrefix(route.ID, "/user/logincallback/type/"); found {
		provider = suffix
	}
	switch provider {
	case "github", "gitee", "qq", "weixin":
	default:
		return reject(404)
	}
	destination := "/api/oauth/" + provider + "/authorize?mode=page"
	if route.ID != "/user/oauth" {
		if query.Get("state") == "" || query.Get("code") == "" {
			return reject(422)
		}
		destination = "/api/oauth/" + provider + "/callback?" + url.Values{"state": {query.Get("state")}, "code": {query.Get("code")}}.Encode()
	}
	return resolve.Result{Kind: resolve.KindRedirect, Location: destination}, nil
}

var memberPages = map[string]string{
	"/user/logout": "退出登录", "/user/upgrade": "会员套餐", "/user/bind": "绑定账户", "/user/unbind": "解除绑定", "/user/portrait": "头像", "/user/reward": "邀请奖励", "/user/ulog": "访问记录", "/user/dynamics": "我的动态",
	"/user/checkin": "签到", "/user/mall-orders": "兑换记录", "/user/comment": "我的评论", "/user/gbook": "我的留言", "/user/plog": "积分记录",
	"/user/reg": "注册", "/user/findpass": "找回密码", "/user/findpass-msg": "密码找回结果",
	"/user/favs": "我的收藏", "/user/plays": "播放记录", "/user/downs": "下载记录", "/user/pay": "订单支付", "/user/orders": "我的订单", "/user/order-info": "订单详情", "/user/order_info": "订单详情",
	"/user/notify": "我的消息", "/user/cards": "我的卡密", "/user/mall": "积分商城", "/user/invite": "我的邀请", "/user/popedom": "我的权限", "/user/benefits": "会员权益", "/user/cash": "提现", "/user/buy": "充值",
}

func (resolver *contentResolver) member(ctx context.Context, site *resolve.Site, route resolve.Route, request resolve.Request) (resolve.Result, error) {
	scope := visibility.From(ctx)
	if !scope.MemberEnabled || request.Path != route.ID {
		return reject(404)
	}
	uid := int64(scope.UserID)
	number := pageFromQuery(request)
	page := &resolve.Page{Template: "member.html", Title: memberPages[route.ID], Robots: "noindex,nofollow", NoStore: true, Data: resolve.PageData{SiteName: resolver.siteName, Page: number}}
	result := resolve.Result{Kind: resolve.KindMiss, NoStore: true, Page: page}
	switch route.ID {
	case "/user/logout":
		if request.MemberToken != "" && resolver.memberAuth != nil {
			if err := resolver.memberAuth.Logout(ctx, request.MemberToken); err != nil {
				return resolve.Result{}, err
			}
		}
		return resolve.Result{Kind: resolve.KindRedirect, Location: "/user/login", Logout: true}, nil
	case "/user/reg", "/user/findpass", "/user/findpass-msg":
		if uid != 0 && route.ID == "/user/reg" {
			return resolve.Result{Kind: resolve.KindRedirect, Location: "/user"}, nil
		}
		page.Template = site.Template + "/" + strings.ReplaceAll(strings.TrimPrefix(route.ID, "/"), "/", "_")
		return result, nil
	}
	if route.ID == "/user/buy" && uid == 0 {
		page.Data.Links = []resolve.PageItem{{Title: "登录后充值", URL: "/user/login"}}
		return result, nil
	}
	if uid == 0 && route.ID != "/user/mall" && route.ID != "/user/upgrade" {
		return resolve.Result{Kind: resolve.KindRedirect, Location: "/user/login"}, nil
	}
	query := url.Values(request.Query)
	lang := route.Lang
	data := &page.Data
	size := resolver.pageSize
	add := func(title, link string) { data.Items = append(data.Items, resolve.PageItem{Title: title, URL: link}) }
	switch route.ID {
	case "/user/upgrade":
		var offers []struct {
			ID                                             int64
			Name                                           string
			PointsDay, PointsWeek, PointsMonth, PointsYear int64
		}
		if err := resolver.db.WithContext(ctx).Table("user_group").Select("id,name,points_day,points_week,points_month,points_year").Where("id>2 AND status=1").Order("id").Find(&offers).Error; err != nil {
			return resolve.Result{}, err
		}
		for _, offer := range offers {
			add(fmt.Sprintf("%s · 日 %d / 周 %d / 月 %d / 年 %d 积分", offer.Name, offer.PointsDay, offer.PointsWeek, offer.PointsMonth, offer.PointsYear), "")
		}
	case "/user/bind", "/user/unbind", "/user/portrait":
		var profile struct{ Phone, Email, Portrait, Name string }
		if err := resolver.db.WithContext(ctx).Table("user").Select("phone,email,portrait,name").Where("id=? AND status=1", uid).Take(&profile).Error; err != nil {
			return resolve.Result{}, err
		}
		if route.ID == "/user/portrait" {
			data.Items = []resolve.PageItem{{Title: profile.Name, Pic: profile.Portrait}}
			break
		}
		channel := "email"
		value := profile.Email
		if query.Get("ac") == "phone" {
			channel = "phone"
			value = profile.Phone
		}
		data.Query = channel
		data.Name = value
		if value != "" {
			add(value, "")
		}
		if route.ID == "/user/bind" {
			page.Template = site.Template + "/user_bind"
		}
	case "/user/reward":
		level, _ := strconv.Atoi(query.Get("level"))
		if level < 1 || level > 3 {
			level = 1
		}
		invites := invitecode.New(invitecode.NewGormStore(resolver.db), invitecode.Deps{})
		list, err := invites.ListInvitees(ctx, scope.UserID, invitecode.ListQuery{Level: level, Page: number, PerPage: size})
		if err != nil {
			return resolve.Result{}, err
		}
		for _, invite := range list.Items {
			add(invite.NickName+" · "+invite.CreatedAt.Format("2006-01-02"), "")
		}
		data.TotalPages = (int(list.Total) + size - 1) / size
		route.ID += "?level=" + strconv.Itoa(level)
	case "/user/dynamics":
		var cursor *int64
		if raw := query.Get("cursor"); raw != "" {
			number, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || number < 1 {
				return reject(422)
			}
			cursor = &number
		}
		repository := feed.NewStore(resolver.db)
		stream, err := feed.NewFeed(repository, feed.NewDynamic(repository)).MyTimeline(ctx, uid, cursor, &size)
		if err != nil {
			return resolve.Result{}, err
		}
		for _, event := range stream.Items {
			add(string(event.Type)+" · "+event.Text, "")
		}
		if stream.NextCursor != nil {
			data.Next = route.ID + "?cursor=" + strconv.FormatInt(*stream.NextCursor, 10)
		}
	case "/user/ulog":
		records := resolver.db.WithContext(ctx).Table("user_record").Where("user_id=?", uid)
		filters := url.Values{}
		if kind, err := strconv.Atoi(query.Get("type")); err == nil && kind >= 1 && kind <= 5 {
			records = records.Where("type=?", kind)
			filters.Set("type", strconv.Itoa(kind))
		}
		if module, err := strconv.Atoi(query.Get("mid")); err == nil && module > 0 && module <= 255 {
			records = records.Where("mid=?", module)
			filters.Set("mid", strconv.Itoa(module))
		}
		if len(filters) > 0 {
			route.ID += "?" + filters.Encode()
		}
		var rows []struct {
			Mid, Type, Rid int
			CreatedAt      string
		}
		if err := records.Select("mid,type,rid,created_at").Order("id DESC").Limit(size + 1).Offset((number - 1) * size).Find(&rows).Error; err != nil {
			return resolve.Result{}, err
		}
		if len(rows) > size {
			data.TotalPages = number + 1
			rows = rows[:size]
		}
		for _, row := range rows {
			add(fmt.Sprintf("%s · %d / %d · #%d", row.CreatedAt, row.Mid, row.Type, row.Rid), "")
		}
	case "/user/checkin":
		service := checkinpage.New(sign.NewService(sign.NewGormStore(resolver.db)), checkinpage.Config{SiteName: resolver.siteName, DefaultLang: site.DefaultLang})
		status, err := service.Status(ctx, lang, checkinpage.Identity{UserID: uid, Authenticated: true})
		if err != nil {
			return resolve.Result{}, err
		}
		if status.SignedToday {
			add("今日已签到", "")
		} else {
			add("今日未签到", "")
		}
		add(fmt.Sprintf("连续签到 %d 天", status.SerialDays), "")
		for _, milestone := range status.Milestones {
			add(fmt.Sprintf("%s · %d积分", milestone.Name, milestone.Points), "")
		}
	case "/user/mall-orders", "/user/comment", "/user/gbook", "/user/plog":
		table := map[string]string{"/user/mall-orders": "mall_order", "/user/comment": "comment", "/user/gbook": "gbook", "/user/plog": "points_log"}[route.ID]
		selection := "content AS text,status"
		if table == "mall_order" {
			selection = "goods_name AS text,points,quantity,status"
		}
		if table == "points_log" {
			selection = "remarks AS text,points"
		}
		var rows []struct {
			Text             string
			Points           int64
			Quantity, Status int
		}
		if err := resolver.db.WithContext(ctx).Table(table).Select(selection).Where("user_id=?", uid).Order("id DESC").Offset((number - 1) * size).Limit(size + 1).Find(&rows).Error; err != nil {
			return resolve.Result{}, err
		}
		if len(rows) > size {
			rows = rows[:size]
			data.TotalPages = number + 1
		}
		for _, row := range rows {
			switch table {
			case "mall_order":
				add(fmt.Sprintf("%s × %d · %d积分 · 状态%d", row.Text, row.Quantity, row.Points, row.Status), "")
			case "points_log":
				add(fmt.Sprintf("%+d积分 · %s", row.Points, row.Text), "")
			default:
				add(row.Text, "")
			}
		}
	case "/user/pay", "/user/orders", "/user/order-info", "/user/order_info":
		orders := orderpage.New(resolver.db, orderpage.Config{SiteName: resolver.siteName, DefaultLang: site.DefaultLang})
		owner := orderpage.Identity{UserID: uid, Authenticated: true}
		if route.ID == "/user/order_info" {
			id, err := strconv.ParseUint(query.Get("order_id"), 10, 63)
			if err != nil || id == 0 {
				return reject(404)
			}
			var code string
			if err := resolver.db.WithContext(ctx).Table("payment_order").Select("code").Where("id=? AND user_id=?", id, uid).Scan(&code).Error; err != nil {
				return resolve.Result{}, err
			}
			if code == "" {
				return reject(404)
			}
			return resolve.Result{Kind: resolve.KindRedirect, Location: "/user/order-info?code=" + url.QueryEscape(code)}, nil
		}
		if route.ID == "/user/orders" {
			list, err := orders.List(ctx, lang, owner)
			if err != nil {
				return resolve.Result{}, err
			}
			for _, order := range list.Items {
				add(fmt.Sprintf("%s · %s · %d积分 · %s", order.Code, order.Price, order.Points, order.CreatedAt), "/user/order-info?code="+url.QueryEscape(order.Code))
			}
		} else {
			code := strings.TrimSpace(query.Get("code"))
			if code == "" {
				code = strings.TrimSpace(query.Get("order_code"))
			}
			if code == "" {
				return reject(404)
			}
			detail, err := orders.Detail(ctx, lang, code, owner)
			if errors.Is(err, orderpage.ErrNotFound) {
				return reject(404)
			}
			if err != nil {
				return resolve.Result{}, err
			}
			order := detail.Order
			add("订单号："+order.Code, "")
			add("金额："+order.Price, "")
			add(fmt.Sprintf("积分：%d", order.Points), "")
			add(fmt.Sprintf("状态：%d", order.Status), "")
			add("创建时间："+order.CreatedAt, "")
		}
	case "/user/favs", "/user/plays", "/user/downs":
		kind := map[string]int{"/user/favs": 2, "/user/plays": 4, "/user/downs": 5}[route.ID]
		records, err := userdynamicspage.New(resolver.db, userdynamicspage.Config{SiteName: resolver.siteName, DefaultLang: site.DefaultLang}).Records(ctx, lang, userdynamicspage.Identity{UserID: uid, Authenticated: true}, number, size, kind)
		if err != nil {
			return resolve.Result{}, err
		}
		data.TotalPages = records.Pagination.TotalPages
		for _, record := range records.Items {
			module := map[int64]string{1: "vod", 2: "art", 12: "manga"}[record.Mid]
			if module == "" {
				continue
			}
			var name string
			visible := visibility.Exclude(resolver.db.WithContext(ctx).Table(module), "type_id", scope.PublicIDs())
			if err := visible.Select("name").Where("id=? AND status=1 AND recycled_at IS NULL", record.Rid).Scan(&name).Error; err != nil {
				return resolve.Result{}, err
			}
			if name == "" {
				continue
			}
			params := urlrule.Params{"id": record.Rid}
			if module == "vod" && kind != 2 && record.Sid > 0 && record.Nid > 0 {
				module = "play"
				if kind == 5 {
					module = "down"
				}
				params["sid"] = record.Sid
				params["nid"] = record.Nid
			}
			link, err := resolver.urls.Build(ctx, urlrule.Kind(module), params)
			if err != nil {
				return resolve.Result{}, err
			}
			add(name, link)
		}
	case "/user/notify":
		notices, err := notifypage.New(resolver.db, notifypage.Config{SiteName: resolver.siteName, DefaultLang: site.DefaultLang}).List(ctx, lang, notifypage.Identity{UserID: uid, Authenticated: true}, number, size)
		if err != nil {
			return resolve.Result{}, err
		}
		data.TotalPages = notices.Pagination.TotalPages
		for _, notice := range notices.Items {
			add(notice.Title+" · "+notice.Content, "")
		}
	case "/user/cards":
		cards, err := cardspage.New(resolver.db, cardspage.Config{SiteName: resolver.siteName, DefaultLang: site.DefaultLang}).Cards(ctx, lang, cardspage.Identity{UserID: uid, Authenticated: true}, number, size)
		if err != nil {
			return resolve.Result{}, err
		}
		data.TotalPages = cards.Pagination.TotalPages
		for _, card := range cards.Items {
			add(fmt.Sprintf("%s · %d积分 · %s", card.No, card.Points, card.UsedAt), "")
		}
	case "/user/mall":
		goods, err := mallpage.New(resolver.db, mallpage.Config{SiteName: resolver.siteName, DefaultLang: site.DefaultLang}).Goods(ctx, lang, number, size)
		if err != nil {
			return resolve.Result{}, err
		}
		data.TotalPages = goods.Pagination.TotalPages
		for _, item := range goods.Items {
			add(fmt.Sprintf("%s · %d积分 · 库存%d", item.Name, item.Points, item.Stock), "")
		}
	case "/user/invite":
		invite, err := invitepage.New(resolver.db, invitepage.Config{SiteName: resolver.siteName, DefaultLang: site.DefaultLang}).Status(ctx, lang, invitepage.Identity{UserID: uid, Authenticated: true})
		if err != nil {
			return resolve.Result{}, err
		}
		add("邀请码："+invite.InviteCode, "")
		add(fmt.Sprintf("邀请人数：%d", invite.InviteCount), "")
	case "/user/popedom", "/user/benefits":
		groups, err := usergrouppage.New(resolver.db, usergrouppage.Config{SiteName: resolver.siteName, DefaultLang: site.DefaultLang}).Groups(ctx, lang, usergrouppage.Identity{UserID: uid, Authenticated: true})
		if err != nil {
			return resolve.Result{}, err
		}
		for _, group := range groups.Groups {
			if group.Status == 1 {
				add(group.Name, "")
			}
		}
	case "/user/cash", "/user/buy":
		if route.ID == "/user/buy" {
			data.MemberAction = "order"
		}
		balance, err := tradepage.New(resolver.db, tradepage.Config{SiteName: resolver.siteName, DefaultLang: site.DefaultLang}).Balance(ctx, lang, tradepage.Identity{UserID: uid, Authenticated: true})
		if err != nil {
			return resolve.Result{}, err
		}
		add(fmt.Sprintf("积分余额：%d", balance.Points), "")
		add(fmt.Sprintf("冻结积分：%d", balance.PointsFroze), "")
	default:
		return reject(404)
	}
	if number > 1 {
		data.Prev = seo.PagedCanonical(route.ID, number-1)
	}
	if number < data.TotalPages {
		data.Next = seo.PagedCanonical(route.ID, number+1)
	}
	return result, nil
}
