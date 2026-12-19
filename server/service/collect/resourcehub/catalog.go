package resourcehub

// categoryOrder mirrors v11 ResourceHubCatalogService::CATEGORY_ORDER: the six
// fixed cloud categories, always present (even when empty), followed by any
// unknown categories in first-appearance order, and finally the trailing
// "custom" group appended by Catalog.
var categoryOrder = []string{"main", "vod", "short", "anime", "art", "midnight"}

// siteGroup is one category of grouped (raw) cloud sites.
type siteGroup struct {
	category string
	sites    []Site
}

// groupSites mirrors v11 ResourceHubCatalogService::group: the fixed six
// categories first, then unknown categories appended in first-appearance order
// (an unknown cloud category is never dropped — v10 also surfaces it as its own
// group).
func groupSites(sites []Site) []siteGroup {
	order := append([]string(nil), categoryOrder...)
	byCat := make(map[string][]Site, len(categoryOrder))
	for _, c := range categoryOrder {
		byCat[c] = []Site{}
	}
	for _, site := range sites {
		cat := site.Category
		if _, ok := byCat[cat]; !ok {
			byCat[cat] = []Site{}
			order = append(order, cat)
		}
		byCat[cat] = append(byCat[cat], site)
	}
	out := make([]siteGroup, 0, len(order))
	for _, cat := range order {
		out = append(out, siteGroup{category: cat, sites: byCat[cat]})
	}
	return out
}

// resolveMid mirrors v11 ResourceHubService::resolveMid: a custom site carries
// its own conf.mid; a cloud site has no mid and infers it from the category
// (art → 2, everything else → 1).
func resolveMid(entry Site) int {
	if entry.Mid != 0 {
		return entry.Mid
	}
	if entry.Category == "art" {
		return 2
	}
	return 1
}

// enrich mirrors v11 ResourceHubService::enrich: attach the collect id (nil when
// absent) and the latest health (zero value when never checked).
func enrich(site Site, collectIDs map[string]int64, healthByURL map[string]Health) CatalogItem {
	typ := site.Type
	if typ == 0 {
		typ = 1
	}
	var collectID *int64
	if id, ok := collectIDs[site.URL]; ok {
		v := id
		collectID = &v
	}
	return CatalogItem{
		Name:      site.Name,
		URL:       site.URL,
		Type:      typ,
		Category:  site.Category,
		Recommend: site.Recommend,
		Verified:  site.Verified,
		Remark:    site.Remark,
		Health:    healthByURL[site.URL],
		CollectID: collectID,
	}
}

// uniqueNonEmpty dedups the URL list (v11 array_unique(array_filter(...))),
// preserving order and dropping empty strings.
func uniqueNonEmpty(urls []string) []string {
	seen := make(map[string]struct{}, len(urls))
	out := make([]string, 0, len(urls))
	for _, u := range urls {
		if u == "" {
			continue
		}
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}
	return out
}
