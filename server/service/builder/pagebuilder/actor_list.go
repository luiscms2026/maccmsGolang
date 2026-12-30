package pagebuilder

import (
	"io"

	actorlist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-actor_list-template-twig"
)

// This file is the pagebuilder runtime entry for the actor_list component
// (PB40). actor_list is a list block (palette: false) placed by the scaffold;
// it builds the mac_actor query and delegates the actor cards + empty-state +
// paging to the shared partials. This entry bridges the JSON-shaped block
// ({"component":"actor_list","props":{type,num,by,order,paging,pageurl,card,
// ratio}}) to the typed actorlist component and passes the resolved context +
// items + resolvers as runtime values.

// ActorListRuntime carries the resolved runtime context and SSR resolvers the
// actor_list template delegates to.
type ActorListRuntime struct {
	// Context is the current category/paging context (type_id + param filters).
	Context actorlist.Context
	// Items is the already-fetched actor list (mac_actor).
	Items []any
	// Cover resolves mac_type_cover(type_id); nil uses card/ratio props.
	Cover actorlist.CoverResolver
	// Card renders one actor card via the shared actor_card partial.
	Card actorlist.CardRenderer
	// Empty renders the shared empty_state partial.
	Empty actorlist.EmptyRenderer
	// Paging renders the shared paging partial.
	Paging actorlist.PagingRenderer
}

// ActorListProps extracts the actor_list designer props from a JSON-shaped
// block. It is the page-tree -> typed-props bridge; values are coerced with the
// sanitizer's PHP-cast semantics and the type prop is kept raw (int/float64/
// "current"). The enum/num fields are left verbatim: the component's render
// applies Normalize.
func ActorListProps(block map[string]any) actorlist.Props {
	props, _ := block["props"].(map[string]any)
	return actorListPropsFromMap(props)
}

func actorListPropsFromMap(props map[string]any) actorlist.Props {
	var p actorlist.Props
	if props == nil {
		return p
	}
	if v, ok := props["type"]; ok {
		p.Type = v // raw: int / float64 / "current"
	}
	if v, ok := props["num"]; ok {
		p.Num = phpIntCast(v)
	}
	if v, ok := props["by"]; ok {
		p.By = stringOf(v)
	}
	if v, ok := props["order"]; ok {
		p.Order = stringOf(v)
	}
	if v, ok := props["paging"]; ok {
		p.Paging = phpBool(v)
	}
	if v, ok := props["pageurl"]; ok {
		p.PageURL = stringOf(v)
	}
	if v, ok := props["card"]; ok {
		p.Card = stringOf(v)
	}
	if v, ok := props["ratio"]; ok {
		p.Ratio = stringOf(v)
	}
	return p
}

// RenderActorList renders one actor_list block (JSON-shaped) into w using the
// actorlist component. Props are read from block["props"]; rt supplies the
// resolved context, items and resolvers. It performs no I/O beyond writing to w.
func RenderActorList(w io.Writer, block map[string]any, rt ActorListRuntime) error {
	return actorlist.Render(w, actorlist.Config{
		Props:   ActorListProps(block),
		Context: rt.Context,
		Items:   rt.Items,
		Resolvers: &actorlist.Resolvers{
			Cover:  rt.Cover,
			Card:   rt.Card,
			Empty:  rt.Empty,
			Paging: rt.Paging,
		},
	})
}

// FindActorListBlock returns the first actor_list block in a page tree across
// all six regions (the scaffold places it in the actor list content). It
// returns nil when the page carries no actor_list block.
func FindActorListBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "actor_list" {
				return b
			}
		}
	}
	return nil
}

// RenderActorListPage renders the actor_list block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried an
// actor_list block; false means nothing was written (and err is nil), which is
// a valid outcome for pages without an actor list, not an error.
func RenderActorListPage(w io.Writer, page map[string]any, rt ActorListRuntime) (bool, error) {
	block := FindActorListBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderActorList(w, block, rt)
}
