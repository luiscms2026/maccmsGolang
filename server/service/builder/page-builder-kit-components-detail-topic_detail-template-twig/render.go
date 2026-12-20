package topicdetail

import (
	"bytes"
	"embed"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the topic_detail template. Every dynamic value the component owns is
// escaped contextually by html/template: topic_name/topic_sub in text
// contexts, topic_pic in the attribute (src/alt) context, the breadcrumb
// hrefs in URL context, and the stats numbers in text context. The injected
// HTML fragments — the theme_ads banner1 slot, each vod_card and each art_row
// — are already-escaped by their own producers and are emitted verbatim;
// topic_content is the v11 `|raw` CMS-admin field and is also emitted verbatim
// (see Context.TopicContent).
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Item is one already-fetched related-vod (or related-art) row passed opaquely
// to the shared vod_card (or art_row) renderer. The panel itself never reads
// row fields — the shared partials do — so the concrete row type is owned by
// those components and passed through here as-is.
type Item = any

// Context mirrors the runtime content object (obj.*) the v11 template reads.
type Context struct {
	// TopicID is obj.topic_id; when zero the component renders nothing
	// (template.twig `{% if obj.topic_id|default(0) %}`).
	TopicID int `json:"topic_id,omitempty"`
	// TopicPic is obj.topic_pic (the cover path, resolved by ImgURL).
	TopicPic string `json:"topic_pic,omitempty"`
	// TopicName is obj.topic_name (the breadcrumb, h1 and img alt).
	TopicName string `json:"topic_name,omitempty"`
	// TopicSub is obj.topic_sub (the optional subtitle).
	TopicSub string `json:"topic_sub,omitempty"`
	// TopicContent is obj.topic_content, the CMS-admin-authored rich intro. It
	// is emitted raw (v11 `{{ obj.topic_content|raw }}`); the sanitisation
	// boundary is the admin editor, not this render component.
	TopicContent string `json:"topic_content,omitempty"`
	// TopicHits / TopicUp / TopicDown / TopicCount are the counter stats; each
	// `<li>` row is emitted only when the value is non-zero (v11
	// `{% if obj.topic_hits|default(0) %}`).
	TopicHits  int `json:"topic_hits,omitempty"`
	TopicUp    int `json:"topic_up,omitempty"`
	TopicDown  int `json:"topic_down,omitempty"`
	TopicCount int `json:"topic_count,omitempty"`
	// TopicRelVod is obj.topic_rel_vod (a delimited id list); non-empty enables
	// the re-fetch paths (sort lists / fallback time list).
	TopicRelVod string `json:"topic_rel_vod,omitempty"`
	// TopicRelArt is obj.topic_rel_art (a delimited id list); non-empty enables
	// the art re-fetch path when the pre-filled art list is empty.
	TopicRelArt string `json:"topic_rel_art,omitempty"`
	// VodList is obj.vod_list (pre-filled by Topic::infoData(), sorted by
	// vod_time desc). It is the single-list fallback source.
	VodList []Item `json:"vod_list,omitempty"`
	// ArtList is obj.art_list (pre-filled by Topic::infoData()).
	ArtList []Item `json:"art_list,omitempty"`
}

// Card renders one related-vod card via the shared vod_card partial. It must
// write already-escaped HTML; topic_detail injects the result verbatim into the
// grid. A nil resolver renders an empty card slot.
type Card func(w io.Writer, item Item) error

// ArtRow renders one related-art row via the shared art_row partial (text_only
// mode). It must write already-escaped HTML. A nil resolver renders an empty
// row slot.
type ArtRow func(w io.Writer, item Item) error

// Ads renders the shared theme_ads partial for one slot. It must write
// already-escaped HTML (or nothing when the slot is empty/disabled). A nil
// resolver renders nothing.
type Ads func(w io.Writer, slot string) error

// VodFeed is the mac_vod({num, ids, order, by}).list equivalent: it returns the
// already-resolved related-vod list for the given cap / id list / sort key. A
// nil resolver returns nil (empty list → the vod panel is hidden).
type VodFeed func(num int, ids, by string) []Item

// ArtFeed is the mac_art({num, ids, order, by}).list equivalent. A nil
// resolver returns nil.
type ArtFeed func(num int, ids, by string) []Item

// Config is the full render input for topic_detail: the designer props, the
// runtime topic object (with the pre-filled lists), and the resolvers for the
// shared/SSR concerns. The resolvers are SSR/theme-layer concerns; nil falls
// back to the kit defaults described on each field.
type Config struct {
	Props   Props   `json:"props"`
	Context Context `json:"context"`

	// Path is maccms.path (the breadcrumb home href); empty defaults to "/".
	Path string `json:"path,omitempty"`

	// TopicIndexURL is mac_url('topic/index'); empty defaults to "/topic".
	TopicIndexURL string `json:"topic_index_url,omitempty"`

	// ImgURL is the mac_url_img equivalent: the SSR/theme layer resolves the
	// cover path (topic_pic) to a full URL. nil returns the trimmed value
	// unchanged. It is not part of the JSON contract.
	ImgURL func(string) string `json:"-"`

	// LangKnown reports whether the i18n key (vod_title/art_title + its lang
	// key) is known (v11 mac_i18n_key). nil = never; data-lang is only emitted
	// for known keys. Not part of the JSON contract.
	LangKnown func(title, lang string) bool `json:"-"`

	// FavID is the mac_user_fav_id(topic_id, 3) equivalent: it returns the
	// logged-in user's fav record id (0 = not favourited / anonymous). nil = 0.
	// Not part of the JSON contract.
	FavID func(topicID int) int `json:"-"`

	// Card renders one related-vod card via the shared vod_card partial. nil =
	// render empty card slots. Not part of the JSON contract.
	Card Card `json:"-"`

	// ArtRow renders one related-art row via the shared art_row partial
	// (text_only). nil = render empty row slots. Not part of the JSON contract.
	ArtRow ArtRow `json:"-"`

	// Ads renders the shared theme_ads partial (slot "banner1"). nil = nothing.
	// Not part of the JSON contract.
	Ads Ads `json:"-"`

	// VodFeed resolves the re-fetched related-vod lists (mac_vod). nil = no
	// re-fetch (empty lists). Not part of the JSON contract.
	VodFeed VodFeed `json:"-"`

	// ArtFeed resolves the re-fetched related-art list (mac_art). nil = no
	// re-fetch. Not part of the JSON contract.
	ArtFeed ArtFeed `json:"-"`
}

// DefaultConfig returns the kit defaults: the component.json props, a bare
// (zero-id) context, no lists, and the default path / topic-index URL.
func DefaultConfig() Config {
	return Config{
		Props:         DefaultProps(),
		Context:       Context{},
		Path:          DefaultPath,
		TopicIndexURL: DefaultTopicIndexURL,
	}
}

// sortTab is one vod-sort tab button.
type sortTab struct {
	Key      string
	Lang     string
	Text     string
	IsOn     bool
	Selected string // "true" / "false"
}

// sortPanel is one vod-sort grid panel.
type sortPanel struct {
	Key    string
	Hidden bool
	Cards  []template.HTML
}

// view is the fully-resolved template data model.
type view struct {
	Path          string
	TopicIndexURL string

	Title    string
	Cover    string
	HasSub   bool
	Subtitle string

	HasHits  bool
	Hits     int
	HasUp    bool
	Up       int
	HasDown  bool
	Down     int
	HasCount bool
	Count    int

	FollowIsFav     bool
	FollowDataID    int
	FollowDataUID   string
	FollowLabelLang string
	FollowLabel     string

	AdsHTML template.HTML

	ShowIntro bool
	IntroHTML template.HTML

	HasVod         bool
	VodSortEnabled bool
	VodSortDefault string
	VodTitle       string
	VodTitleLang   string
	SortTabs       []sortTab
	SortPanels     []sortPanel
	Cards          []template.HTML

	HasArt       bool
	ArtTitle     string
	ArtTitleLang string
	ArtRows      []template.HTML
}

// Render executes the topic_detail template into w for cfg. It mirrors the v11
// template: a zero TopicID writes nothing; props are defaulted via
// NormalizeProps; the cover, i18n keys, fav id, ads, and the re-fetched lists
// resolve through their resolvers (nil degrades); the intro panel appears only
// when show_intro is on and topic_content trims non-empty; the vod panel uses
// the three-tab sort mode only when vod_sort is on and topic_rel_vod is
// non-empty (otherwise a single list); the art panel renders text-only rows. It
// performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	cfg = normalizeConfig(cfg)
	if cfg.Context.TopicID == 0 {
		// template.twig `{% if obj.topic_id|default(0) %}` — no output.
		return nil
	}
	return tmpl.Execute(w, buildView(cfg))
}

// normalizeConfig fills empty render inputs with the kit defaults.
func normalizeConfig(cfg Config) Config {
	cfg.Props = NormalizeProps(cfg.Props)
	if cfg.Path == "" {
		cfg.Path = DefaultPath
	}
	if cfg.TopicIndexURL == "" {
		cfg.TopicIndexURL = DefaultTopicIndexURL
	}
	return cfg
}

// resolveImage mirrors mac_url_img for the cover: trim, empty → "", then hand
// the value to the resolver (ImgURL); a nil resolver returns the trimmed value
// unchanged.
func resolveImage(src string, imgURL func(string) string) string {
	src = strings.TrimSpace(src)
	if src == "" {
		return ""
	}
	if imgURL != nil {
		return imgURL(src)
	}
	return src
}

// fetchNum mirrors `num_cap > 0 ? num_cap : 999`.
func fetchNum(numCap int) int {
	if numCap > 0 {
		return numCap
	}
	return 999
}

// fetchVod invokes the mac_vod resolver; nil returns nil.
func fetchVod(feed VodFeed, num int, ids, by string) []Item {
	if feed == nil {
		return nil
	}
	return feed(num, ids, by)
}

// fetchArt invokes the mac_art resolver; nil returns nil.
func fetchArt(feed ArtFeed, num int, ids, by string) []Item {
	if feed == nil {
		return nil
	}
	return feed(num, ids, by)
}

// renderCardHTML invokes the shared vod_card renderer; nil (or an error) renders
// an empty card slot.
func renderCardHTML(card Card, item Item) template.HTML {
	if card == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := card(&buf, item); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

// renderArtRowHTML invokes the shared art_row renderer; nil (or an error)
// renders an empty row slot.
func renderArtRowHTML(artRow ArtRow, item Item) template.HTML {
	if artRow == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := artRow(&buf, item); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

// renderAds invokes the shared theme_ads renderer for the given slot; nil (or
// an error) renders nothing.
func renderAds(ads Ads, slot string) template.HTML {
	if ads == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := ads(&buf, slot); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

// renderCards renders a list of items into already-escaped HTML slots.
func renderCards(card Card, items []Item) []template.HTML {
	out := make([]template.HTML, 0, len(items))
	for _, it := range items {
		out = append(out, renderCardHTML(card, it))
	}
	return out
}

// renderArtRows renders a list of art items into already-escaped HTML slots.
func renderArtRows(artRow ArtRow, items []Item) []template.HTML {
	out := make([]template.HTML, 0, len(items))
	for _, it := range items {
		out = append(out, renderArtRowHTML(artRow, it))
	}
	return out
}

// buildSortTabs builds the three tab buttons in the fixed key order.
func buildSortTabs(def string) []sortTab {
	out := make([]sortTab, 0, len(VodSortKeys))
	for _, k := range VodSortKeys {
		lang, text := vodSortLabel(k)
		on := k == def
		sel := "false"
		if on {
			sel = "true"
		}
		out = append(out, sortTab{Key: k, Lang: lang, Text: text, IsOn: on, Selected: sel})
	}
	return out
}

// buildSortPanels builds the three grid panels in the fixed key order.
func buildSortPanels(def string, lists map[string][]Item, card Card) []sortPanel {
	out := make([]sortPanel, 0, len(VodSortKeys))
	for _, k := range VodSortKeys {
		out = append(out, sortPanel{
			Key:    k,
			Hidden: k != def,
			Cards:  renderCards(card, lists[k]),
		})
	}
	return out
}

func langKnown(known func(title, lang string) bool, title, lang string) bool {
	return known != nil && known(title, lang)
}

// buildView resolves the whole render model.
func buildView(cfg Config) view {
	p := cfg.Props
	ctx := cfg.Context

	v := view{
		Path:          cfg.Path,
		TopicIndexURL: cfg.TopicIndexURL,
		Title:         ctx.TopicName,
		Cover:         resolveImage(ctx.TopicPic, cfg.ImgURL),
		FollowDataID:  ctx.TopicID,
	}

	if ctx.TopicSub != "" {
		v.HasSub = true
		v.Subtitle = ctx.TopicSub
	}

	v.HasHits = ctx.TopicHits != 0
	v.Hits = ctx.TopicHits
	v.HasUp = ctx.TopicUp != 0
	v.Up = ctx.TopicUp
	v.HasDown = ctx.TopicDown != 0
	v.Down = ctx.TopicDown
	v.HasCount = ctx.TopicCount != 0
	v.Count = ctx.TopicCount

	// Follow / fav state (mac_user_fav_id(topic_id, 3)).
	favID := 0
	if cfg.FavID != nil {
		favID = cfg.FavID(ctx.TopicID)
	}
	v.FollowIsFav = favID != 0
	if favID != 0 {
		v.FollowDataUID = strconv.Itoa(favID)
		v.FollowLabelLang = "string_isfav"
		v.FollowLabel = "已收藏"
	} else {
		v.FollowLabelLang = "string_fav"
		v.FollowLabel = "收藏"
	}

	// theme_ads banner1 slot — the v11 include renders regardless of props.
	v.AdsHTML = renderAds(cfg.Ads, "banner1")

	// Intro panel.
	if p.ShowIntro && strings.TrimSpace(ctx.TopicContent) != "" {
		v.ShowIntro = true
		v.IntroHTML = template.HTML(ctx.TopicContent) // v11 `{{ obj.topic_content|raw }}`
	}

	// Related-vod panel with the three-tab sort mode.
	relVodIDs := strings.TrimSpace(ctx.TopicRelVod)
	numCap := p.Num
	vodSortEnabled := p.VodSort
	vodSortDefault := p.VodSortDefault
	vodList := ctx.VodList
	vodSortLists := map[string][]Item{}

	if vodSortEnabled && relVodIDs != "" {
		fetch := fetchNum(numCap)
		for _, k := range VodSortKeys {
			vodSortLists[k] = fetchVod(cfg.VodFeed, fetch, relVodIDs, k)
		}
		vodList = vodSortLists[vodSortDefault]
	} else {
		vodSortEnabled = false
		if len(vodList) == 0 && relVodIDs != "" {
			fetch := fetchNum(numCap)
			vodList = fetchVod(cfg.VodFeed, fetch, relVodIDs, "time")
		} else if numCap > 0 && len(vodList) > numCap {
			vodList = vodList[:numCap]
		}
	}

	if len(vodList) > 0 {
		v.HasVod = true
		v.VodSortEnabled = vodSortEnabled
		v.VodSortDefault = vodSortDefault
		v.VodTitle = p.VodTitle
		if p.VodTitleLang != "" && langKnown(cfg.LangKnown, p.VodTitle, p.VodTitleLang) {
			v.VodTitleLang = p.VodTitleLang
		}
		if vodSortEnabled {
			v.SortTabs = buildSortTabs(vodSortDefault)
			v.SortPanels = buildSortPanels(vodSortDefault, vodSortLists, cfg.Card)
		} else {
			v.Cards = renderCards(cfg.Card, vodList)
		}
	}

	// Related-art panel (text-only rows).
	artList := ctx.ArtList
	relArtIDs := strings.TrimSpace(ctx.TopicRelArt)
	if len(artList) == 0 && relArtIDs != "" {
		fetch := fetchNum(numCap)
		artList = fetchArt(cfg.ArtFeed, fetch, relArtIDs, "time")
	} else if numCap > 0 && len(artList) > numCap {
		artList = artList[:numCap]
	}
	if len(artList) > 0 {
		v.HasArt = true
		v.ArtTitle = p.ArtTitle
		if p.ArtTitleLang != "" && langKnown(cfg.LangKnown, p.ArtTitle, p.ArtTitleLang) {
			v.ArtTitleLang = p.ArtTitleLang
		}
		v.ArtRows = renderArtRows(cfg.ArtRow, artList)
	}

	return v
}
