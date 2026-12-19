package themeads

import (
	"embed"
	"html"
	"html/template"
	"io"
	"regexp"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the theme_ads template. Every structural dynamic value (href, title,
// alt text, text labels) is escaped contextually by html/template, and the
// href values additionally pass the html/template URL-scheme filter (a
// javascript: link cannot be emitted). The only raw values are the resolved ad
// payloads, which are template.HTML to reproduce the v11 `|raw` passthrough of
// the admin-supplied ad code / picture markup.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// pictureMaxWidth is the responsive <picture> breakpoint, mirroring
// ThemeAdsService::PICTURE_MAX_WIDTH (issue #1794).
const pictureMaxWidth = "640px"

// adLabel is the default ad label text, mirroring theme_lang('string_ads_gg',
// '广告') with the zh-Hans default.
const adLabel = "广告"

var (
	// schemeRe detects any URI scheme prefix (^[a-zA-Z][a-zA-Z0-9+.-]*:),
	// mirroring ThemeAdsService::isAllowedSrc's scheme test.
	schemeRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
	// httpRe matches an absolute http(s) URL (^https?://\S+$), mirroring
	// ThemeAdsService::imageSrc's keep-verbatim branch.
	httpRe = regexp.MustCompile(`(?i)^https?://\S+$`)
	// heightRe matches a 1-4 digit px/% height (^\d{1,4}(px|%)?$), mirroring
	// ThemeAdsService::rowHtml's inline-height guard.
	heightRe = regexp.MustCompile(`^\d{1,4}(px|%)?$`)
)

// Render executes the theme_ads template into w for cfg. It mirrors the v11
// template: the slot is dispatched, each slot's visibility gate is applied, and
// the resolved ad payloads are wrapped in the structural markup. An empty or
// unknown slot renders nothing (the v11 elseif chain falls through). It
// performs no I/O beyond writing to w and never mutates state.
func Render(w io.Writer, cfg Config) error {
	return tmpl.Execute(w, buildView(cfg))
}

// --- template data model ---

type codeAdView struct {
	Render bool
	HTML   template.HTML
}

type doubleAdView struct {
	Render      bool
	W           string
	H           string
	LeftRender  bool
	RightRender bool
	LeftHTML    template.HTML
	RightHTML   template.HTML
}

type playAdView struct {
	Render  bool
	Link    string
	Title   string
	Tbtn    bool
	PicHTML template.HTML
}

type bannerAdView struct {
	URL     string
	Title   string
	HasNote bool
	PicHTML template.HTML
}

type icon1ItemView struct {
	URL      string
	Text     string
	PicHTML  template.HTML // alt = note ?: text ?: 广告
	NoAltPic template.HTML // alt = "" (marquee aria-hidden copy)
}

type icon1GroupView struct {
	AriaHidden bool
	Items      []icon1ItemView
}

type icon1AdView struct {
	Render    bool
	Marquee   bool
	Inline    bool
	Grid4     bool
	GridItems []icon1ItemView
	Groups    []icon1GroupView
}

type searchVAdView struct {
	Render   bool
	Link     string
	HasLink  bool
	Title    string
	HasTitle bool
	Tbtn     bool
	Sub      string
	PicHTML  template.HTML
	HasPic   bool
}

type bottomAdView struct {
	Render bool
	HTML   template.HTML
}

type view struct {
	Slot    string
	All     codeAdView
	VodW    codeAdView
	ArtW    codeAdView
	VodR    codeAdView
	ArtR    codeAdView
	Double  doubleAdView
	Play    playAdView
	Banner1 []bannerAdView
	Icon1   icon1AdView
	SearchV searchVAdView
	Bottom  bottomAdView
	SiteJS  []template.HTML
}

func buildView(cfg Config) view {
	v := view{Slot: cfg.Props.Slot}
	visible := cfg.Visible

	v.All = codeAdViewFor(cfg.Ads.All, visible)
	v.VodW = codeAdViewFor(cfg.Ads.VodW, visible)
	v.ArtW = codeAdViewFor(cfg.Ads.ArtW, visible)
	v.VodR = codeAdViewFor(cfg.Ads.VodR, visible)
	v.ArtR = codeAdViewFor(cfg.Ads.ArtR, visible)
	v.Double = doubleAdViewFor(cfg.Ads.Double, visible)
	v.Play = playAdViewFor(cfg.Ads.Play, visible)
	v.Banner1 = bannerAdViews(cfg.Slots.Banner1, visible)
	v.Icon1 = icon1AdViewFor(cfg.Props, cfg.Slots.Icon1, visible)
	v.SearchV = searchVAdViewFor(cfg.Ads.SearchV, visible)
	v.Bottom = bottomAdViewFor(cfg.Slots.Bottom, visible)
	v.SiteJS = siteJSViews(cfg.Slots.SiteJS, visible)
	return v
}

func codeAdViewFor(g CodeSlot, visible bool) codeAdView {
	payload := codeOrPicHTML(g)
	return codeAdView{
		Render: visible && g.Btn && payload != "",
		HTML:   payload,
	}
}

func doubleAdViewFor(d DoubleSlot, visible bool) doubleAdView {
	left := doubleHTML(d, "left")
	right := doubleHTML(d, "right")
	w := strings.TrimSpace(d.W)
	if w == "" {
		w = "100px"
	}
	h := strings.TrimSpace(d.H)
	if h == "" {
		h = "300px"
	}
	return doubleAdView{
		Render:      visible && d.Btn && (left != "" || right != ""),
		W:           w,
		H:           h,
		LeftRender:  left != "",
		RightRender: right != "",
		LeftHTML:    left,
		RightHTML:   right,
	}
}

func playAdViewFor(p PlaySlot, visible bool) playAdView {
	return playAdView{
		Render:  visible && p.Btn,
		Link:    p.Link,
		Title:   p.Title,
		Tbtn:    p.Tbtn,
		PicHTML: picHTML(p.Pic, p.PicMobile, p.Title, ""),
	}
}

func bannerAdViews(rows []SlotRow, visible bool) []bannerAdView {
	if !visible {
		return nil
	}
	out := make([]bannerAdView, 0, len(rows))
	for _, r := range rows {
		note := strings.TrimSpace(r.Note)
		alt := note
		if alt == "" {
			alt = adLabel
		}
		out = append(out, bannerAdView{
			URL:     r.URL,
			Title:   alt,
			HasNote: note != "",
			PicHTML: picHTML(r.Image, r.ImageMobile, alt, strings.TrimSpace(r.Height)),
		})
	}
	return out
}

func icon1AdViewFor(p Props, rows []SlotRow, visible bool) icon1AdView {
	inline := p.Variant == "inline"
	if !visible || len(rows) == 0 {
		return icon1AdView{Inline: inline}
	}
	marquee := p.Marquee || (inline && len(rows) > 4)
	out := icon1AdView{
		Render:  true,
		Marquee: marquee,
		Inline:  inline,
		Grid4:   p.Variant == "grid",
	}
	if marquee {
		out.Groups = make([]icon1GroupView, 2)
		for copyIdx := 0; copyIdx < 2; copyIdx++ {
			ariaHidden := copyIdx == 1
			g := icon1GroupView{AriaHidden: ariaHidden}
			for _, r := range rows {
				g.Items = append(g.Items, icon1Item(r))
			}
			out.Groups[copyIdx] = g
		}
	} else {
		for _, r := range rows {
			out.GridItems = append(out.GridItems, icon1Item(r))
		}
	}
	return out
}

func icon1Item(r SlotRow) icon1ItemView {
	alt := firstNonEmpty(r.Note, r.Text, adLabel)
	return icon1ItemView{
		URL:      r.URL,
		Text:     firstNonEmpty(r.Text, r.Note),
		PicHTML:  picHTML(r.Image, r.ImageMobile, alt, ""),
		NoAltPic: picHTML(r.Image, r.ImageMobile, "", ""),
	}
}

func searchVAdViewFor(s SearchVSlot, visible bool) searchVAdView {
	title := s.Title
	alt := title
	if alt == "" {
		alt = adLabel
	}
	pic := picHTML(s.Pic, s.PicMobile, alt, "")
	return searchVAdView{
		Render:   visible && s.Btn && (pic != "" || title != ""),
		Link:     s.Link,
		HasLink:  s.Link != "",
		Title:    title,
		HasTitle: title != "",
		Tbtn:     s.Tbtn,
		Sub:      s.Sub,
		PicHTML:  pic,
		HasPic:   pic != "",
	}
}

func bottomAdViewFor(rows []SlotRow, visible bool) bottomAdView {
	if !visible || len(rows) == 0 {
		return bottomAdView{}
	}
	// Deterministic first row (v11 uses random(); see doc.go).
	r := rows[0]
	var payload template.HTML
	if strings.TrimSpace(r.Code) != "" {
		payload = template.HTML(r.Code)
	} else {
		payload = rowHTML(r.Image, r.ImageMobile, r.URL, r.Note, r.Height, false)
	}
	return bottomAdView{Render: true, HTML: payload}
}

func siteJSViews(rows []SlotRow, visible bool) []template.HTML {
	if !visible {
		return nil
	}
	out := make([]template.HTML, 0, len(rows))
	for _, r := range rows {
		if strings.TrimSpace(r.Code) != "" {
			out = append(out, template.HTML(r.Code))
		} else {
			out = append(out, rowHTML(r.Image, r.ImageMobile, r.URL, r.Note, r.Height, false))
		}
	}
	return out
}

// --- ad HTML helpers (v11 ThemeAdsService::codeOrPicHtml / doubleHtml / rowHtml) ---

// codeOrPicHTML returns the resolved payload of a code-or-pic group: Content
// verbatim when non-empty, else the Pic/PicMobile picture wrapped in the Link
// anchor. Mirrors ThemeAdsService::codeOrPicHtml.
func codeOrPicHTML(g CodeSlot) template.HTML {
	if strings.TrimSpace(g.Content) != "" {
		return template.HTML(g.Content)
	}
	return rowHTML(g.Pic, g.PicMobile, g.Link, "", "", false)
}

// doubleHTML returns one side of the double ad: Content verbatim, else the
// per-side picture pair (falling back to the common pair) wrapped in the
// per-side link (falling back to the common link). Mirrors
// ThemeAdsService::doubleHtml with fillContainer=true (no inline width/height).
func doubleHTML(d DoubleSlot, side string) template.HTML {
	if strings.TrimSpace(d.Content) != "" {
		return template.HTML(d.Content)
	}
	sidePic := d.PicLeft
	sideMobile := d.PicLeftMobile
	sideLink := d.LinkLeft
	if side == "right" {
		sidePic = d.PicRight
		sideMobile = d.PicRightMobile
		sideLink = d.LinkRight
	}
	sidePic = strings.TrimSpace(sidePic)
	sideMobile = strings.TrimSpace(sideMobile)
	hasSide := sidePic != "" || sideMobile != ""
	image := sidePic
	imageMobile := sideMobile
	if !hasSide {
		image = strings.TrimSpace(d.Pic)
		imageMobile = strings.TrimSpace(d.PicMobile)
	}
	link := firstNonEmpty(sideLink, d.Link)
	return rowHTML(image, imageMobile, link, "", "", true)
}

// picHTML is the Go counterpart of ad_pic_html(pic, picMobile, url="", note,
// height): the responsive picture (or plain <img>) for one image pair with the
// given alt text and optional inline height. Mirrors
// ThemeAdsService::rowHtml with maxWidth=0 and fillContainer=false.
func picHTML(pic, picMobile, note, height string) template.HTML {
	return rowHTML(pic, picMobile, "", note, height, false)
}

// rowHTML renders one ad row's picture HTML. PC/mobile URLs fall back to each
// other; when both resolved URLs differ it emits a <picture> with a
// 640px <source>; a non-empty url wraps the image in a nofollow anchor. The
// image src/alt/url/height are HTML-escaped; a relative src is normalized to
// "/path" and any non-http scheme (javascript:, data:, //, ...) is dropped.
// fillContainer omits the inline width/height (the double rails are sized by
// the container CSS). Mirrors ThemeAdsService::rowHtml.
func rowHTML(image, imageMobile, url, note, height string, fillContainer bool) template.HTML {
	pcFinal := imageSrc(image)
	mobileFinal := imageSrc(imageMobile)
	if pcFinal == "" {
		pcFinal = mobileFinal
	}
	if mobileFinal == "" {
		mobileFinal = pcFinal
	}
	if pcFinal == "" {
		return ""
	}

	alt := html.EscapeString(note)
	var style string
	if !fillContainer {
		h := strings.TrimSpace(height)
		if heightRe.MatchString(h) {
			style = ` style="width:100%;height:` + html.EscapeString(h) + `;object-fit:cover;display:block;"`
		} else {
			style = ` style="width:100%;height:auto;object-fit:cover;display:block;"`
		}
	}
	img := `<img src="` + html.EscapeString(pcFinal) + `" alt="` + alt + `"` + style + ` loading="lazy">`
	if mobileFinal != pcFinal {
		img = `<picture><source media="(max-width: ` + pictureMaxWidth + `)" srcset="` + html.EscapeString(mobileFinal) + `">` + img + `</picture>`
	}

	u := strings.TrimSpace(url)
	if u != "" {
		return template.HTML(`<a href="` + html.EscapeString(u) + `" target="_blank" rel="nofollow noopener">` + img + `</a>`)
	}
	return template.HTML(img)
}

// imageSrc normalizes an ad image path: absolute http(s) is kept verbatim,
// everything else becomes "/" + ltrim(path, "/"); a protocol-relative "//" or
// a non-http scheme is rejected. Mirrors ThemeAdsService::imageSrc (the default
// when no img_url resolver is wired).
func imageSrc(path string) string {
	path = strings.TrimSpace(path)
	if path == "" || !isAllowedSrc(path) {
		return ""
	}
	if httpRe.MatchString(path) {
		return path
	}
	return "/" + strings.TrimLeft(path, "/")
}

// isAllowedSrc mirrors ThemeAdsService::isAllowedSrc: reject protocol-relative
// "//" and any scheme that is not http(s).
func isAllowedSrc(path string) bool {
	if strings.HasPrefix(path, "//") {
		return false
	}
	if schemeRe.MatchString(path) {
		return httpRe.MatchString(path)
	}
	return true
}

// firstNonEmpty returns the first non-empty trimmed value, mirroring
// ThemeAdsService::firstNonEmpty.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
