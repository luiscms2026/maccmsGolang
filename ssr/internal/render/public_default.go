package render

import (
	findpassview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/html-user-findpass-twig"
	findpassmsgview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/html-user-findpass_msg-twig"
	regview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/html-user-reg-twig"
	bindview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/user_bind"

	ai_chatview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/ai_chat"
	commentview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/comment"
	gbookview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/gbook"
	userview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/user"
	vodroleview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/vod_role"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
	artdetailview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/art_detail"
	artindexview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/art_index"
	artreadview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/art_read"
	artshowview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/art_show"
	downview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/down"
	labelview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/label"
	livedetailview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/live_detail"
	liveindexview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/live_index"
	mangaview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/manga"
	mangadetailview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/manga_detail"
	mangareadview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/manga_read"
	mapview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/map"
	playview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/play"
	plotview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/plot"
	plotdetailview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/plot_detail"
	roleview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/role"
	searchhubview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/search_hub"
	topicdetailview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/topic_detail"
	topicindexview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/topic_index"
	typeindexview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/type_index"
	voddetailview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/vod_detail"
	vodindexview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/vod_index"
	vodlastview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/vod_last"
	vodsearchview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/vod_search"
	vodshowview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/vod_show"
	websiteview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/website"
	"io"
)

func renderDefault(out io.Writer, name string, model page.Model) error {
	data := model.Data
	prefix := model.Language.Prefix(model.Language.Lang)
	switch name {
	case "user_reg":
		return regview.Render(out, regview.Page{SiteName: data.SiteName, Lang: model.Language.Lang})
	case "user_findpass":
		return findpassview.Render(out, findpassview.FindPassPage{SiteName: data.SiteName, Lang: model.Language.Lang})
	case "user_findpass-msg":
		return findpassmsgview.Render(out, findpassmsgview.Page{SiteName: data.SiteName, Lang: model.Language.Lang})
	case "user_bind":
		phone, email := "", ""
		if data.Query == "phone" {
			phone = data.Name
		} else {
			email = data.Name
		}
		return bindview.Render(out, bindview.Page{SiteName: data.SiteName, Robots: model.Robots, Lang: model.Language.Lang, AC: data.Query, Readonly: data.Name != "", Phone: phone, Email: email})
	case "user_login":
		return userview.RenderLogin(out, userview.LoginPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang})
	case "user_index", "user_info":
		member := data.Member
		if member == nil && name == "user_index" {
			return userview.RenderIndex(out, userview.IndexPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Member: nil})
		}
		if member == nil {
			return ErrUnknownTemplate
		}
		profile := userview.Member{ID: int(member.ID), Name: member.Name, NickName: member.NickName, Points: int(member.Points)}
		if name == "user_info" {
			return userview.RenderInfo(out, userview.InfoPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Member: profile})
		}
		return userview.RenderIndex(out, userview.IndexPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Member: &profile})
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
		view := gbookview.Page{SiteName: data.SiteName, Title: model.Title, Canonical: model.Canonical, Lang: model.Language.Lang, RID: int64(discussion.Rid), Config: gbookview.Config{Status: true, Audit: discussion.Audit, Timespan: discussion.Timespan, Login: discussion.Login, Verify: discussion.Verify, ContentMaxLen: discussion.MaxLen}}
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
	case "vod_role":
		view := vodroleview.ShowPage{SiteName: data.SiteName, Lang: model.Language.Lang, Canonical: model.Canonical, Vod: vodroleview.Vod{ID: data.ID, Name: data.Name}, Total: int(data.Total)}
		for _, item := range data.Items {
			view.Roles = append(view.Roles, vodroleview.Role{ID: item.ID, Name: item.Title, Pic: item.Pic})
		}
		return vodroleview.Render(out, view)
	case "vod_index":
		view := vodindexview.IndexPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Page: data.Page, TotalPages: data.TotalPages, PageBase: prefix + "/vod"}
		for _, card := range data.Items {
			view.Items = append(view.Items, card)
		}
		return vodindexview.Render(out, view)
	case "vod_detail":
		view := voddetailview.DetailPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Vod: voddetailview.Vod{ID: data.ID, Name: data.Name, Blurb: data.Blurb, Pic: data.Cover}}
		return voddetailview.Render(out, view)
	case "vod_search":
		view := vodsearchview.SearchPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total), Keyword: data.Query, Prev: data.Prev, Next: data.Next}
		for _, card := range data.Items {
			view.Items = append(view.Items, vodsearchview.SearchItem{Item: card, Thumb: card.Pic, DetailURL: card.URL})
		}
		return vodsearchview.Render(out, view)
	case "vod_last":
		view := vodlastview.LastPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots}
		view.Groups = []vodlastview.Group{{}}
		for _, card := range data.Items {
			view.Groups[0].Items = append(view.Groups[0].Items, vodlastview.Item{Item: card, ID: card.ID, Pic: card.Pic})
		}
		return vodlastview.Render(out, view)
	case "vod_show":
		view := vodshowview.ShowPage{Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total), TypeName: model.Title}
		view.Data = data
		return vodshowview.Render(out, view)
	case "search_hub":
		view := searchhubview.SearchHubPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, SearchAction: prefix + "/search"}
		return searchhubview.Render(out, view)
	case "type_index":
		view := typeindexview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Type: typeindexview.TypeInfo{ID: data.ID, Name: model.Title}, Pager: typeindexview.Pager{Page: data.Page, TotalPages: data.TotalPages, Total: int64(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, typeindexview.Item{Item: card, Thumb: card.Pic})
		}
		return typeindexview.Render(out, view)
	case "map":
		view := mapview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Pagination: mapview.Pagination{Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, mapview.Item{ID: uint32(card.ID), Name: card.Title, URL: card.URL, Thumb: card.Pic})
		}
		return mapview.Render(out, view)
	case "label_rank":
		view := labelview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords}
		view.Week = []labelview.RankRow{{}}
		for _, card := range data.Items {
			view.Week[0].Items = append(view.Week[0].Items, labelview.RankItem{ID: card.ID, Name: card.Title, URL: card.URL})
		}
		return labelview.Render(out, view)
	case "role_index":
		view := roleview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Pager: roleview.Pager{Page: data.Page, TotalPages: data.TotalPages, Total: int64(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, roleview.Item{Item: card, ID: card.ID, Thumb: card.Pic})
		}
		return roleview.Render(out, view)
	case "role_detail":
		view := roleview.DetailPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Vod: &roleview.Vod{ID: data.ID, Name: data.Name, Pic: data.Cover, URL: model.Canonical}, Role: roleview.Role{ID: data.ID, Name: data.Name, Pic: data.Cover}}
		return roleview.RenderDetail(out, view)
	case "art_index":
		view := artindexview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots}
		for _, card := range data.Items {
			view.LatestItems = append(view.LatestItems, artindexview.ArtItem{Item: card, Pic: card.Pic})
		}
		if data.Arts != nil {
			for _, card := range data.Arts.Hot {
				view.HotItems = append(view.HotItems, artindexview.ArtItem{Item: card, Pic: card.Pic})
			}
		}
		return artindexview.Render(out, view)
	case "art_detail":
		view := artdetailview.DetailPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Art: artdetailview.Art{ID: data.ID, Name: data.Name, Blurb: data.Blurb, Pic: data.Cover}}
		for _, chapter := range data.Links {
			view.Art.Pages = append(view.Art.Pages, artdetailview.Chapter{Page: int(chapter.ID), Title: chapter.Title})
		}
		return artdetailview.Render(out, view)
	case "art_read":
		view := artreadview.ReadPage{SiteName: data.SiteName, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Robots: model.Robots, Art: artreadview.Art{ID: data.ID, Name: data.Name, Blurb: data.Blurb}, Read: artreadview.Read{Page: data.NID, PageCount: data.TotalPages}}
		return artreadview.Render(out, view)
	case "art_show":
		view := artshowview.ShowPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Page: data.Page, TotalPages: data.TotalPages, Total: int64(data.Total), TypeName: model.Title}
		for _, card := range data.Items {
			view.Items = append(view.Items, artshowview.ArtItem{Title: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return artshowview.Render(out, view)
	case "manga_index":
		view := mangaview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots}
		for _, card := range data.Items {
			view.LatestItems = append(view.LatestItems, mangaview.MangaItem{Item: card, ID: card.ID, Pic: card.Pic})
		}
		return mangaview.Render(out, view)
	case "manga_detail":
		view := mangadetailview.DetailPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Manga: mangadetailview.Manga{ID: data.ID, Name: data.Name, Blurb: data.Blurb, Pic: data.Cover}}
		return mangadetailview.Render(out, view)
	case "manga_read":
		view := mangareadview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Manga: mangareadview.Manga{ID: data.ID, Name: data.Name, Pic: data.Cover}, Chapter: mangareadview.Chapter{Name: data.Name, Pages: pictures(data.Items)}}
		return mangareadview.Render(out, view)
	case "manga_show":
		view := mangaview.ShowPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Pager: mangaview.ShowPager{Page: data.Page, TotalPages: data.TotalPages, Total: int64(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, mangaview.MangaItem{Item: card, ID: card.ID, Pic: card.Pic})
		}
		return mangaview.RenderShow(out, view)
	case "plot_index":
		view := plotview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Page: data.Page, TotalPages: data.TotalPages}
		for _, card := range data.Items {
			view.Items = append(view.Items, plotview.Item{ID: card.ID, Name: card.Title, Pic: card.Pic, Href: card.URL})
		}
		return plotview.Render(out, view)
	case "plot_detail":
		view := plotdetailview.DetailPage{SiteName: data.SiteName, Lang: model.Language.Lang, Canonical: model.Canonical, Robots: model.Robots, Vod: plotdetailview.Vod{ID: data.ID, Name: data.Name}}
		return plotdetailview.Render(out, view)
	case "website_index":
		view := websiteview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Page: data.Page, TotalPages: data.TotalPages, Total: int64(data.Total)}
		for _, card := range data.Items {
			view.Items = append(view.Items, websiteview.Website{ID: card.ID, Name: card.Title, Href: card.URL})
		}
		return websiteview.Render(out, view)
	case "website_detail":
		view := websiteview.DetailPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Website: websiteview.WebsiteDetail{ID: data.ID, Name: data.Name}}
		return websiteview.RenderDetail(out, view)
	case "live_index":
		view := liveindexview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Pagination: liveindexview.Pagination{Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, liveindexview.LiveItem{ID: uint32(card.ID), Name: card.Title, Pic: card.Pic, Href: card.URL})
		}
		return liveindexview.Render(out, view)
	case "live_detail":
		view := livedetailview.DetailPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Robots: model.Robots, Live: livedetailview.LiveDetail{ID: uint32(data.ID), Name: data.Name, Blurb: data.Blurb, Pic: data.Cover}}
		return livedetailview.Render(out, view)
	case "topic_index":
		view := topicindexview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Pager: topicindexview.Pager{Page: data.Page, TotalPages: data.TotalPages, Total: int64(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, topicindexview.Item{Item: card, ID: card.ID, Pic: card.Pic})
		}
		return topicindexview.Render(out, view)
	case "topic_detail":
		view := topicdetailview.Page{SiteName: data.SiteName, Lang: model.Language.Lang, Canonical: model.Canonical, Robots: model.Robots, Topic: topicdetailview.Topic{ID: data.ID, Name: data.Name, Blurb: data.Blurb, Pic: data.Cover}, Pagination: topicdetailview.Pagination{Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, topicdetailview.RelatedItem{ID: card.ID, Name: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return topicdetailview.Render(out, view)
	case "play":
		view := playview.PlayPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Vod: playview.Vod{ID: data.ID, Name: data.Name, Pic: data.Cover}, Gate: playview.Gate{State: data.GateState, Reason: data.GateReason, Points: data.GatePoints}, Episode: playview.Episode{Name: model.Title, NID: data.NID, URL: model.Canonical}, Source: playview.Source{SID: data.SID}}
		return playview.Render(out, view)
	case "down":
		view := downview.DownPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, TypeName: model.Title, Vod: downview.DownVod{ID: data.ID, Name: data.Name, Pic: data.Cover}, Gate: downview.DownGate{State: data.GateState, Points: data.GatePoints}, Episode: downview.DownEpisode{Name: model.Title, NID: data.NID, URL: model.Canonical}, Source: downview.DownSource{SID: data.SID}}
		return downview.RenderDown(out, view)
	default:
		return ErrUnknownTemplate
	}
}
