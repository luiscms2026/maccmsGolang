package mediarelatedpanel

// Subject is the current page object the panel relates against — the entity
// being viewed on the detail/play page. The v11 template reads obj.type_id,
// obj.vod_id / obj.vod_rel_vod, obj.art_id / obj.art_rel_art and
// obj.manga_id / obj.manga_rel_manga.
type Subject struct {
	// TypeID is the resolved current category id (v11
	// `type.id|default(obj.type_id|default(0))` — the SSR layer resolves the
	// page type object vs the entity's own category).
	TypeID int
	// VodID / VodRelVod are the current vod entity id and its related-vod key.
	VodID     int
	VodRelVod string
	// ArtID / ArtRelArt are the current art entity id and its related-art key.
	ArtID     int
	ArtRelArt string
	// MangaID / MangaRelManga are the current manga entity id and its
	// related-manga key.
	MangaID       int
	MangaRelManga string
}

// FeedArgs is the resolved feed query for the bound entity, mirroring the v11
// mac_vod / mac_art / mac_manga args the template builds.
type FeedArgs struct {
	// Bind is the entity: vod|art|manga.
	Bind string
	// Num is the item count.
	Num int
	// Order is the sort direction (always "desc" for this component).
	Order string
	// By is the sort key: hits|time|score.
	By string
	// Type is the category filter; 0 = unset.
	Type int
	// Rel is the relation key filter; "" = unset.
	Rel string
	// Not is the excluded id (the subject itself); 0 = unset.
	Not int
}

// Query builds the feed args from the normalized props and the current subject,
// reproducing the v11 template's branch chain: context=="play" filters by the
// subject's category and excludes the subject id; otherwise relation==true
// prefers the subject's rel key, then its category, then the prop's category
// filter (pb_list_type_id).
func (p Props) Query(s Subject) FeedArgs {
	p = p.Normalize()
	args := FeedArgs{
		Bind:  p.Bind,
		Num:   p.Num,
		Order: "desc",
		By:    p.By,
	}
	id := p.subjectID(s)
	rel := p.relKey(s)
	switch {
	case p.Context == ContextPlay:
		args.Type = s.TypeID
		args.Not = id
	case p.Relation && rel != "":
		args.Rel = rel
		args.Not = id
	case p.Relation && s.TypeID != 0:
		args.Type = s.TypeID
		args.Not = id
	default:
		args.Type = p.typeID(s.TypeID)
	}
	return args
}

// subjectID returns the subject entity id for the bound entity (v11
// obj.vod_id / obj.art_id / obj.manga_id).
func (p Props) subjectID(s Subject) int {
	switch p.Bind {
	case BindArt:
		return s.ArtID
	case BindManga:
		return s.MangaID
	default:
		return s.VodID
	}
}

// relKey returns the subject relation key for the bound entity (v11
// obj.vod_rel_vod / obj.art_rel_art / obj.manga_rel_manga).
func (p Props) relKey(s Subject) string {
	switch p.Bind {
	case BindArt:
		return s.ArtRelArt
	case BindManga:
		return s.MangaRelManga
	default:
		return s.VodRelVod
	}
}
