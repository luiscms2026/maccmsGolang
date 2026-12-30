package pagewire

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/publishgate"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"net/url"
)

func (resolver *contentResolver) publish(request resolve.Request) (resolve.Result, error) {
	settings := resolver.settings
	gate := publishgate.New(publishgate.SiteConfig{Name: settings.SiteName, PublishStatus: settings.PublishStatus, PublishGroups: settings.PublishGroups, PublishLinks: settings.PublishLinks, PublishPermanentText: settings.PublishPermanentText, PublishPermanentURL: settings.PublishPermanentURL, Langs: publishgate.LanguageConfig{Default: settings.DefaultLang, Enabled: settings.Langs}})
	kind, id, _ := publishgate.MatchRoute(request.Path)
	page := &resolve.Page{Template: "publish.html", Title: settings.SiteName, Canonical: "/", NoStore: true, Data: resolve.PageData{SiteName: settings.SiteName}}
	add := func(title, href string) {
		page.Data.Links = append(page.Data.Links, resolve.PageItem{Title: title, URL: href})
	}
	switch kind {
	case publishgate.RouteEnter:
		verdict := gate.Enter()
		return resolve.Result{Kind: resolve.KindRedirect, Location: verdict.Location, Status: verdict.Status, PublishEnter: true}, nil
	case publishgate.RouteSwitch:
		query := url.Values(request.Query)
		target := query.Get("to")
		verdict, err := gate.SwitchLang(target, query.Get("back"))
		if err != nil {
			return reject(404)
		}
		return resolve.Result{Kind: resolve.KindRedirect, Location: verdict.Location, Status: verdict.Status, SwitchLang: target}, nil
	case publishgate.RouteGroup:
		group, err := gate.Group(id)
		if err != nil {
			return reject(404)
		}
		page.Canonical = group.Canonical
		page.Title = group.GroupTitle
		page.Data.Blurb = group.GroupHint
		for _, href := range group.GroupURLs {
			add(href, href)
		}
		if group.HasPermanent {
			add(group.PermanentText, group.PermanentURL)
		}
		add("返回", group.BackHref)
	default:
		if request.Path != "/" {
			return reject(404)
		}
		front := gate.GatePage()
		add("进入网站", front.EnterHref)
		if front.HasPermanent {
			add(front.PermanentText, front.PermanentURL)
		}
		for _, group := range front.Groups {
			add(group.Title, group.Href)
		}
		for _, link := range front.Links {
			add(link.Name, link.URL)
		}
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: page, NoStore: true}, nil
}
