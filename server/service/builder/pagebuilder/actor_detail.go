package pagebuilder

import (
	"io"

	actordetail "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-actor_detail-template-twig"
)

// This file is the pagebuilder runtime entry for the actor_detail component
// (PB27). actor_detail is a detail block (palette: false) placed by the scaffold
// for actor detail pages; it reads the current actor object (obj.*) and the
// related-vod list, and delegates each vod card to the shared vod_card renderer.
// This entry bridges the JSON-shaped block ({"component":"actor_detail",
// "props":{show_intro,num,vod_title,vod_title_lang}}) to the typed actordetail
// component and passes the resolved actor + related items + resolvers as
// runtime values.

// ActorDetailRuntime carries the resolved runtime context and shared SSR
// resolvers the actor_detail template delegates to.
type ActorDetailRuntime struct {
	// Actor is the current actor detail object (obj.*); ID 0 renders nothing.
	Actor actordetail.Actor
	// HomePath is maccms.path (home breadcrumb href); empty -> "/".
	HomePath string
	// ActorIndexURL is mac_url('actor/index'); empty -> "/actor".
	ActorIndexURL string
	// Items is the related-vod list (mac_vod), already fetched/limited by SSR.
	Items []any
	// ImgURL resolves mac_url_img; nil returns the path unchanged.
	ImgURL func(string) string
	// Card renders one vod card via the shared vod_card partial; nil renders
	// empty cards.
	Card actordetail.CardRenderer
	// I18nKey resolves mac_i18n_key; nil uses the component's default.
	I18nKey func(text, key string) string
}

// ActorDetailProps extracts the actor_detail designer props (show_intro / num /
// vod_title / vod_title_lang) from a JSON-shaped block. It is the page-tree ->
// typed-props bridge; values are coerced with the sanitizer's PHP-cast
// semantics and num is validated.
func ActorDetailProps(block map[string]any) (actordetail.Props, error) {
	props, _ := block["props"].(map[string]any)
	return actorDetailPropsFromMap(props)
}

func actorDetailPropsFromMap(props map[string]any) (actordetail.Props, error) {
	var p actordetail.Props
	if props == nil {
		return p, nil
	}
	if v, ok := props["show_intro"]; ok {
		p.ShowIntro = boolPtrValue(phpBool(v))
	}
	if v, ok := props["num"]; ok {
		p.Num = phpIntCast(v)
	}
	if v, ok := props["vod_title"]; ok {
		p.VodTitle = stringOf(v)
	}
	if v, ok := props["vod_title_lang"]; ok {
		p.VodTitleLang = stringOf(v)
	}
	if err := p.Validate(); err != nil {
		return p, err
	}
	return p, nil
}

// RenderActorDetail renders one actor_detail block (JSON-shaped) into w using
// the actordetail component. Props are read from block["props"]; rt supplies
// the resolved actor, related items and resolvers. It performs no I/O beyond
// writing to w.
func RenderActorDetail(w io.Writer, block map[string]any, rt ActorDetailRuntime) error {
	props, err := ActorDetailProps(block)
	if err != nil {
		return err
	}
	return actordetail.Render(w, actordetail.Config{
		Props:         props,
		Actor:         rt.Actor,
		HomePath:      rt.HomePath,
		ActorIndexURL: rt.ActorIndexURL,
		Items:         rt.Items,
		Resolvers: &actordetail.Resolvers{
			ImgURL:  rt.ImgURL,
			Card:    rt.Card,
			I18nKey: rt.I18nKey,
		},
	})
}

// FindActorDetailBlock returns the first actor_detail block in a page tree
// across all six regions (the scaffold places it in the actor detail content).
// It returns nil when the page carries no actor_detail block.
func FindActorDetailBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "actor_detail" {
				return b
			}
		}
	}
	return nil
}

// RenderActorDetailPage renders the actor_detail block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried an
// actor_detail block; false means nothing was written (and err is nil), which
// is a valid outcome for pages without an actor detail, not an error.
func RenderActorDetailPage(w io.Writer, page map[string]any, rt ActorDetailRuntime) (bool, error) {
	block := FindActorDetailBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderActorDetail(w, block, rt)
}
