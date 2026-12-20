package bottomnav

// Context mirrors the component.json context.requires ["maccms"]: the runtime
// maccms globals the template reads.
type Context struct {
	// Path is maccms.path (the site base path, e.g. "/" or "/subdir"), used as
	// the home item's default href.
	Path string `json:"path"`
	// UserAuthExternalURL is maccms.user_auth_external_url; when non-empty the
	// "me" item links to it (with target=_blank rel=noopener noreferrer),
	// otherwise it links to the internal user/index route.
	UserAuthExternalURL string `json:"user_auth_external_url,omitempty"`
}

// Routes are the resolved mac_url() URLs the template links to when an item
// has no explicit href. In production the SSR theme resolver supplies these;
// DefaultRoutes provides the kit defaults for previews/tests.
type Routes struct {
	VodIndex   string `json:"vod_index"`   // mac_url('vod/index')
	ArtIndex   string `json:"art_index"`   // mac_url('art/index')
	MangaIndex string `json:"manga_index"` // mac_url('manga/index')
	RankIndex  string `json:"rank_index"`  // mac_url('label/rank')
	UserIndex  string `json:"user_index"`  // mac_url('user/index')
}

// DefaultRoutes returns the kit default module URLs.
func DefaultRoutes() Routes {
	return Routes{
		VodIndex:   "/vod/index",
		ArtIndex:   "/art/index",
		MangaIndex: "/manga/index",
		RankIndex:  "/label/rank",
		UserIndex:  "/user/index",
	}
}

// ModuleLabel is one mac_module_label(mid) result, mirroring
// PageBuilderMacBridge::macModuleLabel for the two modules the template
// renames (mid 2 art, mid 12 manga).
type ModuleLabel struct {
	// Name is the module entry text (default 小说/漫画, or the renamed single
	// top-level category name).
	Name string `json:"name"`
	// Lang is the i18n key (string_art/string_manga); "" when the admin
	// renamed the module so no data-lang is attached.
	Lang string `json:"lang"`
}

// ModuleLabels holds the two module entry labels the template reads.
type ModuleLabels struct {
	Art   ModuleLabel `json:"art"`
	Manga ModuleLabel `json:"manga"`
}

// DefaultModuleLabels returns the kit defaults, mirroring macModuleLabel's
// default table for mid 2 / mid 12.
func DefaultModuleLabels() ModuleLabels {
	return ModuleLabels{
		Art:   ModuleLabel{Name: "小说", Lang: "string_art"},
		Manga: ModuleLabel{Name: "漫画", Lang: "string_manga"},
	}
}

// Config is the full render input for bottom_nav: designer props plus the
// runtime maccms context, the resolved module URLs and the module entry
// labels.
type Config struct {
	Props        Props        `json:"props"`
	Context      Context      `json:"context"`
	Routes       Routes       `json:"routes"`
	ModuleLabels ModuleLabels `json:"module_labels"`
}

// DefaultConfig returns the kit defaults: the five default items, path "/",
// default module URLs and default module labels (mirroring the v11 fixture
// fixtures/default.json context.maccms.path = "/").
func DefaultConfig() Config {
	return Config{
		Props:        DefaultProps(),
		Context:      Context{Path: "/"},
		Routes:       DefaultRoutes(),
		ModuleLabels: DefaultModuleLabels(),
	}
}
