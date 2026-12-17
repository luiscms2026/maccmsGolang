package pagebuilder

import "strings"

// Sanitizer ports v11 PageBuilderHomepageSanitizer: the homepage/page step
// sanitizers used by SaveStep. The zero value is usable; it holds no state and
// every method builds fresh maps so the input draft is never mutated. Blocks and
// regions stay JSON-shaped: []any whose elements are map[string]any.
type Sanitizer struct{}

// NewSanitizer returns a Sanitizer.
func NewSanitizer() *Sanitizer { return &Sanitizer{} }

// NormalizeRoute mirrors v11 PageBuilderHomepageSanitizer::normalizeRoute:
// trim + backslash->slash, ""/"index" -> "index/index", a single segment gets a
// "/index" suffix.
func (s *Sanitizer) NormalizeRoute(route string) string {
	route = strings.Trim(strings.ReplaceAll(route, "\\", "/"), "/")
	if route == "" || route == "index" {
		return "index/index"
	}
	if !strings.Contains(route, "/") {
		return route + "/index"
	}
	return route
}

// SanitizeHomepageStep mirrors v11 sanitizeHomepageStep: the payload may carry
// the page under `data.page` or be the page itself; when an existing page is
// supplied only the explicitly present regions override it (autosave merge).
func (s *Sanitizer) SanitizeHomepageStep(data map[string]any, existingPage map[string]any) map[string]any {
	page, ok := data["page"].(map[string]any)
	if !ok {
		page = data
	}
	if existingPage != nil {
		page = s.mergeIncomingHomepagePage(page, existingPage)
	}
	return map[string]any{"page": s.sanitizeHomepagePage(page)}
}

// SanitizePageStep mirrors v11 sanitizePageStep: auth-modal routes return an
// empty result (their config lives under the dedicated auth_modal step), the
// index/index route delegates to the homepage sanitizer, and every other route
// sanitizes a PB page document.
func (s *Sanitizer) SanitizePageStep(route string, data map[string]any, existingPage map[string]any) map[string]any {
	route = s.NormalizeRoute(route)
	if route == AuthModalVirtualRoute {
		return map[string]any{}
	}
	page, ok := data["page"].(map[string]any)
	if !ok {
		page = data
	}
	if route == "index/index" {
		return s.SanitizeHomepageStep(data, existingPage)
	}
	if existingPage != nil {
		page = s.mergeIncomingPbPage(page, existingPage)
	}
	return map[string]any{"page": s.SanitizePbPage(route, page)}
}

// SanitizePbPage mirrors v11 sanitizePbPage: keep the layout metadata, sanitize
// every region's blocks (dropping unknown components), then apply the banner1 /
// search_v ad relocations for the route.
func (s *Sanitizer) SanitizePbPage(route string, page map[string]any) map[string]any {
	route = s.NormalizeRoute(route)
	meta, _ := Get(route)
	defaultPageType := "list"
	if meta.PageType != "" {
		defaultPageType = meta.PageType
	}

	out := map[string]any{
		"template":  stringKeyOr(page, "template", route),
		"layout":    stringKeyOr(page, "layout", "base"),
		"page_type": stringKeyOr(page, "page_type", defaultPageType),
	}
	if v := stringKeyOr(page, "layout_mod", ""); v != "" {
		out["layout_mod"] = v
	}
	if lc, ok := page["layout_compile"].(map[string]any); ok {
		out["layout_compile"] = deepCopyAny(lc)
	}
	if ts, ok := page["twig_sets"].(map[string]any); ok {
		out["twig_sets"] = deepCopyAny(ts)
	}
	if v := stringOr(page["extra_page_class"], ""); v != "" {
		out["extra_page_class"] = v
	}

	regionsIn, _ := page["regions"].(map[string]any)
	regions := map[string]any{}
	for _, name := range RegionNames {
		src := regionBlocks(regionsIn, name)
		regions[name] = sanitizeBlocks(src)
	}
	regions = s.applyGlobalBanner1Placement(route, regions)
	regions = s.relocateSearchVAd(route, regions)
	out["regions"] = regions
	out["blocks"] = regions["content"]

	return out
}

// ExtractPageForRoute mirrors v11 extractPageForRoute.
func (s *Sanitizer) ExtractPageForRoute(cfg map[string]any, route string) map[string]any {
	route = s.NormalizeRoute(route)
	if pages, ok := cfg["pages"].(map[string]any); ok {
		if p, ok := pages[route].(map[string]any); ok {
			return p
		}
	}
	if route == "index/index" {
		if home, ok := cfg["homepage"].(map[string]any); ok {
			if p, ok := home["page"].(map[string]any); ok {
				return p
			}
		}
	}
	return map[string]any{}
}

// ExtractContentBlocks mirrors v11 extractContentBlocks: the raw (unsanitized)
// content blocks of the homepage page (from homepage.page, falling back to
// pages["index/index"]).
func (s *Sanitizer) ExtractContentBlocks(cfg map[string]any) []any {
	var page map[string]any
	if home, ok := cfg["homepage"].(map[string]any); ok {
		if inner, ok := home["page"].(map[string]any); ok {
			page = inner
		} else {
			page = home
		}
	}
	if page == nil {
		if pages, ok := cfg["pages"].(map[string]any); ok {
			if p, ok := pages["index/index"].(map[string]any); ok {
				page = p
			}
		}
	}
	if page == nil {
		return nil
	}
	if blocks, ok := page["blocks"].([]any); ok {
		return blocks
	}
	if regions, ok := page["regions"].(map[string]any); ok {
		if content, ok := regions["content"].([]any); ok {
			return content
		}
	}
	return nil
}

// RehydratePageSlotsFromPreset mirrors v11 rehydratePageSlotsFromPreset: fill
// the slots a PB autosave stripped away by pairing blocks with the preset seed
// blocks "per component occurrence" (#1480/#1492). It never mutates the input.
func (s *Sanitizer) RehydratePageSlotsFromPreset(page map[string]any, presetID string) map[string]any {
	presetID = NormalizePresetID(presetID)
	if presetID == "" {
		return page
	}
	seed, ok := HomepageSeed(presetID)
	if !ok {
		return page
	}
	seedContent := seedContentBlocks(seed)
	if len(seedContent) == 0 {
		return page
	}

	regionsIn, _ := page["regions"].(map[string]any)
	content := regionBlocks(regionsIn, "content")
	if len(content) == 0 {
		if blocks, ok := page["blocks"].([]any); ok {
			content = blocks
		}
	}
	if len(content) == 0 {
		return page
	}

	fixed := s.rehydrateBlockTreeFromSeed(content, seedContent)
	out := cloneShallowPage(page)
	if _, hasRegions := page["regions"].(map[string]any); hasRegions {
		regions := cloneMap(regionsIn)
		regions["content"] = fixed
		out["regions"] = regions
	}
	out["blocks"] = fixed
	return out
}

// seedContentBlocks extracts the content blocks from a homepage seed.
func seedContentBlocks(seed map[string]any) []any {
	if regions, ok := seed["regions"].(map[string]any); ok {
		if content, ok := regions["content"].([]any); ok {
			return content
		}
	}
	if blocks, ok := seed["blocks"].([]any); ok {
		return blocks
	}
	return nil
}

// cloneShallowPage returns a shallow copy of page (fresh top-level map).
func cloneShallowPage(page map[string]any) map[string]any {
	out := make(map[string]any, len(page)+2)
	for k, v := range page {
		out[k] = v
	}
	return out
}

// mergeIncomingHomepagePage merges an incoming homepage page with the existing
// page (autosave merge; only explicitly present regions override).
func (s *Sanitizer) mergeIncomingHomepagePage(incoming, existing map[string]any) map[string]any {
	return s.mergeIncomingPbPage(incoming, existing)
}

// mergeIncomingPbPage mirrors v11 mergeIncomingPbPage.
func (s *Sanitizer) mergeIncomingPbPage(incoming, existing map[string]any) map[string]any {
	regionsIn, _ := incoming["regions"].(map[string]any)
	exRegions, _ := existing["regions"].(map[string]any)

	if regionsIn == nil {
		if blocks, ok := incoming["blocks"].([]any); ok {
			regionsIn = map[string]any{"content": blocks}
		}
	}
	if regionsIn == nil {
		return incoming
	}

	merged := map[string]any{}
	for _, name := range RegionNames {
		if _, present := regionsIn[name]; present {
			inRegion, _ := regionsIn[name].([]any)
			if name == "content" {
				if exContent, ok := exRegions["content"].([]any); ok {
					merged[name] = s.mergeContentBlocks(inRegion, exContent)
					continue
				}
			}
			merged[name] = inRegion
		} else if ex, ok := exRegions[name]; ok {
			merged[name] = ex
		} else {
			merged[name] = []any{}
		}
	}

	out := cloneShallowPage(incoming)
	out["regions"] = merged
	for _, key := range []string{"template", "layout", "page_type", "layout_mod", "layout_compile", "twig_sets", "extra_page_class"} {
		if _, present := out[key]; !present {
			if ex, ok := existing[key]; ok {
				out[key] = ex
			}
		}
	}
	return out
}

// mergeContentBlocks mirrors v11 mergeContentBlocks: incoming blocks override
// existing blocks matched by id (or by index), merging slots shallowly.
func (s *Sanitizer) mergeContentBlocks(incoming, existing []any) []any {
	if len(incoming) == 0 {
		return incoming
	}
	byID := map[string]map[string]any{}
	for _, b := range existing {
		block, ok := b.(map[string]any)
		if !ok {
			continue
		}
		if id := stringOf(block["id"]); id != "" {
			byID[id] = block
		}
	}

	out := make([]any, 0, len(incoming))
	for i, b := range incoming {
		block, ok := b.(map[string]any)
		if !ok {
			continue
		}
		var ex map[string]any
		if id := stringOf(block["id"]); id != "" {
			ex = byID[id]
		}
		if ex == nil && i < len(existing) {
			if e, ok := existing[i].(map[string]any); ok {
				ex = e
			}
		}
		if ex != nil {
			block = s.mergePbBlockShallow(block, ex)
		}
		out = append(out, block)
	}
	return out
}

// rehydrateBlockTreeFromSeed mirrors v11 rehydrateBlockTreeFromSeed.
func (s *Sanitizer) rehydrateBlockTreeFromSeed(blocks, seedBlocks []any) []any {
	seedByComp := map[string][]map[string]any{}
	for _, seed := range seedBlocks {
		if b, ok := seed.(map[string]any); ok {
			c := stringOf(b["component"])
			seedByComp[c] = append(seedByComp[c], b)
		}
	}
	seen := map[string]int{}
	out := make([]any, 0, len(blocks))
	for _, b := range blocks {
		block, ok := b.(map[string]any)
		if !ok {
			continue
		}
		comp := stringOf(block["component"])
		k := seen[comp]
		seen[comp] = k + 1
		if k < len(seedByComp[comp]) {
			block = s.mergePbBlockShallow(block, seedByComp[comp][k])
		}
		out = append(out, block)
	}
	return out
}

// mergePbBlockShallow mirrors v11 mergePbBlockShallow: re-fill stripped slots
// from the existing/seed block.
func (s *Sanitizer) mergePbBlockShallow(incoming, existing map[string]any) map[string]any {
	inSlots, _ := incoming["slots"].(map[string]any)
	exSlots, _ := existing["slots"].(map[string]any)

	if len(inSlots) == 0 && len(exSlots) > 0 {
		out := cloneShallowPage(incoming)
		out["slots"] = exSlots
		return out
	}
	if len(inSlots) == 0 || len(exSlots) == 0 {
		return incoming
	}

	merged := map[string]any{}
	for slotKey, exChildren := range exSlots {
		kids, ok := exChildren.([]any)
		if !ok {
			continue
		}
		var inKids []any
		if ic, ok := inSlots[slotKey].([]any); ok {
			inKids = ic
		}
		if len(inKids) == 0 {
			merged[slotKey] = kids
		} else {
			merged[slotKey] = s.mergeContentBlocks(inKids, kids)
		}
	}
	for slotKey, children := range inSlots {
		if _, ok := merged[slotKey]; !ok {
			if kids, ok := children.([]any); ok {
				merged[slotKey] = kids
			}
		}
	}
	if len(merged) == 0 {
		return incoming
	}
	out := cloneShallowPage(incoming)
	out["slots"] = merged
	return out
}

// sanitizeHomepagePage mirrors v11 sanitizeHomepagePage.
func (s *Sanitizer) sanitizeHomepagePage(page map[string]any) map[string]any {
	regionsIn, _ := page["regions"].(map[string]any)
	regions := map[string]any{}
	for _, name := range RegionNames {
		src := regionBlocks(regionsIn, name)
		if len(src) == 0 && name == "content" {
			if blocks, ok := page["blocks"].([]any); ok {
				src = blocks
			}
		}
		regions[name] = sanitizeBlocks(src)
	}

	regions = s.relocateHomeChannelBannerAds(regions)
	regions = s.applyGlobalBanner1Placement("index/index", regions)

	content := regions["content"]
	out := map[string]any{
		"template":   stringKeyOr(page, "template", "index/index"),
		"layout":     stringKeyOr(page, "layout", "base"),
		"page_type":  stringKeyOr(page, "page_type", "home"),
		"layout_mod": stringKeyOr(page, "layout_mod", "home"),
		"regions":    regions,
		"blocks":     content,
	}
	if lc, ok := page["layout_compile"].(map[string]any); ok {
		out["layout_compile"] = deepCopyAny(lc)
	}
	if ts, ok := page["twig_sets"].(map[string]any); ok {
		out["twig_sets"] = deepCopyAny(ts)
	}
	if v := stringOr(page["extra_page_class"], ""); v != "" {
		out["extra_page_class"] = v
	}
	return out
}

// --- ad relocation helpers (all operate on JSON-shaped []any blocks) ---

// inComponentBannerRoutes mirrors v11 IN_COMPONENT_BANNER_ROUTES.
var inComponentBannerRoutes = map[string]struct{}{
	"vod/detail": {}, "vod/play": {}, "manga/detail": {}, "manga/play": {},
	"art/detail": {}, "art/read": {}, "topic/detail": {},
}

// regionBlocks returns the []any blocks of a region, or nil.
func regionBlocks(regions map[string]any, name string) []any {
	if regions == nil {
		return nil
	}
	v, _ := regions[name].([]any)
	return v
}

// asBlock coerces a block value to map[string]any.
func asBlock(v any) (map[string]any, bool) {
	b, ok := v.(map[string]any)
	return b, ok
}

// blockComponent returns a block's component string.
func blockComponent(b map[string]any) string { return stringOf(b["component"]) }

// blockSlot returns a theme_ads block's props.slot.
func blockSlot(b map[string]any) string {
	props, _ := b["props"].(map[string]any)
	return stringOf(props["slot"])
}

// setBlockProp sets a single prop on a block, creating props when needed.
func setBlockProp(b map[string]any, key string, value any) {
	props, _ := b["props"].(map[string]any)
	if props == nil {
		props = map[string]any{}
		b["props"] = props
	}
	props[key] = value
}

// stripBanner1FromBlocks recursively removes theme_ads/banner1 blocks.
func stripBanner1FromBlocks(blocks []any) []any {
	out := make([]any, 0, len(blocks))
	for _, v := range blocks {
		b, ok := asBlock(v)
		if !ok {
			continue
		}
		if blockComponent(b) == "theme_ads" && blockSlot(b) == "banner1" {
			continue
		}
		if slots, ok := b["slots"].(map[string]any); ok && len(slots) > 0 {
			cleaned := map[string]any{}
			for k, children := range slots {
				if kids, ok := children.([]any); ok {
					cleaned[k] = stripBanner1FromBlocks(kids)
				}
			}
			b = cloneShallowPage(b)
			b["slots"] = cleaned
		}
		out = append(out, b)
	}
	return out
}

// applyGlobalBanner1Placement mirrors v11 applyGlobalBanner1Placement.
func (s *Sanitizer) applyGlobalBanner1Placement(route string, regions map[string]any) map[string]any {
	route = s.NormalizeRoute(route)
	for _, name := range RegionNames {
		regions[name] = stripBanner1FromBlocks(regionBlocks(regions, name))
	}

	if IsAuthPageRoute(route) {
		return regions
	}
	if IsImmersiveRoute(route) {
		regions["channel"] = []any{}
		return regions
	}
	if meta, ok := Get(route); ok && meta.PageType == "member" {
		return regions
	}
	if _, in := inComponentBannerRoutes[route]; in {
		regions["channel"] = []any{}
		return regions
	}
	if IsChannellessModuleHomeRoute(route) {
		regions["channel"] = []any{}
		hero := regionBlocks(regions, "hero")
		switch route {
		case "manga/index":
			regions["hero"] = insertBanner1Near(hero, "manga_mosaic_hero", true)
		case "art/index":
			regions["hero"] = insertBanner1Near(hero, "novel_genre_nav", false)
		}
		return regions
	}
	if route == "index/index" {
		regions["hero"] = applyHomeHeaderDecorBanner1(regionBlocks(regions, "hero"))
		return regions
	}

	channel := regionBlocks(regions, "channel")
	hasStrip := false
	for _, v := range channel {
		if b, ok := asBlock(v); ok && blockComponent(b) == "channel_strip" {
			hasStrip = true
			break
		}
	}
	if !hasStrip {
		channel = append([]any{map[string]any{"component": "channel_strip", "props": map[string]any{"compact": true}}}, channel...)
	}
	insertAt := 0
	for i := len(channel) - 1; i >= 0; i-- {
		if b, ok := asBlock(channel[i]); ok && blockComponent(b) == "channel_strip" {
			insertAt = i + 1
			break
		}
	}
	banner := map[string]any{"component": "theme_ads", "props": map[string]any{"slot": "banner1"}}
	regions["channel"] = insertBlock(channel, insertAt, banner)

	return regions
}

// applyHomeHeaderDecorBanner1 mirrors v11 applyHomeHeaderDecorBanner1.
func applyHomeHeaderDecorBanner1(hero []any) []any {
	out := make([]any, 0, len(hero)+1)
	hasDecor := false
	for _, v := range hero {
		b, ok := asBlock(v)
		if !ok {
			continue
		}
		if blockComponent(b) == "header_decor" {
			hasDecor = true
			b = cloneShallowPage(b)
			setBlockProp(b, "show_banner1", true)
		}
		out = append(out, b)
	}
	if hasDecor {
		return out
	}
	return insertBanner1Near(out, "header_decor", true)
}

// insertBanner1Near inserts a banner1 block before/after the named component.
func insertBanner1Near(blocks []any, component string, after bool) []any {
	out := make([]any, len(blocks))
	copy(out, blocks)
	insertAt := 0
	for i, v := range out {
		if b, ok := asBlock(v); ok && blockComponent(b) == component {
			if after {
				insertAt = i + 1
			} else {
				insertAt = i
			}
			break
		}
	}
	return insertBlock(out, insertAt, map[string]any{"component": "theme_ads", "props": map[string]any{"slot": "banner1"}})
}

// insertBlock inserts b into blocks at index (clamping to the slice bounds).
func insertBlock(blocks []any, at int, b map[string]any) []any {
	if at < 0 {
		at = 0
	}
	if at > len(blocks) {
		at = len(blocks)
	}
	out := make([]any, 0, len(blocks)+1)
	out = append(out, blocks[:at]...)
	out = append(out, b)
	out = append(out, blocks[at:]...)
	return out
}

// relocateHomeChannelBannerAds mirrors v11 relocateHomeChannelBannerAds.
func (s *Sanitizer) relocateHomeChannelBannerAds(regions map[string]any) map[string]any {
	var icon1 map[string]any

	pullHomeAds := func(blocks []any) []any {
		kept := make([]any, 0, len(blocks))
		for _, v := range blocks {
			b, ok := asBlock(v)
			if !ok {
				continue
			}
			if blockComponent(b) != "theme_ads" {
				kept = append(kept, b)
				continue
			}
			switch blockSlot(b) {
			case "banner1":
				continue
			case "icon1":
				if icon1 == nil {
					icon1 = b
					continue
				}
			}
			kept = append(kept, b)
		}
		return kept
	}

	hero := pullHomeAds(regionBlocks(regions, "hero"))
	content := pullHomeAds(regionBlocks(regions, "content"))
	regions["hero"] = hero
	regions["content"] = content

	var strips, other []any
	for _, v := range regionBlocks(regions, "channel") {
		b, ok := asBlock(v)
		if !ok {
			continue
		}
		if blockComponent(b) == "channel_strip" {
			strips = append(strips, b)
			continue
		}
		if blockComponent(b) == "theme_ads" {
			switch blockSlot(b) {
			case "banner1":
				continue
			case "icon1":
				if icon1 == nil {
					icon1 = b
					continue
				}
			}
		}
		other = append(other, b)
	}

	if icon1 == nil {
		regions["channel"] = append(strips, other...)
		return regions
	}
	if len(strips) == 0 {
		regions["content"] = append([]any{icon1}, content...)
		regions["channel"] = other
		return regions
	}

	newChannel := append(append([]any{}, strips...), other...)
	insertAt := len(strips)
	for i := len(newChannel) - 1; i >= 0; i-- {
		if b, ok := asBlock(newChannel[i]); ok && blockComponent(b) == "channel_strip" {
			insertAt = i + 1
			break
		}
	}
	regions["channel"] = insertBlock(newChannel, insertAt, icon1)
	return regions
}

// relocateSearchVAd mirrors v11 relocateSearchVAd.
func (s *Sanitizer) relocateSearchVAd(route string, regions map[string]any) map[string]any {
	if s.NormalizeRoute(route) != "vod/search" {
		return regions
	}
	var searchV map[string]any
	for _, name := range RegionNames {
		blocks := regionBlocks(regions, name)
		kept := make([]any, 0, len(blocks))
		for _, v := range blocks {
			b, ok := asBlock(v)
			if !ok {
				continue
			}
			if blockComponent(b) == "theme_ads" && blockSlot(b) == "search_v" {
				if searchV == nil {
					searchV = b
				}
				continue
			}
			kept = append(kept, b)
		}
		regions[name] = kept
	}
	if searchV == nil {
		return regions
	}
	channel := regionBlocks(regions, "channel")
	insertAt := len(channel)
	for i, v := range channel {
		if b, ok := asBlock(v); ok && blockComponent(b) == "theme_ads" && blockSlot(b) == "banner1" {
			insertAt = i
			break
		}
	}
	regions["channel"] = insertBlock(channel, insertAt, searchV)
	return regions
}

// stringOr returns stringOf(v), or def when empty.
func stringOr(v any, def string) string {
	s := stringOf(v)
	if s == "" {
		return def
	}
	return s
}

// stringKeyOr returns stringOf(page[key]) when the key is present, else def.
// It mirrors PHP's `??` (null-coalescing) semantics: an explicit empty string
// is preserved, only a missing/null key falls back to def.
func stringKeyOr(page map[string]any, key, def string) string {
	if v, ok := page[key]; ok {
		return stringOf(v)
	}
	return def
}
