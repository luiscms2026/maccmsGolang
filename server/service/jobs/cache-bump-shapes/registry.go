package cachebumpshapes

// Domain is one registered cache-shape domain: the `cachever:<Name>` Valkey
// counter that versions every structured cache key built over that domain.
type Domain struct {
	// Name is the domain segment used in the cachever:<Name> counter key and
	// the <Name>:v<ver>:... cache key (v11 CacheShapeDomainRegistry key).
	Name string
	// Description is the human-readable content the domain caches (the v11
	// registry's value column).
	Description string
}

// domains is the explicit, hand-maintained cache-shape registry (v11
// CacheShapeDomainRegistry::ENTRIES, scoped to the domains with a real
// cachever read/bump call site in this baseline — see the package doc). It is a
// fixed compile-time slice, never scanned from directories or config strings,
// and each entry mirrors the exact domain string other packages use so a bump
// here invalidates the right counter.
var domains = []Domain{
	{Name: "vod", Description: "影片列表/详情缓存"},
	{Name: "art", Description: "文章列表/详情缓存"},
	{Name: "manga", Description: "漫画列表/详情缓存"},
	{Name: "topic", Description: "专题列表/详情缓存"},
	{Name: "actor", Description: "演员列表/详情缓存"},
	{Name: "role", Description: "角色列表/详情缓存"},
	{Name: "website", Description: "网址导航列表/详情缓存"},
	{Name: "search", Description: "搜索结果缓存"},
	{Name: "legacy-search", Description: "旧入口搜索与联想缓存"},
	{Name: "type", Description: "公开分类树/分类页缓存"},
	{Name: "theme_display", Description: "主题呈现层配置缓存"},
	{Name: "domain_resolve", Description: "多域名白名单缓存"},
	{Name: "link", Description: "友情链接公开列表缓存"},
}

// Domains returns a defensive copy of the registered domains in registration
// order, so callers may inspect the registry without mutating it.
func Domains() []Domain {
	out := make([]Domain, len(domains))
	copy(out, domains)
	return out
}

// Names returns the registered domain names in registration order.
func Names() []string {
	out := make([]string, len(domains))
	for i, d := range domains {
		out[i] = d.Name
	}
	return out
}

// IsKnown reports whether name is a registered cache-shape domain.
func IsKnown(name string) bool {
	for _, d := range domains {
		if d.Name == name {
			return true
		}
	}
	return false
}
