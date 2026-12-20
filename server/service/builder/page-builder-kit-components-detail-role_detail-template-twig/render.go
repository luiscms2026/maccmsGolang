package roledetail

import (
	"bytes"
	"embed"
	"html/template"
	"io"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

// tmpl is the role_detail template. Every dynamic value the component owns is
// escaped contextually by html/template: role_name/role_pic in attribute and
// text contexts, role_actor/role_remarks in text context, and the breadcrumb
// home/role-index hrefs in URL context. The two injected HTML fragments
// (ActorHTML from mac_url_create and each Card from the shared vod_card
// partial) are already-escaped by their own producers and are injected
// verbatim; role_content is the v11 `|raw` CMS-admin field and is also emitted
// verbatim (see Context.RoleContent).
var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Item is one already-fetched related-vod row passed opaquely to the shared
// vod_card renderer. The panel itself never reads row fields — the shared
// vod_card partial does — so the concrete row type is owned by that card
// component and passed through here as-is.
type Item = any

// Context mirrors the runtime content object (obj.*) the v11 template reads.
type Context struct {
	// RoleID is obj.role_id; when zero the component renders nothing
	// (template.twig `{% if obj.role_id|default(0) %}`).
	RoleID int `json:"role_id,omitempty"`
	// RolePic is obj.role_pic (the cover path, resolved by ImgURL).
	RolePic string `json:"role_pic,omitempty"`
	// RoleName is obj.role_name (the title, alt and data-label).
	RoleName string `json:"role_name,omitempty"`
	// RoleActor is obj.role_actor (a delimited actor-name string rendered by
	// mac_url_create as search links via the ActorLinks resolver).
	RoleActor string `json:"role_actor,omitempty"`
	// RoleRemarks is obj.role_remarks (the 备注 meta row).
	RoleRemarks string `json:"role_remarks,omitempty"`
	// RoleContent is obj.role_content, the CMS-admin-authored rich intro. It is
	// emitted raw (v11 `{{ obj.role_content|raw }}`); the sanitisation boundary
	// is the admin editor, not this render component.
	RoleContent string `json:"role_content,omitempty"`
}

// ActorLinks renders the v11 mac_url_create(obj.role_actor, 'actor') HTML — the
// clickable actor search links (one <a target="_blank"> per delimited name,
// joined with &nbsp;) — into w. It is an SSR/theme-layer concern (the vod
// search URL builder); a nil resolver degrades to the escaped actor name text.
type ActorLinks func(w io.Writer, actor string) error

// Card renders one related-vod card via the shared vod_card partial. It must
// write already-escaped HTML; role_detail injects the result verbatim into the
// grid. A nil resolver renders an empty card slot.
type Card func(w io.Writer, item Item) error

// Config is the full render input for role_detail: the designer props, the
// runtime role object, the already-resolved related-vod list, and the
// resolvers for the shared/SSR concerns (image URL, actor links, i18n key
// lookup and vod card). The resolvers are SSR/theme-layer concerns; nil falls
// back to the kit defaults described on each field.
type Config struct {
	Props   Props   `json:"props"`
	Context Context `json:"context"`
	Vods    []Item  `json:"vods,omitempty"`

	// Path is maccms.path (the breadcrumb home href); empty defaults to "/".
	Path string `json:"path,omitempty"`

	// RoleIndexURL is mac_url('role/index'); empty defaults to "/role".
	RoleIndexURL string `json:"role_index_url,omitempty"`

	// ImgURL is the mac_url_img equivalent: the SSR/theme layer resolves the
	// cover path (role_pic) to a full URL. nil returns the trimmed value
	// unchanged. It is not part of the JSON contract.
	ImgURL func(string) string `json:"-"`

	// ActorLinks is the mac_url_create equivalent (see the ActorLinks type).
	// nil degrades to the escaped actor name text. Not part of the JSON
	// contract.
	ActorLinks ActorLinks `json:"-"`

	// LangKnown reports whether the i18n key (vod_title, vod_title_lang) is
	// known (v11 mac_i18n_key). nil = never; data-lang is only emitted for
	// known keys. Not part of the JSON contract.
	LangKnown func(title, lang string) bool `json:"-"`

	// Card renders one related-vod card via the shared vod_card partial. nil =
	// render empty card slots. Not part of the JSON contract.
	Card Card `json:"-"`
}

// DefaultConfig returns the kit defaults: the component.json props, a bare
// (zero-id) context, no vods, and the default path / role-index URL.
func DefaultConfig() Config {
	return Config{
		Props:        DefaultProps(),
		Context:      Context{},
		Vods:         nil,
		Path:         DefaultPath,
		RoleIndexURL: DefaultRoleIndexURL,
	}
}

// view is the fully-resolved template data model.
type view struct {
	Path         string
	RoleIndexURL string

	Title     string // role_name
	DataLabel string // == role_name (the broken-cover CSS label)
	Cover     string // mac_url_img(role_pic)

	HasActor   bool
	ActorHTML  template.HTML // mac_url_create(role_actor, 'actor')
	HasRemarks bool
	Remarks    string

	ShowIntro bool
	Content   template.HTML // role_content (raw)

	HasVods  bool
	VodTitle string
	DataLang string
	Cards    []template.HTML
}

// Render executes the role_detail template into w for cfg. It mirrors the v11
// template: a zero RoleID writes nothing; props are defaulted via
// NormalizeProps; the cover, actor links and title data-lang resolve through
// their resolvers (nil degrades); the intro panel appears only when show_intro
// is on and role_content trims non-empty; the related-vod panel appears only
// when the list is non-empty. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	cfg = normalizeConfig(cfg)
	if cfg.Context.RoleID == 0 {
		// template.twig `{% if obj.role_id|default(0) %}` — no output.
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
	if cfg.RoleIndexURL == "" {
		cfg.RoleIndexURL = DefaultRoleIndexURL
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

// buildView resolves the whole render model.
func buildView(cfg Config) view {
	p := cfg.Props
	ctx := cfg.Context

	v := view{
		Path:         cfg.Path,
		RoleIndexURL: cfg.RoleIndexURL,
		Title:        ctx.RoleName,
		DataLabel:    ctx.RoleName,
		Cover:        resolveImage(ctx.RolePic, cfg.ImgURL),
	}

	if ctx.RoleActor != "" {
		v.HasActor = true
		v.ActorHTML = renderActorLinks(cfg.ActorLinks, ctx.RoleActor)
	}
	if ctx.RoleRemarks != "" {
		v.HasRemarks = true
		v.Remarks = ctx.RoleRemarks
	}

	if p.ShowIntro && strings.TrimSpace(ctx.RoleContent) != "" {
		v.ShowIntro = true
		v.Content = template.HTML(ctx.RoleContent) // v11 `{{ obj.role_content|raw }}`
	}

	if len(cfg.Vods) > 0 {
		v.HasVods = true
		v.VodTitle = p.VodTitle
		if p.VodTitleLang != "" && langKnown(cfg.LangKnown, p.VodTitle, p.VodTitleLang) {
			v.DataLang = p.VodTitleLang
		}
		v.Cards = make([]template.HTML, 0, len(cfg.Vods))
		for _, it := range cfg.Vods {
			v.Cards = append(v.Cards, renderCard(cfg.Card, it))
		}
	}

	return v
}

// renderActorLinks invokes the mac_url_create resolver; nil (or an error)
// degrades to the escaped actor name text.
func renderActorLinks(links ActorLinks, actor string) template.HTML {
	if links == nil {
		return template.HTML(template.HTMLEscapeString(actor))
	}
	var buf bytes.Buffer
	if err := links(&buf, actor); err != nil {
		return template.HTML(template.HTMLEscapeString(actor))
	}
	return template.HTML(buf.String())
}

// renderCard invokes the shared vod_card renderer; nil (or an error) renders an
// empty card slot.
func renderCard(card Card, item Item) template.HTML {
	if card == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := card(&buf, item); err != nil {
		return ""
	}
	return template.HTML(buf.String())
}

func langKnown(known func(title, lang string) bool, title, lang string) bool {
	return known != nil && known(title, lang)
}
