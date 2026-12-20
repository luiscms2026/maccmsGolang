package actorlist

// Context is the current page context the template reads for the category and
// paging filters: the current category id (v11
// `type.id|default(obj.type_id|default(0))`, resolved by the SSR layer) and the
// request filters param.area / param.letter / param.wd.
type Context struct {
	// TypeID is the resolved current category id (the `_cur_tid` the template
	// feeds to pb_list_type_id).
	TypeID int
	// Area is param.area (the paging area filter, "" when absent).
	Area string
	// Letter is param.letter (the paging letter filter).
	Letter string
	// WD is param.wd (the paging keyword filter).
	WD string
}

// ActorArgs is the resolved mac_actor args the template builds (actor_args).
type ActorArgs struct {
	// Num is the item count, grid-rounded when paging is on.
	Num int
	// Type is the resolved category id (pb_list_type_id result).
	Type int
	// Order is the sort direction (desc|asc).
	Order string
	// By is the sort key (time|hits|hits_day|hits_week|hits_month|score).
	By string
	// Paging is true when the paging fields are attached.
	Paging bool
	// PageURL is the paging target route (only when Paging).
	PageURL string
	// Area / Letter / WD are the paging filters (only when Paging).
	Area   string
	Letter string
	WD     string
}

// ActorQuery builds the mac_actor args from the normalized props and the
// current context, reproducing the template's `actor_args` set-chain: num is
// grid-rounded when paging is on, type resolves via pb_list_type_id, and the
// paging-only fields (pageurl/area/letter/wd) are merged only when paging is on.
func (p Props) ActorQuery(c Context) ActorArgs {
	p = p.Normalize()
	num := p.Num
	if p.Paging {
		num = gridNum(num)
	}
	args := ActorArgs{
		Num:   num,
		Type:  p.typeID(c.TypeID),
		Order: p.Order,
		By:    p.By,
	}
	if p.Paging {
		args.Paging = true
		args.PageURL = p.PageURL
		args.Area = c.Area
		args.Letter = c.Letter
		args.WD = c.WD
	}
	return args
}

// gridNum rounds num up to a multiple of 60 with a floor of 60, mirroring the
// template's `_grid_num < 60 ? 60 : (((_grid_num + 59) // 60) * 60)` — the
// 2/3/4/5-column LCM so a paged grid's last row has no gap.
func gridNum(num int) int {
	if num < 60 {
		return 60
	}
	return ((num + 59) / 60) * 60
}
