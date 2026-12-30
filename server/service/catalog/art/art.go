// Package art implements the D03 article-management CRUD slice: List, Detail,
// Create and Update on the main `art` table. It reproduces the v11 ArtService
// list/detail/create/update behaviour (app/common/service/ArtService.php)
// minus the pieces owned by later slices or cross-domain wiring:
//
//   - recycle/restore/physical delete → T27 (RecycleBinService);
//   - art_i18n read/write → T28 (ContentI18nRepository): this slice never
//     touches art_i18n, so an Update cannot pollute i18n fields;
//   - dedupe/batch/import/export/generate-tags → blocked (16/14);
//   - tags/classes/relations write-back, cache/Meili/page-cache invalidation,
//     HTML sanitization, content-protocol rewrite, FormatCharGuard, URL scheme
//     guard and the strict-JSON integer form → integrator / API layer.
//
// The rules reproduced here are the ones in the task's acceptance surface:
//
//   - type_id is required on create (absent → validation_failed) and, when
//     provided, must be a positive id that hits the `type` table with
//     mid == MID (otherwise art_type_invalid); type_id_1 is derived from the
//     type's pid. On update an absent type_id keeps the current value and
//     type_id_1, so re-submitting the same type_id is idempotent.
//   - List filters out recycle-bin rows by default (recycled_at IS NULL) and
//     returns only recycled rows when recycle is requested.
//   - status is a 0/1 switch: default 0 on create, kept on update when absent,
//     and rejected with validation_failed outside {0,1}.
//   - name is required (non-empty after trim); pages (the $$$-joined
//     title/note/content columns) are required with at least one page.
//
// The package is self-contained: persistence is expressed through the Store
// interface so a later GORM adapter can plug the `art` table without touching
// this package; type existence is injected as TypeLookup (mirroring the roles
// package's VodExists/ActorExists hooks). Tests run against an in-memory store
// with synthetic values only; no database, network or real data is involved.
package art

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/article"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/taxonomy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/imageurl"
)

// MID is the article module id shared by the type / content_tag / content_class
// tables (v11 ArtService::MID).
const MID = 2

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 to 422 responses.
const (
	CodeValidationFailed = "validation_failed"
	CodeArtTypeInvalid   = "art_type_invalid"
	CodeNotFound         = "not_found"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed = errors.New("art: validation_failed")
	ErrTypeInvalid      = errors.New("art: art_type_invalid")
	ErrNotFound         = errors.New("art: not_found")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrTypeInvalid):
		return CodeArtTypeInvalid
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

// TypeRef is the minimal `type` row needed by the type_id resolution: the
// identity, the module (mid) and the parent (pid, used to derive type_id_1).
type TypeRef struct {
	ID  int32
	Mid int8
	Pid int32
}

// TypeLookup reports the type row with the given id. A nil hook skips the
// row-existence check (contract/pure-test mode); a (nil, nil) result means the
// type does not exist. The DB-backed integration layer supplies the real
// lookup.
type TypeLookup func(ctx context.Context, id int32) (*TypeRef, error)

// PinyinFunc generates a URL alias from a name (v10 Pinyin::get). It is the
// pluggable boundary for the empty-en fallback; a nil hook defaults to the
// embedded taxonomy table.
type PinyinFunc func(name string, maxLen int) string

// Screenshot is one entry of the pic_screenshot JSON column: either a bare URL
// (Name == "") or a named URL (v10 `name$url`).
type Screenshot struct {
	Name string
	URL  string
}

// Art is the full main-table row. Title/Note/Content hold the $$$-joined page
// columns (see article.Separator); RecycledAt is nil for a visible row and
// non-nil for a recycle-bin row.
type Art struct {
	ID            int32
	TypeID        int32
	TypeID1       int32
	GroupID       int32
	Name          string
	Sub           string
	En            string
	Status        int8
	Letter        string
	Color         string
	SourceName    string
	Author        string
	Pic           string
	PicThumb      string
	PicSlide      string
	PicScreenshot []Screenshot
	Blurb         string
	Remarks       string
	JumpURL       string
	Tpl           string
	Level         int8
	IsLocked      int8
	Points        int32
	PointsDetail  int32
	Hits          int32
	HitsDay       int32
	HitsWeek      int32
	HitsMonth     int32
	Up            int32
	Down          int32
	Score         float64
	ScoreAll      int32
	ScoreNum      int32
	Pwd           string
	PwdURL        string
	Title         string
	Note          string
	Content       string
	RecycledAt    *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// Recycled reports whether the row is in the recycle bin.
func (a Art) Recycled() bool { return a.RecycledAt != nil }

// PageBody is one page of the article body.
type PageBody struct {
	Title   string
	Note    string
	Content string
}

// Pages splits the $$$-joined title/note/content columns into pages, mirroring
// v11 ArtService::splitPages (the page count is the max across the three
// columns).
func (a Art) Pages() []PageBody {
	bodies := article.Split(a.Title, a.Note, a.Content)
	out := make([]PageBody, len(bodies))
	for i, b := range bodies {
		out[i] = PageBody{Title: b.Title, Note: b.Note, Content: b.Content}
	}
	return out
}

// Detail is the full article detail view: the main-table row plus its pages.
type Detail struct {
	Art
	Pages []PageBody
}

// ListItem is one row of the admin article list, matching v11 ArtService::list
// `items` (the content columns are not returned; page_count is derived from
// content only).
type ListItem struct {
	ID         int32
	TypeID     int32
	TypeID1    int32
	Name       string
	Sub        string
	Status     int8
	Level      int8
	IsLocked   int8
	Pic        string
	Author     string
	Hits       int32
	HitsDay    int32
	HitsWeek   int32
	HitsMonth  int32
	Score      float64
	PageCount  int
	UpdatedAt  time.Time
	RecycledAt *time.Time
}

// Filter is the admin list filter (ArtListFilter). All fields are optional
// (nil = no constraint). Recycle switches between the visible (false) and
// recycle-bin (true) sets. Pic is limited to "empty" here; the "external" /
// "sync_failed" values need cross-table/service wiring (disk image cleaner,
// image_sync_failure) and are left to the integrator.
type Filter struct {
	TypeID    *int32
	Level     *int8
	Status    *int8
	IsLocked  *int8
	HasPoints *int8
	Pic       *string
	Wd        *string
	Recycle   bool
}

// Query is the pagination/ordering part of List. Order is one of updated_at
// (default), id, hits, hits_day, hits_week, hits_month.
type Query struct {
	Page    int
	PerPage int
	Order   string
	Repeat  bool
}

// PageInput is one submitted page of a create/update body.
type PageInput struct {
	Title   string
	Note    string
	Content string
}

// Input is the create/update payload for the main `art` table fields. A nil
// pointer means "not submitted" (keep the current value on update, use the
// zero value on create); a non-nil pointer means "submitted with this value".
// Pages is required on both create and update (at least one page), mirroring
// v11 issue #1719.
type Input struct {
	TypeID        *int32
	GroupID       *int32
	Name          *string
	Sub           *string
	En            *string
	Letter        *string
	Color         *string
	SourceName    *string
	Author        *string
	Pic           *string
	PicThumb      *string
	PicSlide      *string
	PicScreenshot *[]Screenshot
	Blurb         *string
	Remarks       *string
	JumpURL       *string
	Tpl           *string
	Level         *int8
	IsLocked      *int8
	Points        *int32
	PointsDetail  *int32
	Status        *int8
	Pwd           *string
	PwdURL        *string
	Pages         []PageInput
	Hits          *int32
	HitsDay       *int32
	HitsWeek      *int32
	HitsMonth     *int32
	Up            *int32
	Down          *int32
	Score         *float64
	ScoreAll      *int32
	ScoreNum      *int32
}

// Store is the persistence boundary for the article CRUD slice. A GORM adapter
// implements it in production against the `art` table; MemoryStore backs tests
// and local dev. Update must only rewrite the main table (never art_i18n,
// which is owned by T28).
type Store interface {
	// Find returns the full art row by id (content columns included), or nil
	// when it does not exist. Recycle-bin rows are returned too (detail and
	// the recycle check read them).
	Find(ctx context.Context, id int32) (*Art, error)
	// List returns the page of list items matching f and q, plus the total
	// count. Visibility (recycled_at) and all filters are applied by the store
	// (the SQL concern); PageCount is derived from the content column only.
	List(ctx context.Context, f Filter, q Query) ([]ListItem, int64, error)
	// Create inserts a new row and returns the persisted row with its
	// assigned id.
	Create(ctx context.Context, a *Art) (*Art, error)
	// Update rewrites the main-table row identified by a.ID and returns the
	// persisted row. It is only called for a visible (non-recycled) row the
	// service already loaded via Find; a missing row yields (nil, nil).
	Update(ctx context.Context, a *Art) (*Art, error)
}

// Service implements the D03 article-management CRUD slice.
type Service struct {
	store      Store
	typeLookup TypeLookup
	pinyin     PinyinFunc
	now        func() time.Time
}

// New returns a Service backed by store. typeLookup may be nil to skip the type
// existence check until the DB adapter is wired; a nil pinyin defaults to the
// embedded taxonomy table. The clock defaults to time.Now.
func New(store Store, typeLookup TypeLookup, pinyin PinyinFunc) *Service {
	if pinyin == nil {
		pinyin = taxonomy.DefaultPinyin
	}
	return &Service{store: store, typeLookup: typeLookup, pinyin: pinyin, now: time.Now}
}

// List returns a page of articles. With f.Recycle false (the default) only
// visible rows (recycled_at IS NULL) are returned; with f.Recycle true only
// recycle-bin rows are returned.
func (s *Service) List(ctx context.Context, f Filter, q Query) ([]ListItem, int64, error) {
	return s.store.List(ctx, f, q)
}

// Detail returns the full article row (recycle-bin rows are readable, matching
// v11 ArtService::detail) plus its pages. A missing id yields ErrNotFound.
func (s *Service) Detail(ctx context.Context, id int32) (*Detail, error) {
	row, err := s.store.Find(ctx, id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrNotFound
	}
	return &Detail{Art: *row, Pages: row.Pages()}, nil
}

// Create persists a new article. On failure it returns ErrValidationFailed or
// ErrTypeInvalid and performs no write.
func (s *Service) Create(ctx context.Context, in Input) (*Art, error) {
	return s.save(ctx, nil, in)
}

// Update rewrites the article identified by id. A missing or recycle-bin row
// yields ErrNotFound; an absent type_id keeps the current value (idempotent
// re-submission). The main-table write never touches art_i18n.
func (s *Service) Update(ctx context.Context, id int32, in Input) (*Art, error) {
	return s.save(ctx, &id, in)
}

// save implements the shared create/update body: resolve the type, merge the
// submitted fields over the existing row, derive en/letter/blurb, join the
// pages and persist. id is nil for create.
func (s *Service) save(ctx context.Context, id *int32, in Input) (*Art, error) {
	isNew := id == nil

	var existing *Art
	if !isNew {
		cur, err := s.store.Find(ctx, *id)
		if err != nil {
			return nil, err
		}
		if cur == nil || cur.Recycled() {
			return nil, ErrNotFound
		}
		existing = cur
	}

	typeID, typeID1, err := s.resolveType(ctx, in.TypeID, existing, isNew)
	if err != nil {
		return nil, err
	}

	name := strVal(in.Name, existing, func(a *Art) string { return a.Name })
	if strings.TrimSpace(name) == "" {
		return nil, ErrValidationFailed
	}

	pages, err := normalizePages(in.Pages)
	if err != nil {
		return nil, err
	}

	status, err := statusVal(in.Status, existing)
	if err != nil {
		return nil, err
	}

	row := &Art{
		ID:            idOf(id, existing),
		TypeID:        typeID,
		TypeID1:       typeID1,
		GroupID:       int32Val(in.GroupID, existing, func(a *Art) int32 { return a.GroupID }),
		Name:          name,
		Sub:           strVal(in.Sub, existing, func(a *Art) string { return a.Sub }),
		En:            strVal(in.En, existing, func(a *Art) string { return a.En }),
		Letter:        strVal(in.Letter, existing, func(a *Art) string { return a.Letter }),
		Color:         strVal(in.Color, existing, func(a *Art) string { return a.Color }),
		SourceName:    strVal(in.SourceName, existing, func(a *Art) string { return a.SourceName }),
		Author:        strVal(in.Author, existing, func(a *Art) string { return a.Author }),
		Pic:           strVal(in.Pic, existing, func(a *Art) string { return a.Pic }),
		PicThumb:      strVal(in.PicThumb, existing, func(a *Art) string { return a.PicThumb }),
		PicSlide:      strVal(in.PicSlide, existing, func(a *Art) string { return a.PicSlide }),
		PicScreenshot: shotsVal(in.PicScreenshot, existing),
		Blurb:         strVal(in.Blurb, existing, func(a *Art) string { return a.Blurb }),
		Remarks:       strVal(in.Remarks, existing, func(a *Art) string { return a.Remarks }),
		JumpURL:       strVal(in.JumpURL, existing, func(a *Art) string { return a.JumpURL }),
		Tpl:           strVal(in.Tpl, existing, func(a *Art) string { return a.Tpl }),
		Level:         int8Val(in.Level, existing, func(a *Art) int8 { return a.Level }),
		IsLocked:      int8Val(in.IsLocked, existing, func(a *Art) int8 { return a.IsLocked }),
		Points:        int32Val(in.Points, existing, func(a *Art) int32 { return a.Points }),
		PointsDetail:  int32Val(in.PointsDetail, existing, func(a *Art) int32 { return a.PointsDetail }),
		Status:        status,
		Pwd:           strVal(in.Pwd, existing, func(a *Art) string { return a.Pwd }),
		PwdURL:        strVal(in.PwdURL, existing, func(a *Art) string { return a.PwdURL }),
		// Counter fields are only written when submitted (issue #2310): absent
		// keeps the current value on update and zero on create.
		Hits:      int32Val(in.Hits, existing, func(a *Art) int32 { return a.Hits }),
		HitsDay:   int32Val(in.HitsDay, existing, func(a *Art) int32 { return a.HitsDay }),
		HitsWeek:  int32Val(in.HitsWeek, existing, func(a *Art) int32 { return a.HitsWeek }),
		HitsMonth: int32Val(in.HitsMonth, existing, func(a *Art) int32 { return a.HitsMonth }),
		Up:        int32Val(in.Up, existing, func(a *Art) int32 { return a.Up }),
		Down:      int32Val(in.Down, existing, func(a *Art) int32 { return a.Down }),
		Score:     scoreVal(in.Score, existing),
		ScoreAll:  int32Val(in.ScoreAll, existing, func(a *Art) int32 { return a.ScoreAll }),
		ScoreNum:  int32Val(in.ScoreNum, existing, func(a *Art) int32 { return a.ScoreNum }),
	}

	row.Title, row.Note, row.Content = joinPages(pages)
	row.En = s.resolveEn(row.En, name)
	row.Letter = resolveLetter(row.Letter, row.En)
	row.Blurb = resolveBlurb(row.Blurb, pages)

	if isNew {
		row.CreatedAt = s.now()
		row.UpdatedAt = row.CreatedAt
		created, err := s.store.Create(ctx, row)
		if err != nil {
			return nil, err
		}
		return created, nil
	}

	row.UpdatedAt = s.now()
	row.CreatedAt = existing.CreatedAt
	row.RecycledAt = existing.RecycledAt
	updated, err := s.store.Update(ctx, row)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, ErrNotFound
	}
	return updated, nil
}

// resolveType implements v11 ArtService::resolveType. On create an absent
// type_id is validation_failed; a non-positive value is validation_failed; a
// positive id that misses the type table or has mid != MID is art_type_invalid.
// On update an absent type_id keeps the current type_id/type_id_1 (idempotent).
func (s *Service) resolveType(ctx context.Context, typeID *int32, existing *Art, isNew bool) (int32, int32, error) {
	if typeID != nil {
		if *typeID <= 0 {
			return 0, 0, ErrValidationFailed
		}
		t, err := s.lookupType(ctx, *typeID)
		if err != nil {
			return 0, 0, err
		}
		if t == nil || t.Mid != MID {
			return 0, 0, ErrTypeInvalid
		}
		return *typeID, t.Pid, nil
	}
	if isNew {
		return 0, 0, ErrValidationFailed
	}
	return existing.TypeID, existing.TypeID1, nil
}

// lookupType runs the injected type hook when one is wired. A nil hook skips
// the check (contract/pure-test mode).
func (s *Service) lookupType(ctx context.Context, id int32) (*TypeRef, error) {
	if s.typeLookup == nil {
		return &TypeRef{ID: id, Mid: MID}, nil
	}
	return s.typeLookup(ctx, id)
}

// resolveEn mirrors ArtService::resolveEn: an empty en falls back to the
// pinyin alias of the name.
func (s *Service) resolveEn(en, name string) string {
	if en == "" {
		return s.pinyin(name, 255)
	}
	return en
}

// resolveLetter mirrors ArtService::resolveLetter (app/common/service/ArtService.php:393-403):
// an empty letter is derived from the first rune of en after mb_strtoupper,
// when that result matches [A-Z0-9], else it stays empty. The first rune is
// decoded as UTF-8 (mb_substr) and uppercased before the check, so a lowercase
// alias like "dongzuo" yields "D" and "abc" yields "A", matching v11.
func resolveLetter(letter, en string) string {
	if letter != "" {
		return letter
	}
	if en == "" {
		return ""
	}
	r, _ := utf8.DecodeRuneInString(en)
	c := unicode.ToUpper(r)
	if (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
		return string(c)
	}
	return ""
}

// resolveBlurb mirrors ArtService::resolveBlurb: an empty blurb falls back to
// the whitespace-collapsed page contents truncated to 100 runes.
func resolveBlurb(blurb string, pages []PageInput) string {
	if strings.TrimSpace(blurb) != "" {
		return blurb
	}
	var sb strings.Builder
	for i, p := range pages {
		if i > 0 {
			sb.WriteByte(' ')
		}
		sb.WriteString(imageurl.Text(p.Content))
	}
	plain := strings.Join(strings.Fields(sb.String()), " ")
	return truncateRunes(plain, 100)
}

// normalizePages validates the submitted pages (at least one page; no page
// field may contain the $$$ separator) and returns a defensive copy.
func normalizePages(pages []PageInput) ([]PageInput, error) {
	if len(pages) < 1 || len(pages) > 500 {
		return nil, ErrValidationFailed
	}
	out := make([]PageInput, len(pages))
	for i, p := range pages {
		if strings.Contains(p.Title, article.Separator) ||
			strings.Contains(p.Note, article.Separator) ||
			strings.Contains(p.Content, article.Separator) {
			return nil, ErrValidationFailed
		}
		p.Content = imageurl.Purify(p.Content)
		if strings.Contains(p.Content, article.Separator) {
			return nil, ErrValidationFailed
		}
		out[i] = p
	}
	return out, nil
}

// joinPages joins the page triples into the $$$-joined title/note/content
// columns (v11 implode("$$$", …)).
func joinPages(pages []PageInput) (title, note, content string) {
	titles := make([]string, len(pages))
	notes := make([]string, len(pages))
	contents := make([]string, len(pages))
	for i, p := range pages {
		titles[i] = p.Title
		notes[i] = p.Note
		contents[i] = p.Content
	}
	return strings.Join(titles, article.Separator),
		strings.Join(notes, article.Separator),
		strings.Join(contents, article.Separator)
}

// PageCount computes the list page_count from the content column only,
// mirroring v11's SQL expression (number of $$$ segments; 0 for empty).
func PageCount(content string) int {
	if content == "" {
		return 0
	}
	return strings.Count(content, article.Separator) + 1
}

// truncateRunes truncates s to at most n runes.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func idOf(id *int32, existing *Art) int32 {
	if id != nil {
		return *id
	}
	if existing != nil {
		return existing.ID
	}
	return 0
}

func strVal(p *string, existing *Art, get func(*Art) string) string {
	if p != nil {
		return *p
	}
	if existing != nil {
		return get(existing)
	}
	return ""
}

func int32Val(p *int32, existing *Art, get func(*Art) int32) int32 {
	if p != nil {
		return *p
	}
	if existing != nil {
		return get(existing)
	}
	return 0
}

func int8Val(p *int8, existing *Art, get func(*Art) int8) int8 {
	if p != nil {
		return *p
	}
	if existing != nil {
		return get(existing)
	}
	return 0
}

func shotsVal(p *[]Screenshot, existing *Art) []Screenshot {
	if p != nil {
		return append([]Screenshot(nil), (*p)...)
	}
	if existing != nil {
		return append([]Screenshot(nil), existing.PicScreenshot...)
	}
	return nil
}

// statusVal resolves the status switch (0/1): a submitted value outside
// {0,1} is validation_failed; an absent value keeps the current value on
// update and defaults to 0 on create (v11 ArtService::persist).
func statusVal(p *int8, existing *Art) (int8, error) {
	if p != nil {
		if *p != 0 && *p != 1 {
			return 0, ErrValidationFailed
		}
		return *p, nil
	}
	if existing != nil {
		return existing.Status, nil
	}
	return 0, nil
}

func scoreVal(p *float64, existing *Art) float64 {
	if p != nil {
		return *p
	}
	if existing != nil {
		return existing.Score
	}
	return 0
}
