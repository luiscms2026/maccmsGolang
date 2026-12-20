package cinemadetailstage

import (
	"embed"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the cinema_detail_stage template. Every dynamic value is escaped
// contextually by html/template (title/type/tag text in text context, cover/
// type/play/home URLs in attribute/CSS-URL context), so hostile vod data
// cannot inject markup or an unsafe URL scheme. The literal href="javascript:;"
// (the no-play poster, reproduced from the v11 template) is static template
// content, not a dynamic action, so it passes through verbatim like the v11
// Twig literal.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// metaSpan is one hero_meta entry: either a plain span (year/area/lang) or the
// remarks span (the v11 `span is iterable` branch).
type metaSpan struct {
	// Text is the plain meta value (year/area/lang); empty for remarks spans.
	Text string
	// Remarks is non-nil for the remarks span (rendered via episode_remarks).
	Remarks *remarksView
}

// view is the template data model.
type view struct {
	Title    string
	CoverURL string
	HomeURL  string

	HasType  bool
	TypeName string
	TypeURL  string

	HasPlay bool
	PlayURL string

	Meta []metaSpan

	Intro         string
	IntroEllipsis bool

	Score     string
	ShowScore bool

	KeywordTags []string

	ShowIntroTab bool
}

// Render executes the cinema_detail_stage template into w for cfg. It mirrors
// the v11 template: a zero obj.vod_id renders nothing, the intro/tags/meta/
// score/tab derivations are applied, and every dynamic value is escaped by
// html/template. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	if cfg.Obj.VODID == 0 {
		return nil
	}
	return tmpl.Execute(w, buildView(cfg))
}

// buildView derives the render model from cfg, mirroring the template.twig
// `{% set %}` chain.
func buildView(cfg Config) view {
	obj := cfg.Obj

	home := cfg.HomeURL
	if home == "" {
		home = "/"
	}

	typeName := strings.TrimSpace(obj.TypeName)
	hasType := typeName != ""
	hasPlay := cfg.PlayURL != ""

	// intro_raw = plain_text(vod_blurb) ?: plain_text(vod_content)
	intro := PlainText(obj.Blurb)
	if intro == "" {
		intro = PlainText(obj.Content)
	}
	introRunes := []rune(intro)
	introEllipsis := len(introRunes) > 200
	if introEllipsis {
		introRunes = introRunes[:200]
	}

	// keyword tags = mac_txt_merge(vod_class, vod_tag) split ',', slice(0,4),
	// then trim + drop empty / entries equal to type_name.
	var keywordTags []string
	if tagSrc := MergeTags(obj.Class, obj.Tag); tagSrc != "" {
		parts := strings.Split(tagSrc, ",")
		if len(parts) > 4 {
			parts = parts[:4]
		}
		for _, tag := range parts {
			t := strings.TrimSpace(tag)
			if t == "" {
				continue
			}
			if hasType && t == typeName {
				continue
			}
			keywordTags = append(keywordTags, t)
		}
	}

	// hero_meta = [year?, area?, lang?, {rm: remarks}?]
	var meta []metaSpan
	if obj.Year != 0 {
		meta = append(meta, metaSpan{Text: strconv.FormatUint(uint64(obj.Year), 10)})
	}
	if obj.Area != "" {
		meta = append(meta, metaSpan{Text: obj.Area})
	}
	if obj.Lang != "" {
		meta = append(meta, metaSpan{Text: obj.Lang})
	}
	if obj.Remarks != "" {
		rv := episodeRemarks(obj.Remarks)
		meta = append(meta, metaSpan{Remarks: &rv})
	}

	// score badge: vod_score non-empty and neither "0.0" nor "0".
	showScore := obj.Score != "" && obj.Score != "0.0" && obj.Score != "0"

	return view{
		Title:    obj.Name,
		CoverURL: cfg.CoverURL,
		HomeURL:  home,

		HasType:  hasType,
		TypeName: typeName,
		TypeURL:  cfg.TypeURL,

		HasPlay: hasPlay,
		PlayURL: cfg.PlayURL,

		Meta: meta,

		Intro:         string(introRunes),
		IntroEllipsis: introEllipsis,

		Score:     obj.Score,
		ShowScore: showScore,

		KeywordTags: keywordTags,

		ShowIntroTab: obj.Content != "",
	}
}
