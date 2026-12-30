// Package mangapage implements the MANGA01 manga browsing read service for the
// internal page resolve contract: the real GORM-backed manga list, detail and
// chapter projections that fill page.data.mangas for the default/kanju/lulu
// manga index/detail/chapter pages.
//
// It mirrors v11 MangaPublicService (app/common/service/MangaPublicService.php)
// and the web controller (app/web/controller/Manga.php index/show/chapter).
// Every read is a real GORM query against `manga` / `manga_i18n` /
// `manga_chapter` / `content_tag` / `content_class`; no in-memory store.
//
// Faithful v11 rules: visibility status=1 AND recycled_at IS NULL; list with
// the 16-key whitelist + popedom hidden types + list permission; detail with
// i18n overlay + tags/classes + the chapter-source TOC + password pending +
// prev/next; chapter read with (sid,nid) and the restricted blanking
// (member-group read permission + points + password). URLs are generated via
// url_rule.manga.
//
// Fail-closed: a nil AccessPolicy refuses the list type_id filter and the
// chapter read; a nil PasswordUnlock/PurchaseCheck keeps password-protected/
// chargeable content locked.
package mangapage

import (
	"context"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/unlock"
	"gorm.io/gorm"
)

const defaultLangTag = "zh-Hans"
const phpTrimChars = " \t\n\r\x00\x0B"

type Config struct {
	SiteName     string
	DefaultLang  string
	EnabledLangs []string
}

func (c Config) defaultLang() string {
	if c.DefaultLang == "" {
		return defaultLangTag
	}
	return c.DefaultLang
}

func (c Config) enabledLangs() []string {
	if len(c.EnabledLangs) == 0 {
		return []string{c.defaultLang()}
	}
	return c.EnabledLangs
}

type Service struct {
	db       *gorm.DB
	urls     *urlrule.Service
	cfg      Config
	policy   AccessPolicy
	password PasswordUnlock
	purchase PurchaseCheck
}

func New(db *gorm.DB, urls *urlrule.Service, cfg Config) *Service {
	return &Service{db: db, urls: urls, cfg: cfg}
}

func (s *Service) WithAccessPolicy(p AccessPolicy) *Service     { s.policy = p; return s }
func (s *Service) WithPasswordUnlock(p PasswordUnlock) *Service { s.password = p; return s }
func (s *Service) WithPurchaseCheck(p PurchaseCheck) *Service   { s.purchase = p; return s }

// List returns the manga index page data.
func (s *Service) List(ctx context.Context, lang string, query map[string][]string, identity Identity) (MangaData, error) {
	if err := s.requireLang(lang); err != nil {
		return MangaData{}, err
	}
	raw := newRawValues(query)
	delete(raw, "verify_token")
	lq, err := parseListQuery(raw)
	if err != nil {
		return MangaData{}, err
	}
	if lq.TypeID != nil {
		if s.policy == nil {
			return MangaData{}, ErrDependencyUnavailable
		}
		ok, err := s.policy.AllowList(ctx, identity, *lq.TypeID)
		if err != nil {
			return MangaData{}, err
		}
		if !ok {
			return MangaData{}, ErrForbidden
		}
	}
	hidden, err := s.hidden(ctx, identity)
	if err != nil {
		return MangaData{}, err
	}
	rows, total, err := s.queryList(ctx, lq, hidden)
	if err != nil {
		return MangaData{}, err
	}
	ids := make([]uint32, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	i18n, err := s.mangaI18n(ctx, ids, lang)
	if err != nil {
		return MangaData{}, err
	}
	items := make([]MangaCard, 0, len(rows))
	for _, r := range rows {
		path, err := s.buildMangaPath(ctx, r.ID, r.En)
		if err != nil {
			return MangaData{}, err
		}
		items = append(items, cardFromMangaRow(r, i18n[r.ID], path, false, nil, nil, 0))
	}
	return MangaData{
		SiteName:   s.cfg.SiteName,
		Lang:       lang,
		Module:     "manga",
		ListQuery:  listQueryMap(raw),
		Pagination: MangaPagination{Page: lq.Page, PerPage: lq.PerPage, Total: total, TotalPages: totalPages(total, lq.PerPage)},
		Items:      items,
		Alternates: s.listAlternates(queryString(listQueryMap(raw))),
	}, nil
}

// Detail returns the manga detail page data.
func (s *Service) Detail(ctx context.Context, lang, idRaw string, identity Identity) (MangaData, error) {
	if err := s.requireLang(lang); err != nil {
		return MangaData{}, err
	}
	id, err := parseID(idRaw)
	if err != nil {
		return MangaData{}, ErrNotFound
	}
	row, err := s.findVisibleManga(ctx, id)
	if err != nil {
		return MangaData{}, err
	}
	if row == nil {
		return MangaData{}, ErrNotFound
	}
	i18n, err := s.mangaI18n(ctx, []uint32{id}, lang)
	if err != nil {
		return MangaData{}, err
	}
	tr := i18n[id]
	path, err := s.buildMangaPath(ctx, id, row.En)
	if err != nil {
		return MangaData{}, err
	}
	tags, err := s.namesFor(ctx, id, "content_tag", "tag", "tag_id")
	if err != nil {
		return MangaData{}, err
	}
	classes, err := s.namesFor(ctx, id, "content_class", "class", "class_id")
	if err != nil {
		return MangaData{}, err
	}
	chRows, err := s.chapterRows(ctx, id)
	if err != nil {
		return MangaData{}, err
	}
	sources := buildChapterSources(row.ChapterFrom, chRows)
	chapterCount := 0
	for _, src := range sources {
		if len(src.Chapters) > chapterCount {
			chapterCount = len(src.Chapters)
		}
	}
	typeRef, err := s.resolveTypeRef(ctx, row.TypeID, lang)
	if err != nil {
		return MangaData{}, err
	}
	prevNext, err := s.prevNext(ctx, id, row.TypeID, lang)
	if err != nil {
		return MangaData{}, err
	}

	card := cardFromMangaRow(*row, tr, path, true, overlayNames(tr.Tag, tags), overlayNames(tr.Class, classes), chapterCount)
	password := s.detailPassword(ctx, *row, identity)
	card.AccessRestricted = password != nil && password.Pending

	translated, err := s.translatedLangs(ctx, id)
	if err != nil {
		return MangaData{}, err
	}

	return MangaData{
		SiteName:       s.cfg.SiteName,
		Lang:           lang,
		Manga:          &card,
		Type:           &typeRef,
		ChapterSources: sources,
		PrevNext:       &prevNext,
		Password:       password,
		Alternates:     s.detailAlternates(translated, path),
	}, nil
}

// Chapter returns the manga chapter read page data.
func (s *Service) Chapter(ctx context.Context, lang, idRaw string, sid, nid int, identity Identity) (MangaData, error) {
	if err := s.requireLang(lang); err != nil {
		return MangaData{}, err
	}
	id, err := parseID(idRaw)
	if err != nil {
		return MangaData{}, ErrNotFound
	}
	row, err := s.findVisibleManga(ctx, id)
	if err != nil {
		return MangaData{}, err
	}
	if row == nil {
		return MangaData{}, ErrNotFound
	}
	i18n, err := s.mangaI18n(ctx, []uint32{id}, lang)
	if err != nil {
		return MangaData{}, err
	}
	tr := i18n[id]
	path, err := s.buildMangaPath(ctx, id, row.En)
	if err != nil {
		return MangaData{}, err
	}
	chRows, err := s.chapterRows(ctx, id)
	if err != nil {
		return MangaData{}, err
	}
	sources := buildChapterSources(row.ChapterFrom, chRows)

	// locate (sid, nid).
	var source *MangaChapterSource
	var idx = -1
	for i := range sources {
		if sources[i].Sid == sid {
			source = &sources[i]
			for j := range source.Chapters {
				if source.Chapters[j].Nid == nid {
					idx = j
					break
				}
			}
			break
		}
	}
	if source == nil || idx < 0 {
		return MangaData{}, ErrNotFound
	}

	// find the raw chapter row for pages/url.
	var raw *mangaChapterRow
	for _, r := range chRows {
		if int(r.Sid) == sid && int(r.Nid) == nid {
			cp := r
			raw = &cp
			break
		}
	}

	restricted, err := s.isBlocked(ctx, *row, identity, sid, nid)
	if err != nil {
		return MangaData{}, err
	}

	chapter := MangaChapterRead{Sid: sid, Nid: nid, SourceName: source.Name, Name: source.Chapters[idx].Name, Restricted: restricted}
	if !restricted && raw != nil {
		chapter.URL = raw.URL
		chapter.Pages = parsePages(raw.Pages)
	}
	if idx > 0 {
		c := source.Chapters[idx-1]
		chapter.Prev = &MangaChapterMeta{Nid: c.Nid, Name: c.Name}
	}
	if idx+1 < len(source.Chapters) {
		c := source.Chapters[idx+1]
		chapter.Next = &MangaChapterMeta{Nid: c.Nid, Name: c.Name}
	}

	typeRef, err := s.resolveTypeRef(ctx, row.TypeID, lang)
	if err != nil {
		return MangaData{}, err
	}
	card := cardFromMangaRow(*row, tr, path, true, nil, nil, len(sources))
	popedom := 0
	if !restricted {
		popedom = 1
	}

	translated, err := s.translatedLangs(ctx, id)
	if err != nil {
		return MangaData{}, err
	}

	return MangaData{
		SiteName:   s.cfg.SiteName,
		Lang:       lang,
		Manga:      &card,
		Type:       &typeRef,
		Chapter:    &chapter,
		Param:      &MangaParam{Sid: sid, Nid: nid},
		Popedom:    &popedom,
		Alternates: s.detailAlternates(translated, path),
	}, nil
}

func (s *Service) isBlocked(ctx context.Context, row mangaRow, identity Identity, sid, nid int) (bool, error) {
	if s.policy == nil {
		return true, ErrDependencyUnavailable
	}
	pointsLocked := row.Points > 0
	if !pointsLocked && row.PointsDetail > 0 {
		whole, err := unlock.Pricing(ctx, s.db, unlock.MidManga)
		if err != nil {
			return true, err
		}
		pointsLocked = !whole
	}
	if pointsLocked {
		exempt, err := s.policy.IsPointsExempt(ctx, identity)
		if err != nil {
			return true, err
		}
		if !exempt && !s.isPurchased(ctx, identity, int32(row.ID), sid, nid) {
			return true, nil
		}
	}
	allowed, err := s.policy.AllowRead(ctx, identity, int32(row.TypeID))
	if err != nil || !allowed {
		return true, err
	}
	if row.Pwd != "" {
		unlocked, err := s.passwordUnlocked(ctx, int32(row.ID), identity)
		if err != nil {
			return false, err
		}
		return !unlocked, nil
	}
	return false, nil
}

func (s *Service) isPurchased(ctx context.Context, identity Identity, mangaID int32, sid, nid int) bool {
	if s.purchase == nil {
		return false
	}
	ok, err := s.purchase.IsPurchased(ctx, identity, mangaID, sid, nid)
	if err != nil {
		return false
	}
	return ok
}

func (s *Service) passwordUnlocked(ctx context.Context, mangaID int32, identity Identity) (bool, error) {
	if s.password == nil {
		return false, nil
	}
	return s.password.IsUnlocked(ctx, mangaID, identity)
}

func (s *Service) detailPassword(ctx context.Context, row mangaRow, identity Identity) *MangaPassword {
	if row.Pwd == "" {
		return nil
	}
	pending := true
	if s.password != nil {
		if unlocked, err := s.password.IsUnlocked(ctx, int32(row.ID), identity); err == nil {
			pending = !unlocked
		}
	}
	text := ""
	if row.PwdURL == "" {
		text = row.Pwd
	}
	return &MangaPassword{Pending: pending, URL: row.PwdURL, Text: text}
}

func (s *Service) hidden(ctx context.Context, identity Identity) ([]int32, error) {
	if s.policy == nil {
		return nil, nil
	}
	return s.policy.HiddenTypeIDs(ctx, identity)
}

func (s *Service) listAlternates(qs string) []MangaAlternate {
	out := make([]MangaAlternate, 0, len(s.cfg.enabledLangs()))
	for _, alt := range s.cfg.enabledLangs() {
		path := "/manga"
		if alt != s.cfg.defaultLang() {
			path = "/" + alt + "/manga"
		}
		href := path
		if qs != "" {
			href = path + "?" + qs
		}
		out = append(out, MangaAlternate{Lang: alt, Href: href})
	}
	return out
}

func (s *Service) detailAlternates(translated []string, contentPath string) []MangaAlternate {
	enabled := map[string]bool{}
	for _, l := range s.cfg.enabledLangs() {
		enabled[l] = true
	}
	out := make([]MangaAlternate, 0, len(translated))
	for _, alt := range translated {
		if !enabled[alt] {
			continue
		}
		href := contentPath
		if alt != s.cfg.defaultLang() {
			href = "/" + alt + contentPath
		}
		out = append(out, MangaAlternate{Lang: alt, Href: href})
	}
	return out
}

func (s *Service) requireLang(lang string) error {
	if lang == "" {
		lang = s.cfg.defaultLang()
	}
	for _, l := range s.cfg.enabledLangs() {
		if l == lang {
			return nil
		}
	}
	return ErrNotFound
}

func parseID(raw string) (uint32, error) {
	if raw == "" {
		return 0, ErrNotFound
	}
	n, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || n == 0 {
		return 0, ErrNotFound
	}
	return uint32(n), nil
}

func totalPages(total int64, perPage int) int {
	if perPage <= 0 {
		return 0
	}
	return int((total + int64(perPage) - 1) / int64(perPage))
}

// --- list query parsing (mirrors artpage) ---

func PageQueryKeys() []string { return append([]string(nil), listQueryKeys...) }

var listQueryKeys = []string{"type_id", "letter", "class", "tag", "author", "is_vip", "age_rating", "level", "order", "page", "per_page", "wd", "sort", "ids", "tid", "name"}
var listQueryKeySet = func() map[string]bool {
	m := make(map[string]bool, len(listQueryKeys))
	for _, k := range listQueryKeys {
		m[k] = true
	}
	return m
}()

var pageQueryKeys = []string{"type_id", "letter", "class", "tag", "author", "is_vip", "age_rating", "level", "order", "page", "per_page", "wd", "sort", "ids", "tid", "name"}
var pagingKeys = map[string]bool{"page": true, "per_page": true}

type rawValues map[string]string

func newRawValues(q map[string][]string) rawValues {
	out := make(rawValues, len(q))
	for k, vs := range q {
		if len(vs) > 0 {
			out[k] = vs[0]
		}
	}
	return out
}

func parseListQuery(q rawValues) (listQuery, error) {
	for k := range q {
		if !listQueryKeySet[k] {
			return listQuery{}, ErrValidationFailed
		}
	}
	page := intValue(q, "page", 1)
	if page < 1 || page > 1_000_000_000 {
		return listQuery{}, ErrValidationFailed
	}
	perPage := intValue(q, "per_page", 20)
	if perPage < 1 || perPage > 100 {
		return listQuery{}, ErrValidationFailed
	}
	lq := listQuery{Page: page, PerPage: perPage, Order: orderValue(q), Sort: sortValue(q)}
	if v, ok := q["type_id"]; ok {
		n, err := strconv.ParseInt(v, 10, 32)
		if err != nil || n <= 0 {
			return listQuery{}, ErrValidationFailed
		}
		x := int32(n)
		lq.TypeID = &x
	}
	if v, ok := q["tid"]; ok {
		if n, err := strconv.ParseInt(v, 10, 32); err == nil && n > 0 {
			x := int32(n)
			if lq.TypeID == nil {
				lq.TypeID = &x
			}
			lq.Tid = &x
		}
	}
	if v, ok := q["wd"]; ok {
		if wd := strings.Trim(v, phpTrimChars); wd != "" {
			lq.WD = &wd
		}
	}
	if v, ok := q["author"]; ok {
		lq.Author = &v
	}
	if v, ok := q["class"]; ok {
		lq.Class = &v
	}
	if v, ok := q["tag"]; ok {
		lq.Tag = &v
	}
	if v, ok := q["is_vip"]; ok {
		if n, err := strconv.Atoi(v); err == nil {
			x := int32(n)
			lq.IsVip = &x
		}
	}
	if v, ok := q["age_rating"]; ok {
		if n, err := strconv.Atoi(v); err == nil {
			x := int32(n)
			lq.Age = &x
		}
	}
	lq.Letters = parseLetter(q)
	lq.Levels = parseLevels(q)
	lq.IDs = parseIDs(q)
	lq.Names = parseCommaIN(q, "name")
	return lq, nil
}

func intValue(q rawValues, key string, def int) int {
	if v, ok := q[key]; ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return def
}

func orderValue(q rawValues) string {
	v, ok := q["order"]
	if !ok || v == "" {
		return "time"
	}
	switch v {
	case "rnd", "time", "time_add", "id", "hits", "hits_day", "hits_week", "hits_month", "score", "up", "down", "level":
		return v
	default:
		return "time"
	}
}

func sortValue(q rawValues) string {
	if v, ok := q["sort"]; ok && v == "asc" {
		return "asc"
	}
	return "desc"
}

func parseLetter(q rawValues) []string {
	v, ok := q["letter"]
	if !ok || v == "" {
		return nil
	}
	if len(v) >= 3 && v[0] == '0' && v[2] == '9' {
		out := make([]string, 10)
		for i := 0; i < 10; i++ {
			out[i] = strconv.Itoa(i)
		}
		return out
	}
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	seen := map[string]bool{}
	for _, p := range parts {
		p = strings.ToUpper(strings.TrimSpace(p))
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

func parseLevels(q rawValues) []int {
	v, ok := q["level"]
	if !ok || v == "" {
		return nil
	}
	if v == "all" {
		out := make([]int, 9)
		for i := range out {
			out[i] = i + 1
		}
		return out
	}
	parts := strings.Split(v, ",")
	out := make([]int, 0, len(parts))
	seen := map[int]bool{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if n, err := strconv.Atoi(p); err == nil && n >= 0 && n <= 9 && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

func parseIDs(q rawValues) []int32 {
	v, ok := q["ids"]
	if !ok || v == "" || v == "all" {
		return nil
	}
	parts := strings.Split(v, ",")
	out := make([]int32, 0, len(parts))
	seen := map[int32]bool{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if n, err := strconv.ParseInt(p, 10, 32); err == nil && n > 0 && !seen[int32(n)] {
			seen[int32(n)] = true
			out = append(out, int32(n))
		}
	}
	return out
}

func parseCommaIN(q rawValues, key string) []string {
	v, ok := q[key]
	if !ok || v == "" {
		return nil
	}
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	seen := map[string]bool{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

func listQueryMap(q rawValues) map[string]string {
	out := map[string]string{}
	for _, k := range pageQueryKeys {
		if pagingKeys[k] {
			continue
		}
		if v, ok := q[k]; ok && v != "" {
			out[k] = v
		}
	}
	return out
}

func queryString(m map[string]string) string {
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(urlQueryEscape(m[k]))
	}
	return b.String()
}

func urlQueryEscape(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0xf])
		}
	}
	return b.String()
}
