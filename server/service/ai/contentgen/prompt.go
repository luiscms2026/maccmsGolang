package contentgen

import (
	"encoding/json"
	"regexp"
	"strings"
)

// Result is one parsed model response (v11 parseResponse): description /
// tags / seo_title plus the raw text it was parsed from.
type Result struct {
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
	SeoTitle    string   `json:"seo_title"`
	Raw         string   `json:"raw"`
}

// buildPrompt ports v10 ContentGenerator::buildPrompt (AiContentGenerateService.php
// :76-115): take prompt_<type> → prompt_video → the built-in default; replace
// every {key} placeholder with the data value (empty values included, v10 uses
// ?? which treats "" as present); then replace any remaining {lower_snake}
// placeholder with "N/A".
func buildPrompt(data map[string]string, contentType string, cfg Config) string {
	template := strings.TrimSpace(promptTemplateFor(contentType, cfg))
	if template == "" {
		template = defaultTemplate(contentType)
	}

	for key, value := range data {
		template = strings.ReplaceAll(template, "{"+key+"}", value)
	}

	return placeholderRe.ReplaceAllString(template, "N/A")
}

func promptTemplateFor(contentType string, cfg Config) string {
	switch contentType {
	case ContentTypeVideo:
		if t := strings.TrimSpace(cfg.PromptVideo); t != "" {
			return t
		}
	case ContentTypeArticle:
		if t := strings.TrimSpace(cfg.PromptArticle); t != "" {
			return t
		}
	case ContentTypeTopic:
		if t := strings.TrimSpace(cfg.PromptTopic); t != "" {
			return t
		}
	}
	// Fallback to prompt_video for every type (v10 prompt_video fallback).
	return strings.TrimSpace(cfg.PromptVideo)
}

// placeholderRe matches a leftover {lower_snake} template placeholder after the
// known data keys have been substituted (v10 `preg_replace('/\{[a-z_]+\}/', ...)`).
var placeholderRe = regexp.MustCompile(`\{[a-z_]+\}`)

// openFenceRe / closeFenceRe strip the opening ``` / ```json fence and the
// closing ``` fence (v10 ContentGenerator::parseResponse's two preg_replace
// calls). Backticks cannot appear in a raw string, so they are written in
// double-quoted literals (a backtick is an ordinary character there).
var (
	openFenceRe  = regexp.MustCompile("(?i)^```(?:json)?\\s*")
	closeFenceRe = regexp.MustCompile("\\s*```$")
)

// parseResponse ports v10 ContentGenerator::parseResponse: strip markdown
// fences, then JSON-decode; a decoded object yields its description / tags /
// seo_title (scalars only), any other text (or a non-object decode) is taken
// verbatim as the description with no tags and no seo_title.
func parseResponse(raw string) Result {
	raw = strings.TrimSpace(raw)
	raw = openFenceRe.ReplaceAllString(raw, "")
	raw = closeFenceRe.ReplaceAllString(raw, "")

	var decoded map[string]any
	if err := json.Unmarshal([]byte(raw), &decoded); err == nil {
		description := ""
		if v, ok := decoded["description"].(string); ok {
			description = v
		}
		tags := normalizeTags(decoded["tags"])
		seoTitle := ""
		if v, ok := decoded["seo_title"].(string); ok {
			seoTitle = v
		}
		return Result{Description: description, Tags: tags, SeoTitle: seoTitle, Raw: raw}
	}

	return Result{Description: raw, Tags: []string{}, SeoTitle: "", Raw: raw}
}

// normalizeTags ports v10 ContentGenerator::normalizeTags: an array yields its
// scalar entries with empties dropped; a string is split on "," then trimmed
// and empties dropped; anything else yields no tags.
func normalizeTags(tags any) []string {
	switch t := tags.(type) {
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		out := make([]string, 0, len(t))
		for _, s := range t {
			if s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		parts := strings.Split(t, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				out = append(out, p)
			}
		}
		return out
	default:
		return []string{}
	}
}

// defaultTemplate ports v10 ContentGenerator::getDefaultTemplate: articles use
// the article template, everything else (video, topic) the video template.
func defaultTemplate(contentType string) string {
	if contentType == ContentTypeArticle {
		return "Based on the article titled \"{title}\" in the category \"{type}\", generate content in JSON format with keys: description, tags (array), seo_title. Reply ONLY with valid JSON."
	}
	return "Based on the video titled \"{title}\" ({year}, {area}), starring {actor}, directed by {director}, genre: {type}, generate content in JSON format with keys: description, tags (array), seo_title. Reply ONLY with valid JSON."
}
