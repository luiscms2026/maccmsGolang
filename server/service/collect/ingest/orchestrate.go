package ingest

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/chapters"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/dedupe"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/updates"
)

// doIngest is the v11 CollectIngestService::doIngest flow, minus the
// extended-content branch (handled by IngestItem). Every store/repository error
// is converted to OutcomeFailed; panics are recovered by IngestItem.
func (s *Service) doIngest(ctx context.Context, c Collect, item Item) Result {
	item = item.clone()
	mid := c.Mid

	name := strings.TrimSpace(item["name"])
	if name == "" {
		return skip(ReasonName)
	}

	localTypeID, ok := c.Binding[item["remote_type_id"]]
	if !ok {
		return skip(ReasonType)
	}

	if s.cfg != nil {
		words := s.cfg.FilterWords(mid)
		if len(words) > 0 && matchesFilterWord(name, words) {
			return skip(ReasonNameFilter)
		}
	}

	year, hasYear := parseYear(item["year"])
	if hasYear && len(c.FilterYear) > 0 && !containsInt(c.FilterYear, year) {
		return skip(ReasonFilterYear)
	}

	// issue #52：内容加工在去重查询之前；后续去重/更新/新增都用加工后的条目。
	if s.proc != nil {
		item = s.proc.Process(mid, item)
		name = strings.TrimSpace(item["name"])
	}

	existing, found, err := s.findExisting(ctx, c, item, name, year, localTypeID)
	if err != nil {
		return s.fail(err)
	}

	if found {
		if len(c.UpRule) == 0 {
			return skip(ReasonUpruleEmpty)
		}
		locked, err := s.isLocked(ctx, mid, existing.ID)
		if err != nil {
			return s.fail(err)
		}
		if locked {
			return skip(ReasonLocked)
		}
		if c.Opt == 1 {
			return skip(ReasonNoUpdate)
		}
		return s.updateExisting(ctx, c, item, existing)
	}

	if c.Opt == 2 {
		return skip(ReasonNoAdd)
	}

	return s.insertNew(ctx, c, item, localTypeID, year)
}

// findExisting wraps dedupe.FindExisting with the ingest-side item conversion.
func (s *Service) findExisting(ctx context.Context, c Collect, item Item, name string, year int, localTypeID int64) (*dedupe.Row, bool, error) {
	if s.repo == nil {
		return nil, false, fmt.Errorf("ingest: dedupe repository not wired")
	}
	return dedupe.FindExisting(ctx, s.repo, dedupe.Mid(c.Mid), c.InRule, localTypeID, name, year, toDedupeItem(item))
}

// isLocked resolves v11 `is_locked` for a matched row (data_lock gate).
func (s *Service) isLocked(ctx context.Context, mid int, id int64) (bool, error) {
	switch mid {
	case int(dedupe.MidVod):
		if s.vod == nil {
			return false, fmt.Errorf("ingest: vod store not wired")
		}
		return s.vod.IsLocked(ctx, id)
	case int(dedupe.MidArt):
		if s.art == nil {
			return false, fmt.Errorf("ingest: art store not wired")
		}
		return s.art.IsLocked(ctx, id)
	case int(dedupe.MidManga):
		if s.manga == nil {
			return false, fmt.Errorf("ingest: manga store not wired")
		}
		return s.manga.IsLocked(ctx, id)
	default:
		return false, fmt.Errorf("ingest: unsupported mid %d", mid)
	}
}

// withAutoTags mirrors v11 withAutoTags: for vod/art with no tags, fetch cloud
// tags and write them as a comma-joined tag string (the item map is already a
// private copy, so mutation is safe).
func (s *Service) withAutoTags(mid int, item Item, existingID *int64) Item {
	if s.tagger == nil {
		return item
	}
	typ := ""
	switch mid {
	case int(dedupe.MidVod):
		typ = "vod"
	case int(dedupe.MidArt):
		typ = "art"
	default:
		return item
	}
	if typ == "vod" && len(updates.SplitList(item["tag"])) > 0 {
		return item
	}
	tags := s.tagger.FetchForCollect(typ, item["name"], item["content"], existingID)
	if tags != nil {
		item["tag"] = strings.Join(tags, ",")
	}
	return item
}

// insertNew builds the create payload for mid and persists it, returning the
// inserted outcome.
func (s *Service) insertNew(ctx context.Context, c Collect, item Item, localTypeID int64, year int) Result {
	item = s.withAutoTags(c.Mid, item, nil)

	var id int64
	var err error

	switch c.Mid {
	case int(dedupe.MidVod):
		if s.vod == nil {
			return s.fail(fmt.Errorf("ingest: vod store not wired"))
		}
		p := s.buildVodCreate(c, item, localTypeID, year)
		p.Status = s.defaultStatus(c.Mid)
		id, err = s.vod.Create(ctx, p)
	case int(dedupe.MidArt):
		if s.art == nil {
			return s.fail(fmt.Errorf("ingest: art store not wired"))
		}
		p := s.buildArtCreate(c, item, localTypeID)
		p.Status = s.defaultStatus(c.Mid)
		id, err = s.art.Create(ctx, p)
	case int(dedupe.MidManga):
		if s.manga == nil {
			return s.fail(fmt.Errorf("ingest: manga store not wired"))
		}
		p := s.buildMangaCreate(c, item, localTypeID)
		p.Status = s.defaultStatus(c.Mid)
		id, err = s.manga.Create(ctx, p)
	default:
		return s.fail(fmt.Errorf("ingest: unsupported mid %d", c.Mid))
	}

	if err != nil {
		return s.fail(err)
	}

	return Result{
		Outcome: OutcomeInserted,
		ID:      &id,
		Mid:     intPtr(c.Mid),
		PicURL:  nonEmptyPtr(item["pic"]),
	}
}

func (s *Service) defaultStatus(mid int) int {
	if s.cfg == nil {
		return 0
	}
	return s.cfg.DefaultStatus(mid)
}

// updateExisting fetches the existing detail, builds the field-level update
// plan for mid and persists it. A plan with no change routes to
// not_need_update without touching the store (v11 :1198-1211).
func (s *Service) updateExisting(ctx context.Context, c Collect, item Item, existing *dedupe.Row) Result {
	id := existing.ID
	item = s.withAutoTags(c.Mid, item, &id)

	switch c.Mid {
	case int(dedupe.MidVod):
		return s.updateVod(ctx, c, item, id)
	case int(dedupe.MidArt):
		return s.updateArt(ctx, c, item, id)
	case int(dedupe.MidManga):
		return s.updateManga(ctx, c, item, id)
	default:
		return s.fail(fmt.Errorf("ingest: unsupported mid %d", c.Mid))
	}
}

func (s *Service) updateVod(ctx context.Context, c Collect, item Item, id int64) Result {
	if s.vod == nil {
		return s.fail(fmt.Errorf("ingest: vod store not wired"))
	}
	detail, err := s.vod.Detail(ctx, id)
	if err != nil {
		return s.fail(err)
	}

	plan := updates.PlanVodUpdate(updates.UpdateInput{
		Letters:      updates.FilterUprule(int(dedupe.MidVod), c.UpRule),
		Item:         updates.Item(item),
		Detail:       detail,
		IncomingPlay: s.incomingGroups(item, "play", c, false),
		IncomingDown: s.incomingGroups(item, "down", c, false),
		URLRole:      c.URLRole,
		Options:      updates.Options{Purify: s.purify},
	})

	if !plan.Changed {
		return skip(ReasonNotNeeded)
	}
	if err := s.vod.Update(ctx, id, plan); err != nil {
		return s.fail(err)
	}

	return Result{
		Outcome: OutcomeUpdated,
		ID:      &id,
		Mid:     intPtr(c.Mid),
		PicURL:  picChangedURL(plan.PicChanged, item["pic"]),
	}
}

func (s *Service) updateArt(ctx context.Context, c Collect, item Item, id int64) Result {
	if s.art == nil {
		return s.fail(fmt.Errorf("ingest: art store not wired"))
	}
	detail, err := s.art.Detail(ctx, id)
	if err != nil {
		return s.fail(err)
	}

	plan := s.planArtUpdate(item, detail, updates.FilterUprule(int(dedupe.MidArt), c.UpRule))

	if !plan.Changed {
		return skip(ReasonNotNeeded)
	}
	if err := s.art.Update(ctx, id, plan); err != nil {
		return s.fail(err)
	}

	return Result{
		Outcome: OutcomeUpdated,
		ID:      &id,
		Mid:     intPtr(c.Mid),
		PicURL:  picChangedURL(plan.PicChanged, item["pic"]),
	}
}

func (s *Service) updateManga(ctx context.Context, c Collect, item Item, id int64) Result {
	if s.manga == nil {
		return s.fail(fmt.Errorf("ingest: manga store not wired"))
	}
	detail, err := s.manga.Detail(ctx, id)
	if err != nil {
		return s.fail(err)
	}

	plan := s.planMangaUpdate(item, detail, updates.FilterUprule(int(dedupe.MidManga), c.UpRule))

	if !plan.Changed {
		return skip(ReasonNotNeeded)
	}
	if err := s.manga.Update(ctx, id, plan); err != nil {
		return s.fail(err)
	}

	return Result{
		Outcome: OutcomeUpdated,
		ID:      &id,
		Mid:     intPtr(c.Mid),
		PicURL:  nil, // manga uprule has no cover letter; pic is never updated
	}
}

// picChangedURL mirrors v11 updateExisting: the pic_url is only present when
// the cover actually changed (uprule `j` for vod / `d` for art) and the
// incoming pic is non-empty.
func picChangedURL(picChanged bool, pic string) *string {
	if !picChanged || pic == "" {
		return nil
	}
	return &pic
}

// planArtUpdate builds the art field-level update plan (v11 planArtUpdate),
// reusing chapters.MergeArtPages for the `a` (content/pages) letter.
func (s *Service) planArtUpdate(item Item, d ArtDetail, letters []string) ArtUpdate {
	p := ArtUpdate{
		Pages:   d.Pages,
		Tags:    d.Tags,
		Classes: d.Classes,
	}
	has := makeHas(letters)

	if has("a") {
		pages, changed := chapters.MergeArtPages(d.Pages, toChaptersItem(item), chapters.Sanitizer(s.purify))
		if changed {
			p.Pages = pages
			p.Changed = true
		}
	}

	if has("b") {
		v := strings.TrimSpace(item["author"])
		if filled(v) && v != d.Author {
			p.Author = &v
			p.Changed = true
		}
	}
	if has("c") {
		v := strings.TrimSpace(item["from"])
		if filled(v) && v != d.SourceName {
			p.SourceName = &v
			p.Changed = true
		}
	}
	if has("d") && updates.PicReplaceable(item["pic"], d.Pic) {
		v := item["pic"]
		p.Pic = &v
		p.Changed = true
		p.PicChanged = true
	}
	if has("e") {
		tags := updates.SplitList(item["tag"])
		if len(tags) > 0 && !strSliceEq(tags, d.Tags) {
			p.Tags = tags
			p.Changed = true
		}
	}
	if has("f") {
		blurb := strings.TrimSpace(item["blurb"])
		if blurb == "" {
			blurb = firstRunes(strings.TrimSpace(stripTags(strings.ReplaceAll(item["content"], chapters.Separator, ""))), 100)
		}
		if filled(blurb) && blurb != d.Blurb {
			p.Blurb = &blurb
			p.Changed = true
		}
	}

	return p
}

// planMangaUpdate builds the manga field-level update plan (v11
// planMangaUpdate), reusing chapters.MergeMangaSources for the `a` letter.
func (s *Service) planMangaUpdate(item Item, d MangaDetail, letters []string) MangaUpdate {
	p := MangaUpdate{
		ChapterSources: d.ChapterSources,
		Tags:           d.Tags,
		Classes:        d.Classes,
	}
	if makeHas(letters)("a") {
		merged, changed := chapters.MergeMangaSources(d.ChapterSources, toChaptersItem(item))
		if changed {
			p.ChapterSources = merged
			p.Changed = true
			p.URLsChanged = true
		}
	}
	return p
}

// buildVodCreate mirrors v11 buildVodCreatePayload for the fields a resource
// site can carry. Play/download sources go through the player/downloader
// registry + filter/filter_from gate via incomingGroups.
func (s *Service) buildVodCreate(c Collect, item Item, localTypeID int64, year int) VodCreate {
	p := VodCreate{
		TypeID:  localTypeID,
		Name:    strings.TrimSpace(item["name"]),
		Year:    year,
		Area:    item["area"],
		Lang:    item["lang"],
		Content: item["content"],
		Pic:     item["pic"],
		Remarks: item["remarks"],
		Persons: updates.Persons{
			Actor:    updates.SplitList(item["actor"]),
			Director: updates.SplitList(item["director"]),
			Writer:   updates.SplitList(item["writer"]),
			Behind:   updates.SplitList(item["behind"]),
		},
		PlaySources: groupsToSources(s.incomingGroups(item, "play", c, true)),
	}

	if down := groupsToSources(s.incomingGroups(item, "down", c, true)); len(down) > 0 {
		p.DownSources = down
	}

	for _, kv := range []struct {
		key string
		dst *string
	}{
		{"sub", &p.Sub}, {"version", &p.Version}, {"state", &p.State},
		{"blurb", &p.Blurb}, {"tv", &p.TV}, {"weekday", &p.Weekday},
	} {
		v := strings.TrimSpace(item[kv.key])
		if filled(v) {
			*kv.dst = v
		}
	}

	if serial := intval(item["serial"]); serial > 0 {
		p.Serial = strconv.Itoa(serial)
	}
	if total := intval(item["total"]); total > 0 {
		p.Total = min(total, 16777215)
	}
	if raw := strings.TrimSpace(item["isend"]); raw != "" {
		if intval(raw) != 0 {
			p.IsEnd = 1
		}
	}
	if d := dedupe.ParseDoubanID(item["douban_id"]); d > 0 {
		p.DoubanID = min(d, int64(4294967295))
	}
	if tags := updates.SplitList(item["tag"]); len(tags) > 0 {
		p.Tags = tags
	}
	if classes := updates.SplitList(item["class"]); len(classes) > 0 {
		p.Classes = classes
	}
	if plots := updates.ParsePlots(item["plot_name"], item["plot_detail"]); len(plots) > 0 {
		p.Plots = plots
	}

	return p
}

// buildArtCreate mirrors v11 buildArtCreatePayload.
func (s *Service) buildArtCreate(c Collect, item Item, localTypeID int64) ArtCreate {
	p := ArtCreate{
		TypeID:  localTypeID,
		Name:    strings.TrimSpace(item["name"]),
		Remarks: item["remarks"],
		Pic:     item["pic"],
		Pages:   artPages(item),
	}
	for _, kv := range []struct {
		key string
		dst *string
	}{
		{"author", &p.Author}, {"from", &p.SourceName}, {"blurb", &p.Blurb},
	} {
		v := strings.TrimSpace(item[kv.key])
		if filled(v) {
			*kv.dst = v
		}
	}
	if tags := updates.SplitList(item["tag"]); len(tags) > 0 {
		p.Tags = tags
	}
	if classes := updates.SplitList(item["class"]); len(classes) > 0 {
		p.Classes = classes
	}
	return p
}

// buildMangaCreate mirrors v11 buildMangaCreatePayload.
func (s *Service) buildMangaCreate(c Collect, item Item, localTypeID int64) MangaCreate {
	p := MangaCreate{
		TypeID:         localTypeID,
		Name:           strings.TrimSpace(item["name"]),
		Remarks:        item["remarks"],
		Content:        item["content"],
		Pic:            item["pic"],
		ChapterSources: chapters.ParseMangaSources(toChaptersItem(item)),
	}
	if tags := updates.SplitList(item["tag"]); len(tags) > 0 {
		p.Tags = tags
	}
	if classes := updates.SplitList(item["class"]); len(classes) > 0 {
		p.Classes = classes
	}
	return p
}

// incomingGroups parses the play/download source groups for one item, dropping
// unregistered flags and applying the filter/filter_from range gate (v11
// CollectIngestService::incomingGroups). isCreate selects filter 1/2 vs 1/3.
func (s *Service) incomingGroups(item Item, kind string, c Collect, isCreate bool) []updates.Group {
	var registered map[string]struct{}
	if s.registry != nil {
		registered = make(map[string]struct{})
		for _, code := range s.registry.Codes(kind) {
			registered[code] = struct{}{}
		}
	}

	rawFrom := item[kind+"_from"]
	var flags []string
	if rawFrom != "" {
		sep := ","
		if strings.Contains(rawFrom, chapters.Separator) {
			sep = chapters.Separator
		}
		for _, f := range strings.Split(rawFrom, sep) {
			flags = append(flags, strings.TrimSpace(f))
		}
	}
	groups := splitGroups(item[kind+"_url"])

	result := make([]updates.Group, 0)
	seen := make(map[string]int) // flag -> result index (last wins, v11 $result[$flag]=...)
	for index, flag := range flags {
		if flag == "" || (registered != nil && !hasKey(registered, flag)) {
			continue
		}
		urlOne := ""
		if index < len(groups) {
			urlOne = groups[index]
		}
		if urlOne == "" {
			continue
		}
		eps := parseEpisodes(urlOne)
		urls := make([]updates.SourceURL, 0, len(eps))
		for _, e := range eps {
			urls = append(urls, updates.SourceURL{Name: e.Name, URL: e.URL})
		}
		if len(urls) == 0 {
			continue
		}
		g := updates.Group{Flag: flag, URLs: urls}
		if pos, ok := seen[flag]; ok {
			result[pos] = g
		} else {
			seen[flag] = len(result)
			result = append(result, g)
		}
	}

	filter := c.Filter
	if isCreate {
		if filter == 1 || filter == 2 {
			result = filterGroups(result, c.FilterFrom)
		}
	} else {
		if filter == 1 || filter == 3 {
			result = filterGroups(result, c.FilterFrom)
		}
	}
	return result
}

// filterGroups mirrors v11 array_intersect_key($result, array_flip($filter_from)):
// only groups whose flag is in the whitelist survive, in the original order.
// An empty whitelist drops every group (v10 original behavior).
func filterGroups(groups []updates.Group, whitelist []string) []updates.Group {
	set := make(map[string]struct{}, len(whitelist))
	for _, f := range whitelist {
		set[f] = struct{}{}
	}
	out := make([]updates.Group, 0, len(groups))
	for _, g := range groups {
		if hasKey(set, g.Flag) {
			out = append(out, g)
		}
	}
	return out
}

// artPages splits the "$$$"-joined art title/note/content into pages (v11
// artPages): the first page title falls back to the article name and the first
// note falls back to remarks.
func artPages(item Item) []chapters.Page {
	contents := strings.Split(item["content"], chapters.Separator)

	var titles []string
	if strings.TrimSpace(item["title"]) != "" {
		titles = strings.Split(item["title"], chapters.Separator)
	} else {
		titles = []string{strings.TrimSpace(item["name"])}
	}
	var notes []string
	if strings.TrimSpace(item["note"]) != "" {
		notes = strings.Split(item["note"], chapters.Separator)
	} else {
		notes = []string{item["remarks"]}
	}

	pages := make([]chapters.Page, 0, len(contents))
	for i, content := range contents {
		title := ""
		if i < len(titles) {
			title = strings.TrimSpace(titles[i])
		}
		note := ""
		if i < len(notes) {
			note = strings.TrimSpace(notes[i])
		}
		pages = append(pages, chapters.Page{Title: title, Note: note, Content: content})
	}
	return pages
}

// splitGroups mirrors PlayListCodec::splitGroups: "$$$"-split with PHP empty()
// semantics ("" and "0" yield no groups).
func splitGroups(raw string) []string {
	if phpEmpty(raw) {
		return nil
	}
	return strings.Split(raw, chapters.Separator)
}

// parseEpisodes mirrors PlayListCodec::parseEpisodes for the vod play/download
// source lists: "#"-split episode list, each "name$url" (optional third "$from"
// ignored). A missing/empty url means the whole segment is the url and the name
// is the generated "第N集".
func parseEpisodes(urlOne string) []updates.SourceURL {
	var eps []updates.SourceURL
	for key, val := range strings.Split(urlOne, "#") {
		if phpEmpty(val) {
			continue
		}
		nid := key + 1
		if nid > chapters.MaxNID {
			break
		}
		seg := strings.Split(val, "$")
		title := seg[0]
		urlPart := ""
		if len(seg) > 1 {
			urlPart = seg[1]
		}
		if phpEmpty(urlPart) {
			eps = append(eps, updates.SourceURL{Name: fmt.Sprintf("第%d集", nid), URL: title})
		} else {
			eps = append(eps, updates.SourceURL{Name: title, URL: urlPart})
		}
	}
	return eps
}

// --- conversion helpers ---

func toDedupeItem(item Item) dedupe.Item {
	return dedupe.Item{
		Area:     item["area"],
		Lang:     item["lang"],
		Actor:    item["actor"],
		Director: item["director"],
		DoubanID: item["douban_id"],
	}
}

func toChaptersItem(item Item) chapters.Item {
	return chapters.Item{
		Name:     item["name"],
		Title:    item["title"],
		Note:     item["note"],
		Content:  item["content"],
		PlayFrom: item["play_from"],
		PlayURL:  item["play_url"],
	}
}

func groupsToSources(groups []updates.Group) []updates.Source {
	out := make([]updates.Source, len(groups))
	for i, g := range groups {
		out[i] = updates.Source{Flag: g.Flag, URLs: g.URLs}
	}
	return out
}

// --- small pure helpers (kept local to avoid importing unexported slice code) ---

func makeHas(letters []string) func(string) bool {
	return func(letter string) bool {
		for _, l := range letters {
			if l == letter {
				return true
			}
		}
		return false
	}
}

func hasKey(set map[string]struct{}, k string) bool {
	_, ok := set[k]
	return ok
}

// filled mirrors v11 filled: trimmed, non-empty and not "0".
func filled(s string) bool {
	s = strings.TrimSpace(s)
	return s != "" && s != "0"
}

// phpEmpty mirrors PHP empty() on strings: both "" and "0" are empty.
func phpEmpty(s string) bool { return s == "" || s == "0" }

// intval mirrors the PHP (int) cast: optional sign + leading digit run.
func intval(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	i := 0
	neg := false
	if s[0] == '+' || s[0] == '-' {
		neg = s[0] == '-'
		i++
	}
	n := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		n = n*10 + int(s[i]-'0')
		i++
	}
	if neg {
		return -n
	}
	return n
}

var tagRe = regexp.MustCompile(`(?s)<[^>]*>`)

// stripTags is a minimal approximation of PHP strip_tags for the blurb
// fallback (removes <...> spans).
func stripTags(s string) string { return tagRe.ReplaceAllString(s, "") }

// firstRunes returns the first n runes of s (PHP mb_substr(..., 0, n)).
func firstRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func strSliceEq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
