// Package manga — management CRUD slice (List/Detail/Create/Update) for the
// D03 manga module, built on the chapter slice in chapter.go. It mirrors v11
// MangaService (app/common/service/MangaService.php) for the create/update/
// detail/list rules, minus the pieces owned by later slices or cross-domain
// wiring (see the out-of-scope note).
//
// The chapter write stays in chapter.go: chapter_sources normalization (sid/nid
// range validation and missing-number allocation) and the `(manga_id, sid,
// nid)` unique-key guard are reused here unchanged.
//
// Transaction boundary (v11 MangaService::save): chapter normalization runs
// before any main-table write; the main-table write and the chapter write are
// one atomic unit owned by the store; a duplicate chapter rejects with
// validation_failed and the main-table write rolls back.
//
// Persistence is expressed through the MangaStore interface (main table +
// chapters) with the optional ContentStore extension (i18n/tag/class/relation
// read + atomic write). A GORM adapter (gorm_store.go) implements both;
// MangaMemoryStore backs tests. The type existence check, the tag/class
// name↔id resolution, the relation existence check, the pinyin transliteration
// and the HTML sanitizer are injected as hooks so the slice stays self-contained
// and testable without a database.
//
// Out of scope for this slice and left to other tasks / the integrator: the
// recycle/restore/physical delete (shared RecycleBinService), the chapter list
// aggregation (chapter_count/source_count/has_chapters) and the per-source
// display name (chapter_from) derivation, the cloud `uptag`, the real
// HtmlSanitizer + ContentProtocol::imgSrcToMac content pipeline (the PurifyFunc
// hook is the boundary), the wd simplified/traditional variant expansion, the
// pic=external/sync_failed list filters, and the cache bumpDomain('manga') /
// Meili sync / page-cache invalidation (the WriteInvalidator hook is the
// boundary).
package manga

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// MID is the manga module id: a valid manga type_id must reference a `type`
// row whose mid equals MID (v11 MangaService::MID).
const MID int8 = 12

// Field width and range bounds mirroring v11 MangaService STRING_FIELDS /
// UINT_FIELDS / COUNTER_FIELDS / URL_OR_EMPTY.
const (
	nameMaxLen      = 255
	subMaxLen       = 255
	enMaxLen        = 255
	letterMaxLen    = 1
	colorMaxLen     = 6
	sourceNameMax   = 30
	authorMaxLen    = 255
	picMaxLen       = 1024
	blurbMaxLen     = 255
	remarksMaxLen   = 100
	jumpURLMaxLen   = 150
	tplMaxLen       = 30
	pwdMaxLen       = 10
	pwdURLMaxLen    = 255
	serialMaxLen    = 20
	copyrightMaxLen = 255

	groupIDMax      = 65535
	levelMax        = 9
	isLockedMax     = 1
	pointsMax       = 65535
	pointsDetailMax = 65535
	totalMax        = 16777215
	ageRatingMax    = 2
	orientationMax  = 3
	isVipMax        = 1
	statusMax       = 1

	counterHitsMax = 4294967295
	counterMedMax  = 16777215

	contentMaxBytes = 16777215 // MEDIUMTEXT

	maxTags    = 50
	maxClasses = 20
)

const phpTrimChars = " \t\n\r\x00\x0B"

var httpURLRe = regexp.MustCompile(`^https?://\S+$`)

// Machine codes carried by this package's errors.
const (
	CodeValidationFailed = "validation_failed"
	CodeMangaTypeInvalid = "manga_type_invalid"
	CodeNotFound         = "not_found"
)

var (
	ErrValidationFailed   = errors.New("manga: validation_failed")
	ErrMangaTypeInvalid   = errors.New("manga: manga_type_invalid")
	ErrNotFound           = errors.New("manga: not_found")
	ErrTypeLookupRequired = errors.New("manga: type lookup not wired")
)

// Code returns the v11 machine code for err.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrMangaTypeInvalid):
		return CodeMangaTypeInvalid
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrDuplicateChapter),
		errors.Is(err, ErrSequenceOutOfRange),
		errors.Is(err, ErrDuplicateSequence),
		errors.Is(err, ErrSequenceOverflow):
		return CodeValidationFailed
	default:
		return ""
	}
}

// Manga is the full `manga` main-table row (management view).
type Manga struct {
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
	Pwd           string
	PwdURL        string
	Content       string
	Serial        string
	Total         int32
	ChapterFrom   string
	AgeRating     int8
	Orientation   int8
	IsVip         int8
	CopyrightInfo string
	Hits          int32
	HitsDay       int32
	HitsWeek      int32
	HitsMonth     int32
	Up            int32
	Down          int32
	Score         float64
	ScoreAll      int32
	ScoreNum      int32
	LastChapterAt *time.Time
	MadeAt        *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
	RecycledAt    *time.Time
}

// Recycled reports whether the manga is currently in the recycle bin.
func (m Manga) Recycled() bool { return m.RecycledAt != nil }

// ListItem is the list projection.
type ListItem struct {
	Manga
}

// MangaFields is the resolved main-table field set written on create/update.
type MangaFields struct {
	TypeID        int32
	TypeID1       int32
	GroupID       int32
	Name          string
	Sub           string
	En            string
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
	Status        int8
	Pwd           string
	PwdURL        string
	Content       string
	Serial        string
	Total         int32
	AgeRating     int8
	Orientation   int8
	IsVip         int8
	CopyrightInfo string
	Hits          int32
	HitsDay       int32
	HitsWeek      int32
	HitsMonth     int32
	Up            int32
	Down          int32
	Score         float64
	ScoreAll      int32
	ScoreNum      int32
	MadeAt        *time.Time
}

// MangaInput is the raw create/update input. A nil pointer means "not
// submitted" (merge semantics on update, default/required on create). Chapters
// is full-replace (nil = empty chapter set). Tags/Classes are full-replace;
// I18n/Relations are present-replace / absent-keep.
type MangaInput struct {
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
	Content       *string
	Serial        *string
	Total         *int32
	AgeRating     *int8
	Orientation   *int8
	IsVip         *int8
	CopyrightInfo *string
	Hits          *int32
	HitsDay       *int32
	HitsWeek      *int32
	HitsMonth     *int32
	Up            *int32
	Down          *int32
	Score         *float64
	ScoreAll      *int32
	ScoreNum      *int32
	MadeAt        *time.Time // nil = keep/none; non-nil = set (null handled by adapter as nil)
	Chapters      []Source
	Uptime        *bool
	Tags          []string
	Classes       []string
	I18n          map[string]*I18nInput
	Relations     []RelationRef
}

// ListFilter is the manga list filter set.
type ListFilter struct {
	Order     string
	Repeat    bool
	TypeID    *int32
	Level     *int8
	Status    *int8
	IsLocked  *int8
	HasPoints *int8
	Pic       *string
	Wd        *string
	Recycle   bool
}

// TypeLookup reports the owning module (mid) and parent id (pid) of a `type`
// row.
type TypeLookup func(ctx context.Context, id int32) (mid int8, pid int32, found bool, err error)

// MangaStore is the persistence boundary for the manga aggregate (main table
// plus its chapter rows).
type MangaStore interface {
	List(ctx context.Context, f ListFilter, page, perPage int) (items []ListItem, total int64, err error)
	FindByID(ctx context.Context, id int32) (*Manga, bool, error)
	Create(ctx context.Context, f MangaFields, chapters []ChapterRow) (*Manga, error)
	Update(ctx context.Context, id int32, f MangaFields, chapters []ChapterRow) (*Manga, error)
}

// MangaService implements the D03 manga main-table CRUD slice.
type MangaService struct {
	store          MangaStore
	lookupType     TypeLookup
	purify         PurifyFunc
	pinyin         PinyinFunc
	tagResolver    TagResolver
	classResolver  ClassResolver
	tagNames       TagNames
	classNames     ClassNames
	relationExists RelationExists
	invalidator    WriteInvalidator
}

// NewMangaService returns a MangaService backed by store.
func NewMangaService(store MangaStore, lookupType TypeLookup) *MangaService {
	return &MangaService{store: store, lookupType: lookupType}
}

// List returns the manga page filtered by f, ordered by updated_at DESC, id
// DESC.
func (s *MangaService) List(ctx context.Context, f ListFilter, page, perPage int) ([]ListItem, int64, error) {
	return s.store.List(ctx, f, page, perPage)
}

// Detail returns the full manga detail (main row + chapters + tags/classes/
// i18n/relations). Recycled rows are still readable.
func (s *MangaService) Detail(ctx context.Context, id int32) (*Detail, error) {
	m, found, err := s.store.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	d := &Detail{Manga: *m, I18n: map[string]I18nEntry{}, Tags: []string{}, Classes: []string{}, Relations: []RelationRef{}, Chapters: []ChapterRow{}}

	if s.tagNames != nil {
		if tags, err := s.tagNames(ctx, MID, id); err != nil {
			return nil, err
		} else {
			d.Tags = tags
		}
	}
	if s.classNames != nil {
		if classes, err := s.classNames(ctx, MID, id); err != nil {
			return nil, err
		} else {
			d.Classes = classes
		}
	}
	if cs, ok := s.store.(ContentStore); ok {
		rows, err := cs.I18n(ctx, id)
		if err != nil {
			return nil, err
		}
		for lang, r := range rows {
			d.I18n[lang] = toI18nEntry(r)
		}
		if rels, err := cs.Relations(ctx, id); err != nil {
			return nil, err
		} else {
			d.Relations = rels
		}
		if chapters, err := cs.Chapters(ctx, id); err != nil {
			return nil, err
		} else {
			d.Chapters = chapters
		}
	}
	return d, nil
}

// Create validates the chapter set and the full field set, then commits the
// main row, chapters and taxonomy/i18n/relations as one atomic unit.
func (s *MangaService) Create(ctx context.Context, in MangaInput) (*Detail, error) {
	rows, err := Normalize(in.Chapters)
	if err != nil {
		return nil, err
	}
	fields, err := s.resolveFields(ctx, in, nil)
	if err != nil {
		return nil, err
	}
	links, err := s.resolveLinks(ctx, in)
	if err != nil {
		return nil, err
	}

	var created *Manga
	if cs, ok := s.store.(ContentStore); ok {
		created, err = cs.CreateWithContent(ctx, fields, rows, links)
	} else {
		created, err = s.store.Create(ctx, fields, rows)
	}
	if err != nil {
		return nil, err
	}
	s.afterWrite(ctx, created.ID, created.TypeID)
	return s.Detail(ctx, created.ID)
}

// Update validates the chapter set and the full field set, then commits the
// main-table update, chapter replacement and taxonomy/i18n/relations as one
// atomic unit.
func (s *MangaService) Update(ctx context.Context, id int32, in MangaInput) (*Detail, error) {
	rows, err := Normalize(in.Chapters)
	if err != nil {
		return nil, err
	}
	existing, found, err := s.store.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found || existing.RecycledAt != nil {
		return nil, ErrNotFound
	}
	fields, err := s.resolveFields(ctx, in, existing)
	if err != nil {
		return nil, err
	}
	links, err := s.resolveLinks(ctx, in)
	if err != nil {
		return nil, err
	}

	var updated *Manga
	if cs, ok := s.store.(ContentStore); ok {
		updated, err = cs.UpdateWithContent(ctx, id, fields, rows, links)
	} else {
		updated, err = s.store.Update(ctx, id, fields, rows)
	}
	if err != nil {
		return nil, err
	}
	s.afterWrite(ctx, updated.ID, updated.TypeID)
	return s.Detail(ctx, id)
}

// resolveLinks resolves the submitted tags/classes/i18n/relations.
func (s *MangaService) resolveLinks(ctx context.Context, in MangaInput) (Links, error) {
	links := Links{}
	if s.tagResolver != nil {
		ids, err := s.tagResolver(ctx, in.Tags)
		if err != nil {
			return Links{}, err
		}
		links.TagIDs = ids
	}
	if s.classResolver != nil {
		ids, err := s.classResolver(ctx, MID, in.Classes)
		if err != nil {
			return Links{}, err
		}
		links.ClassIDs = ids
	}
	if in.I18n != nil {
		norm, err := s.normalizeI18n(in.I18n)
		if err != nil {
			return Links{}, err
		}
		links.I18n = norm
	}
	if in.Relations != nil {
		norm, err := s.normalizeRelations(ctx, in.Relations)
		if err != nil {
			return Links{}, err
		}
		links.Relations = &norm
	}
	return links, nil
}

// normalizeRelations validates and de-duplicates the relations (dst_mid 1/2).
func (s *MangaService) normalizeRelations(ctx context.Context, raw []RelationRef) ([]RelationRef, error) {
	if len(raw) > 500 {
		return nil, ErrValidationFailed
	}
	seen := map[[2]int64]struct{}{}
	out := make([]RelationRef, 0, len(raw))
	for _, r := range raw {
		if r.DstMid != 1 && r.DstMid != 2 {
			return nil, ErrValidationFailed
		}
		if r.DstID < 1 {
			return nil, ErrValidationFailed
		}
		if s.relationExists != nil {
			found, err := s.relationExists(ctx, r.DstMid, r.DstID)
			if err != nil {
				return nil, err
			}
			if !found {
				return nil, ErrValidationFailed
			}
		}
		key := [2]int64{int64(r.DstMid), int64(r.DstID)}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, r)
	}
	return out, nil
}

// afterWrite fires the write-after invalidation.
func (s *MangaService) afterWrite(ctx context.Context, id, typeID int32) {
	if s.invalidator == nil {
		return
	}
	_ = s.invalidator.BumpDomain(ctx, CacheDomain)
	_ = s.invalidator.InvalidateContent(ctx, CacheDomain, id, &typeID)
	s.invalidator.SyncMeili(ctx, int(MID), []int32{id})
}

// resolveFields resolves and validates the full main-table field set.
func (s *MangaService) resolveFields(ctx context.Context, in MangaInput, existing *Manga) (MangaFields, error) {
	typeID, typeID1, err := s.resolveType(ctx, in.TypeID, existing)
	if err != nil {
		return MangaFields{}, err
	}

	f := MangaFields{TypeID: typeID, TypeID1: typeID1}
	isNew := existing == nil

	// name (required non-empty after trim, ≤255).
	name := ""
	if in.Name != nil {
		name = strings.TrimSpace(*in.Name)
	} else if existing != nil {
		name = existing.Name
	}
	if name == "" || utf8.RuneCountInString(name) > nameMaxLen || hasDisallowedChar(name) {
		return MangaFields{}, ErrValidationFailed
	}
	f.Name = name

	// guarded string fields (trim + length + FormatCharGuard).
	var err2 error
	if f.Sub, err2 = mergeStr(in.Sub, strOf(existing, "sub"), isNew, subMaxLen); err2 != nil {
		return MangaFields{}, err2
	}
	if f.En, err2 = mergeStr(in.En, strOf(existing, "en"), isNew, enMaxLen); err2 != nil {
		return MangaFields{}, err2
	}
	if f.Letter, err2 = mergeStr(in.Letter, strOf(existing, "letter"), isNew, letterMaxLen); err2 != nil {
		return MangaFields{}, err2
	}
	if f.Color, err2 = mergeStr(in.Color, strOf(existing, "color"), isNew, colorMaxLen); err2 != nil {
		return MangaFields{}, err2
	}
	if f.SourceName, err2 = mergeStr(in.SourceName, strOf(existing, "source_name"), isNew, sourceNameMax); err2 != nil {
		return MangaFields{}, err2
	}
	if f.Author, err2 = mergeStr(in.Author, strOf(existing, "author"), isNew, authorMaxLen); err2 != nil {
		return MangaFields{}, err2
	}
	if f.Pic, err2 = mergeStr(in.Pic, strOf(existing, "pic"), isNew, picMaxLen); err2 != nil {
		return MangaFields{}, err2
	}
	if f.PicThumb, err2 = mergeStr(in.PicThumb, strOf(existing, "pic_thumb"), isNew, picMaxLen); err2 != nil {
		return MangaFields{}, err2
	}
	if f.PicSlide, err2 = mergeStr(in.PicSlide, strOf(existing, "pic_slide"), isNew, picMaxLen); err2 != nil {
		return MangaFields{}, err2
	}
	if f.Blurb, err2 = mergeStr(in.Blurb, strOf(existing, "blurb"), isNew, blurbMaxLen); err2 != nil {
		return MangaFields{}, err2
	}
	if f.Remarks, err2 = mergeStr(in.Remarks, strOf(existing, "remarks"), isNew, remarksMaxLen); err2 != nil {
		return MangaFields{}, err2
	}
	if f.Tpl, err2 = mergeStr(in.Tpl, strOf(existing, "tpl"), isNew, tplMaxLen); err2 != nil {
		return MangaFields{}, err2
	}
	if f.Pwd, err2 = mergeStr(in.Pwd, strOf(existing, "pwd"), isNew, pwdMaxLen); err2 != nil {
		return MangaFields{}, err2
	}
	if f.PwdURL, err2 = mergeStr(in.PwdURL, strOf(existing, "pwd_url"), isNew, pwdURLMaxLen); err2 != nil {
		return MangaFields{}, err2
	}
	if f.Serial, err2 = mergeStr(in.Serial, strOf(existing, "serial"), isNew, serialMaxLen); err2 != nil {
		return MangaFields{}, err2
	}
	if f.CopyrightInfo, err2 = mergeStr(in.CopyrightInfo, strOf(existing, "copyright_info"), isNew, copyrightMaxLen); err2 != nil {
		return MangaFields{}, err2
	}

	// URL scheme guards.
	if f.Pic != "" && !allowedScheme(f.Pic, imageSchemes) {
		return MangaFields{}, ErrValidationFailed
	}
	if f.PicThumb != "" && !allowedScheme(f.PicThumb, imageSchemes) {
		return MangaFields{}, ErrValidationFailed
	}
	if f.PicSlide != "" && !allowedScheme(f.PicSlide, imageSchemes) {
		return MangaFields{}, ErrValidationFailed
	}
	if f.PwdURL != "" && !allowedScheme(f.PwdURL, genericSchemes) {
		return MangaFields{}, ErrValidationFailed
	}

	// jump_url.
	if f.JumpURL, err2 = mergeURL(in.JumpURL, strOf(existing, "jump_url"), isNew, jumpURLMaxLen); err2 != nil {
		return MangaFields{}, err2
	}

	// pic_screenshot.
	if f.PicScreenshot, err2 = mergeScreenshots(in.PicScreenshot, existing); err2 != nil {
		return MangaFields{}, err2
	}

	// uint fields.
	if f.GroupID, err2 = mergeI32(in.GroupID, i32Of(existing, "group_id"), isNew, groupIDMax); err2 != nil {
		return MangaFields{}, err2
	}
	if f.Level, err2 = mergeI8(in.Level, i8Of(existing, "level"), isNew, levelMax); err2 != nil {
		return MangaFields{}, err2
	}
	if f.IsLocked, err2 = mergeI8(in.IsLocked, i8Of(existing, "is_locked"), isNew, isLockedMax); err2 != nil {
		return MangaFields{}, err2
	}
	if f.Points, err2 = mergeI32(in.Points, i32Of(existing, "points"), isNew, pointsMax); err2 != nil {
		return MangaFields{}, err2
	}
	if f.PointsDetail, err2 = mergeI32(in.PointsDetail, i32Of(existing, "points_detail"), isNew, pointsDetailMax); err2 != nil {
		return MangaFields{}, err2
	}
	if f.Total, err2 = mergeI32(in.Total, i32Of(existing, "total"), isNew, totalMax); err2 != nil {
		return MangaFields{}, err2
	}
	if f.AgeRating, err2 = mergeI8(in.AgeRating, i8Of(existing, "age_rating"), isNew, ageRatingMax); err2 != nil {
		return MangaFields{}, err2
	}
	if f.Orientation, err2 = mergeI8(in.Orientation, i8Of(existing, "orientation"), isNew, orientationMax); err2 != nil {
		return MangaFields{}, err2
	}
	if f.IsVip, err2 = mergeI8(in.IsVip, i8Of(existing, "is_vip"), isNew, isVipMax); err2 != nil {
		return MangaFields{}, err2
	}
	if f.Status, err2 = mergeI8(in.Status, i8Of(existing, "status"), isNew, statusMax); err2 != nil {
		return MangaFields{}, err2
	}

	// en pinyin fallback + letter derivation.
	if f.En == "" && s.pinyin != nil {
		f.En = s.pinyin(f.Name, enMaxLen)
	}
	f.Letter = deriveLetter(f.Letter, f.En)

	// content (single-page, sanitized).
	content := strOf(existing, "content")
	if in.Content != nil {
		if len(*in.Content) > contentMaxBytes {
			return MangaFields{}, ErrValidationFailed
		}
		content = *in.Content
	}
	if s.purify != nil {
		content = s.purify(content)
	}
	f.Content = content

	// made_at.
	if in.MadeAt != nil {
		f.MadeAt = in.MadeAt
	} else if existing != nil {
		f.MadeAt = existing.MadeAt
	}

	// counters (only written when submitted).
	f.Hits = counterVal(in.Hits, existing, func(m *Manga) int32 { return m.Hits })
	f.HitsDay = counterVal(in.HitsDay, existing, func(m *Manga) int32 { return m.HitsDay })
	f.HitsWeek = counterVal(in.HitsWeek, existing, func(m *Manga) int32 { return m.HitsWeek })
	f.HitsMonth = counterVal(in.HitsMonth, existing, func(m *Manga) int32 { return m.HitsMonth })
	f.Up = counterVal(in.Up, existing, func(m *Manga) int32 { return m.Up })
	f.Down = counterVal(in.Down, existing, func(m *Manga) int32 { return m.Down })
	f.ScoreAll = counterVal(in.ScoreAll, existing, func(m *Manga) int32 { return m.ScoreAll })
	f.ScoreNum = counterVal(in.ScoreNum, existing, func(m *Manga) int32 { return m.ScoreNum })
	if in.Score != nil {
		if *in.Score < 0 || *in.Score > 10 {
			return MangaFields{}, ErrValidationFailed
		}
		f.Score = round1(*in.Score)
	} else if existing != nil {
		f.Score = existing.Score
	}

	return f, nil
}

// resolveType mirrors v11 MangaService::resolveType.
func (s *MangaService) resolveType(ctx context.Context, in *int32, existing *Manga) (int32, int32, error) {
	if in == nil {
		if existing == nil {
			return 0, 0, ErrValidationFailed
		}
		return existing.TypeID, existing.TypeID1, nil
	}
	if *in <= 0 {
		return 0, 0, ErrValidationFailed
	}
	if s.lookupType == nil {
		return 0, 0, ErrTypeLookupRequired
	}
	mid, pid, found, err := s.lookupType(ctx, *in)
	if err != nil {
		return 0, 0, err
	}
	if !found || mid != MID {
		return 0, 0, ErrMangaTypeInvalid
	}
	return *in, pid, nil
}

// ——— merge helpers ———

func mergeStr(in *string, existing string, isNew bool, max int) (string, error) {
	if in == nil {
		if !isNew {
			return existing, nil
		}
		return "", nil
	}
	v := strings.Trim(*in, phpTrimChars)
	if utf8.RuneCountInString(v) > max || hasDisallowedChar(v) {
		return "", ErrValidationFailed
	}
	return v, nil
}

func mergeURL(in *string, existing string, isNew bool, max int) (string, error) {
	if in == nil {
		if !isNew {
			return existing, nil
		}
		return "", nil
	}
	v := *in
	if utf8.RuneCountInString(v) > max || !jumpURLAllowed(v) {
		return "", ErrValidationFailed
	}
	return v, nil
}

func mergeScreenshots(in *[]Screenshot, existing *Manga) ([]Screenshot, error) {
	if in == nil {
		if existing != nil {
			return append([]Screenshot(nil), existing.PicScreenshot...), nil
		}
		return nil, nil
	}
	if len(*in) > 50 {
		return nil, ErrValidationFailed
	}
	out := make([]Screenshot, 0, len(*in))
	for _, s := range *in {
		name := strings.Trim(s.Name, phpTrimChars)
		url := strings.Trim(s.URL, phpTrimChars)
		if utf8.RuneCountInString(name) > 255 || strings.ContainsAny(name, "$#") ||
			utf8.RuneCountInString(url) > 1024 || hasDisallowedChar(url) {
			return nil, ErrValidationFailed
		}
		if url != "" && !allowedScheme(url, genericSchemes) {
			return nil, ErrValidationFailed
		}
		out = append(out, Screenshot{Name: name, URL: url})
	}
	return out, nil
}

func mergeI8(in *int8, existing int8, isNew bool, max int8) (int8, error) {
	if in == nil {
		if !isNew {
			return existing, nil
		}
		return 0, nil
	}
	if *in < 0 || *in > max {
		return 0, ErrValidationFailed
	}
	return *in, nil
}

func mergeI32(in *int32, existing int32, isNew bool, max int32) (int32, error) {
	if in == nil {
		if !isNew {
			return existing, nil
		}
		return 0, nil
	}
	if *in < 0 || *in > max {
		return 0, ErrValidationFailed
	}
	return *in, nil
}

func counterVal(in *int32, existing *Manga, get func(*Manga) int32) int32 {
	if in != nil {
		return *in
	}
	if existing != nil {
		return get(existing)
	}
	return 0
}

func strOf(existing *Manga, field string) string {
	if existing == nil {
		return ""
	}
	switch field {
	case "sub":
		return existing.Sub
	case "en":
		return existing.En
	case "letter":
		return existing.Letter
	case "color":
		return existing.Color
	case "source_name":
		return existing.SourceName
	case "author":
		return existing.Author
	case "pic":
		return existing.Pic
	case "pic_thumb":
		return existing.PicThumb
	case "pic_slide":
		return existing.PicSlide
	case "blurb":
		return existing.Blurb
	case "remarks":
		return existing.Remarks
	case "jump_url":
		return existing.JumpURL
	case "tpl":
		return existing.Tpl
	case "pwd":
		return existing.Pwd
	case "pwd_url":
		return existing.PwdURL
	case "serial":
		return existing.Serial
	case "copyright_info":
		return existing.CopyrightInfo
	case "content":
		return existing.Content
	default:
		return ""
	}
}

func i8Of(existing *Manga, field string) int8 {
	if existing == nil {
		return 0
	}
	switch field {
	case "level":
		return existing.Level
	case "is_locked":
		return existing.IsLocked
	case "age_rating":
		return existing.AgeRating
	case "orientation":
		return existing.Orientation
	case "is_vip":
		return existing.IsVip
	case "status":
		return existing.Status
	default:
		return 0
	}
}

func i32Of(existing *Manga, field string) int32 {
	if existing == nil {
		return 0
	}
	switch field {
	case "group_id":
		return existing.GroupID
	case "points":
		return existing.Points
	case "points_detail":
		return existing.PointsDetail
	case "total":
		return existing.Total
	default:
		return 0
	}
}

func round1(f float64) float64 { return float64(int(f*10+0.5)) / 10 }

func jumpURLAllowed(v string) bool {
	if v == "" {
		return true
	}
	if httpURLRe.MatchString(v) {
		return true
	}
	if v[0] != '/' {
		return false
	}
	if len(v) >= 2 && (v[1] == '/' || v[1] == '\\') {
		return false
	}
	for _, r := range v[1:] {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			return false
		}
	}
	return true
}

// ——— in-memory store ———

// MangaMemoryStore is an in-memory MangaStore (and ContentStore).
type MangaMemoryStore struct {
	mu        sync.RWMutex
	rows      map[int32]*Manga
	chapters  *MemoryStore
	tags      map[int32][]int32
	classes   map[int32][]int32
	i18n      map[int32]map[string]I18nRow
	relations map[int32][]RelationRef
	next      int32
}

// NewMangaMemoryStore returns an in-memory manga store.
func NewMangaMemoryStore(seed ...Manga) *MangaMemoryStore {
	m := &MangaMemoryStore{
		rows:      make(map[int32]*Manga, len(seed)),
		chapters:  NewMemoryStore(),
		tags:      make(map[int32][]int32),
		classes:   make(map[int32][]int32),
		i18n:      make(map[int32]map[string]I18nRow),
		relations: make(map[int32][]RelationRef),
		next:      1,
	}
	for _, r := range seed {
		cp := cloneManga(r)
		if cp.ID >= m.next {
			m.next = cp.ID + 1
		}
		m.rows[cp.ID] = &cp
	}
	return m
}

func cloneManga(r Manga) Manga {
	cp := r
	if r.RecycledAt != nil {
		t := *r.RecycledAt
		cp.RecycledAt = &t
	}
	if r.MadeAt != nil {
		t := *r.MadeAt
		cp.MadeAt = &t
	}
	if r.LastChapterAt != nil {
		t := *r.LastChapterAt
		cp.LastChapterAt = &t
	}
	cp.PicScreenshot = append([]Screenshot(nil), r.PicScreenshot...)
	return cp
}

// List implements MangaStore.
func (m *MangaMemoryStore) List(_ context.Context, f ListFilter, page, perPage int) ([]ListItem, int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	wd := strings.ToLower(strings.TrimSpace(func() string {
		if f.Wd != nil {
			return *f.Wd
		}
		return ""
	}()))
	matched := make([]Manga, 0, len(m.rows))
	for _, r := range m.rows {
		if f.Recycle != r.Recycled() {
			continue
		}
		if f.TypeID != nil && r.TypeID != *f.TypeID && r.TypeID1 != *f.TypeID {
			continue
		}
		if f.Level != nil && r.Level != *f.Level {
			continue
		}
		if f.Status != nil && r.Status != *f.Status {
			continue
		}
		if f.IsLocked != nil && r.IsLocked != *f.IsLocked {
			continue
		}
		if f.HasPoints != nil {
			if *f.HasPoints == 1 {
				if r.Points <= 0 && r.PointsDetail <= 0 {
					continue
				}
			} else if r.Points != 0 || r.PointsDetail != 0 {
				continue
			}
		}
		if f.Pic != nil && *f.Pic == "empty" && r.Pic != "" {
			continue
		}
		if wd != "" {
			hay := strings.ToLower(r.Name + "\x00" + r.Sub + "\x00" + r.Author)
			if !strings.Contains(hay, wd) {
				continue
			}
		}
		matched = append(matched, cloneManga(*r))
	}

	sort.Slice(matched, func(i, j int) bool {
		if !matched[i].UpdatedAt.Equal(matched[j].UpdatedAt) {
			return matched[i].UpdatedAt.After(matched[j].UpdatedAt)
		}
		return matched[i].ID > matched[j].ID
	})

	total := int64(len(matched))
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	start := (page - 1) * perPage
	if start >= len(matched) {
		return []ListItem{}, total, nil
	}
	end := start + perPage
	if end > len(matched) {
		end = len(matched)
	}
	items := make([]ListItem, 0, end-start)
	for _, r := range matched[start:end] {
		items = append(items, ListItem{Manga: r})
	}
	return items, total, nil
}

// FindByID implements MangaStore.
func (m *MangaMemoryStore) FindByID(_ context.Context, id int32) (*Manga, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.rows[id]
	if !ok {
		return nil, false, nil
	}
	cp := cloneManga(*r)
	return &cp, true, nil
}

// Create implements MangaStore.
func (m *MangaMemoryStore) Create(ctx context.Context, f MangaFields, chapters []ChapterRow) (*Manga, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.next
	if err := m.chapters.Insert(ctx, id, chapters); err != nil {
		return nil, err
	}
	now := time.Now()
	r := fromFields(id, f)
	r.CreatedAt = now
	r.UpdatedAt = now
	m.next++
	m.rows[id] = r
	cp := cloneManga(*r)
	return &cp, nil
}

// Update implements MangaStore.
func (m *MangaMemoryStore) Update(ctx context.Context, id int32, f MangaFields, chapters []ChapterRow) (*Manga, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[id]
	if !ok {
		return nil, ErrNotFound
	}
	if err := m.chapters.Replace(ctx, id, chapters); err != nil {
		return nil, err
	}
	nr := fromFields(id, f)
	nr.CreatedAt = r.CreatedAt
	nr.RecycledAt = cloneTime(r.RecycledAt)
	nr.UpdatedAt = time.Now()
	m.rows[id] = nr
	cp := cloneManga(*nr)
	return &cp, nil
}

// I18n implements ContentStore.
func (m *MangaMemoryStore) I18n(_ context.Context, id int32) (map[string]I18nRow, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	src := m.i18n[id]
	out := make(map[string]I18nRow, len(src))
	for lang, r := range src {
		out[lang] = r
	}
	return out, nil
}

// Relations implements ContentStore.
func (m *MangaMemoryStore) Relations(_ context.Context, id int32) ([]RelationRef, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]RelationRef(nil), m.relations[id]...), nil
}

// Chapters implements ContentStore.
func (m *MangaMemoryStore) Chapters(ctx context.Context, id int32) ([]ChapterRow, error) {
	return m.chapters.Get(ctx, id)
}

// CreateWithContent implements ContentStore.
func (m *MangaMemoryStore) CreateWithContent(ctx context.Context, f MangaFields, chapters []ChapterRow, links Links) (*Manga, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.next
	if err := m.chapters.Insert(ctx, id, chapters); err != nil {
		return nil, err
	}
	now := time.Now()
	r := fromFields(id, f)
	r.CreatedAt = now
	r.UpdatedAt = now
	m.next++
	m.rows[id] = r
	m.putLinks(id, links)
	cp := cloneManga(*r)
	return &cp, nil
}

// UpdateWithContent implements ContentStore.
func (m *MangaMemoryStore) UpdateWithContent(ctx context.Context, id int32, f MangaFields, chapters []ChapterRow, links Links) (*Manga, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[id]
	if !ok {
		return nil, ErrNotFound
	}
	if err := m.chapters.Replace(ctx, id, chapters); err != nil {
		return nil, err
	}
	nr := fromFields(id, f)
	nr.CreatedAt = r.CreatedAt
	nr.RecycledAt = cloneTime(r.RecycledAt)
	nr.UpdatedAt = time.Now()
	m.rows[id] = nr
	m.putLinks(id, links)
	cp := cloneManga(*nr)
	return &cp, nil
}

func (m *MangaMemoryStore) putLinks(id int32, links Links) {
	if links.TagIDs != nil {
		m.tags[id] = append([]int32(nil), links.TagIDs...)
	}
	if links.ClassIDs != nil {
		m.classes[id] = append([]int32(nil), links.ClassIDs...)
	}
	if links.I18n != nil {
		cur := m.i18n[id]
		if cur == nil {
			cur = map[string]I18nRow{}
			m.i18n[id] = cur
		}
		for lang, r := range links.I18n {
			if r == nil {
				delete(cur, lang)
			} else {
				cur[lang] = *r
			}
		}
	}
	if links.Relations != nil {
		m.relations[id] = append([]RelationRef(nil), (*links.Relations)...)
	}
}

func fromFields(id int32, f MangaFields) *Manga {
	return &Manga{
		ID:            id,
		TypeID:        f.TypeID,
		TypeID1:       f.TypeID1,
		GroupID:       f.GroupID,
		Name:          f.Name,
		Sub:           f.Sub,
		En:            f.En,
		Letter:        f.Letter,
		Color:         f.Color,
		SourceName:    f.SourceName,
		Author:        f.Author,
		Pic:           f.Pic,
		PicThumb:      f.PicThumb,
		PicSlide:      f.PicSlide,
		PicScreenshot: append([]Screenshot(nil), f.PicScreenshot...),
		Blurb:         f.Blurb,
		Remarks:       f.Remarks,
		JumpURL:       f.JumpURL,
		Tpl:           f.Tpl,
		Level:         f.Level,
		IsLocked:      f.IsLocked,
		Points:        f.Points,
		PointsDetail:  f.PointsDetail,
		Status:        f.Status,
		Pwd:           f.Pwd,
		PwdURL:        f.PwdURL,
		Content:       f.Content,
		Serial:        f.Serial,
		Total:         f.Total,
		AgeRating:     f.AgeRating,
		Orientation:   f.Orientation,
		IsVip:         f.IsVip,
		CopyrightInfo: f.CopyrightInfo,
		Hits:          f.Hits,
		HitsDay:       f.HitsDay,
		HitsWeek:      f.HitsWeek,
		HitsMonth:     f.HitsMonth,
		Up:            f.Up,
		Down:          f.Down,
		Score:         f.Score,
		ScoreAll:      f.ScoreAll,
		ScoreNum:      f.ScoreNum,
		MadeAt:        cloneTime(f.MadeAt),
	}
}

func cloneTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}

// keep fmt/json imported for the relation/validation helpers.
var _ = fmt.Sprintf
var _ = json.Marshal
