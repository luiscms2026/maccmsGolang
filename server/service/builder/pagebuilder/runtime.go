package pagebuilder

import (
	"context"

	channelstrip "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-channel_strip-template-twig"
)

// CategoryResolver is the dependency boundary for the two category reads a
// channel_strip render performs at request time (v11 mac_type / mac_top_types).
// The catalog domain wires a GORM adapter over the `type` table; tests inject
// synthetic rows. Each returned TypeRow must carry its resolved URL
// (v11 mac_url_type(t)), so this resolver stays free of URL-rule concerns.
type CategoryResolver interface {
	// TypesByIDs resolves mac_type({ids, num:0}).list: the type rows for the
	// requested ids, preserving the requested id order. v11 macType for explicit
	// ids is cross-module (issue #1612), so the mid argument is accepted but the
	// resolver ignores it as a filter.
	TypesByIDs(ctx context.Context, ids []int, mid int) ([]channelstrip.TypeRow, error)
	// TopTypes resolves mac_top_types(mid, limit): the top-level (pid=0) type
	// rows of mid, limited to the newest `limit` rows.
	TopTypes(ctx context.Context, mid int, limit int) ([]channelstrip.TypeRow, error)
}

// ResolveChannelStripRuntime resolves the runtime context a channel_strip
// block needs beyond its designer props: the selected type rows (props.type_ids
// when set, else the theme-design navbar.type_ids fallback), the top-level
// fallback rows (mac_top_types), and the static routes/labels. It is the
// production counterpart of the raw ChannelStripRuntime literal used in tests:
// the SSR/theme-design bridge calls it with the resolved theme design and
// request context, then passes the result to RenderChannelStrip /
// RenderChannelRegion. A nil CategoryResolver means "no category data" (empty
// database): the runtime is still assembled with empty Types/TopTypes, so the
// component renders the nav without chips rather than erroring.
func ResolveChannelStripRuntime(ctx context.Context, block map[string]any, themeDesign channelstrip.ThemeDesign, context channelstrip.Context, categories CategoryResolver) (ChannelStripRuntime, error) {
	props, err := ChannelStripProps(block)
	if err != nil {
		return ChannelStripRuntime{}, err
	}

	ids := props.TypeIDs
	if len(ids) == 0 {
		ids = themeDesign.NavbarTypeIDs
	}

	var types []channelstrip.TypeRow
	if len(ids) > 0 && categories != nil {
		// v11 mac_type for explicit ids is cross-module (issue #1612): the mid
		// argument is accepted for API stability but the resolver ignores it.
		types, err = categories.TypesByIDs(ctx, ids, 1)
		if err != nil {
			return ChannelStripRuntime{}, err
		}
	}

	var topTypes []channelstrip.TypeRow
	if categories != nil {
		topTypes, err = categories.TopTypes(ctx, 1, channelChipLimit(props.ChipLimit, themeDesign.ChannelChipLimit))
		if err != nil {
			return ChannelStripRuntime{}, err
		}
	}

	return ChannelStripRuntime{
		Context:      context,
		ThemeDesign:  themeDesign,
		Types:        types,
		TopTypes:     topTypes,
		Routes:       channelstrip.DefaultRoutes(),
		ModuleLabels: channelstrip.DefaultModuleLabels(),
	}, nil
}

// channelChipLimit mirrors the channelstrip template's chip_limit chain
// (props.chip_limit -> theme-design channel_chip_limit -> 11), so the resolver
// requests exactly the rows the component will use for the top-level fallback.
func channelChipLimit(propChipLimit, themeChipLimit int) int {
	if propChipLimit > 0 {
		return propChipLimit
	}
	if themeChipLimit >= channelstrip.ChipLimitMin && themeChipLimit <= channelstrip.ChipLimitMax {
		return themeChipLimit
	}
	return channelstrip.ChipLimitDefault
}
