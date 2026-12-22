package contentfeed

import "io"

// Context mirrors the runtime globals the template reads: the current category
// id (v11 `type.id|default(obj.type_id|default(0))`), used as the "current"
// fallback for the type-id resolution.
type Context struct {
	// CurTypeID is the current category id (obj.type_id / type.id).
	CurTypeID int `json:"cur_type_id,omitempty"`
}

// Cover is one mac_type_cover result (the subset the template reads: w/h/orient
// for the data-type-cover attribute).
type Cover struct {
	W      int    `json:"w"`
	H      int    `json:"h"`
	Orient string `json:"orient"` // "h" (w > h) or "v" (w <= h)
}

// ChildKind is the delegated list component key (the v11 include target).
type ChildKind string

const (
	KindVod     ChildKind = "vod_list"
	KindManga   ChildKind = "manga_list"
	KindArt     ChildKind = "art_list"
	KindTopic   ChildKind = "topic_list"
	KindLive    ChildKind = "live_list"
	KindWebsite ChildKind = "website_list"
	KindActor   ChildKind = "actor_list"
	KindRole    ChildKind = "role_list"
	KindGbook   ChildKind = "gbook_list"
)

// ChildForBind maps a bind value to the delegated list component kind (the v11
// `{% include "<bind>_list/template.twig" %}` branch).
func ChildForBind(bind string) ChildKind {
	switch bind {
	case BindManga:
		return KindManga
	case BindArt:
		return KindArt
	case BindTopic:
		return KindTopic
	case BindLive:
		return KindLive
	case BindWebsite:
		return KindWebsite
	case BindActor:
		return KindActor
	case BindRole:
		return KindRole
	case BindGbook:
		return KindGbook
	default:
		return KindVod
	}
}

// ChildRenderer renders the bind-specific list component's body (the v11
// `{% include "<bind>_list/template.twig" with {props: p} %}` capture). It must
// write already-escaped HTML; content_feed injects the result verbatim.
type ChildRenderer func(w io.Writer, kind ChildKind, props Props) error

// Resolvers bundles the SSR/shared concerns the template delegates to. A nil
// Resolvers (or a nil field) means "shared data unavailable", in which case the
// feed body renders empty and no data-type-cover is emitted.
type Resolvers struct {
	// Child renders the delegated list body. nil = empty body.
	Child ChildRenderer
	// TypeCover resolves mac_type_cover(type_id); nil = no cover data.
	TypeCover func(typeID int) *Cover
}

// Config is the full render input for content_feed: the designer props, the
// runtime current-category context and the shared resolvers.
type Config struct {
	Props     Props      `json:"props"`
	Context   Context    `json:"context"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults: the component.json props, an empty
// context and no resolvers (the feed body renders empty).
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}
