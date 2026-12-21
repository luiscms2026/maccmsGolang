package channelactorinline

// Icon identity, mirroring the v11 icon file path and its component_icon.twig
// include arguments { component: 'channel_strip', name: 'channel-actor',
// mode: 'inline' } that select this fragment.
const (
	// IconName is the icon name (the basename "channel-actor").
	IconName = "channel-actor"
	// ParentComponent is the component that owns this icon.
	ParentComponent = "channel_strip"
	// Category is the owning component's category.
	Category = "chrome"
	// Mode is the rendering mode this fragment implements ("inline").
	Mode = "inline"
	// IconPath is the v11 source path of this icon fragment.
	IconPath = "page-builder-kit/components/chrome/channel_strip/icons/channel-actor.inline.twig"
)

// Meta is the icon definition, equivalent to the component_icon.twig
// { component, name, mode } include arguments.
type Meta struct {
	Name      string `json:"name"`
	Component string `json:"component"`
	Category  string `json:"category"`
	Mode      string `json:"mode"`
	Path      string `json:"path"`
}

// Component returns the icon metadata.
func Component() Meta {
	return Meta{Name: IconName, Component: ParentComponent, Category: Category, Mode: Mode, Path: IconPath}
}

// Schema returns the icon's props schema. It is empty by construction.
func Schema() map[string]any { return map[string]any{} }
