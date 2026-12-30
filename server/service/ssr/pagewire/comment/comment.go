// Package comment is the pagewire adapter for the COMMENT01 comment read
// service (server/service/ssr/commentpage). It turns commentpage.Service into
// a resolve.ContentResolver for /comment/{mid}/{rid}.
//
// Wiring notes for W07: resolve.matchRoute does not match /comment — extend
// matchRoute (route.Kind == "comment"). resolve.PageData has no `Comments`
// field.
package comment

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/commentpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type Resolver struct {
	comment *commentpage.Service
	meta    Meta
}

func New(comment *commentpage.Service, meta Meta) *Resolver {
	return &Resolver{comment: comment, meta: meta}
}

type fullResult struct {
	page    *resolve.Page
	comment *commentpage.CommentData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "comment" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveComment(ctx, site, req)
	if err != nil {
		return mapCommentError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.comment == nil {
		return fullResult{}, errors.New("pagewire/comment: no comment service wired")
	}
	return r.resolveComment(ctx, site, req)
}

func (r *Resolver) resolveComment(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	rest := stripLangPrefix(req.Path)
	segs := strings.Split(strings.TrimPrefix(rest, "/"), "/")
	if len(segs) < 3 || segs[0] != "comment" {
		return fullResult{}, commentpage.ErrNotFound
	}
	mid, e1 := strconv.Atoi(segs[1])
	rid, e2 := strconv.Atoi(segs[2])
	if e1 != nil || e2 != nil {
		return fullResult{}, commentpage.ErrNotFound
	}
	page := 1
	if v := firstQuery(req.Query, "page"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			page = n
		}
	}
	data, err := r.comment.List(ctx, lang, mid, rid, page, 20)
	if err != nil {
		return fullResult{}, err
	}
	title := "评论"
	if r.meta.SiteName != "" {
		title = "评论 - " + r.meta.SiteName
	}
	return fullResult{
		page:    &resolve.Page{Template: r.theme(site) + "/comment_index", Title: title, Canonical: r.langPrefix(lang) + "/comment/" + strconv.Itoa(mid) + "/" + strconv.Itoa(rid), Data: resolve.PageData{}},
		comment: &data,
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

func stripLangPrefix(path string) string {
	l := langFromPath(path)
	if l == "" {
		return path
	}
	rest := strings.TrimPrefix(path, "/"+l)
	if rest == "" {
		return "/"
	}
	return rest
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

func mapCommentError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, commentpage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, commentpage.ErrValidationFailed):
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
