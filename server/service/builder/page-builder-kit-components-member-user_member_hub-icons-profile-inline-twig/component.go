package profileinline

// Icon identity, mirroring the v11 icon file path and its component_icon.twig
// include arguments { component: 'user_member_hub', name: 'profile',
// mode: 'inline' } that select this fragment.
const (
	// IconName is the icon name (the basename "profile").
	IconName = "profile"
	// ParentComponent is the component that owns this icon (the component_icon.twig
	// `component` argument).
	ParentComponent = "user_member_hub"
	// Category is the owning component's category (component.json category).
	Category = "member"
	// Mode is the rendering mode this fragment implements ("inline": an inline
	// SVG body using currentColor, as opposed to "img"/"current" which use the
	// .svg file via <img>/mask and are handled by the shared wrapper).
	Mode = "inline"
	// IconPath is the v11 source path of this icon fragment.
	IconPath = "page-builder-kit/components/member/user_member_hub/icons/profile.inline.twig"
)

// Meta is the icon definition, equivalent to the component_icon.twig
// { component, name, mode } include arguments that select this fragment.
type Meta struct {
	// Name is the icon name (IconName).
	Name string `json:"name"`
	// Component is the owning component id (ParentComponent).
	Component string `json:"component"`
	// Category is the owning component category.
	Category string `json:"category"`
	// Mode is the rendering mode ("inline").
	Mode string `json:"mode"`
	// Path is the v11 source path.
	Path string `json:"path"`
}

// Component returns the icon metadata.
func Component() Meta {
	return Meta{
		Name:      IconName,
		Component: ParentComponent,
		Category:  Category,
		Mode:      Mode,
		Path:      IconPath,
	}
}

// Schema returns the icon's props schema. It is empty by construction: unlike
// a designer block, an icon has no component.json and no designer-configurable
// props — the SVG body is fixed and the class/label/aria attributes are owned
// by the shared component_icon.twig wrapper, not by this fragment. (The owning
// component user_member_hub does carry a component.json, but its "props" object
// is empty in v11 — see component.json `"props": {}` — so there is nothing
// configurable to surface here either.)
func Schema() map[string]any {
	return map[string]any{}
}
