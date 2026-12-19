package mangamosaichero

import (
	"bytes"
	"html/template"
	"strings"
)

// Render renders the manga_mosaic_hero component to escaped HTML, mirroring
// template.twig. An empty items slice renders nothing (the Twig `{% if
// hero_list is not empty %}` guard). Every dynamic value is escaped by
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

// viewItem is one rendered feed item with its loop-position-derived display
// fields (pi/gi/shape/first/last) precomputed so the template stays a pure
// presentation layer. Blurb is preserved as plain text (the Twig does not
// strip tags here, it only slices and lets autoescape render any markup as
// text); html/template performs the same escaping.
type viewItem struct {
	Name      string
	URL       string
	Pic       string
	Pi        int    // loop.index0 % 6
	Gi        int    // floor(loop.index0 / 6)
	Shape     string // tall | md | sm
	First     bool   // loop.first (group is-focus)
	Last      bool   // loop.last (closes the final, possibly partial group)
	Tag       string // class|split(',')|first, "" when class is empty
	Snippet   string // Blurb truncated to blurbMax runes
	Truncated bool
}

// dotView is one carousel dot, emitted only for group starts (i % 6 == 0).
// Index is the 0-based item index (v11 loop.index0), N is the 1-based loop
// position (v11 loop.index) used verbatim in the aria-label/data-lang-vars.
type dotView struct {
	Index int
	N     int
}

type viewModel struct {
	Items  []viewItem
	HasNav bool // len(items) > 6 -> render nav + dots
	Dots   []dotView
}

func buildViewModel(_ Props, items []Item) viewModel {
	vm := viewModel{
		Items: make([]viewItem, 0, len(items)),
	}
	for i, it := range items {
		vi := viewItem{
			Name:  it.Name,
			URL:   it.URL,
			Pic:   it.Pic,
			Pi:    i % groupSize,
			Gi:    i / groupSize,
			First: i == 0,
			Last:  i == len(items)-1,
			Tag:   firstTag(it.Class),
		}
		vi.Shape = shapeFor(vi.Pi)
		vi.Snippet, vi.Truncated = truncateBlurb(it.Blurb)
		vm.Items = append(vm.Items, vi)
	}
	vm.HasNav = len(items) > groupSize
	for i := range items {
		if i%groupSize == 0 {
			vm.Dots = append(vm.Dots, dotView{Index: i, N: i + 1})
		}
	}
	return vm
}

// shapeFor mirrors template.twig: pi==0 -> tall, pi==3 -> md, else sm.
func shapeFor(pi int) string {
	switch pi {
	case 0:
		return shapeTall
	case 3:
		return shapeMd
	default:
		return shapeSm
	}
}

// firstTag mirrors `vo.class|split(',')|first`: the literal first segment of
// the comma-separated class string, guarded by the Twig `{% if vo.class %}`.
func firstTag(class string) string {
	if class == "" {
		return ""
	}
	return strings.Split(class, ",")[0]
}

// truncateBlurb mirrors `vo.blurb|slice(0, 36)` plus the `…` ellipsis emitted
// when `vo.blurb|length > 36`. It is rune-safe so it never splits a UTF-8 code
// point. The blurb is kept as plain text (no tag stripping in this component).
func truncateBlurb(blurb string) (snippet string, truncated bool) {
	if blurb == "" {
		return "", false
	}
	rs := []rune(blurb)
	if len(rs) <= blurbMax {
		return blurb, false
	}
	return string(rs[:blurbMax]), true
}

// componentTemplate is the restricted Go html/template equivalent of
// template.twig. It uses only built-in actions/functions (range/if/eq/or), no
// custom funcs, so it stays within the "受限 Go 模板" boundary from B04. The
// group/stack/slot divs are opened and closed by the same pi-dependent
// conditionals as the Twig source, preserving the exact (partial) group
// structure, including the last possibly-short group closed by loop.last.
const componentTemplate = `{{- if .Items -}}
<section class="mc-mosaic pb-manga-mosaic" data-component="manga_mosaic_hero" data-mc-mosaic aria-label="推荐拼贴" data-lang-aria-label="carousel_collage_aria">
  <div class="mc-mosaic__viewport">
    <div class="mc-mosaic__track">
{{- range $i, $vo := .Items }}
{{- if eq $vo.Pi 0 }}
      <div class="mc-mosaic__group{{ if $vo.First }} is-focus{{ end }}" data-group="{{ $vo.Gi }}">
{{- end }}
{{- if eq $vo.Pi 1 }}
        <div class="mc-mosaic__stack">
{{- end }}
{{- if eq $vo.Pi 4 }}
        <div class="mc-mosaic__stack">
{{- end }}
{{- if eq $vo.Pi 3 }}
        <div class="mc-mosaic__slot">
{{- end }}
        <a class="mc-mosaic__card mc-mosaic__card--{{ $vo.Shape }}" href="{{ $vo.URL }}" data-i="{{ $i }}">
          <span class="mc-mosaic__cover" style="background-image:url('{{ $vo.Pic }}')"></span>
{{- if eq $vo.Shape "tall" }}
          <span class="mc-mosaic__shade"></span>
          <span class="mc-mosaic__meta">
            <span class="mc-mosaic__thumb" style="background-image:url('{{ $vo.Pic }}')"></span>
            <span class="mc-mosaic__meta-body">
              <strong>{{ $vo.Name }}</strong>
{{- if $vo.Tag }}
              <span class="mc-mosaic__tag">{{ $vo.Tag }}</span>
{{- end }}
{{- if $vo.Snippet }}
              <em>{{ $vo.Snippet }}{{ if $vo.Truncated }}…{{ end }}</em>
{{- end }}
            </span>
          </span>
{{- end }}
        </a>
{{- if eq $vo.Pi 3 }}
        </div>
{{- end }}
{{- if or (eq $vo.Pi 2) (eq $vo.Pi 5) }}
        </div>
{{- end }}
{{- if or (eq $vo.Pi 5) $vo.Last }}
      </div>
{{- end }}
{{- end }}
    </div>
  </div>
{{- if .HasNav }}
  <button type="button" class="mc-mosaic__nav mc-mosaic__nav--prev" data-dir="-1" aria-label="上一张" data-lang-aria-label="carousel_prev_slide_aria">‹</button>
  <button type="button" class="mc-mosaic__nav mc-mosaic__nav--next" data-dir="1" aria-label="下一张" data-lang-aria-label="carousel_next_slide_aria">›</button>
  <div class="mc-mosaic__dots" role="tablist" aria-label="轮播指示" data-lang-aria-label="carousel_indicator_aria">
{{- range $d := .Dots }}
    <button type="button" class="mc-mosaic__dot{{ if eq $d.Index 0 }} is-on{{ end }}" data-i="{{ $d.Index }}" aria-label="第{{ $d.N }}组" data-aria-label="pb_dot_group" data-lang-vars='{"n": {{ $d.N }}}'></button>
{{- end }}
  </div>
{{- end }}
</section>
{{- end -}}`
