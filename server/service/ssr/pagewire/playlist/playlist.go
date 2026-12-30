// Package playlist is the pagewire adapter for the PLAYLIST01 playlist service
// (server/service/ssr/playlistpage). It turns playlistpage.Service into a
// resolve.ContentResolver for /playlists.
//
// Wiring notes for W07: resolve.matchRoute does not match /playlists — extend
// matchRoute (route.Kind == "playlists"). resolve.PageData has no `Playlist`
// field. The plugin_kanjutheme_playlist tables have no Go schema slice (D07).
package playlist

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/playlistpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type Resolver struct {
	playlist *playlistpage.Service
	meta     Meta
}

func New(p *playlistpage.Service, meta Meta) *Resolver { return &Resolver{playlist: p, meta: meta} }

type fullResult struct {
	page     *resolve.Page
	playlist *playlistpage.PlaylistData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "playlists" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolvePlaylist(ctx, site, req)
	if err != nil {
		return mapPlaylistError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.playlist == nil {
		return fullResult{}, errors.New("pagewire/playlist: no playlist service wired")
	}
	return r.resolvePlaylist(ctx, site, req)
}

func (r *Resolver) resolvePlaylist(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	sort := firstQuery(req.Query, "sort")
	page := 1
	if v := firstQuery(req.Query, "page"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			page = n
		}
	}
	data, err := r.playlist.Explore(ctx, lang, sort, page, 20)
	if err != nil {
		return fullResult{}, err
	}
	title := "片单"
	if r.meta.SiteName != "" {
		title = "片单 - " + r.meta.SiteName
	}
	return fullResult{
		page:     &resolve.Page{Template: r.theme(site) + "/playlist_index", Title: title, Canonical: r.langPrefix(lang) + "/playlists", Data: resolve.PageData{}},
		playlist: &data,
	}, nil
}

func (r *Resolver) effectiveLang(lang string) string {
	if lang == "" {
		if r.meta.DefaultLang != "" {
			return r.meta.DefaultLang
		}
		return "zh-Hans"
	}
	return lang
}
func (r *Resolver) langPrefix(lang string) string {
	if lang == "" || lang == r.meta.DefaultLang {
		return ""
	}
	return "/" + lang
}
func (r *Resolver) theme(site *resolve.Site) string {
	if site != nil && site.Template != "" {
		return site.Template
	}
	return "default"
}

func langFromPath(path string) string {
	if len(path) < 2 || path[0] != '/' {
		return ""
	}
	rest := path[1:]
	for i := 0; i < len(rest); i++ {
		if rest[i] == '/' {
			if langTags[rest[:i]] {
				return rest[:i]
			}
			return ""
		}
	}
	if langTags[rest] {
		return rest
	}
	return ""
}

var langTags = map[string]bool{
	"zh-Hans": true, "zh-Hant": true, "en": true, "ja": true,
	"ko": true, "de": true, "es": true, "fr": true, "pt": true,
}

func mapPlaylistError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, playlistpage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, playlistpage.ErrValidationFailed):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusUnprocessableEntity}, nil
	default:
		return resolve.Result{}, err
	}
}

func firstQuery(q map[string][]string, key string) string {
	if vs, ok := q[key]; ok && len(vs) > 0 {
		return vs[0]
	}
	return ""
}
