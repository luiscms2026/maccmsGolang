package meilisync

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Row is one content row keyed by column name, mirroring v11's
// `Db::name($table)->find()` result (array<string,mixed>). Values are whatever
// the storage adapter produced (string, int, int64, float64, time.Time, nil,
// ...). The mapper only reads the columns it documents; unknown columns are
// ignored. Column access is defensive: an absent/mis-typed column yields the
// zero value, matching v11's null-coalescing reads (empty string / zero on
// absence).
type Row map[string]any

// Person is one vod_person row used by the vod document (actors/directors/
// writers/crew), mirroring v11's `field(['role','name'])` projection.
type Person struct {
	Role int
	Name string
}

// TaxonomyReader supplies tag/class names for a content row via the shared
// content_tag/content_class foreign keys (v11 ContentTaxonomyReader).
type TaxonomyReader interface {
	// TagNames returns the tag names for (mid,rid) ordered by content_tag.sort.
	TagNames(ctx context.Context, mid, rid int) ([]string, error)
	// ClassNames returns the class names for (mid,rid) ordered by sort.
	ClassNames(ctx context.Context, mid, rid int) ([]string, error)
}

// PersonReader supplies the vod_person rows for a vod, ordered role ASC then
// sort ASC (v11 MeiliDocumentMapper::vodExtra / vodActorsAndDirectors).
type PersonReader interface {
	Persons(ctx context.Context, vodID int) ([]Person, error)
}

// VariantsFunc converts text between traditional/simplified Chinese, mirroring
// v11 ChineseVariants::t2s / s2t (issue #250). toSimplified=true requests
// traditional→simplified, false requests simplified→traditional. Text with no
// Han characters is returned unchanged. A nil func means the variant table is
// not wired yet and yields "" (the mapper then stores no variant).
type VariantsFunc func(text string, toSimplified bool) string

// PinyinFunc transliterates text into pinyin, mirroring v11 Pinyin::get with
// retFormat "all" (full=true) or "first" (full=false, initials only). It trims,
// keeps ASCII letters/digits, maps known non-ASCII runes through the table and
// drops the rest plus the v11 separator set; the result may be empty. A nil
// func means the pinyin table is not wired yet and yields "".
type PinyinFunc func(text string, full bool) string

// MeiliDocumentMapper maps one content row into a Meili document, mirroring
// v11 MeiliDocumentMapper (MeiliDocumentMapper.php:154). The simplified/
// traditional variants and pinyin fields are supplied through the VariantsFunc
// / PinyinFunc boundaries so the package stays testable without the real
// OpenCC/pinyin tables; tags/classes and vod persons go through the
// TaxonomyReader / PersonReader boundaries.
type MeiliDocumentMapper struct {
	taxonomy TaxonomyReader
	persons  PersonReader
	variants VariantsFunc
	pinyin   PinyinFunc
}

// MapperOption customizes a MeiliDocumentMapper.
type MapperOption func(*MeiliDocumentMapper)

// WithTaxonomy wires the tag/class name reader. A nil reader yields empty
// tag/class slices.
func WithTaxonomy(r TaxonomyReader) MapperOption {
	return func(m *MeiliDocumentMapper) { m.taxonomy = r }
}

// WithPersons wires the vod_person reader. A nil reader yields empty persons.
func WithPersons(r PersonReader) MapperOption { return func(m *MeiliDocumentMapper) { m.persons = r } }

// WithVariants wires the simplified/traditional converter. A nil func disables
// variant fields.
func WithVariants(f VariantsFunc) MapperOption {
	return func(m *MeiliDocumentMapper) { m.variants = f }
}

// WithPinyin wires the pinyin transliterator. A nil func disables pinyin fields.
func WithPinyin(f PinyinFunc) MapperOption { return func(m *MeiliDocumentMapper) { m.pinyin = f } }

// NewDocumentMapper returns a MeiliDocumentMapper with the given options.
func NewDocumentMapper(opts ...MapperOption) *MeiliDocumentMapper {
	m := &MeiliDocumentMapper{}
	for _, o := range opts {
		o(m)
	}
	return m
}

// hasType are the modules whose table carries type_id/type_id_1 (v11
// MeiliDocumentMapper::HAS_TYPE).
var hasType = map[int]bool{MidVod: true, MidArt: true, MidActor: true, MidWebsite: true, MidManga: true}

// hasLocked are the modules carrying is_locked (all but topic, v11
// MeiliDocumentMapper::HAS_LOCKED).
var hasLocked = map[int]bool{MidVod: true, MidArt: true, MidActor: true, MidRole: true, MidWebsite: true, MidManga: true}

// IsVisible reports whether a content row is publicly visible under the shared
// 02/03 visibility口径: status=1 and not recycled (recycled_at IS NULL). This
// is the predicate the sync service uses to decide upsert vs delete.
func (m *MeiliDocumentMapper) IsVisible(row Row) bool {
	return intOf(row["status"]) == 1 && isNull(row["recycled_at"])
}

// Map converts one content row into its Meili document. It returns an error
// when a taxonomy or vod_person read fails; the sync service catches and logs
// it (never surfaced to the content caller). Unknown mids still produce the
// seven-type envelope without any per-type extras (v11's `default => $doc`).
func (m *MeiliDocumentMapper) Map(ctx context.Context, mid int, row Row) (map[string]any, error) {
	rid := intOf(row["id"])

	doc := map[string]any{
		"id":           DocumentID(mid, rid),
		"mid":          mid,
		"rid":          rid,
		"name":         strOf(row["name"]),
		"sub":          strOf(row["sub"]),
		"en":           strOf(row["en"]),
		"blurb":        strOf(row["blurb"]),
		"content_text": contentText(strOf(row["content"])),
		"letter":       strOf(row["letter"]),
		"level":        intOf(row["level"]),
		"status":       intOf(row["status"]),
		"score":        floatOf(row["score"]),
		"hits":         intOf(row["hits"]),
		"hits_day":     intOf(row["hits_day"]),
		"hits_week":    intOf(row["hits_week"]),
		"hits_month":   intOf(row["hits_month"]),
		"created_at":   timestampOf(row["created_at"]),
		"updated_at":   timestampOf(row["updated_at"]),
	}

	tags, err := m.tagNames(ctx, mid, rid)
	if err != nil {
		return nil, err
	}
	classes, err := m.classNames(ctx, mid, rid)
	if err != nil {
		return nil, err
	}
	doc["tags"] = tags
	doc["classes"] = classes

	name := doc["name"].(string)
	sub := doc["sub"].(string)

	// issue #250: store both variants of the searchable Chinese text; when the
	// text has no Han characters or the conversion is a no-op, store "" so no
	// space is wasted.
	doc["name_t2s"] = m.variantOf(name, true)
	doc["name_s2t"] = m.variantOf(name, false)
	doc["sub_t2s"] = m.variantOf(sub, true)
	doc["sub_s2t"] = m.variantOf(sub, false)
	doc["tags_t2s"] = variantSlice(tags, m.variantOf, true)
	doc["tags_s2t"] = variantSlice(tags, m.variantOf, false)

	// issue #519: pinyin search fields. Only vod needs the person-derived
	// "extra" text, so fetch persons once and share with vodExtra.
	var persons []Person
	if mid == MidVod {
		persons, err = m.personList(ctx, rid)
		if err != nil {
			return nil, err
		}
	}
	for k, v := range m.pinyinDoc(mid, row, doc, persons) {
		doc[k] = v
	}

	if hasType[mid] {
		doc["type_id"] = intOf(row["type_id"])
		doc["type_id_1"] = intOf(row["type_id_1"])
	}
	if hasLocked[mid] {
		doc["is_locked"] = intOf(row["is_locked"])
	}

	var extra map[string]any
	switch mid {
	case MidVod:
		extra = m.vodExtra(row, persons)
	case MidTopic:
		extra = m.topicExtra(row)
	case MidActor:
		extra = m.actorExtra(row)
	case MidRole:
		extra = m.roleExtra(row)
	case MidWebsite:
		extra = m.websiteExtra(row)
	case MidManga:
		extra = m.mangaExtra(row)
	}
	for k, v := range extra {
		doc[k] = v
	}
	return doc, nil
}

func (m *MeiliDocumentMapper) tagNames(ctx context.Context, mid, rid int) ([]string, error) {
	if m.taxonomy == nil {
		return []string{}, nil
	}
	return m.taxonomy.TagNames(ctx, mid, rid)
}

func (m *MeiliDocumentMapper) classNames(ctx context.Context, mid, rid int) ([]string, error) {
	if m.taxonomy == nil {
		return []string{}, nil
	}
	return m.taxonomy.ClassNames(ctx, mid, rid)
}

func (m *MeiliDocumentMapper) personList(ctx context.Context, vodID int) ([]Person, error) {
	if m.persons == nil {
		return nil, nil
	}
	return m.persons.Persons(ctx, vodID)
}

// variantOf returns the converted variant, or "" when the conversion is a
// no-op (converted == text) or the converter is not wired (v11
// MeiliDocumentMapper::variantOf).
func (m *MeiliDocumentMapper) variantOf(text string, toSimplified bool) string {
	if m.variants == nil {
		return ""
	}
	converted := m.variants(text, toSimplified)
	if converted == text {
		return ""
	}
	return converted
}

// variantSlice applies variantOf to each tag and drops empty results (v11
// `array_values(array_filter(array_map(...)))`).
func variantSlice(tags []string, conv func(string, bool) string, toSimplified bool) []string {
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		if v := conv(t, toSimplified); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// pinyinDoc builds the eight pinyin search fields (name/sub/extra/tags ×
// _py/_initials), mirroring v11 MeiliDocumentMapper::pinyinDoc. The "extra"
// source text per mid matches the v11 table (vod = actors+directors, art/manga
// = author, topic = seo_key+seo_des+remarks, actor = alias+works+remarks,
// role = actor_name, website = remarks).
func (m *MeiliDocumentMapper) pinyinDoc(mid int, row Row, doc map[string]any, persons []Person) map[string]string {
	col := func(keys ...string) string {
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = strOf(row[k])
		}
		return strings.Join(parts, " ")
	}
	tags := strings.Join(stringSlice(doc["tags"]), " ")

	var sub, extra, tagsText string
	switch mid {
	case MidVod:
		sub, extra, tagsText = col("sub"), vodActorsAndDirectors(persons), tags
	case MidArt:
		sub, extra, tagsText = col("sub"), col("author"), tags
	case MidManga:
		sub, extra, tagsText = col("sub"), col("author"), tags
	case MidTopic:
		sub, extra, tagsText = col("sub"), col("seo_key", "seo_des", "remarks"), tags
	case MidActor:
		sub, extra, tagsText = col("en"), col("alias", "works", "remarks"), tags
	case MidRole:
		sub, extra, tagsText = col("en"), col("actor_name"), ""
	case MidWebsite:
		sub, extra, tagsText = col("sub"), col("remarks"), tags
	}

	out := make(map[string]string, 8)
	for _, e := range []struct{ prefix, text string }{
		{"name", col("name")},
		{"sub", sub},
		{"extra", extra},
		{"tags", tagsText},
	} {
		full, initials := m.pinyinOf(e.text)
		out[e.prefix+"_py"] = full
		out[e.prefix+"_initials"] = initials
	}
	return out
}

// pinyinOf returns the lowercased full pinyin and initials for text (v11
// MeiliDocumentMapper::pinyinOf). A conversion failure or unwired converter
// yields ("", "").
func (m *MeiliDocumentMapper) pinyinOf(text string) (full, initials string) {
	if m.pinyin == nil {
		return "", ""
	}
	return strings.ToLower(m.pinyin(text, true)), strings.ToLower(m.pinyin(text, false))
}

// vodActorsAndDirectors joins the role=1 (actor) and role=2 (director) names
// with spaces, in role/sort order (v11 MeiliDocumentMapper::vodActorsAndDirectors).
func vodActorsAndDirectors(persons []Person) string {
	names := make([]string, 0, len(persons))
	for _, p := range persons {
		if p.Role == 1 || p.Role == 2 {
			names = append(names, p.Name)
		}
	}
	return strings.Join(names, " ")
}

// roleField maps a vod_person role to its document array field (v11
// MeiliDocumentMapper::vodExtra $roleMap).
var roleField = map[int]string{1: "actor", 2: "director", 3: "writer", 4: "crew"}

func (m *MeiliDocumentMapper) vodExtra(row Row, persons []Person) map[string]any {
	byRole := map[string][]string{"actor": {}, "director": {}, "writer": {}, "crew": {}}
	for _, p := range persons {
		if key, ok := roleField[p.Role]; ok {
			byRole[key] = append(byRole[key], p.Name)
		}
	}
	return map[string]any{
		"year":         intOf(row["year"]),
		"area":         strOf(row["area"]),
		"content_lang": strOf(row["lang"]),
		"state":        strOf(row["state"]),
		"version":      strOf(row["version"]),
		"serial":       strOf(row["serial"]),
		"weekday":      strOf(row["weekday"]),
		"is_end":       intOf(row["is_end"]),
		"copyright":    intOf(row["copyright"]),
		"total":        intOf(row["total"]),
		"actors":       byRole["actor"],
		"directors":    byRole["director"],
		"writers":      byRole["writer"],
		"crew":         byRole["crew"],
	}
}

func (m *MeiliDocumentMapper) topicExtra(row Row) map[string]any {
	return map[string]any{
		"sort":      intOf(row["sort"]),
		"mid_scope": strOf(row["mid_scope"]),
	}
}

func (m *MeiliDocumentMapper) actorExtra(row Row) map[string]any {
	return map[string]any{
		"area": strOf(row["area"]),
		"sex":  strOf(row["sex"]),
	}
}

func (m *MeiliDocumentMapper) roleExtra(row Row) map[string]any {
	return map[string]any{
		"vod_id":   intOf(row["vod_id"]),
		"actor_id": intOf(row["actor_id"]),
	}
}

func (m *MeiliDocumentMapper) websiteExtra(row Row) map[string]any {
	return map[string]any{
		"area":         strOf(row["area"]),
		"content_lang": strOf(row["lang"]),
	}
}

func (m *MeiliDocumentMapper) mangaExtra(row Row) map[string]any {
	return map[string]any{
		"age_rating":  intOf(row["age_rating"]),
		"orientation": intOf(row["orientation"]),
		"is_vip":      intOf(row["is_vip"]),
		"total":       intOf(row["total"]),
	}
}

const maxContentTextLength = 2000

var tagRe = regexp.MustCompile(`<[^>]*>`)

// contentText strips HTML tags, trims and truncates to maxContentTextLength
// runes (v11 MeiliDocumentMapper::contentText = mb_substr(trim(strip_tags($html)),
// 0, 2000)). HTML entities are not decoded, matching strip_tags.
func contentText(html string) string {
	plain := strings.TrimSpace(tagRe.ReplaceAllString(html, ""))
	return truncateRunes(plain, maxContentTextLength)
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// ——— column access helpers (defensive, mirroring v11's `?? ''` / `?? 0`) ———

func strOf(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case []byte:
		return string(t)
	default:
		return fmt.Sprint(t)
	}
}

func intOf(v any) int {
	switch t := v.(type) {
	case int:
		return t
	case int8:
		return int(t)
	case int16:
		return int(t)
	case int32:
		return int(t)
	case int64:
		return int(t)
	case uint:
		return int(t)
	case uint8:
		return int(t)
	case uint16:
		return int(t)
	case uint32:
		return int(t)
	case uint64:
		return int(t)
	case float32:
		return int(t)
	case float64:
		return int(t)
	case bool:
		if t {
			return 1
		}
		return 0
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(t))
		return n
	case json.Number:
		n, _ := strconv.Atoi(t.String())
		return n
	default:
		return 0
	}
}

func floatOf(v any) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case float32:
		return float64(t)
	case int:
		return float64(t)
	case int8:
		return float64(t)
	case int16:
		return float64(t)
	case int32:
		return float64(t)
	case int64:
		return float64(t)
	case uint:
		return float64(t)
	case uint32:
		return float64(t)
	case uint64:
		return float64(t)
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(t), 64)
		return f
	case json.Number:
		f, _ := t.Float64()
		return f
	default:
		return 0
	}
}

// timestampOf converts a created_at/updated_at column value into a unix
// timestamp, mirroring v11 MeiliDocumentMapper::toTimestamp (strtotime). It
// accepts time.Time, *time.Time, an integer unix value, or a string in a common
// datetime layout / unix form; anything else (or unparseable) yields 0.
func timestampOf(v any) int64 {
	switch t := v.(type) {
	case time.Time:
		return t.Unix()
	case *time.Time:
		if t == nil {
			return 0
		}
		return t.Unix()
	case int:
		return int64(t)
	case int64:
		return t
	case int32:
		return int64(t)
	case float64:
		return int64(t)
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return 0
		}
		for _, layout := range []string{time.RFC3339, time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02"} {
			if ts, err := time.Parse(layout, s); err == nil {
				return ts.Unix()
			}
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
		return 0
	default:
		return 0
	}
}

// isNull reports whether a column value represents SQL NULL (nil, nil pointer,
// or a zero time). The visibility predicate treats it as "not recycled".
func isNull(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case *time.Time:
		return t == nil
	case time.Time:
		return t.IsZero()
	default:
		return false
	}
}

func stringSlice(v any) []string {
	switch t := v.(type) {
	case []string:
		return t
	case nil:
		return nil
	default:
		return nil
	}
}
