package render

import (
	ai "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/ai"
	findpassview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/html-user-findpass-twig"
	findpassmsgview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/html-user-findpass_msg-twig"
	regview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/html-user-reg-twig"
	recommended "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/label_recommended"
	bindview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/user_bind"

	seriesindex "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/series_index"
	seriesshow "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/series_show"
	shortdramaindex "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/short_drama_index"
	shortdramashow "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/short_drama_show"
	"strconv"

	ai_chatview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/ai_chat"
	commentview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/comment"
	gbookview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/gbook"
	userview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/user"
	vodroleview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/vod_role"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
	artdetailview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/art_detail"
	artindexview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/art_index"
	artreadview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/art_read"
	artshowview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/art_show"
	downview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/down"
	labelview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/label"
	livedetailview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/live_detail"
	liveindexview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/live_index"
	mangadetailview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/manga_detail"
	mangaindexview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/manga_index"
	mangareadview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/manga_read"
	mangashowview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/manga_show"
	mapview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/map"
	playview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/play"
	plotdetailview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/plot_detail"
	plotindexview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/plot_index"
	roleview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/role"
	searchhubview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/search_hub"
	topicdetailview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/topic_detail"
	topicindexview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/topic_index"
	typeindexview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/type_index"
	voddetailview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/vod_detail"
	vodindexview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/vod_index"
	vodlastview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/vod_last"
	vodsearchview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/vod_search"
	vodshowview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/vod_show"
	websiteview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/website"
	websitedetailview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/website_detail"
	"io"
)

func renderLulu(out io.Writer, name string, model page.Model) error {
	data := model.Data
	prefix := model.Language.Prefix(model.Language.Lang)
	switch name {
	case "user_reg":
		return regview.Render(out, regview.Page{SiteName: data.SiteName, Lang: model.Language.Lang})
	case "user_findpass":
		return findpassview.Render(out, findpassview.Page{SiteName: data.SiteName, Lang: model.Language.Lang})
	case "user_findpass-msg":
		return findpassmsgview.Render(out, findpassmsgview.Page{SiteName: data.SiteName, Lang: model.Language.Lang})
	case "recommended":
		view := recommended.RecommendedPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Canonical: model.Canonical, Pagination: recommended.Pagination{Page: data.Page, Total: int(data.Total), TotalPages: data.TotalPages, PerPage: 20}}
		for _, item := range data.Items {
			view.Items = append(view.Items, recommended.Card{ID: item.ID, Name: item.Title, Pic: item.Pic, Href: item.URL})
		}
		return recommended.RenderRecommended(out, view)
	case "ai":
		if data.Plugin == nil {
			return ErrUnknownTemplate
		}
		online := data.Name == "43"
		view := ai.Page{SiteName: data.SiteName, Lang: model.Language.Lang, Title: model.Title, ToolID: data.Name, ToolOnline: &online, View: data.Query, Canonical: model.Canonical}
		for _, entry := range data.Plugin.Cases {
			view.Cases = append(view.Cases, ai.Case{Title: entry.Title, Prompt: entry.Prompt, Original: entry.Original, Result: entry.Result, Thumb: entry.Thumb, CreateHref: "/ai/create/43"})
		}
		return ai.Render(out, view)
	case "user_bind":
		phone, email := "", ""
		if data.Query == "phone" {
			phone = data.Name
		} else {
			email = data.Name
		}
		return bindview.Render(out, bindview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Ac: data.Query, BindReadonly: data.Name != "", Phone: phone, Email: email})
	case "user_login":
		return userview.RenderLogin(out, userview.LoginPage{Envelope: userview.Envelope{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang}})
	case "user_index", "user_info":
		member := data.Member
		if member == nil && name == "user_index" {
			return userview.RenderIndex(out, userview.IndexPage{Envelope: userview.Envelope{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang}, User: nil})
		}
		if member == nil {
			return ErrUnknownTemplate
		}
		profile := userview.User{ID: int(member.ID), Name: member.Name, NickName: member.NickName, Points: member.Points}
		if name == "user_info" {
			return userview.RenderInfo(out, userview.InfoPage{Envelope: userview.Envelope{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang}, User: profile})
		}
		return userview.RenderIndex(out, userview.IndexPage{Envelope: userview.Envelope{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang}, User: &profile})
	case "ai_chat":
		chat := data.Chat
		if chat == nil {
			return ErrUnknownTemplate
		}
		return ai_chatview.Render(out, ai_chatview.ChatPage{SiteName: data.SiteName, Lang: model.Language.Lang, DefaultLang: model.Language.Default, Canonical: model.Canonical, APIURL: chat.APIURL, CaptchaURL: chat.CaptchaURL, VerifyURL: chat.VerifyURL, LoginURL: chat.LoginURL, SearchURL: chat.SearchURL, MaxChars: chat.MaxChars})
	case "gbook":
		discussion := data.Discussion
		if discussion == nil {
			return ErrUnknownTemplate
		}
		view := gbookview.Page{SiteName: data.SiteName, Title: model.Title, Canonical: model.Canonical, Lang: model.Language.Lang, RID: int64(discussion.Rid), Config: gbookview.Config{Login: discussion.Login, Verify: discussion.Verify, ContentMaxLen: discussion.MaxLen}}
		for _, message := range discussion.Messages {
			view.Items = append(view.Items, gbookview.Item{Status: 1, RID: uint32(discussion.Rid), ID: message.ID, UserName: message.Name, Content: message.Content, Reply: message.Reply, CreatedAt: message.CreatedAt})
		}
		return gbookview.Render(out, view)
	case "comment":
		discussion := data.Discussion
		if discussion == nil {
			return ErrUnknownTemplate
		}
		view := commentview.Page{SiteName: data.SiteName, Title: model.Title, Canonical: model.Canonical, Lang: model.Language.Lang, DefaultLang: model.Language.Default, Mid: discussion.Mid, Rid: discussion.Rid}
		for _, message := range discussion.Messages {
			view.Items = append(view.Items, commentview.CommentItem{ID: message.ID, Mid: int8(discussion.Mid), Rid: int32(discussion.Rid), UserName: message.Name, Content: message.Content, CreatedAt: message.CreatedAt})
		}
		return commentview.Render(out, view)
	case "short_drama_index":
		view := shortdramaindex.Page{SiteName: data.SiteName, Lang: model.Language.Lang, Title: model.Title, Canonical: model.Canonical}
		for _, card := range data.Items {
			view.Items = append(view.Items, shortdramaindex.Item{Title: card.Title, Pic: card.Pic, Href: card.URL, ID: strconv.FormatInt(card.ID, 10)})
		}
		return shortdramaindex.Render(out, view)
	case "short_drama_show":
		view := shortdramashow.Page{SiteName: data.SiteName, Lang: model.Language.Lang, ShortID: strconv.FormatInt(data.ID, 10), Canonical: model.Canonical}
		for _, card := range data.Items {
			view.Items = append(view.Items, shortdramashow.Item{ID: card.ID, Title: card.Title, Pic: card.Pic})
		}
		return shortdramashow.Render(out, view)
	case "series_index":
		view := seriesindex.Page{SiteName: data.SiteName, Lang: model.Language.Lang, Canonical: model.Canonical, Keyword: data.Query, Total: int(data.Total), Pagination: seriesindex.Pagination{Page: data.Page, TotalPages: data.TotalPages}}
		for _, card := range data.Items {
			view.Items = append(view.Items, seriesindex.Card{Title: card.Title, Pic: card.Pic, Href: card.URL})
		}
		return seriesindex.Render(out, view)
	case "series_show":
		view := seriesshow.ShowPage{SiteName: data.SiteName, Lang: model.Language.Lang, Canonical: model.Canonical, SeriesID: data.ID, SeriesTitle: data.Name, SeriesBlurb: data.Blurb, Vod: seriesshow.Vod{ID: data.ID, Name: data.Name, Pic: data.Cover}}
		for _, link := range data.Links {
			view.Episodes = append(view.Episodes, seriesshow.Episode{NID: int(link.ID), Name: link.Title, Href: link.URL})
		}
		return seriesshow.Render(out, view)
	case "vod_role":
		view := vodroleview.ShowPage{SiteName: data.SiteName, Lang: model.Language.Lang, Canonical: model.Canonical, Vod: vodroleview.Vod{ID: data.ID, Name: data.Name}, Total: int(data.Total)}
		for _, item := range data.Items {
			view.Roles = append(view.Roles, vodroleview.Role{ID: item.ID, Name: item.Title, Pic: item.Pic})
		}
		return vodroleview.Render(out, view)
	case "vod_index":
		view := vodindexview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Page: data.Page, TotalPages: data.TotalPages, PageTitle: model.Title, Base: prefix + "/vod"}
		for _, card := range data.Items {
			view.Items = append(view.Items, vodindexview.Card{ID: card.ID, Title: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return vodindexview.Render(out, view)
	case "vod_detail":
		view := voddetailview.DetailPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, TypeName: model.Title, Vod: voddetailview.Vod{ID: data.ID, Name: data.Name, Blurb: data.Blurb, Pic: data.Cover}}
		return voddetailview.Render(out, view)
	case "vod_search":
		view := vodsearchview.Page{SiteName: data.SiteName, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total), WD: data.Query}
		for _, card := range data.Items {
			view.Items = append(view.Items, vodsearchview.Item{ID: int(card.ID), Name: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return vodsearchview.Render(out, view)
	case "vod_last":
		view := vodlastview.LastPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Page: data.Page}
		for _, card := range data.Items {
			view.Items = append(view.Items, vodlastview.Item{ID: card.ID, Name: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return vodlastview.Render(out, view)
	case "vod_show":
		view := vodshowview.ShowPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, PageTitle: model.Title, Pagination: vodshowview.Pagination{Page: data.Page, TotalPages: data.TotalPages}}
		for _, card := range data.Items {
			view.Items = append(view.Items, vodshowview.Card{ID: int(card.ID), Name: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return vodshowview.Render(out, view)
	case "search_hub":
		view := searchhubview.Page{SiteName: data.SiteName, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Page: data.Page, TotalPages: data.TotalPages, WD: data.Query}
		for _, card := range data.Items {
			view.Items = append(view.Items, searchhubview.Card{ID: card.ID, Title: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return searchhubview.Render(out, view)
	case "type_index":
		view := typeindexview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Robots: model.Robots, TypeName: model.Title, TypeID: data.ID, Pagination: typeindexview.Pagination{Page: data.Page, TotalPages: data.TotalPages}}
		for _, card := range data.Items {
			view.Items = append(view.Items, typeindexview.Item{Item: card, ID: card.ID, Pic: card.Pic})
		}
		return typeindexview.Render(out, view)
	case "map":
		view := mapview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Pagination: mapview.Pagination{Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, mapview.Item{ID: uint32(card.ID), Name: card.Title, ResolvedURL: card.URL})
		}
		return mapview.Render(out, view)
	case "label_rank":
		view := labelview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, PageTitle: model.Title, Pagination: labelview.Pagination{Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, labelview.Card{ID: card.ID, Name: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return labelview.Render(out, view)
	case "role_index":
		view := roleview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, PageTitle: model.Title, Pagination: roleview.Pagination{Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, roleview.Card{ID: card.ID, Name: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return roleview.Render(out, view)
	case "role_detail":
		view := roleview.DetailPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, PageTitle: model.Title, Vod: &roleview.VodCard{ID: data.ID, Name: data.Name, Pic: data.Cover}, Role: roleview.RoleDetail{ID: data.ID, Name: data.Name, Pic: data.Cover}}
		return roleview.RenderDetail(out, view)
	case "art_index":
		view := artindexview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, PageTitle: model.Title}
		for _, card := range data.Items {
			view.Latest = append(view.Latest, artindexview.Card{ID: card.ID, Name: card.Title, URL: card.URL, Pic: card.Pic})
		}
		if data.Arts != nil {
			for _, card := range data.Arts.Hot {
				view.Hot = append(view.Hot, artindexview.Card{ID: card.ID, Name: card.Title, URL: card.URL, Pic: card.Pic})
			}
		}
		return artindexview.Render(out, view)
	case "art_detail":
		view := artdetailview.DetailPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Art: artdetailview.Art{ID: data.ID, Name: data.Name, Blurb: data.Blurb, Pic: data.Cover}}
		for _, chapter := range data.Links {
			view.Art.Pages = append(view.Art.Pages, artdetailview.Page{Page: int(chapter.ID), Title: chapter.Title})
		}
		return artdetailview.Render(out, view)
	case "art_read":
		view := artreadview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Canonical: model.Canonical, Robots: model.Robots, Art: artreadview.Art{ID: data.ID, Name: data.Name, URL: model.Canonical}, Read: artreadview.Read{Page: data.NID, PageCount: data.TotalPages}}
		return artreadview.Render(out, view)
	case "art_show":
		view := artshowview.Page{SiteName: data.SiteName, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, TypeName: model.Title, PageTitle: model.Title, Pagination: artshowview.Pagination{Page: data.Page, TotalPages: data.TotalPages}}
		for _, card := range data.Items {
			view.Items = append(view.Items, artshowview.Card{ID: card.ID, Name: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return artshowview.Render(out, view)
	case "manga_index":
		view := mangaindexview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, PageTitle: model.Title}
		for _, card := range data.Items {
			view.Latest = append(view.Latest, mangaindexview.Card{ID: card.ID, Name: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return mangaindexview.Render(out, view)
	case "manga_detail":
		view := mangadetailview.DetailPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Manga: mangadetailview.Manga{ID: data.ID, Name: data.Name, Blurb: data.Blurb, Pic: data.Cover}}
		return mangadetailview.Render(out, view)
	case "manga_read":
		view := mangareadview.ChapterPage{SiteName: data.SiteName, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Manga: mangareadview.Manga{ID: data.ID, Name: data.Name, Pic: data.Cover}, Chapter: mangareadview.Chapter{Name: data.Name, SID: data.SID, NID: data.NID, Pages: pictures(data.Items)}}
		return mangareadview.Render(out, view)
	case "manga_show":
		view := mangashowview.ShowPage{SiteName: data.SiteName, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, TypeName: model.Title, PageTitle: model.Title, Pagination: mangashowview.Pagination{Page: data.Page, TotalPages: data.TotalPages}}
		for _, card := range data.Items {
			view.Items = append(view.Items, mangashowview.Card{ID: card.ID, Name: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return mangashowview.Render(out, view)
	case "plot_index":
		view := plotindexview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, PageTitle: model.Title, Pagination: plotindexview.Pagination{Page: data.Page, TotalPages: data.TotalPages}}
		for _, card := range data.Items {
			view.Items = append(view.Items, plotindexview.Item{ID: card.ID, Name: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return plotindexview.Render(out, view)
	case "plot_detail":
		view := plotdetailview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, PageTitle: model.Title, Vod: plotdetailview.Vod{ID: data.ID, Name: data.Name, Blurb: data.Blurb, Pic: data.Cover}}
		return plotdetailview.Render(out, view)
	case "website_index":
		view := websiteview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, PageTitle: model.Title, Pagination: websiteview.Pagination{Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, websiteview.Card{ID: card.ID, Name: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return websiteview.Render(out, view)
	case "website_detail":
		view := websitedetailview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, PageTitle: model.Title, Website: websitedetailview.Website{ID: data.ID, Name: data.Name, Blurb: data.Blurb, Pic: data.Cover}}
		return websitedetailview.Render(out, view)
	case "live_index":
		view := liveindexview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Pagination: liveindexview.Pagination{Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, liveindexview.Item{ID: uint32(card.ID), Name: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return liveindexview.Render(out, view)
	case "live_detail":
		view := livedetailview.DetailPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Robots: model.Robots, Live: livedetailview.LiveDetail{ID: uint32(data.ID), Name: data.Name, Blurb: data.Blurb, Pic: data.Cover}}
		return livedetailview.Render(out, view)
	case "topic_index":
		view := topicindexview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, PageTitle: model.Title, Pagination: topicindexview.Pagination{Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, topicindexview.Card{ID: card.ID, Name: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return topicindexview.Render(out, view)
	case "topic_detail":
		view := topicdetailview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, PageTitle: model.Title, Topic: topicdetailview.Topic{ID: data.ID, Name: data.Name, Blurb: data.Blurb, Pic: data.Cover}}
		for _, card := range data.Items {
			view.Items = append(view.Items, topicdetailview.Item{ID: card.ID, Name: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return topicdetailview.Render(out, view)
	case "play":
		view := playview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, TypeName: model.Title, SID: data.SID, NID: data.NID, Vod: playview.Vod{ID: data.ID, Name: data.Name, Pic: data.Cover}, Gate: playview.Gate{State: data.GateState, Reason: data.GateReason, Points: data.GatePoints}}
		return playview.Render(out, view)
	case "down":
		view := downview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, PageTitle: model.Title, Vod: downview.Vod{ID: data.ID, Name: data.Name, Pic: data.Cover}}
		return downview.Render(out, view)
	default:
		return ErrUnknownTemplate
	}
}
