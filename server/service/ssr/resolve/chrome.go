package resolve

import (
	"bytes"
	"context"
	"strconv"

	channelstrip "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-channel_strip-template-twig"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/pagebuilder"
)

// ChannelNavRenderer renders the site chrome channel nav (the channel_strip
// component) HTML for a matched route. It is the dependency boundary between
// the resolve service and the page-builder chrome: a nil renderer means "no
// channel nav" (the page renders without it, which is the F00 no-wiring state).
// The HTML is produced by the channelstrip package's html/template renderer, so
// it is already contextually escaped and safe to carry as the page's
// `channel_nav` field.
type ChannelNavRenderer interface {
	RenderChannelNav(ctx context.Context, site *Site, r Route) (string, error)
}

// PageTreeResolver resolves the published page tree for a page-builder route
// (the route key "index/index", "vod/show", ...). It returns nil when the
// route has no published page tree (so no channel nav is rendered). It is the
// boundary to the theme-design storage (the published pages map, D16a object
// storage); the HomePageTree fallback below covers the no-storage state with
// the embedded preset homepage seed.
type PageTreeResolver interface {
	PageTree(ctx context.Context, route string) map[string]any
}

// HomePageTree is the fallback PageTreeResolver for the no-storage state: it
// returns the embedded preset homepage seed for index/index and nil for every
// other route. The production D16a-backed resolver replaces it with the real
// published pages map (which also carries the list/detail page trees).
type HomePageTree struct{}

// PageTree implements PageTreeResolver.
func (HomePageTree) PageTree(_ context.Context, route string) map[string]any {
	if route != "index/index" {
		return nil
	}
	seed, ok := pagebuilder.HomepageSeed(pagebuilder.DefaultPresetID)
	if !ok {
		return nil
	}
	return seed
}

// DefaultChannelNavRenderer renders the channel nav for a route from the
// published page tree (via the runtime registry), the resolved theme design
// (navbar.type_ids, channel_chip_limit) and the injected category resolver.
// Published reads the D16a object store; Pages is the no-storage fallback
// (HomePageTree). A route without a channel_strip block renders no nav.
type DefaultChannelNavRenderer struct {
	Categories  pagebuilder.CategoryResolver
	ThemeDesign channelstrip.ThemeDesign
	Pages       PageTreeResolver
	Published   *PublishedChromeReader
}

// RenderChannelNav implements ChannelNavRenderer.
func (r DefaultChannelNavRenderer) RenderChannelNav(ctx context.Context, site *Site, route Route) (string, error) {
	page, themeDesign, err := r.resolveChrome(ctx, site, route)
	if err != nil {
		return "", err
	}
	block := pagebuilder.FindChannelStripBlock(page)
	if block == nil {
		return "", nil
	}
	rt, err := pagebuilder.ResolveChannelStripRuntime(ctx, block, themeDesign, routeContext(route), r.Categories)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := pagebuilder.RenderBlock(&buf, block, rt); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// resolveChrome resolves the page tree + theme design for a route: the
// published config (when the object store and the active theme are available)
// wins; otherwise it falls back to the no-storage page tree and the injected
// theme design. A real storage / JSON error is surfaced (never silently
// swallowed) so the resolve service maps it to a controlled 502 instead of
// long-term stale preset output.
func (r DefaultChannelNavRenderer) resolveChrome(ctx context.Context, site *Site, route Route) (map[string]any, channelstrip.ThemeDesign, error) {
	key := pageBuilderRoute(route)
	if r.Published != nil && site != nil && site.Template != "" {
		chrome, err := r.Published.Resolve(ctx, site.Template, key)
		if err != nil {
			return nil, channelstrip.ThemeDesign{}, err
		}
		if chrome.PageTree != nil {
			return chrome.PageTree, chrome.ThemeDesign, nil
		}
	}
	var page map[string]any
	if r.Pages != nil {
		page = r.Pages.PageTree(ctx, key)
	}
	return page, r.ThemeDesign, nil
}

// pageBuilderRoute maps a resolve Route to its page-builder route key. The
// home route maps to index/index; the /type/{id} category-list route maps to
// vod/type (v11 TYPE_LIST_PB_ROUTES renders vod/type, vod/show, art/type, ...
// through type/index, and their channel_strip is identical); a content route
// maps to its registered list route ({kind}/{id} for show/type/...) or falls
// back to the detail page ({kind}/detail) for a numeric id.
func pageBuilderRoute(r Route) string {
	if r.Kind == RouteHome {
		return "index/index"
	}
	if r.Kind == "type" {
		return "vod/type"
	}
	if candidate := r.Kind + "/" + r.ID; pagebuilder.IsRegistered(candidate) {
		return candidate
	}
	return r.Kind + "/detail"
}

// routeContext derives the maccms/obj context the channel_strip highlights use
// from a matched route. mid reflects the module of the route kind (vod/type/
// play/down -> 1, art -> 2, manga -> 12, topic -> 3, actor -> 8, role -> 9,
// website -> 11); a type route also carries param.id so the matching chip is
// highlighted. aid/type_id (per-content highlights) are not derivable from the
// minimal router and stay 0.
func routeContext(r Route) channelstrip.Context {
	ctx := channelstrip.Context{Path: "/"}
	switch r.Kind {
	case "art":
		ctx.Mid = 2
	case "manga":
		ctx.Mid = 12
	case "topic":
		ctx.Mid = 3
	case "actor":
		ctx.Mid = 8
	case "role":
		ctx.Mid = 9
	case "website":
		ctx.Mid = 11
	case "type":
		ctx.Mid = 1
		if id, err := strconv.Atoi(r.ID); err == nil {
			ctx.ParamID = id
		}
	default: // vod, play, down, live, plot, home
		ctx.Mid = 1
	}
	return ctx
}
