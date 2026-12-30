package render

import (
	download "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/download"
	playlists "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/playlists"
	shortdramaindex "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/short_drama_index"
	shortdramashow "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/short_drama_show"
	subview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/user_sub"
	"strconv"

	ai_chatview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/ai_chat"
	commentview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/comment"
	gbookview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/gbook"
	userview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/user"
	vodroleview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/vod_role"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
	artdetailview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/art_detail"
	artindexview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/art_index"
	artreadview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/art_read"
	artshowview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/art_show"
	downview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/down"
	labelview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/label"
	livedetailview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/live_detail"
	liveindexview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/live_index"
	mangadetailview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/manga_detail"
	mangaindexview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/manga_index"
	mangareadview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/manga_read"
	mangashowview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/manga_show"
	mapview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/map"
	playview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/play"
	plotdetailview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/plot_detail"
	plotindexview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/plot_index"
	roleview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/role"
	searchhubview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/search_hub"
	topicdetailview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/topic_detail"
	topicindexview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/topic_index"
	typeindexview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/type_index"
	voddetailview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/vod_detail"
	vodindexview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/vod_index"
	vodlastview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/vod_last"
	vodsearchview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/vod_search"
	vodshowview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/vod_show"
	websiteview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/website"
	websitedetailview "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/website_detail"
	"io"
)

func renderKanju(out io.Writer, name string, model page.Model) error {
	data := model.Data
	prefix := model.Language.Prefix(model.Language.Lang)
	switch name {
	case "user_reg":
		return userview.RenderReg(out, userview.RegisterPage{Envelope: userview.Envelope{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang}})
	case "user_findpass":
		return subview.RenderFindpass(out, subview.FindpassPage{Envelope: subview.Envelope{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang}})
	case "user_findpass-msg":
		return subview.RenderFindpassMsg(out, subview.FindpassMsgPage{Envelope: subview.Envelope{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang}})
	case "download", "playlist_mine", "playlist_code", "playlist_detail", "playlist_explore":
		plugin := data.Plugin
		if plugin == nil {
			return ErrUnknownTemplate
		}
		switch name {
		case "download":
			return download.Render(out, download.Page{Title: model.Title, Lang: model.Language.Lang, SiteName: data.SiteName, AndroidURL: plugin.Android, IOSURL: plugin.IOS})
		case "playlist_mine":
			view := playlists.MinePage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, LoggedIn: plugin.SignedIn}
			for _, item := range data.Items {
				view.Created = append(view.Created, playlists.MineCard{ID: item.ID, Title: item.Title, Pic: item.Pic})
			}
			return playlists.RenderMine(out, view)
		case "playlist_code":
			return playlists.RenderShareCode(out, playlists.ShareCodePage{Title: model.Title, SiteName: data.SiteName, Lang: model.Language.Lang})
		case "playlist_detail":
			view := playlists.DetailPage{SiteName: data.SiteName, Lang: model.Language.Lang, Title: model.Title, PlaylistID: strconv.FormatInt(data.ID, 10), PlaylistName: model.Title, PlaylistSummary: data.Blurb, PlaylistCount: len(data.Items), PlaylistIsOwner: plugin.Owner, PlaylistVisibility: plugin.Visibility, PlaylistFavs: plugin.Favorites}
			for _, item := range data.Items {
				view.Items = append(view.Items, playlists.DetailItem{ID: item.ID, Title: item.Title, Name: item.Title, Pic: item.Pic, Href: item.URL})
			}
			return playlists.RenderDetail(out, view)
		}
		view := playlists.ExplorePage{SiteName: data.SiteName, Lang: model.Language.Lang, Canonical: model.Canonical, Sort: data.Query}
		for _, item := range data.Items {
			view.ItemsHot = append(view.ItemsHot, playlists.PlaylistCard{ID: strconv.FormatInt(item.ID, 10), Title: item.Title})
		}
		for _, item := range plugin.Newest {
			view.ItemsNew = append(view.ItemsNew, playlists.PlaylistCard{ID: strconv.FormatInt(item.ID, 10), Title: item.Title})
		}
		return playlists.RenderExplore(out, view)
	case "user_bind":
		phone, email := "", ""
		if data.Query == "phone" {
			phone = data.Name
		} else {
			email = data.Name
		}
		return userview.RenderBind(out, userview.BindPage{Envelope: userview.Envelope{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang}, AC: data.Query, Readonly: data.Name != "", Phone: phone, Email: email})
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
		profile := userview.User{Name: member.Name, NickName: member.NickName, Points: member.Points}
		if name == "user_info" {
			return userview.RenderInfo(out, userview.InfoPage{Envelope: userview.Envelope{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang}, User: &profile})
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
		view := gbookview.Page{SiteName: data.SiteName, Title: model.Title, Canonical: model.Canonical, Lang: model.Language.Lang, Rid: int64(discussion.Rid), Gbook: gbookview.Config{Login: discussion.Login, Verify: discussion.Verify, ContentMaxLen: discussion.MaxLen}}
		for _, message := range discussion.Messages {
			view.Items = append(view.Items, gbookview.Item{ID: message.ID, UserName: message.Name, Content: message.Content, Reply: message.Reply, CreatedAt: message.CreatedAt})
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
			view.Items = append(view.Items, shortdramaindex.Item{Title: card.Title, Pic: card.Pic, Href: card.URL, ID: card.ID})
		}
		return shortdramaindex.Render(out, view)
	case "short_drama_show":
		view := shortdramashow.Page{SiteName: data.SiteName, Lang: model.Language.Lang, ShortID: strconv.FormatInt(data.ID, 10), Canonical: model.Canonical}
		for _, card := range data.Items {
			view.Items = append(view.Items, shortdramashow.Item{ID: card.ID, Title: card.Title, Pic: card.Pic})
		}
		return shortdramashow.Render(out, view)
	case "vod_role":
		view := vodroleview.ShowPage{SiteName: data.SiteName, Lang: model.Language.Lang, Canonical: model.Canonical, Vod: vodroleview.Vod{ID: data.ID, Name: data.Name}, Total: int(data.Total)}
		for _, item := range data.Items {
			view.Roles = append(view.Roles, vodroleview.Role{ID: item.ID, Name: item.Title, Pic: item.Pic})
		}
		return vodroleview.Render(out, view)
	case "vod_index":
		view := vodindexview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, ChannelBase: prefix + "/vod", Pagination: vodindexview.Pagination{Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, vodindexview.Item{ID: card.ID, Name: card.Title, Pic: card.Pic, Href: card.URL})
		}
		return vodindexview.Render(out, view)
	case "vod_detail":
		view := voddetailview.DetailPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Vod: voddetailview.Vod{ID: data.ID, Name: data.Name, Pic: data.Cover}, Type: voddetailview.Type{}}
		return voddetailview.Render(out, view)
	case "vod_search":
		view := vodsearchview.SearchPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total), Keyword: data.Query}
		for _, card := range data.Items {
			view.Results = append(view.Results, vodsearchview.Result{ID: card.ID, Name: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return vodsearchview.Render(out, view)
	case "vod_last":
		view := vodlastview.LastPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots}
		view.Groups = []vodlastview.Group{{}}
		for _, card := range data.Items {
			view.Groups[0].Items = append(view.Groups[0].Items, vodlastview.Item{ID: card.ID, Name: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return vodlastview.Render(out, view)
	case "vod_show":
		view := vodshowview.ShowPage{SiteName: data.SiteName, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, PageTitle: model.Title, Pagination: vodshowview.Pagination{Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, vodshowview.CardItem{ID: card.ID, Name: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return vodshowview.Render(out, view)
	case "search_hub":
		view := searchhubview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Page: data.Page, TotalPages: data.TotalPages, WD: data.Query, SearchAction: prefix + "/search"}
		for _, card := range data.Items {
			view.Items = append(view.Items, searchhubview.Card{ID: card.ID, Name: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return searchhubview.Render(out, view)
	case "type_index":
		view := typeindexview.TypeIndexPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Page: data.Page, TotalPages: data.TotalPages, TypeName: model.Title, BaseURL: model.Canonical}
		for _, card := range data.Items {
			view.Items = append(view.Items, typeindexview.Card{ID: card.ID, Name: card.Title, URL: card.URL})
		}
		return typeindexview.Render(out, view)
	case "map":
		view := mapview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Pagination: mapview.Pagination{Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, mapview.Item{ID: uint32(card.ID), Name: card.Title, Link: card.URL})
		}
		return mapview.Render(out, view)
	case "label_rank":
		view := labelview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots}
		view.Week = []labelview.RankRow{{}}
		for _, card := range data.Items {
			view.Week[0].Items = append(view.Week[0].Items, labelview.RankItem{ID: card.ID, Name: card.Title, URL: card.URL})
		}
		return labelview.Render(out, view)
	case "role_index":
		view := roleview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Pagination: roleview.Pagination{Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, roleview.Card{ID: card.ID, Name: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return roleview.Render(out, view)
	case "role_detail":
		view := roleview.DetailPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Role: roleview.RoleDetail{ID: data.ID, Name: data.Name, Pic: data.Cover}}
		return roleview.RenderDetail(out, view)
	case "art_index":
		view := artindexview.ArtIndexPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots}
		for _, card := range data.Items {
			view.LatestItems = append(view.LatestItems, artindexview.Item{ID: card.ID, Name: card.Title, Pic: card.Pic, Href: card.URL})
		}
		if data.Arts != nil {
			for _, card := range data.Arts.Hot {
				view.HotItems = append(view.HotItems, artindexview.Item{ID: card.ID, Name: card.Title, Pic: card.Pic, Href: card.URL})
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
		view := artreadview.ReadPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Art: artreadview.ReadArt{ID: data.ID, Name: data.Name}, Body: artreadview.ReadBody{Page: data.NID, PageCount: data.TotalPages}}
		return artreadview.RenderRead(out, view)
	case "art_show":
		view := artshowview.ShowPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Pagination: artshowview.Pagination{Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, artshowview.Item{ID: card.ID, Name: card.Title, Pic: card.Pic, Href: card.URL})
		}
		return artshowview.Render(out, view)
	case "manga_index":
		view := mangaindexview.IndexPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots}
		for _, card := range data.Items {
			view.LatestItems = append(view.LatestItems, mangaindexview.Item{ID: card.ID, Name: card.Title, Pic: card.Pic, Href: card.URL})
		}
		return mangaindexview.Render(out, view)
	case "manga_detail":
		view := mangadetailview.DetailPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Manga: mangadetailview.Manga{ID: data.ID, Name: data.Name, Blurb: data.Blurb, Pic: data.Cover}}
		return mangadetailview.Render(out, view)
	case "manga_read":
		view := mangareadview.ChapterPage{SiteName: data.SiteName, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Manga: mangareadview.Manga{ID: data.ID, Name: data.Name}, Chapter: mangareadview.Chapter{Name: data.Name, SID: int64(data.SID), NID: int64(data.NID), Pages: pictures(data.Items)}}
		return mangareadview.Render(out, view)
	case "manga_show":
		view := mangashowview.ShowPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Pagination: mangashowview.Pagination{Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, mangashowview.Item{ID: card.ID, Name: card.Title, Pic: card.Pic, Href: card.URL})
		}
		return mangashowview.Render(out, view)
	case "plot_index":
		view := plotindexview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, PageTitle: model.Title, Pagination: plotindexview.Pagination{Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, plotindexview.Item{ID: card.ID, Name: card.Title, URL: card.URL, Pic: card.Pic})
		}
		return plotindexview.Render(out, view)
	case "plot_detail":
		view := plotdetailview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, PageTitle: model.Title, Vod: plotdetailview.Vod{ID: data.ID, Name: data.Name, Blurb: data.Blurb, Pic: data.Cover}}
		return plotdetailview.Render(out, view)
	case "website_index":
		view := websiteview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Pagination: websiteview.Pagination{Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, websiteview.Website{ID: card.ID, Name: card.Title, Pic: card.Pic, Href: card.URL})
		}
		return websiteview.Render(out, view)
	case "website_detail":
		view := websitedetailview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Website: websitedetailview.Website{ID: data.ID, Name: data.Name, Blurb: data.Blurb, Pic: data.Cover}}
		return websitedetailview.Render(out, view)
	case "live_index":
		view := liveindexview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Pagination: liveindexview.Pagination{Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, liveindexview.LiveItem{ID: uint32(card.ID), Name: card.Title, Pic: card.Pic, Href: card.URL})
		}
		return liveindexview.Render(out, view)
	case "live_detail":
		view := livedetailview.DetailPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Live: livedetailview.LiveDetail{ID: uint32(data.ID), Name: data.Name, Blurb: data.Blurb, Pic: data.Cover}}
		return livedetailview.Render(out, view)
	case "topic_index":
		view := topicindexview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Pagination: topicindexview.Pagination{Page: data.Page, TotalPages: data.TotalPages, Total: int(data.Total)}}
		for _, card := range data.Items {
			view.Items = append(view.Items, topicindexview.Topic{ID: card.ID, Name: card.Title, Pic: card.Pic, Href: card.URL})
		}
		return topicindexview.Render(out, view)
	case "topic_detail":
		view := topicdetailview.Page{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, Topic: topicdetailview.Topic{ID: data.ID, Name: data.Name, Blurb: data.Blurb, Pic: data.Cover}}
		for _, card := range data.Items {
			view.Items = append(view.Items, topicdetailview.Item{ID: card.ID, Name: card.Title, Pic: card.Pic, Href: card.URL})
		}
		return topicdetailview.Render(out, view)
	case "play":
		view := playview.PlayPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Keywords: model.Keywords, Robots: model.Robots, CurrentSID: data.SID, CurrentNID: data.NID, Vod: playview.PlayVod{ID: data.ID, Name: data.Name}, Gate: playview.PlayGate{State: data.GateState, Reason: data.GateReason, Points: int64(data.GatePoints)}}
		return playview.RenderPlay(out, view)
	case "down":
		view := downview.DownerPage{SiteName: data.SiteName, Title: model.Title, Lang: model.Language.Lang, Description: model.Description, Canonical: model.Canonical, Robots: model.Robots, Vod: downview.Vod{ID: data.ID, Name: data.Name, Pic: data.Cover}, Episode: downview.Episode{Name: model.Title, NID: data.NID, URL: model.Canonical}, Source: downview.Source{SID: data.SID}}
		return downview.Render(out, view)
	default:
		return ErrUnknownTemplate
	}
}
