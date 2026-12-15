// Package updates implements the D10 「增量采集字段更新白名单与缺失字段保留」
// slice: the vod field-level update plan of v11 CollectIngestService::planVodUpdate
// (app/common/service/collect/CollectIngestService.php:527-690).
//
// When a collected item matches an existing vod by the inrule dedup key, v11
// updates it field-by-field instead of overwriting it. Only the fields whose
// uprule letter is selected may change (the update whitelist), and every field
// is changed only when the new value is non-empty and differs from the current
// one. Array-shaped fields that a vod owns (play/download sources, persons,
// plots, tags, classes) are always carried forward verbatim from the existing
// detail, because VodService::update clears any array key that is not submitted
// (missing-field retention); the update plan therefore re-submits them so the
// ingest never wipes fields it did not touch.
//
// This package is a pure, self-contained slice: it reads no database, cache or
// network. The player/downloader registry filtering of incoming source groups
// (CollectIngestService::incomingGroups) and the actual VodService::update call
// belong to the ingest pipeline, not here; the pipeline passes the already
// parsed, registry-filtered groups as UpdateInput.IncomingPlay/IncomingDown.
package updates

import "strings"

// Mid constants, mirroring v11 CollectIngestService (MID_VOD..MID_WEBSITE) and
// CollectRuleLetters::MID_COMMENT.
const (
	MidVOD     = 1
	MidArt     = 2
	MidActor   = 8
	MidRole    = 9
	MidWebsite = 11
	MidManga   = 12
	MidComment = 13
)

// Item is one normalized collected entry (v11 `array<string,string>`). Unknown
// keys are ignored; missing keys read as "".
type Item map[string]string

// SourceURL is one episode/address inside a source group.
type SourceURL struct {
	Name string
	URL  string
}

// Source is one play/download source group as carried in the vod detail
// (flag + urls). sid/nid are the persistence layer's concern and are not part
// of the merge decision (v11 mergeSources reads only flag and urls).
type Source struct {
	Flag string
	URLs []SourceURL
}

// Group is one already-parsed, registry-filtered incoming source group. The
// ingest pipeline produces it from play_from/play_url (or down_*) via
// CollectIngestService::incomingGroups; flag order is preserved.
type Group struct {
	Flag string
	URLs []SourceURL
}

// Persons is the persons map of a vod detail (v11 detail['persons']).
type Persons struct {
	Actor    []string
	Director []string
	Writer   []string
	Behind   []string
}

// Plot is one parsed episode plot (v11 planVodUpdate plots).
type Plot struct {
	Name   string
	Detail string
}

// Detail is the subset of a vod detail that planVodUpdate reads. Scalar values
// use the storage-side types the PHP code compares against ((int)/(string)).
type Detail struct {
	Serial      string // serial（连载数，字符串）
	Remarks     string
	Year        int
	Area        string
	Lang        string
	Pic         string
	Content     string
	Sub         string
	Version     string
	State       string
	Blurb       string
	TV          string
	Weekday     string
	Total       int
	IsEnd       int // is_end
	PlaySources []Source
	DownSources []Source
	Persons     Persons
	Plots       []Plot
	Tags        []string
	Classes     []string
}

// Options carries optional injections whose real implementations live outside
// this pure slice.
type Options struct {
	// Purify sanitizes item content for the "changed" comparison of the `k`
	// (content) letter (v11 HtmlSanitizer::purify). When nil the raw content is
	// compared verbatim. The value written to the payload is always the raw item
	// content, matching v11 (only the comparison is sanitized).
	Purify func(string) string
}

// UpdateInput is the full input for PlanVodUpdate.
type UpdateInput struct {
	// Letters is the uprule already filtered to the valid letters for the mid
	// (see FilterUprule); v11 array_intersect(uprule, CollectRuleLetters::uprule).
	Letters []string
	Item    Item
	Detail  Detail

	// IncomingPlay / IncomingDown are the parsed, registry-filtered incoming
	// source groups (nil means "no incoming groups this run"; the existing
	// groups are then retained verbatim). See package doc.
	IncomingPlay []Group
	IncomingDown []Group
	URLRole      int // 0 replace / 1 union (v11 urlrole)
	Options      Options
}

// Plan is the result of PlanVodUpdate. Scalar fields are pointers: nil means
// the field is not in the update payload (unchanged). Array fields are always
// present — either retained from the detail or replaced — so a caller that
// clears unsubmitted array keys never wipes fields the ingest did not touch.
type Plan struct {
	Serial  *string
	Remarks *string
	Year    *int
	Area    *string
	Lang    *string
	Pic     *string
	Content *string
	Sub     *string
	Version *string
	State   *string
	Blurb   *string
	TV      *string
	Weekday *string
	Total   *int
	IsEnd   *int

	PlaySources []Source
	DownSources []Source
	Persons     Persons
	Plots       []Plot
	Tags        []string
	Classes     []string

	Changed     bool // at least one field changed; v11 plan['changed']
	PicChanged  bool // the pic (letter j) actually changed
	URLsChanged bool // the play source list (letter a) actually changed
}

// UpruleLetters returns the valid uprule letters for a content type, mirroring
// v11 CollectRuleLetters::uprule. vod a–w, art a–f, manga a; actor/role/website
// and the comment pseudo-mid are listed for completeness but are not updated by
// PlanVodUpdate (they go through ExtendedContentIngestService /
// CommentIngestService).
func UpruleLetters(mid int) []string {
	switch mid {
	case MidVOD:
		return []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m", "n", "o", "p", "q", "r", "s", "t", "u", "v", "w"}
	case MidArt:
		return []string{"a", "b", "c", "d", "e", "f"}
	case MidManga:
		return []string{"a"}
	case MidActor:
		return []string{"a", "b", "c", "d", "e"}
	case MidRole:
		return []string{"a", "b", "c"}
	case MidWebsite:
		return []string{"a", "b", "c", "d", "e"}
	case MidComment:
		return []string{"a"}
	default:
		return nil
	}
}

// FilterUprule returns the configured letters that are valid for mid, in the
// configured order, de-duplicated. It mirrors v11
// array_values(array_intersect($uprule, CollectRuleLetters::uprule($mid))).
func FilterUprule(mid int, configured []string) []string {
	valid := make(map[string]struct{})
	for _, l := range UpruleLetters(mid) {
		valid[l] = struct{}{}
	}
	seen := make(map[string]struct{}, len(configured))
	out := make([]string, 0, len(configured))
	for _, l := range configured {
		if _, ok := valid[l]; !ok {
			continue
		}
		if _, ok := seen[l]; ok {
			continue
		}
		seen[l] = struct{}{}
		out = append(out, l)
	}
	return out
}

// Filled mirrors v11 CollectIngestService::filled: PHP !empty on a string —
// the empty string and the literal "0" are both treated as empty.
func Filled(s string) bool {
	s = strings.TrimSpace(s)
	return s != "" && s != "0"
}

// PicReplaceable mirrors v11 picReplaceable: a new non-empty picture replaces
// the old one only when the old picture is empty or still a remote http(s) URL
// (not yet localized), and then only when the values differ or the old value
// carries the "#err" failure marker.
func PicReplaceable(newPic, oldPic string) bool {
	if newPic == "" {
		return false
	}
	if oldPic != "" && !strings.HasPrefix(oldPic, "http") {
		return false
	}
	return newPic != oldPic || strings.Contains(oldPic, "#err")
}

// PlanVodUpdate computes the field-level update plan for one matched vod item
// (v11 CollectIngestService::planVodUpdate). It never fails: it is a pure
// value transformation.
func PlanVodUpdate(in UpdateInput) Plan {
	d := in.Detail
	p := Plan{
		PlaySources: d.PlaySources,
		DownSources: d.DownSources,
		Persons:     d.Persons,
		Plots:       d.Plots,
		Tags:        d.Tags,
		Classes:     d.Classes,
	}

	has := func(letter string) bool {
		for _, l := range in.Letters {
			if l == letter {
				return true
			}
		}
		return false
	}

	// a: play source merge; b: down source merge (v10 :991-1044, :1061-1111).
	if has("a") {
		if merged, ok := MergeSources(d.PlaySources, in.IncomingPlay, in.URLRole); ok {
			p.PlaySources = merged
			p.Changed = true
			p.URLsChanged = true
		}
	}
	if has("b") {
		if merged, ok := MergeSources(d.DownSources, in.IncomingDown, in.URLRole); ok {
			p.DownSources = merged
			p.Changed = true
		}
	}

	// c: serial（连载数）— intval, max when both are integers.
	if has("c") {
		n := intval(itemGet(in.Item, "serial"))
		if n > 0 {
			value := n
			if isDigits(d.Serial) && intval(d.Serial) > value {
				value = intval(d.Serial)
			}
			if s := itoa(value); s != d.Serial {
				p.Serial = &s
				p.Changed = true
			}
		}
	}

	// Scalar strings gated by one letter: new value must be filled and differ.
	newString := func(letter, field, old string) {
		value := strings.TrimSpace(itemGet(in.Item, field))
		if has(letter) && Filled(value) && value != old {
			setStringField(&p, field, value)
			p.Changed = true
		}
	}
	newString("d", "remarks", d.Remarks)
	newString("h", "area", d.Area)
	newString("i", "lang", d.Lang)
	newString("m", "sub", d.Sub)
	newString("p", "version", d.Version)
	newString("q", "state", d.State)
	newString("s", "tv", d.TV)
	newString("t", "weekday", d.Weekday)

	// e/f/o: persons (director/actor/writer) via splitList.
	for _, r := range []struct{ letter, role string }{
		{"e", "director"}, {"f", "actor"}, {"o", "writer"},
	} {
		names := SplitList(itemGet(in.Item, r.role))
		if has(r.letter) && len(names) > 0 && !strSliceEq(names, personField(d.Persons, r.role)) {
			setPersonField(&p.Persons, r.role, names)
			p.Changed = true
		}
	}

	// g: year — only a clean digit string updates (v11 $year derived via
	// ctype_digit in doIngest).
	if raw := itemGet(in.Item, "year"); isDigits(raw) {
		year := intval(raw)
		if has("g") && year > 0 && year != d.Year {
			y := year
			p.Year = &y
			p.Changed = true
		}
	}

	// j: pic.
	if has("j") && PicReplaceable(itemGet(in.Item, "pic"), d.Pic) {
		v := itemGet(in.Item, "pic")
		p.Pic = &v
		p.Changed = true
		p.PicChanged = true
	}

	// k: content — compare sanitized, write raw (v11).
	if has("k") && Filled(itemGet(in.Item, "content")) {
		raw := itemGet(in.Item, "content")
		cmp := raw
		if in.Options.Purify != nil {
			cmp = in.Options.Purify(raw)
		}
		if cmp != d.Content {
			p.Content = &raw
			p.Changed = true
		}
	}

	// l: tags via splitList.
	if has("l") {
		tags := SplitList(itemGet(in.Item, "tag"))
		if len(tags) > 0 && !strSliceEq(tags, d.Tags) {
			p.Tags = tags
			p.Changed = true
		}
	}

	// n: classes merge with old values (mac_txt_merge), not overwrite.
	if has("n") {
		classes := SplitList(itemGet(in.Item, "class"))
		merged := mergeUnique(d.Classes, classes)
		if len(classes) > 0 && !strSliceEq(merged, d.Classes) {
			p.Classes = merged
			p.Changed = true
		}
	}

	// r: blurb, falling back to the first 100 chars of stripped content.
	if has("r") {
		blurb := strings.TrimSpace(itemGet(in.Item, "blurb"))
		if blurb == "" {
			blurb = firstRunes(strings.TrimSpace(stripTags(itemGet(in.Item, "content"))), 100)
		}
		if Filled(blurb) && blurb != d.Blurb {
			p.Blurb = &blurb
			p.Changed = true
		}
	}

	// u: total, capped at 16777215 (the column width).
	if has("u") {
		total := intval(itemGet(in.Item, "total"))
		if total > 0 && total != d.Total {
			v := total
			if v > 16777215 {
				v = 16777215
			}
			p.Total = &v
			p.Changed = true
		}
	}

	// v: isend — a missing field must not reset the finished flag to 0.
	if has("v") {
		raw := strings.TrimSpace(itemGet(in.Item, "isend"))
		if raw != "" {
			isEnd := 0
			if intval(raw) != 0 {
				isEnd = 1
			}
			if isEnd != d.IsEnd {
				v := isEnd
				p.IsEnd = &v
				p.Changed = true
			}
		}
	}

	// w: plots via parsePlots ($$$-separated name/detail pairs).
	if has("w") {
		plots := ParsePlots(itemGet(in.Item, "plot_name"), itemGet(in.Item, "plot_detail"))
		if len(plots) > 0 && !strSliceEq(plotNames(plots), plotNames(d.Plots)) {
			p.Plots = plots
			p.Changed = true
		}
	}

	return p
}

// MergeSources merges the incoming groups into the existing source list and
// reports whether anything changed (v11 mergeSources). New flags are appended;
// for a flag already present, urlrole 0 replaces its URLs and urlrole 1 takes
// the union (deduped by name+url, existing first). Groups whose flag is absent
// from the incoming list are retained verbatim. The returned slice never shares
// backing storage with existing: PHP arrays are copy-on-write, so v11's
// `$result = $existing` cannot alias the caller's detail, and neither may this
// Go slice. Every retained group's URLs are deep-copied so in-place mutation of
// the returned plan cannot corrupt the caller's Detail (and vice versa).
func MergeSources(existing []Source, incoming []Group, urlrole int) ([]Source, bool) {
	result := make([]Source, len(existing))
	for i := range existing {
		result[i] = existing[i]
		result[i].URLs = cloneURLs(existing[i].URLs)
	}
	changed := false

	for _, group := range incoming {
		pos := -1
		for i := range result {
			if result[i].Flag == group.Flag {
				pos = i
				break
			}
		}
		if pos == -1 {
			result = append(result, Source{Flag: group.Flag, URLs: cloneURLs(group.URLs)})
			changed = true
			continue
		}

		old := result[pos].URLs
		next := cloneURLs(group.URLs)
		if urlrole == 1 {
			next = unionURLs(old, group.URLs)
		}
		if !urlsEqual(old, next) {
			result[pos].URLs = next
			changed = true
		}
	}

	return result, changed
}

func itemGet(item Item, key string) string {
	return item[key]
}

func setStringField(p *Plan, field, value string) {
	switch field {
	case "remarks":
		p.Remarks = &value
	case "area":
		p.Area = &value
	case "lang":
		p.Lang = &value
	case "sub":
		p.Sub = &value
	case "version":
		p.Version = &value
	case "state":
		p.State = &value
	case "tv":
		p.TV = &value
	case "weekday":
		p.Weekday = &value
	}
}

func personField(p Persons, role string) []string {
	switch role {
	case "actor":
		return p.Actor
	case "director":
		return p.Director
	case "writer":
		return p.Writer
	default:
		return nil
	}
}

func setPersonField(p *Persons, role string, names []string) {
	switch role {
	case "actor":
		p.Actor = names
	case "director":
		p.Director = names
	case "writer":
		p.Writer = names
	}
}
