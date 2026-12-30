// Package topic is the pagewire adapter for the TOPIC01 topic browsing service
// (server/service/ssr/topicpage). It turns the topicpage.Service into a
// resolve.ContentResolver for the topic index (/topic, /{lang}/topic) and topic
// detail (/topic/{id}, /{lang}/topic/{id}) routes.
//
// Topic has no show verification wall (v11 topic/live index never wired
// ContentListGateService) and no identity/permission boundary (guest-cached),
// so this adapter is thin: route dispatch + SEO + error mapping only.
//
// Wiring notes for W07:
//
//  1. Routes: resolve.matchRoute only matches the two-segment detail shape.
//     The index route `/topic` (and `/{lang}/topic`) 404s before any
//     ContentResolver is reached. The integrator must extend matchRoute so
//     `/topic` routes to this Resolver with route.Kind == "topic".
//  2. Page data: resolve.PageData has no `Topics` field yet. The integrator
//     must add `Topics *topicpage.TopicData` (JSON tag `topics`) and map it to
//     page.data.topics. Until then ResolveFull carries the Topic data.
//  3. Tables: the `topic` table has no Go schema slice yet; topic_i18n exists
//     but is missing the `remarks`/`tag` columns v11 ALTER 20261010110001 adds
//     (see the handoff).
package topic

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/topicpage"
)

// Meta is the page-level SEO context the Resolver needs.
type Meta struct {
	SiteName    string
	DefaultLang string
}

// Resolver adapts topicpage.Service to resolve.ContentResolver.
type Resolver struct {
	topic *topicpage.Service
	meta  Meta
}

// New returns a Resolver.
func New(topic *topicpage.Service, meta Meta) *Resolver {
	return &Resolver{topic: topic, meta: meta}
}

// fullResult is the adapter's full projection: the shared resolve.Page SEO
// envelope plus the Topic data model (page.data.topics).
type fullResult struct {
	page  *resolve.Page
	topic *topicpage.TopicData
}

// Resolve implements resolve.ContentResolver for the topic routes.
func (r *Resolver) Resolve(ctx context.Context, site *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "topic" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}
	fr, err := r.resolveTopic(ctx, site, req)
	if err != nil {
		return mapTopicError(err)
	}
	return resolve.Result{Kind: resolve.KindMiss, Page: fr.page}, nil
}

// ResolveFull returns the full projection (page + topic data) for tests and for
// the integrator's resolve.PageData.Topics glue.
func (r *Resolver) ResolveFull(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	if r.topic == nil {
		return fullResult{}, errors.New("pagewire/topic: no topic service wired")
	}
	return r.resolveTopic(ctx, site, req)
}

func (r *Resolver) resolveTopic(ctx context.Context, site *resolve.Site, req resolve.Request) (fullResult, error) {
	kind, id, ok := parseTopicPath(req.Path)
	if !ok {
		return fullResult{}, topicpage.ErrNotFound
	}
	lang := r.effectiveLang(langFromPath(req.Path))

	if kind == topicKindList {
		return r.list(ctx, site, lang, req)
	}
	return r.detail(ctx, site, lang, id, req)
}

func (r *Resolver) list(ctx context.Context, site *resolve.Site, lang string, req resolve.Request) (fullResult, error) {
	data, err := r.topic.List(ctx, lang, req.Query)
	if err != nil {
		return fullResult{}, err
	}
	title := "专题"
	if r.meta.SiteName != "" {
		title = "专题 - " + r.meta.SiteName
	}
	canonical := r.langPrefix(lang) + "/topic"
	if len(data.ListQuery) > 0 {
		canonical = canonical + "?" + listQueryString(data.ListQuery)
	}
	return fullResult{
		page: &resolve.Page{
			Template:  r.theme(site) + "/topic_index",
			Title:     title,
			Canonical: canonical,
			Data:      resolve.PageData{},
		},
		topic: &data,
	}, nil
}

func (r *Resolver) detail(ctx context.Context, site *resolve.Site, lang, id string, req resolve.Request) (fullResult, error) {
	page := 1
	limit := 0
	if v := firstQuery(req.Query, "page"); v != "" {
		page = atoi(v)
	}
	if v := firstQuery(req.Query, "limit"); v != "" {
		limit = atoi(v)
	}
	data, err := r.topic.Detail(ctx, lang, id, page, limit)
	if err != nil {
		return fullResult{}, err
	}

	title := ""
	description := ""
	canonical := ""
	if data.Topic != nil {
		title = data.Topic.Name
		if data.Topic.SeoTitle != "" {
			title = data.Topic.SeoTitle
		}
		description = data.Topic.Blurb
		if data.Topic.SeoDes != "" {
			description = data.Topic.SeoDes
		}
		canonical = r.langPrefix(lang) + data.Topic.URL
	}
	if title != "" && r.meta.SiteName != "" {
		title = title + " - " + r.meta.SiteName
	}
	return fullResult{
		page: &resolve.Page{
			Template:    r.theme(site) + "/topic_detail",
			Title:       title,
			Description: description,
			Canonical:   canonical,
			Data:        resolve.PageData{},
		},
		topic: &data,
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

// --- route parsing ---

type topicKind int

const (
	topicKindList topicKind = iota
	topicKindDetail
)

func parseTopicPath(path string) (topicKind, string, bool) {
	rest := stripLangPrefix(path)
	segs := strings.Split(strings.TrimPrefix(rest, "/"), "/")
	if len(segs) == 0 || segs[0] != "topic" {
		return topicKindList, "", false
	}
	switch len(segs) {
	case 1:
		return topicKindList, "", true
	case 2:
		id := strings.TrimSuffix(segs[1], ".html")
		if id == "" {
			return topicKindDetail, "", false
		}
		return topicKindDetail, id, true
	default:
		return topicKindList, "", false
	}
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

// --- error mapping ---

func mapTopicError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, topicpage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, topicpage.ErrValidationFailed):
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

func atoi(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

func listQueryString(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(escape(m[k]))
	}
	return b.String()
}

func escape(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0xf])
		}
	}
	return b.String()
}
