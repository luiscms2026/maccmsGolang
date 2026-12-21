package resolve

import (
	"bytes"
	"context"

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
	RenderChannelNav(ctx context.Context, r Route) (string, error)
}

// DefaultChannelNavRenderer renders the channel_strip with the default theme
// design (empty navbar, default chip limit) and the injected category resolver.
// A nil Categories means "no category data" (empty database): the first-screen
// still shows the fixed channel icons and the fixed more links; the category
// chips populate once the catalog adapter (pagebuilder.GormCategoryResolver)
// is injected.
type DefaultChannelNavRenderer struct {
	Categories pagebuilder.CategoryResolver
}

// RenderChannelNav implements ChannelNavRenderer.
func (r DefaultChannelNavRenderer) RenderChannelNav(ctx context.Context, _ Route) (string, error) {
	block := map[string]any{"component": "channel_strip"}
	rt, err := pagebuilder.ResolveChannelStripRuntime(ctx, block, channelstrip.ThemeDesign{}, channelstrip.Context{Path: "/"}, r.Categories)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := pagebuilder.RenderChannelStrip(&buf, block, rt); err != nil {
		return "", err
	}
	return buf.String(), nil
}
