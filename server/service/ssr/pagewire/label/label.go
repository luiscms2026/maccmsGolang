// Package label is the pagewire adapter for the LABEL01 ranking/label service
// (server/service/ssr/labelpage). It turns labelpage.Service into a
// resolve.ContentResolver for /label/rank and /label/{file}.
//
// Wiring notes for W07: resolve.matchRoute does not match /label — extend
// matchRoute (route.Kind == "label"). resolve.PageData has no `Label` field.
package label

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/labelpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type Resolver struct {
	label *labelpage.Service
	meta  Meta
}

func New(label *labelpage.Service, meta Meta) *Resolver { return &Resolver{label: label, meta: meta} }

type fullResult struct {
	page  *resolve.Page
	label *labelpage.LabelData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "label" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveLabel(ctx, site, req)
	if err != nil {
		return mapLabelError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.label == nil {
		return fullResult{}, errors.New("pagewire/label: no label service wired")
	}
	return r.resolveLabel(ctx, site, req)
}

func (r *Resolver) resolveLabel(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	rest := stripLangPrefix(req.Path)
	segs := strings.Split(strings.TrimPrefix(rest, "/"), "/")
	if len(segs) < 2 || segs[0] != "label" {
		return fullResult{}, labelpage.ErrNotFound
	}
	file := segs[1]
	isRank := file == "rank"

	var data labelpage.LabelData
	var err error
	if isRank {
		data, err = r.label.Rank(ctx, lang)
	} else {
		data, err = r.label.Page(ctx, lang, file)
	}
	if err != nil {
		return fullResult{}, err
	}

	title := "排行榜"
	if !isRank {
		title = "标签"
	}
	if r.meta.SiteName != "" {
		title = title + " - " + r.meta.SiteName
	}
	return fullResult{
		page:  &resolve.Page{Template: r.theme(site) + "/label_" + file, Title: title, Canonical: r.langPrefix(lang) + "/label/" + file, Data: resolve.PageData{}},
		label: &data,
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

func mapLabelError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, labelpage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, labelpage.ErrValidationFailed):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusUnprocessableEntity}, nil
	default:
		return resolve.Result{}, err
	}
}
