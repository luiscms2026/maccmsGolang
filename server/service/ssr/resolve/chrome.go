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
// design (empty navbar, default chip limit) and no category data, so the
// first-screen still shows the fixed channel icons and the fixed more links
// (最近更新/排行榜/漫画/小说/专题 and 留言/地图). The category chips populate
// once the catalog domain wires the mac_type / mac_top_types adapter behind
// pagebuilder.ResolveChannelStripRuntime's CategoryResolver boundary.
type DefaultChannelNavRenderer struct{}

// RenderChannelNav implements ChannelNavRenderer.
func (DefaultChannelNavRenderer) RenderChannelNav(ctx context.Context, _ Route) (string, error) {
	block := map[string]any{"component": "channel_strip"}
	rt, err := pagebuilder.ResolveChannelStripRuntime(ctx, block, channelstrip.ThemeDesign{}, channelstrip.Context{Path: "/"}, nil)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := pagebuilder.RenderChannelStrip(&buf, block, rt); err != nil {
		return "", err
	}
	return buf.String(), nil
}
