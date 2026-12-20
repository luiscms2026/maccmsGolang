package mangahomespotlight

import (
	"bytes"
	"html/template"
	"regexp"
	"strings"
)

// Render renders the manga_home_spotlight component to escaped HTML, mirroring
// template.twig. An empty items slice renders nothing (the Twig `{% if pick_list
// is not empty and pick_first %}` guard). Every dynamic value is escaped by
// html/template in its attribute/text/URL context.
func Render(p Props, items []Item) (template.HTML, error) {
	if len(items) == 0 {
		return "", nil
	}
	props, err := Normalize(p)
	if err != nil {
		return "", err
	}

	vm := buildViewModel(props, items)
	t, err := template.New(ComponentID).Parse(componentTemplate)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, vm); err != nil {
		return "", err
	}
	return template.HTML(buf.String()), nil
}

// viewProps is the render-time props view with the template-local derived
// values (title_lang / subtitle_lang / cta / cta_lang) resolved from the
// props defaults, exactly as the Twig `{% set %}` chain does.
type viewProps struct {
	Title        string
	TitleLang    string
	Subtitle     string
	SubtitleLang string
	ShowHero     bool
	CTA          string
	CTALang      string
}

// viewItem is one rendered feed item with its derived display fields.
type viewItem struct {
	Name       string
	URL        string
	Pic        string
	Tags       []string // first <=3 non-empty class tags
	Remarks    string   // fallback tag when class is empty
	RemarksTag bool     // class empty && remarks non-empty
	Desc       string   // stripped+trimmed blurb (full, for data-desc)
	Snippet    string   // Desc truncated to blurbMax runes (main display)
	Truncated  bool
	TagString  string // class|default(remarks)|default('') for data-tags
}

type viewModel struct {
	Props viewProps
	First viewItem
	Items []viewItem
}

func buildViewModel(p Props, items []Item) viewModel {
	vm := viewModel{
		Props: viewProps{
			Title:        p.Title,
			TitleLang:    titleLangKey(p.Title),
			Subtitle:     p.Subtitle,
			SubtitleLang: subtitleLangKey(p.Subtitle),
			ShowHero:     *p.ShowHero,
			CTA:          ctaText(p.Bind),
			CTALang:      ctaLangKey(p.Bind),
		},
	}
	vm.Items = make([]viewItem, 0, len(items))
	for _, it := range items {
		vm.Items = append(vm.Items, buildViewItem(it))
	}
	if len(vm.Items) > 0 {
		vm.First = vm.Items[0]
	}
	return vm
}

func buildViewItem(it Item) viewItem {
	desc := strings.TrimSpace(stripTags(it.Blurb))
	v := viewItem{
		Name:    it.Name,
		URL:     it.URL,
		Pic:     it.Pic,
		Desc:    desc,
		Snippet: desc,
	}
	if len([]rune(desc)) > blurbMax {
		v.Snippet = string([]rune(desc)[:blurbMax])
		v.Truncated = true
	}

	// tags: class|split(',')|slice(0,3) with empty entries dropped.
	for _, tag := range strings.Split(it.Class, ",") {
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}
		v.Tags = append(v.Tags, tag)
		if len(v.Tags) == 3 {
			break
		}
	}
	if strings.TrimSpace(it.Class) == "" && strings.TrimSpace(it.Remarks) != "" {
		v.Remarks = strings.TrimSpace(it.Remarks)
		v.RemarksTag = true
	}

	// data-tags = class|default(remarks)|default('')
	switch {
	case strings.TrimSpace(it.Class) != "":
		v.TagString = it.Class
	case strings.TrimSpace(it.Remarks) != "":
		v.TagString = it.Remarks
	default:
		v.TagString = ""
	}
	return v
}

// titleLangKey mirrors the Twig title_lang derivation: the default title maps
// to "spotlight_title_default", any other title maps to empty.
func titleLangKey(title string) string {
	if title == DefaultTitle {
		return "spotlight_title_default"
	}
	return ""
}

// subtitleLangKey mirrors the subtitle_lang derivation.
func subtitleLangKey(subtitle string) string {
	if subtitle == DefaultSubtitle {
		return "spotlight_subtitle"
	}
	return ""
}

// ctaText mirrors `cta = bind == 'vod' ? '立即播放' : '立即阅读'`.
func ctaText(bind string) string {
	if bind == BindVod {
		return "立即播放"
	}
	return "立即阅读"
}

// ctaLangKey mirrors `cta_lang = bind == 'vod' ? 'string_play' : 'manga_spot_read'`.
func ctaLangKey(bind string) string {
	if bind == BindVod {
		return "string_play"
	}
	return "manga_spot_read"
}

var tagStripRe = regexp.MustCompile(`<[^>]*>`)

// stripTags removes HTML tags (Twig `striptags`), used on the blurb.
func stripTags(s string) string {
	return tagStripRe.ReplaceAllString(s, "")
}

// componentTemplate is the restricted Go html/template equivalent of
// template.twig. It uses only built-in actions/functions (range/if/eq), no
// custom funcs, so it stays within the "受限 Go 模板" boundary from B04.
const componentTemplate = `{{- if .Items -}}
<section class="mc-sec mc-sec--pick pb-manga-spot{{ if not .Props.ShowHero }} pb-manga-spot--no-hero{{ end }}" id="mc-pick" aria-labelledby="mc-pick-h" data-component="manga_home_spotlight" data-mc-pick>
  <header class="mc-sec__head">
    <h2 class="mc-sec__title" id="mc-pick-h"{{ if .Props.TitleLang }} data-lang="{{ .Props.TitleLang }}"{{ end }}>{{ .Props.Title }}</h2>{{ if .Props.Subtitle }}
    <p class="mc-sec__sub"{{ if .Props.SubtitleLang }} data-lang="{{ .Props.SubtitleLang }}"{{ end }}>{{ .Props.Subtitle }}</p>{{ end }}
  </header>
  <div class="mc-spot">
    <div class="mc-spot__box">
      <a class="mc-spot__bg-wrap" data-spot-art href="{{ .First.URL }}" aria-label="{{ .First.Name }}">
        <img class="mc-spot__bg-img" data-spot-bg data-current="{{ .First.Pic }}" data-original="{{ .First.Pic }}" src="{{ .First.Pic }}" alt="" width="255" height="340" decoding="async">
      </a>
      <div class="mc-spot__shade" aria-hidden="true"></div>
      <div class="mc-spot__main">
        <h3 class="mc-spot__name" data-spot-name>{{ .First.Name }}</h3>
        <div class="mc-spot__tags" data-spot-tags>{{ range .First.Tags }}
          <span>{{ . }}</span>{{ end }}{{ if .First.RemarksTag }}
          <span>{{ .First.Remarks }}</span>{{ end }}
        </div>
        <p class="mc-spot__desc" data-spot-desc>{{ if .First.Desc }}{{ .First.Snippet }}{{ if .First.Truncated }}…{{ end }}{{ else }}<span data-lang="pb_no_blurb">暂无简介</span>{{ end }}</p>
        <div class="mc-spot__thumbs" role="tablist" aria-label="切换推荐" data-lang-aria-label="spotlight_switch_aria">{{ range $i, $vo := .Items }}
          <button type="button" class="mc-spot__thumb{{ if eq $i 0 }} is-on{{ end }}" data-i="{{ $i }}" data-name="{{ $vo.Name }}" data-desc="{{ $vo.Desc }}" data-href="{{ $vo.URL }}" data-img="{{ $vo.Pic }}" data-tags="{{ $vo.TagString }}" style="background-image:url('{{ $vo.Pic }}')" aria-label="{{ $vo.Name }}" aria-selected="{{ if eq $i 0 }}true{{ else }}false{{ end }}"></button>{{ end }}
        </div>{{ if not .Props.ShowHero }}
        <a class="mc-spot__cta" data-spot-link href="{{ .First.URL }}"{{ if .Props.CTALang }} data-lang="{{ .Props.CTALang }}"{{ end }}>{{ .Props.CTA }}</a>{{ end }}
      </div>{{ if .Props.ShowHero }}
      <div class="mc-spot__hero-wrap">
        <a class="mc-spot__hero" data-spot-art href="{{ .First.URL }}">
          <img data-spot-img data-original="{{ .First.Pic }}" src="{{ .First.Pic }}" alt="{{ .First.Name }}" width="255" height="340" decoding="async">
        </a>
        <a class="mc-spot__cta" data-spot-link href="{{ .First.URL }}"{{ if .Props.CTALang }} data-lang="{{ .Props.CTALang }}"{{ end }}>{{ .Props.CTA }}</a>
      </div>{{ end }}
    </div>
  </div>
</section>
{{- end -}}`
