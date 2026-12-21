package pagebuilder

import (
	"fmt"
	"io"

	channelactorinline "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-channel_strip-icons-channel-actor-inline-twig"
	channelartinline "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-channel_strip-icons-channel-art-inline-twig"
	channelgbookinline "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-channel_strip-icons-channel-gbook-inline-twig"
	channelhotinline "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-channel_strip-icons-channel-hot-inline-twig"
	channelliveinline "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-channel_strip-icons-channel-live-inline-twig"
	channelmangainline "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-channel_strip-icons-channel-manga-inline-twig"
	channelmapinline "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-channel_strip-icons-channel-map-inline-twig"
	channelrankinline "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-channel_strip-icons-channel-rank-inline-twig"
	channelroleinline "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-channel_strip-icons-channel-role-inline-twig"
	channeltopicinline "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-channel_strip-icons-channel-topic-inline-twig"
	chevrondowninline "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-chrome-channel_strip-icons-chevron-down-inline-twig"
)

// This file wires the eleven channel_strip icon slices (the
// page-builder-kit-components-chrome-channel_strip-icons-*-inline-twig
// packages) into the pagebuilder runtime entry as a single ordered catalog.
// The channelstrip template references nine of them (five desktop img icons
// hot/rank/manga/art/topic and four inline fragments live/gbook/map/chevron-down);
// channel-actor and channel-role complete the v11 channel_strip icon family
// (11 groups) and are reachable through the shared component_icon.twig catalog
// for other components. Each slice renders the byte-faithful .inline.twig
// body; this catalog makes "all icons" reachable and testable as one complete
// feature without adding a package per SVG.

// ChannelStripIcon is one wired channel_strip icon: its identity metadata plus
// the inline-fragment renderer.
type ChannelStripIcon struct {
	Name      string
	Component string
	Category  string
	Mode      string
	Path      string
	Render    func(io.Writer) error
}

// ChannelStripIcons returns the eleven channel_strip icons in the template's
// fixed order (desktop img icons, then the more/panel inline icons, then the
// chevron-down toggle, then the actor/role family icons), each wired to its Go
// component slice.
func ChannelStripIcons() []ChannelStripIcon {
	return []ChannelStripIcon{
		wireIcon(channelhotinline.IconName, channelhotinline.ParentComponent, channelhotinline.Category, channelhotinline.Mode, channelhotinline.IconPath, channelhotinline.Render),
		wireIcon(channelrankinline.IconName, channelrankinline.ParentComponent, channelrankinline.Category, channelrankinline.Mode, channelrankinline.IconPath, channelrankinline.Render),
		wireIcon(channelmangainline.IconName, channelmangainline.ParentComponent, channelmangainline.Category, channelmangainline.Mode, channelmangainline.IconPath, channelmangainline.Render),
		wireIcon(channelartinline.IconName, channelartinline.ParentComponent, channelartinline.Category, channelartinline.Mode, channelartinline.IconPath, channelartinline.Render),
		wireIcon(channeltopicinline.IconName, channeltopicinline.ParentComponent, channeltopicinline.Category, channeltopicinline.Mode, channeltopicinline.IconPath, channeltopicinline.Render),
		wireIcon(channelliveinline.IconName, channelliveinline.ParentComponent, channelliveinline.Category, channelliveinline.Mode, channelliveinline.IconPath, channelliveinline.Render),
		wireIcon(channelgbookinline.IconName, channelgbookinline.ParentComponent, channelgbookinline.Category, channelgbookinline.Mode, channelgbookinline.IconPath, channelgbookinline.Render),
		wireIcon(channelmapinline.IconName, channelmapinline.ParentComponent, channelmapinline.Category, channelmapinline.Mode, channelmapinline.IconPath, channelmapinline.Render),
		wireIcon(chevrondowninline.IconName, chevrondowninline.ParentComponent, chevrondowninline.Category, chevrondowninline.Mode, chevrondowninline.IconPath, chevrondowninline.Render),
		wireIcon(channelactorinline.IconName, channelactorinline.ParentComponent, channelactorinline.Category, channelactorinline.Mode, channelactorinline.IconPath, channelactorinline.Render),
		wireIcon(channelroleinline.IconName, channelroleinline.ParentComponent, channelroleinline.Category, channelroleinline.Mode, channelroleinline.IconPath, channelroleinline.Render),
	}
}

// wireIcon assembles one catalog entry from a slice's exported identity
// constants and its Render func.
func wireIcon(name, component, category, mode, path string, render func(io.Writer) error) ChannelStripIcon {
	return ChannelStripIcon{Name: name, Component: component, Category: category, Mode: mode, Path: path, Render: render}
}

// RenderChannelStripIcon renders the inline fragment of one channel_strip icon
// by name. It returns an error for an unknown name.
func RenderChannelStripIcon(w io.Writer, name string) error {
	for _, ic := range ChannelStripIcons() {
		if ic.Name == name {
			return ic.Render(w)
		}
	}
	return fmt.Errorf("pagebuilder: unknown channel_strip icon %q", name)
}
