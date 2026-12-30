// Package verify is the pagewire adapter for the VERIFY01 verification-wall
// page service (server/service/ssr/verifypage). It turns verifypage.Service
// into a resolve.ContentResolver for the public/verify wall page (NoStore).
//
// Wiring notes for W07: the captcha image endpoint (/verify) is a PNG served
// directly by member/captcha (non-HTML); the wall page route (rendered when a
// search/show gate requires verification) must be extended to route.Kind ==
// "verify". resolve.PageData has no `Verify` field.
package verify

import (
	"context"
	"errors"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/verifypage"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type Resolver struct {
	verify *verifypage.Service
	meta   Meta
}

func New(v *verifypage.Service, meta Meta) *Resolver { return &Resolver{verify: v, meta: meta} }

type fullResult struct {
	page   *resolve.Page
	verify *verifypage.VerifyData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "verify" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveVerify(ctx, site, req)
	if err != nil {
		return mapVerifyError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.verify == nil {
		return fullResult{}, errors.New("pagewire/verify: no service wired")
	}
	return r.resolveVerify(ctx, site, req)
}

func (r *Resolver) resolveVerify(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	typ := firstQuery(req.Query, "type")
	data, err := r.verify.Page(ctx, lang, typ)
	if err != nil {
		return fullResult{}, err
	}
	title := "验证"
	if r.meta.SiteName != "" {
		title = "验证 - " + r.meta.SiteName
	}
	return fullResult{
		page:   &resolve.Page{Template: r.theme(site) + "/verify_index", Title: title, Canonical: r.langPrefix(lang) + "/verify", Data: resolve.PageData{}},
		verify: &data,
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

func mapVerifyError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, verifypage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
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
