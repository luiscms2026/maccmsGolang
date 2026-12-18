package contentseo

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/driver"
)

// Invalidator is the post-commit cache invalidation boundary (v11
// PageCacheInvalidator::invalidateContent). It runs after a successful
// seo_ai_result write; a nil invalidator is a no-op (no page cache / Meili
// wired yet). It is never called on a failed write.
type Invalidator interface {
	Invalidate(ctx context.Context, mid, rid int64)
}

// Service implements the D14 content-SEO read/generate slice (v11
// SeoAiService): Prepare (validate + load + payload), Find (read stored result)
// and Generate (AI call → normalize → persist, with fallback on any failure).
type Service struct {
	store       Store
	config      ConfigProvider
	driver      driver.Driver
	invalidator Invalidator
	now         func() time.Time
}

// New returns a Service backed by the given collaborators. Nil collaborators
// are replaced with fail-safe defaults: a nil config fails closed (canGenerate
// false → fallback), a nil driver returns an invalid response (→ fallback, never
// a real outbound call), a nil invalidator is a no-op, and a nil store fails
// every operation. Production wires the resolved ai_seo + site.name config, the
// driver-backed client and the real cache invalidator.
func New(store Store, config ConfigProvider, d driver.Driver, invalidator Invalidator) *Service {
	if store == nil {
		store = nilStore{}
	}
	if config == nil {
		config = func() Config { return Config{} }
	}
	if d == nil {
		d = failClosedDriver{}
	}
	if invalidator == nil {
		invalidator = noopInvalidator{}
	}
	return &Service{
		store:       store,
		config:      config,
		driver:      d,
		invalidator: invalidator,
		now:         func() time.Time { return time.Now().UTC() },
	}
}

// Prepare mirrors v11 SeoAiService::prepare: validate lang (one of the nine
// LANGUAGES → else 422 validation_failed), mid (vod/art/manga → else 422
// validation_failed) and rid (non-positive → 422 validation_failed, a
// Go-side hardening of the malformed-parameter case), load the content row
// (missing → 404 not_found), then build the source payload (content strip_tags
// + $$$ removal, class/tag comma-joined, site name from config). The handler
// calls Prepare before Find (read) and Generate (write), mirroring
// ContentAi::seo/generateSeo.
func (s *Service) Prepare(ctx context.Context, mid, rid int64, lang string) (Payload, error) {
	target, ok := LanguageName(lang)
	if !ok {
		return Payload{}, ErrValidation
	}
	if !IsKnownMid(mid) {
		return Payload{}, ErrValidation
	}
	if rid <= 0 {
		return Payload{}, ErrValidation
	}

	c, found, err := s.store.FindContent(ctx, mid, rid)
	if err != nil {
		return Payload{}, err
	}
	if !found {
		return Payload{}, ErrNotFound
	}

	classes, err := s.store.ClassNames(ctx, mid, rid)
	if err != nil {
		return Payload{}, err
	}
	tags, err := s.store.TagNames(ctx, mid, rid)
	if err != nil {
		return Payload{}, err
	}

	cfg := s.config()

	return Payload{
		Mid:            mid,
		RID:            rid,
		ObjID:          rid,
		Lang:           lang,
		TargetLang:     target,
		TargetLanguage: target,
		Name:           c.Name,
		Subtitle:       c.Sub,
		Blurb:          c.Blurb,
		Content:        stripTags(strings.ReplaceAll(c.Content, "$$$", "")),
		Class:          strings.Join(classes, ","),
		Tag:            strings.Join(tags, ","),
		Year:           c.Year,
		Area:           c.Area,
		ContentLang:    c.Lang,
		SiteName:       cfg.SiteName,
	}, nil
}

// Find mirrors v11 SeoAiService::find: return the stored seo_ai_result row for
// (mid, rid, lang) as the outward SEO shape, or (nil, nil) when nothing has
// been generated yet. It performs no validation (v11 find() queries directly);
// validation happens in Prepare.
func (s *Service) Find(ctx context.Context, mid, rid int64, lang string) (*SEO, error) {
	row, err := s.store.FindResult(ctx, mid, rid, lang)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, nil
	}
	return &SEO{
		Title:            row.Title,
		Keywords:         row.Keywords,
		Description:      row.Description,
		GenerationStatus: row.Status.GenerationStatus(),
		SourceHash:       row.SourceHash,
	}, nil
}

// Generate mirrors v11 SeoAiService::generate: when canGenerate() is false
// (disabled / no key / provider != openai) it falls back; otherwise it calls
// the driver and, on any error or unusable response (invalid JSON, or empty
// normalized title), falls back. The result is persisted into seo_ai_result
// (status 1=generated / 2=fallback) and returned. It accepts the payload
// produced by Prepare.
func (s *Service) Generate(ctx context.Context, p Payload) (SEO, error) {
	if !s.canGenerate() {
		return s.fallback(ctx, p)
	}

	cfg := s.config()
	req := driver.Request{
		Endpoint:        strings.TrimRight(cfg.APIBase, "/") + "/chat/completions",
		Secret:          cfg.APIKey,
		Model:           modelOrDefault(cfg.Model),
		Prompt:          s.prompt(p),
		MaxOutputTokens: 512,
		TimeoutSeconds:  timeoutOrDefault(cfg.Timeout),
		SystemPrompt:    "Return strict JSON with keys title, keywords, description.",
		Temperature:     float64Ptr(0.4),
		JSONObject:      true,
	}

	resp, err := s.driver.Complete(ctx, req)
	if err != nil {
		return s.fallback(ctx, p)
	}

	decoded := map[string]any{}
	if err := json.Unmarshal([]byte(resp.Text), &decoded); err != nil {
		return s.fallback(ctx, p)
	}
	seo := normalizeDecoded(decoded)
	if seo.Title == "" {
		return s.fallback(ctx, p)
	}
	return s.persist(ctx, p, seo, StatusGenerated, "")
}

// canGenerate mirrors v11 SeoAiService::canGenerate: ai_seo.enabled AND
// ai_seo.api_key non-empty AND ai_seo.provider (lowercased) == "openai". The
// api_key check is a byte-wise non-empty comparison (no trim), matching v11.
func (s *Service) canGenerate() bool {
	cfg := s.config()
	return cfg.Enabled && cfg.APIKey != "" && strings.ToLower(cfg.Provider) == "openai"
}

// fallback mirrors v11 SeoAiService::fallback: title = name (+ " - " + site
// when site non-empty); description = blurb, or content when the blurb is
// whitespace-empty; keywords = the comma-joined truthy payload fields
// (name/subtitle/class/tag/year/area/content_lang). The result is normalized
// and persisted with status=fallback.
func (s *Service) fallback(ctx context.Context, p Payload) (SEO, error) {
	suffix := ""
	if p.SiteName != "" {
		suffix = " - " + p.SiteName
	}
	title := strings.TrimSpace(p.Name + suffix)

	description := p.Blurb
	if strings.TrimSpace(description) == "" {
		description = p.Content
	}

	var joined []string
	for _, v := range []string{p.Name, p.Subtitle, p.Class, p.Tag, p.Year, p.Area, p.ContentLang} {
		if phpTruthy(v) {
			joined = append(joined, v)
		}
	}

	seo := normalizeDecoded(map[string]any{
		"title":       title,
		"keywords":    strings.Join(joined, ","),
		"description": description,
	})
	return s.persist(ctx, p, seo, StatusFallback, "")
}

// persist mirrors v11 SeoAiService::persist: compute the source_hash, upsert
// the seo_ai_result row keyed by (mid, rid, lang), then invalidate the content
// cache. provider is the raw cfg.provider (default "openai") for generated rows
// and "fallback" otherwise; model is cfg.model (may be empty).
func (s *Service) persist(ctx context.Context, p Payload, seo seoFields, status Status, errMsg string) (SEO, error) {
	hash := p.SourceHash()
	cfg := s.config()

	provider := "fallback"
	if status == StatusGenerated {
		provider = cfg.Provider
		if provider == "" {
			provider = "openai"
		}
	}

	row := Row{
		Mid:         p.Mid,
		RID:         p.RID,
		ObjUUID:     "",
		Lang:        p.Lang,
		Title:       seo.Title,
		Keywords:    seo.Keywords,
		Description: seo.Description,
		Provider:    provider,
		Model:       cfg.Model,
		SourceHash:  hash,
		Error:       errMsg,
		Status:      status,
		UpdatedAt:   s.now().Format(DateTimeLayout),
	}
	if err := s.store.UpsertResult(ctx, row); err != nil {
		return SEO{}, err
	}

	s.invalidator.Invalidate(ctx, p.Mid, p.RID)

	return SEO{
		Title:            seo.Title,
		Keywords:         seo.Keywords,
		Description:      seo.Description,
		GenerationStatus: status.GenerationStatus(),
		SourceHash:       hash,
	}, nil
}

// prompt mirrors v11 SeoAiService::prompt (sprintf template): target language,
// content kind, name/subtitle/category/tags/year/area, and the blurb/content
// clipped to 220/350 runes.
func (s *Service) prompt(p Payload) string {
	kind := "an article"
	switch p.Mid {
	case MidVod:
		kind = "a video"
	case MidManga:
		kind = "a comic"
	}
	return fmt.Sprintf(
		"Generate SEO metadata in %s for %s.\nName: %s\nSubtitle: %s\nCategory: %s\nTags: %s\nYear: %s\nArea: %s\nSynopsis: %s\nContent: %s",
		p.TargetLanguage, kind, p.Name, p.Subtitle, p.Class, p.Tag, p.Year, p.Area,
		cutRunes(p.Blurb, 220), cutRunes(p.Content, 350),
	)
}

// seoFields is the normalized {title, keywords, description} triple (v11
// SeoAiNormalizer::normalize return shape).
type seoFields struct {
	Title       string
	Keywords    string
	Description string
}

// normalizeDecoded normalizes a decoded model response (or the fallback map).
// keywords may be a JSON string or array (v11 SeoAiNormalizer::keywords handles
// both); title/description are strings.
func normalizeDecoded(m map[string]any) seoFields {
	return seoFields{
		Title:       normalizeTitle(asString(m["title"])),
		Keywords:    normalizeKeywords(m["keywords"]),
		Description: normalizeDescription(asString(m["description"])),
	}
}

// normalizeTitle mirrors SeoAiNormalizer::title: strip_tags, trim, cut 255.
func normalizeTitle(value string) string {
	return cutRunes(strings.TrimSpace(stripTags(value)), 255)
}

// normalizeKeywords mirrors SeoAiNormalizer::keywords: accept a string (split on
// [,，、;；|]) or an array; trim each part, drop empty parts, de-duplicate in
// first-occurrence order, keep at most 12, join with ",", cut 500.
func normalizeKeywords(value any) string {
	var raw []string
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			raw = append(raw, asString(item))
		}
	case []string:
		raw = append(raw, v...)
	default:
		raw = splitKeywords(asString(value))
	}

	seen := make(map[string]struct{}, len(raw))
	parts := make([]string, 0, len(raw))
	for _, p := range raw {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		parts = append(parts, p)
	}
	if len(parts) > 12 {
		parts = parts[:12]
	}
	return cutRunes(strings.Join(parts, ","), 500)
}

// normalizeDescription mirrors SeoAiNormalizer::description: strip_tags, collapse
// whitespace runs to a single space, trim, cut 500. strings.Fields both trims
// and collapses Unicode whitespace, matching v11 `trim(preg_replace('/\s+/u',
// ' ', strip_tags($value)))`.
func normalizeDescription(value string) string {
	text := stripTags(value)
	return cutRunes(strings.Join(strings.Fields(text), " "), 500)
}

// splitKeywords splits a keyword string on runs of the v11 delimiter set
// [,，、;；|] after strip_tags (SeoAiNormalizer::keywords' preg_split).
func splitKeywords(s string) []string {
	return strings.FieldsFunc(stripTags(s), func(r rune) bool {
		switch r {
		case ',', '，', '、', ';', '；', '|':
			return true
		}
		return false
	})
}

// stripTags mirrors PHP strip_tags: everything between '<' and the next '>' (or
// to end-of-string for a dangling '<') is dropped.
func stripTags(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		default:
			if !inTag {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// cutRunes truncates s to at most n UTF-8 runes (mb_substr(s, 0, n)).
func cutRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// phpTruthy mirrors PHP's default array_filter truthiness for strings: a value
// is kept unless it is empty or the literal "0".
func phpTruthy(s string) bool { return s != "" && s != "0" }

// asString converts a decoded JSON value to a string (v11 `(string) $value`).
func asString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case nil:
		return ""
	default:
		return fmt.Sprintf("%v", t)
	}
}

func modelOrDefault(model string) string {
	if model == "" {
		return "gpt-4o-mini"
	}
	return model
}

func timeoutOrDefault(seconds float64) float64 {
	if seconds > 0 {
		return seconds
	}
	return 20
}

func float64Ptr(v float64) *float64 { return &v }

// failClosedDriver returns an invalid response when no driver is wired (never a
// real outbound call): Generate decodes empty text as invalid JSON and falls
// back. Matches the sibling contentgen.failClosedDriver stance.
type failClosedDriver struct{}

func (failClosedDriver) Complete(context.Context, driver.Request) (driver.Result, error) {
	return driver.Result{}, &driver.ResponseInvalidError{Reason: "no driver wired"}
}

// noopInvalidator drops cache invalidation when none is wired.
type noopInvalidator struct{}

func (noopInvalidator) Invalidate(context.Context, int64, int64) {}
