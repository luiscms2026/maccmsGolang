// Package gbookform is the Go rendering component for the v11
// page-builder-kit gbook_form list block (PB47). gbook_form is the guestbook
// compose form: an avatar (user portrait / letter / guest), the 我要留言 title,
// an optional hint, and a POST form (csrf token, gbook_content textarea,
// optional captcha, submit). The runtime user/guestbook/csrf state and the
// mac_url_img / mac_url / mac_verify_on helpers are injected through Context
// and Resolvers; nil seams degrade to safe empty values rather than fabricating
// data. See doc.go for scope and W07 gaps.
package gbookform

// Component identity, mirroring v11 component.json.
const (
	ComponentID = "gbook_form"
	LabelKey    = "admin/themedesign/pb_block_gbook_form"
	Category    = "list"
	Kind        = "form"
	CSSAsset    = "style.css"
	JSAsset     = "script.js"
)

// DefaultHint is the component.json props.show_hint default.
const DefaultHint = true

// PageTypes are the component.json context.pageTypes.
var PageTypes = []string{"gbook"}

// Requires are the component.json context.requires (empty).
var Requires = []string{}

// Props is the typed component.json "props" schema for gbook_form. ShowHint is
// a pointer so an explicit false is distinguished from "unset": the v11
// template uses `p.show_hint is not defined ? true : p.show_hint`, so a
// designer can turn the hint off while the absent key falls back to true.
type Props struct {
	// ShowHint toggles the hint paragraph; nil means unset (default true).
	ShowHint *bool `json:"show_hint,omitempty"`
	// UID is props._uid, the per-instance id suffix for input/textarea ids.
	UID string `json:"_uid,omitempty"`
}

// BoolPtr returns a pointer to v, for building explicit-false props.
func BoolPtr(v bool) *bool { return &v }

// DefaultProps returns the component.json defaults (show_hint true, _uid "0").
func DefaultProps() Props {
	return Props{ShowHint: BoolPtr(DefaultHint), UID: "0"}
}

// Normalize applies the render-time default: an empty _uid falls back to "0".
// ShowHint is left as-is (nil means "not defined" → true at render time).
func (p Props) Normalize() Props {
	if p.UID == "" {
		p.UID = "0"
	}
	return p
}

// Validate performs a strict schema check. show_hint is boolean and _uid is a
// free string, so any Props is valid.
func (Props) Validate() error { return nil }

// PropSchema is one component.json props entry.
type PropSchema struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
	Trait   string `json:"trait,omitempty"`
}

// Schema returns the props schema as data, mirroring component.json props.
func Schema() map[string]PropSchema {
	return map[string]PropSchema{
		"show_hint": {Type: "boolean", Default: DefaultHint, Trait: "show_hint"},
	}
}

// ContextSchema mirrors component.json context.
type ContextSchema struct {
	PageTypes []string `json:"pageTypes"`
	Requires  []string `json:"requires"`
}

// Meta mirrors the component.json-equivalent definition.
type Meta struct {
	ID            string                `json:"id"`
	LabelKey      string                `json:"label_key"`
	Category      string                `json:"category"`
	Kind          string                `json:"kind"`
	Palette       bool                  `json:"palette"`
	PaletteInject bool                  `json:"palette_inject"`
	PeerStyles    []string              `json:"peer_styles"`
	Assets        map[string]string     `json:"assets"`
	Props         map[string]PropSchema `json:"props"`
	Context       ContextSchema         `json:"context"`
}

// Component returns the full component.json-equivalent metadata.
func Component() Meta {
	return Meta{
		ID:            ComponentID,
		LabelKey:      LabelKey,
		Category:      Category,
		Kind:          Kind,
		Palette:       false,
		PaletteInject: true,
		PeerStyles:    []string{},
		Assets:        map[string]string{"css": CSSAsset, "js": JSAsset},
		Props:         Schema(),
		Context: ContextSchema{
			PageTypes: append([]string{}, PageTypes...),
			Requires:  append([]string{}, Requires...),
		},
	}
}

// User mirrors the current user fields the avatar reads.
type User struct {
	UserID       int    `json:"user_id"`
	UserPortrait string `json:"user_portrait"`
	UserName     string `json:"user_name"`
}

// Context mirrors the runtime globals the template reads (gbook.login,
// user.*, csrf_token).
type Context struct {
	// LoginRequired is gbook.login (data-gbook-login="1" when truthy).
	LoginRequired bool `json:"login"`
	// User is the current user (avatar).
	User User `json:"user"`
	// CSRF is csrf_token for the hidden __token__ input.
	CSRF string `json:"csrf_token"`
}

// Resolvers carry the shared-helpers the template delegates to.
type Resolvers struct {
	// ImgURL mirrors mac_url_img(portrait). nil passes the raw value through.
	ImgURL func(portrait string) string
	// ActionURL mirrors mac_url('gbook/index') (the form action). nil yields "".
	ActionURL func() string
	// VerifyOn mirrors mac_verify_on('gbook') (captcha row). nil means off.
	VerifyOn func() bool
}

// Config is the full render input for gbook_form.
type Config struct {
	Props     Props      `json:"props"`
	Context   Context    `json:"context"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults (show_hint true, bare context, nil
// resolvers).
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}
