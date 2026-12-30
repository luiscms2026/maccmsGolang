package pagebuilder

import (
	"io"

	friendlinks "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-friend_links-template-twig"
)

// This file is the pagebuilder runtime entry for the friend_links component
// (PB11). friend_links is a designer palette block (palette: true) that is not
// placed by any default seed — the designer drops it into a region (typically
// footer/sidebar). Its template renders the 友情链接 section from the
// already-fetched link feed. The only designer prop (num) bounds the mac_link
// fetch and has no render-time effect, so this entry bridges the JSON-shaped
// block to the typed friendlinks component and passes the resolved feed + image
// resolver as runtime values.

// FriendLinksRuntime carries the already-fetched friend-link feed (the v11
// mac_link list) and the image resolver (mac_url_img) — both produced by the
// catalog/SSR bridge (out of scope of this slice).
type FriendLinksRuntime struct {
	// Links is the resolved link feed, already filtered/limited by the bridge.
	Links []friendlinks.Link
	// Image resolves a bare logo path to a full URL; nil returns the path
	// unchanged.
	Image friendlinks.ImageResolver
}

// FriendLinksProps extracts the friend_links designer prop (num) from a
// JSON-shaped block and applies the template's default chain (num < 1 -> 50,
// no upper clamp). num only bounds the mac_link fetch; it is validated by the
// pagebuilder sanitizer (kitdata.go num min 1 max 100) and coerced here to the
// template's render default.
func FriendLinksProps(block map[string]any) friendlinks.Props {
	props, _ := block["props"].(map[string]any)
	return friendLinksPropsFromMap(props)
}

func friendLinksPropsFromMap(props map[string]any) friendlinks.Props {
	var p friendlinks.Props
	if props == nil {
		return p.Normalize()
	}
	if v, ok := props["num"]; ok {
		p.Num = phpIntCast(v)
	}
	return p.Normalize()
}

// RenderFriendLinks renders one friend_links block (JSON-shaped) into w using
// the friendlinks component. The block is consulted only for the num prop
// (the fetch bound, no render-time effect); rt supplies the resolved link feed
// and image resolver. It performs no I/O beyond writing to w.
func RenderFriendLinks(w io.Writer, block map[string]any, rt FriendLinksRuntime) error {
	_ = FriendLinksProps(block) // num: fetch bound only (see FriendLinksProps)
	return friendlinks.Render(w, rt.Links, rt.Image)
}

// FindFriendLinksBlock returns the first friend_links block in a page tree
// across all six regions (it is a palette block with no fixed region). It
// returns nil when the page carries no friend_links block.
func FindFriendLinksBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "friend_links" {
				return b
			}
		}
	}
	return nil
}

// RenderFriendLinksPage renders the friend_links block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// friend_links block; false means nothing was written (and err is nil), which
// is a valid outcome for pages without a friend-links section, not an error.
func RenderFriendLinksPage(w io.Writer, page map[string]any, rt FriendLinksRuntime) (bool, error) {
	block := FindFriendLinksBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderFriendLinks(w, block, rt)
}
