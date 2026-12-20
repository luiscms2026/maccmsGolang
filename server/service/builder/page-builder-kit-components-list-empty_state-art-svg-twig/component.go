package artsvg

// Fragment identity, mirroring the v11 file path and the empty_state
// component.json that owns this illustration fragment: the fragment is the
// "svg" variant of the empty_state illustration (props.illustration enum
// {"svg","image"}, default "svg"), selected when the empty_state template.twig
// renders `{% if illustration == 'svg' %}`.
const (
	// ArtName is the fragment name (the basename "art" of art.svg.twig).
	ArtName = "art"
	// ParentComponent is the component id that owns this fragment
	// (component.json "id" of the empty_state component).
	ParentComponent = "empty_state"
	// Category is the owning component's category (component.json category).
	Category = "list"
	// Variant is the illustration variant this fragment implements ("svg":
	// the inline themeable SVG, as opposed to "image" which uses an <img>).
	Variant = "svg"
	// ArtPath is the v11 source path of this fragment.
	ArtPath = "page-builder-kit/components/list/empty_state/art.svg.twig"
)

// Meta is the illustration-fragment definition: the component/name/variant
// selectors that pick this fragment (the empty_state "svg" illustration).
type Meta struct {
	// Name is the fragment name (ArtName).
	Name string `json:"name"`
	// Component is the owning component id (ParentComponent).
	Component string `json:"component"`
	// Category is the owning component category.
	Category string `json:"category"`
	// Variant is the illustration variant ("svg").
	Variant string `json:"variant"`
	// Path is the v11 source path.
	Path string `json:"path"`
}

// Component returns the fragment metadata.
func Component() Meta {
	return Meta{
		Name:      ArtName,
		Component: ParentComponent,
		Category:  Category,
		Variant:   Variant,
		Path:      ArtPath,
	}
}

// Schema returns the fragment's props schema. It is empty by construction:
// unlike a designer block, an illustration fragment has no component.json and
// no designer-configurable props — the SVG body is fixed and its themeability
// is purely CSS (var(--c-accent) + color-mix). The props that select this
// fragment (illustration/show_art/image) belong to the empty_state
// template.twig component, not to this fragment.
func Schema() map[string]any {
	return map[string]any{}
}
