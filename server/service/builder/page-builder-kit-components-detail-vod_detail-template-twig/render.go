package voddetailtemplate

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"strings"
	"time"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the vod_detail template. Every dynamic value the component owns is
// escaped contextually by html/template (title/type/tag/stats/meta text in text
// context, cover/type/play/home URLs and the poster style in attribute/CSS-URL
// context), so hostile vod data cannot inject markup or an unsafe URL scheme.
// The vod_content intro is the v11 `|raw` CMS-admin field and is emitted
// verbatim; the injected ad/comment HTML is already-escaped by its own
// producer. The literal href="javascript:;" (the no-play poster) is static
// template content reproduced from the v11 Twig literal. The cover-shape
// <script> is static, data-independent JS reproduced verbatim from the v11
// template.
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// statView is one hero stat row (播放 / 周榜).
type statView struct {
	Key   string
	Value int64
	Label string
	// Lang is the data-lang key, "" when the i18n key is not known.
	Lang string
}

// metaSpan is one hero_meta entry: either a plain span (area/lang) or the
// remarks span (the v11 `span is iterable` branch).
type metaSpan struct {
	Text    string
	Remarks *remarksView
}

// epView is one episode link inside an episode group.
type epView struct {
	URL      string
	Name     string
	NID      int
	Active   bool
	Nofollow bool
}

// groupView is one episode source group (the episodes macro body).
type groupView struct {
	SID      int
	Active   bool
	HasTitle bool
	Title    string
	Note     string
	Eps      []epView
}

// episodesView is the resolved episodes macro output.
type episodesView struct {
	Groups []groupView
}

// view is the fully-resolved template data model.
type view struct {
	RootClass  string
	CoverStyle template.CSS

	HomeURL string
	HasType bool
	TypeURL string
	Title   string

	TypeNameRaw string // breadcrumb type link text (raw obj.type.type_name)
	HasTypeTag  bool
	TypeTagName string // title-row type tag text (trimmed)

	CoverURL string

	HasPlay bool
	PlayURL string
	IconSrc string

	KeywordTags []string

	Stats []statView

	HasMeta     bool
	UpdatedDate string
	Meta        []metaSpan

	Intro         string
	IntroEllipsis bool

	VodID     int
	FavUID    string
	IsFav     bool
	LikeUID   string
	IsLike    bool
	LikeCount int64

	AdsAll     template.HTML
	AdsBanner1 template.HTML
	AdsVodW    template.HTML

	ShowIntro   bool
	ContentHTML template.HTML

	HasPlayList  bool
	PlayEpisodes episodesView

	HasDownList  bool
	DownEpisodes episodesView

	CommentHTML template.HTML
}

// Render executes the vod_detail template into w for cfg. It mirrors the v11
// template: a zero VodID writes nothing; props are defaulted via Normalize; the
// wrapper cover classes/style derive from the category cover (or the card/ratio
// props); the intro/tags/stats/meta derivations are applied; the play/down
// episode panels and the comment section are built from their resolvers. It
// performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	cfg = normalizeConfig(cfg)
	if cfg.Context.VodID == 0 {
		// template.twig `{% if obj.vod_id|default(0) %}` — no output.
		return nil
	}
	return tmpl.Execute(w, buildView(cfg))
}

// normalizeConfig fills empty render inputs with the kit defaults.
func normalizeConfig(cfg Config) Config {
	cfg.Props = Normalize(cfg.Props)
	if cfg.Path == "" {
		cfg.Path = "/"
	}
	if cfg.PathTpl == "" {
		cfg.PathTpl = "/"
	}
	return cfg
}

// resolveImage mirrors mac_url_img for the cover: trim, empty → "", then hand
// the value to the resolver (ImgURL); a nil resolver returns the trimmed value
// unchanged. When Config.CoverURL is already resolved it is used verbatim.
func resolveImage(cfg Config) string {
	if cfg.CoverURL != "" {
		return cfg.CoverURL
	}
	src := strings.TrimSpace(cfg.Context.VodPic)
	if src == "" {
		return ""
	}
	if cfg.Resolvers != nil && cfg.Resolvers.ImgURL != nil {
		return cfg.Resolvers.ImgURL(src)
	}
	return src
}

// dateFmt resolves the updated date for a unix timestamp.
func dateFmt(r *Resolvers, unix int64) string {
	if r != nil && r.DateFmt != nil {
		return r.DateFmt(unix)
	}
	return time.Unix(unix, 0).UTC().Format("2006-01-02")
}

// langKnown mirrors mac_i18n_key: data-lang is emitted only for known keys.
func langKnown(r *Resolvers, label, lang string) bool {
	return r != nil && r.LangKnown != nil && r.LangKnown(label, lang)
}

func playURLFor(r *Resolvers, sid, nid int) string {
	if r != nil && r.PlayURLFor != nil {
		return r.PlayURLFor(sid, nid)
	}
	return ""
}

func adsFor(r *Resolvers, slot string) template.HTML {
	if r != nil && r.Ads != nil {
		return template.HTML(r.Ads(slot))
	}
	return ""
}

func commentFor(r *Resolvers, mid, rid int, csrf string) template.HTML {
	if r != nil && r.Comment != nil {
		return template.HTML(r.Comment(mid, rid, csrf))
	}
	return ""
}

func favUID(id int64) string {
	if id == 0 {
		return ""
	}
	return fmt.Sprintf("%d", id)
}

// buildView resolves the whole render model.
func buildView(cfg Config) view {
	ctx := cfg.Context

	var cover *TypeCover
	if cfg.Resolvers != nil && cfg.Resolvers.TypeCover != nil {
		cover = cfg.Resolvers.TypeCover(ctx.TypeID)
	}
	cp := coverPropsOf(cfg.Props, cover)

	typeName := strings.TrimSpace(ctx.TypeName)

	// intro_raw = plain_text(vod_blurb) ?: plain_text(vod_content)
	intro := PlainText(ctx.VodBlurb)
	if intro == "" {
		intro = PlainText(ctx.VodContent)
	}
	introLen := runeLen(intro)

	// hero_stats = [hits?, hits_week?]
	var stats []statView
	if ctx.VodHits > 0 {
		stats = append(stats, statView{
			Key: "hits", Value: ctx.VodHits, Label: "播放",
			Lang: statLang(cfg.Resolvers, "播放", "string_stat_plays"),
		})
	}
	if ctx.VodHitsWeek > 0 {
		stats = append(stats, statView{
			Key: "week", Value: ctx.VodHitsWeek, Label: "周榜",
			Lang: statLang(cfg.Resolvers, "周榜", "string_stat_week_rank"),
		})
	}

	// hero_meta = [area?, lang?, {rm: remarks}?] plus the updated date.
	var meta []metaSpan
	if ctx.VodArea != "" {
		meta = append(meta, metaSpan{Text: ctx.VodArea})
	}
	if ctx.VodLang != "" {
		meta = append(meta, metaSpan{Text: ctx.VodLang})
	}
	if ctx.VodRemarks != "" {
		rv := episodeRemarks(ctx.VodRemarks)
		meta = append(meta, metaSpan{Remarks: &rv})
	}

	var updatedDate string
	switch {
	case ctx.VodTime > 0:
		updatedDate = dateFmt(cfg.Resolvers, ctx.VodTime)
	case ctx.VodTimeAdd > 0:
		updatedDate = dateFmt(cfg.Resolvers, ctx.VodTimeAdd)
	}

	hasMeta := updatedDate != "" || len(meta) > 0

	// comment mid fallback: comment_mid → maccms.mid → 1.
	cmtMid := cfg.CommentMid
	if cmtMid < 1 {
		cmtMid = ctx.Mid
	}
	if cmtMid < 1 {
		cmtMid = 1
	}

	return view{
		RootClass:  coverClasses(cp),
		CoverStyle: template.CSS(coverStyle(cp)),

		HomeURL:     cfg.Path,
		HasType:     ctx.TypeName != "",
		TypeURL:     cfg.TypeURL,
		Title:       ctx.VodName,
		TypeNameRaw: ctx.TypeName,
		HasTypeTag:  typeName != "",
		TypeTagName: typeName,

		CoverURL: resolveImage(cfg),

		HasPlay: cfg.PlayURL != "",
		PlayURL: cfg.PlayURL,
		IconSrc: cfg.PathTpl + "page-builder-components/vod_detail/icons/play.svg",

		KeywordTags: keywordTags(MergeTags(ctx.VodClass, ctx.VodTag), typeName, 4),

		Stats: stats,

		HasMeta:     hasMeta,
		UpdatedDate: updatedDate,
		Meta:        meta,

		Intro:         sliceRunes(intro, 200),
		IntroEllipsis: introLen > 200,

		VodID:     ctx.VodID,
		FavUID:    favUID(cfg.FavID),
		IsFav:     cfg.FavID != 0,
		LikeUID:   favUID(cfg.LikeID),
		IsLike:    cfg.LikeID != 0,
		LikeCount: cfg.LikeCount,

		AdsAll:     adsFor(cfg.Resolvers, "all"),
		AdsBanner1: adsFor(cfg.Resolvers, "banner1"),
		AdsVodW:    adsFor(cfg.Resolvers, "vod_w"),

		ShowIntro:   cfg.Props.ShowIntro && ctx.VodContent != "",
		ContentHTML: template.HTML(ctx.VodContent), // v11 `{{ obj.vod_content|raw }}`

		HasPlayList:  len(cfg.PlayList) > 0,
		PlayEpisodes: buildEpisodes(cfg.PlayList, "play", ctx.ParamSID, ctx.ParamNID, cfg.Resolvers),

		HasDownList:  len(cfg.DownList) > 0,
		DownEpisodes: buildEpisodes(cfg.DownList, "down", ctx.ParamSID, ctx.ParamNID, cfg.Resolvers),

		CommentHTML: commentFor(cfg.Resolvers, cmtMid, ctx.VodID, cfg.CommentCSRF),
	}
}

// statLang resolves the data-lang for a stat label (empty when unknown).
func statLang(r *Resolvers, label, lang string) string {
	if langKnown(r, label, lang) {
		return lang
	}
	return ""
}

// buildEpisodes reproduces the v11 shared episodes macro with the fixed vod
// opts (class "eps eps--media", group_class "eps-g", item_class "", active_class
// "is-cur"). flag "down" links to the pre-resolved ep.url with rel="nofollow";
// flag "play" links to mac_url_vod_play(obj, {sid,nid}) via PlayURLFor.
func buildEpisodes(groups []EpisodeGroup, flag string, paramSID, paramNID int, r *Resolvers) episodesView {
	multiGroup := len(groups) > 1
	ev := episodesView{}
	for _, g := range groups {
		gv := groupView{
			SID:      g.SID,
			Active:   g.SID == paramSID,
			HasTitle: multiGroup,
		}
		if multiGroup {
			gv.Title = g.FromName
			if gv.Title == "" {
				gv.Title = g.From
			}
			gv.Note = g.Note
		}
		for _, ep := range g.URLs {
			ev2 := epView{
				NID:      ep.NID,
				Name:     ep.Name,
				Active:   g.SID == paramSID && ep.NID == paramNID,
				Nofollow: flag == "down",
			}
			if flag == "down" {
				ev2.URL = ep.URL
			} else {
				ev2.URL = playURLFor(r, g.SID, ep.NID)
			}
			gv.Eps = append(gv.Eps, ev2)
		}
		ev.Groups = append(ev.Groups, gv)
	}
	return ev
}
