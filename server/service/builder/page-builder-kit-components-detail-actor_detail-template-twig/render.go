package actordetail

import (
	"bytes"
	"embed"
	"html/template"
	"io"
	"regexp"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the actor_detail template. Every dynamic value is escaped
// contextually by html/template (actor name / meta text in text context, the
// avatar src and breadcrumb hrefs in URL context), so a hostile actor name,
// meta value, cover path or URL cannot inject markup. The only trusted values
// emitted verbatim are the already-escaped vod card HTML (Resolvers.Card) and
// the actor_content body (v11 `|raw`).
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// sectionClass is the v11 vod section class: "pb-entity-detail__panel
// pb-entity-detail__vod" plus the pb_cover_classes(props) result. actor_detail
// declares no card/ratio props (component.json props are show_intro/num/
// vod_title/vod_title_lang only), so pb_cover_classes({}) always yields
// "pb-cover pb-cover--poster-h pb-cover--landscape" (the poster-h frame plus
// the landscape modifier — the macros.twig default) and pb_cover_style({}) is
// empty (no ratio_w/ratio_h), so there is no inline style attribute.
const sectionClass = "pb-entity-detail__panel pb-entity-detail__vod pb-cover pb-cover--poster-h pb-cover--landscape"

// view is the template data model.
type view struct {
	Title    string
	CoverURL string

	HomePath      string
	ActorIndexURL string

	Area     string
	Sex      string
	Birthday string
	Height   string
	Works    string

	ShowIntro bool
	IntroHTML template.HTML

	HasVod       bool
	VodTitle     string
	VodTitleLang string
	VodCards     []template.HTML

	SectionClass string
}

// Render executes the actor_detail template into w for cfg. It mirrors the v11
// template: the props default chain is applied, the cover/title/intro/vod-title
// derivations are computed, each non-empty meta row is emitted, the intro panel
// renders only for a non-empty (trimmed) actor_content, and the vod section
// renders only for a non-empty item list with each card injected verbatim. An
// actor id of 0 renders nothing. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	cfg = normalizeConfig(cfg)
	if cfg.Actor.ID == 0 {
		// v11 `{% if obj.actor_id|default(0) %}`: no actor -> no output.
		return nil
	}
	return tmpl.Execute(w, buildView(cfg))
}

// normalizeConfig fills empty render inputs with the kit defaults, mirroring
// the template's `|default` chains and the always-resolved mac_* calls.
func normalizeConfig(cfg Config) Config {
	if cfg.HomePath == "" {
		cfg.HomePath = "/"
	}
	if cfg.ActorIndexURL == "" {
		cfg.ActorIndexURL = "/actor"
	}
	return cfg
}

func buildView(cfg Config) view {
	p := cfg.Props.Normalize()
	actor := cfg.Actor

	coverURL := resolveImage(actor.Pic, cfg.Resolvers)

	// show_intro && obj.actor_content|default('')|trim
	showIntro := effectiveBool(p.ShowIntro, true) && strings.TrimSpace(actor.Content) != ""

	// vod panel title: data-lang only when vod_title_lang is set and
	// mac_i18n_key(vod_title, vod_title_lang) is non-empty.
	vodTitleLang := ""
	if p.VodTitleLang != "" && i18nKey(cfg.Resolvers, p.VodTitle, p.VodTitleLang) != "" {
		vodTitleLang = p.VodTitleLang
	}

	v := view{
		Title:    actor.Name,
		CoverURL: coverURL,

		HomePath:      cfg.HomePath,
		ActorIndexURL: cfg.ActorIndexURL,

		Area:     actor.Area,
		Sex:      actor.Sex,
		Birthday: actor.Birthday,
		Height:   actor.Height,
		Works:    actor.Works,

		ShowIntro: showIntro,
		IntroHTML: template.HTML(actor.Content),

		VodTitle:     p.VodTitle,
		VodTitleLang: vodTitleLang,
		SectionClass: sectionClass,
	}

	if len(cfg.Items) > 0 {
		v.HasVod = true
		v.VodCards = make([]template.HTML, 0, len(cfg.Items))
		for _, it := range cfg.Items {
			v.VodCards = append(v.VodCards, renderCard(cfg.Resolvers, it))
		}
	}

	return v
}

// effectiveBool applies the template's `is defined ? value : default` for the
// show_intro toggle.
func effectiveBool(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

// resolveImage mirrors mac_url_img: trim, empty -> "", then hand the value to
// the resolver; a nil resolver returns the trimmed value unchanged.
func resolveImage(src string, r *Resolvers) string {
	src = strings.TrimSpace(src)
	if src == "" {
		return ""
	}
	if r != nil && r.ImgURL != nil {
		return r.ImgURL(src)
	}
	return src
}

// renderCard renders one vod card through the shared card renderer; a nil
// renderer yields empty item content (the v11 template renders an empty grid
// item when the shared partial is unavailable).
func renderCard(r *Resolvers, item Item) template.HTML {
	if r == nil || r.Card == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := r.Card(&buf, item); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

// i18nKey resolves mac_i18n_key; a nil resolver falls back to DefaultI18nKey.
func i18nKey(r *Resolvers, text, key string) string {
	if r != nil && r.I18nKey != nil {
		return r.I18nKey(text, key)
	}
	return DefaultI18nKey(text, key)
}

// DefaultI18nKey mirrors v11 PageBuilderMacBridge::macI18nKey for the zh
// strings known to this component (string_xgtj → 相关推荐). The full
// strings_zh.properties lookup is a shared SSR concern, injected through
// Resolvers.I18nKey.
func DefaultI18nKey(text, key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return key
	}
	zh, known := pbZhString(key)
	if !known {
		if text == key {
			return key
		}
		return ""
	}
	if text == zh {
		return key
	}
	if strings.Contains(zh, "%s") {
		re := "^" + strings.ReplaceAll(regexp.QuoteMeta(zh), "%s", ".*") + "$"
		if regexp.MustCompile(re).MatchString(text) {
			return key
		}
	}
	return ""
}

// pbZhString is the minimal mac_i18n_key zh lookup for the keys this component
// can reference. The full strings_zh.properties map is a shared SSR concern.
func pbZhString(key string) (string, bool) {
	switch key {
	case DefaultVodTitleLang:
		return DefaultVodTitle, true
	default:
		return "", false
	}
}
