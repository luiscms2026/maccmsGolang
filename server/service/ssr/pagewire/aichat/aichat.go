// Package aichat is the pagewire adapter for the AICHAT01 AI-chat page service
// (server/service/ssr/aichatpage). It turns aichatpage.Service into a
// resolve.ContentResolver for /ai-chat.
//
// Wiring notes for W07: resolve.matchRoute does not match /ai-chat — extend
// matchRoute (route.Kind == "ai_chat"). resolve.PageData has no `AiChat` field.
package aichat

import (
	"context"
	"errors"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/aichatpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

type Meta struct {
	SiteName    string
	DefaultLang string
}

type Resolver struct {
	aichat *aichatpage.Service
	meta   Meta
}

func New(a *aichatpage.Service, meta Meta) *Resolver { return &Resolver{aichat: a, meta: meta} }

type fullResult struct {
	page   *resolve.Page
	aichat *aichatpage.AiChatData
}

func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "ai_chat" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveAiChat(ctx, site, req)
	if err != nil {
		return mapAiChatError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.aichat == nil {
		return fullResult{}, errors.New("pagewire/aichat: no service wired")
	}
	return r.resolveAiChat(ctx, site, req)
}

func (r *Resolver) resolveAiChat(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	lang := r.effectiveLang(langFromPath(req.Path))
	data, err := r.aichat.Page(ctx, lang)
	if err != nil {
		return fullResult{}, err
	}
	title := "AI 对话"
	if r.meta.SiteName != "" {
		title = "AI 对话 - " + r.meta.SiteName
	}
	return fullResult{
		page:   &resolve.Page{Template: r.theme(site) + "/ai_chat_index", Title: title, Canonical: r.langPrefix(lang) + "/ai-chat", Data: resolve.PageData{}},
		aichat: &data,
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

func mapAiChatError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, aichatpage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	default:
		return resolve.Result{}, err
	}
}
