package i18n

import (
	"context"
	"sync"
	"time"
)

// Store is the persistence boundary for the multi-language slice. A GORM
// adapter implements it in production against the seven *_i18n tables (and the
// main tables for the default-language name); MemoryStore backs tests and local
// dev. The composite primary key (entity_id, lang) is the adapter's concern:
// Upsert must be atomic on it (INSERT ... ON DUPLICATE KEY UPDATE, v11
// ContentI18nRepository::write / TypeI18n::upsert).
type Store interface {
	// DefaultName returns the main-table name of the entity (the default-
	// language name), or ok=false when the entity does not exist.
	DefaultName(ctx context.Context, kind Kind, id int32) (name string, ok bool, err error)

	// Translation returns the i18n row for (kind, id, lang), or nil when there
	// is no such row. The default language is never stored in an i18n table, so
	// a call with lang == defaultLang simply returns nil.
	Translation(ctx context.Context, kind Kind, id int32, lang string) (*Translation, error)

	// Translations returns every i18n row for the entity, keyed by lang
	// (excluding the default language, which lives in the main table). A missing
	// entity yields an empty map (the service performs the existence check via
	// DefaultName).
	Translations(ctx context.Context, kind Kind, id int32) (map[string]*Translation, error)

	// Upsert writes or overwrites the translation for (kind, id, lang) with the
	// given name, atomically on the (entity_id, lang) composite primary key, and
	// returns the stored row (with source=manual, status=1 and an updated
	// UpdatedAt). The service has already validated kind, lang and the entity's
	// existence.
	Upsert(ctx context.Context, kind Kind, id int32, lang, name string) (*Translation, error)
}

// Service implements the D03 catalog multi-language fallback and read/write
// slice shared by the seven translated entities.
type Service struct {
	store Store
}

// New returns a Service backed by the given store.
func New(store Store) *Service {
	return &Service{store: store}
}

// Resolve returns the entity's name in lang with the default-language fallback,
// enforcing the enabled-language gate. lang must be servable: empty (no prefix)
// or defaultLang read the main-table name (Fallback=false); any other lang must
// be in enabled, else the result is ErrNotFound (an un-enabled language prefix
// maps to 404, never a silent fallback to the default language). A servable
// non-default language uses its i18n name when present and non-empty, otherwise
// the main-table name with Fallback=true (name_fallback). A missing entity is
// ErrNotFound.
func (s *Service) Resolve(ctx context.Context, kind Kind, id int32, lang, defaultLang string, enabled []string) (Name, error) {
	if !kind.Valid() {
		return Name{}, ErrValidationFailed
	}
	if !Enabled(lang, defaultLang, enabled) {
		return Name{}, ErrNotFound
	}
	if lang == "" {
		lang = defaultLang
	}

	base, ok, err := s.store.DefaultName(ctx, kind, id)
	if err != nil {
		return Name{}, err
	}
	if !ok {
		return Name{}, ErrNotFound
	}

	if lang == defaultLang {
		return Name{Value: base, Fallback: false}, nil
	}

	tr, err := s.store.Translation(ctx, kind, id, lang)
	if err != nil {
		return Name{}, err
	}
	translated := ""
	if tr != nil {
		translated = tr.Name
	}
	name, fallback := PickName(lang, defaultLang, base, translated)
	return Name{Value: name, Fallback: fallback}, nil
}

// TranslatedLangs returns the entity's hreflang candidates: the default
// language always first, then the non-default languages with a non-empty name
// translation (v11 translatedLangs). A missing entity is ErrNotFound.
func (s *Service) TranslatedLangs(ctx context.Context, kind Kind, id int32, defaultLang string) ([]string, error) {
	if !kind.Valid() {
		return nil, ErrValidationFailed
	}
	if _, ok, err := s.store.DefaultName(ctx, kind, id); err != nil {
		return nil, err
	} else if !ok {
		return nil, ErrNotFound
	}

	trs, err := s.store.Translations(ctx, kind, id)
	if err != nil {
		return nil, err
	}

	names := make(map[string]string, len(trs))
	for lang, tr := range trs {
		if tr != nil && tr.Name != "" {
			names[lang] = tr.Name
		}
	}
	return TranslatedLangs(defaultLang, names), nil
}

// Hreflang returns the enabled languages among the entity's translated
// languages — the hreflang alternates to emit. The default language is always
// published; un-enabled languages are never published, so a single-language
// site emits only the default language even when translations for other
// languages exist. A missing entity is ErrNotFound.
func (s *Service) Hreflang(ctx context.Context, kind Kind, id int32, defaultLang string, enabled []string) ([]string, error) {
	translated, err := s.TranslatedLangs(ctx, kind, id, defaultLang)
	if err != nil {
		return nil, err
	}
	return HreflangLangs(translated, enabled), nil
}

// AdminLang is one language cell of the admin edit read. It covers all nine
// supported languages regardless of the front-site enabled set (v11 detail,
// 后台编辑页展示全部 9 语言译文录入格，即使某语言当前未对外启用).
type AdminLang struct {
	Lang string
	Name string
	// Translated reports whether a translation exists for this language. It is
	// always false for the default language (its content is the main-table
	// fields, not an i18n row, matching v11 detail's `translated => $row !==
	// null`); for a non-default language it reports whether an i18n row exists.
	Translated bool
	Status     int8
	Source     string
}

// AdminTranslations returns the admin edit view of an entity's translations:
// all 9 supported languages in canonical order, not filtered by the front-site
// enabled set. The default language's cell is empty (Name="" and
// Translated=false): v11 detail() reads the i18n table for that cell, which has
// no default-language row, and the default-language name lives in the entity's
// own main-table field (returned separately by the entity detail), not in the
// i18n grid. The other eight languages carry their i18n name (empty when
// untranslated, with Translated=false). A missing entity is ErrNotFound.
func (s *Service) AdminTranslations(ctx context.Context, kind Kind, id int32, defaultLang string) ([]AdminLang, error) {
	if !kind.Valid() {
		return nil, ErrValidationFailed
	}
	if _, ok, err := s.store.DefaultName(ctx, kind, id); err != nil {
		return nil, err
	} else if !ok {
		return nil, ErrNotFound
	}

	trs, err := s.store.Translations(ctx, kind, id)
	if err != nil {
		return nil, err
	}

	out := make([]AdminLang, 0, len(supportedLangs))
	for _, lang := range supportedLangs {
		cell := AdminLang{Lang: lang}
		if lang == defaultLang {
			out = append(out, cell)
			continue
		}
		if tr := trs[lang]; tr != nil {
			cell.Name = tr.Name
			cell.Translated = true
			cell.Status = tr.Status
			cell.Source = tr.Source
		}
		out = append(out, cell)
	}
	return out, nil
}

// Upsert writes the translation name for (kind, id, lang). It mirrors v11
// ContentI18nRepository::normalize / write:
//
//   - kind must be one of the seven translated entities, else ErrValidationFailed;
//   - lang must be one of the 9 supported languages (the admin write path uses
//     the full set, not the front-site enabled set), else ErrValidationFailed;
//   - lang must not be the default language (its content is the main-table
//     fields, never an i18n row), else ErrValidationFailed;
//   - the entity must exist, else ErrNotFound.
//
// The default-language rejection matches v11 ContentI18nRepository::normalize
// for art/manga/actor/role/topic/website (six of the seven entities). The one
// exception is v11 TypeService::upsertI18nFields, which checks only the
// 9-language ceiling and therefore permits writing a type_i18n row for the
// default language; that row is then ignored by translatedLangs/formatPublic
// (which always read the default language from the main table), so it is a v11
// quirk this shared slice deliberately does not reproduce.
//
// It returns the stored translation (source=manual, status=1).
func (s *Service) Upsert(ctx context.Context, kind Kind, id int32, lang, defaultLang, name string) (*Translation, error) {
	if !kind.Valid() {
		return nil, ErrValidationFailed
	}
	if !IsSupported(lang) {
		return nil, ErrValidationFailed
	}
	if lang == defaultLang {
		return nil, ErrValidationFailed
	}
	if _, ok, err := s.store.DefaultName(ctx, kind, id); err != nil {
		return nil, err
	} else if !ok {
		return nil, ErrNotFound
	}
	return s.store.Upsert(ctx, kind, id, lang, name)
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data. It models the per-entity main-table name and the
// (kind, id, lang) translation rows with the composite-primary-key overwrite
// semantics.
type MemoryStore struct {
	mu    sync.RWMutex
	names map[Kind]map[int32]string
	trs   map[Kind]map[int32]map[string]*Translation
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		names: make(map[Kind]map[int32]string),
		trs:   make(map[Kind]map[int32]map[string]*Translation),
	}
}

// SetDefaultName records the main-table (default-language) name for (kind, id).
// It is a test/dev helper; production persists this on the main table.
func (m *MemoryStore) SetDefaultName(kind Kind, id int32, name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.names[kind] == nil {
		m.names[kind] = make(map[int32]string)
	}
	m.names[kind][id] = name
}

// SetTranslation records the i18n name for (kind, id, lang), with
// source=manual/status=1 to mirror a manual admin write. It is a test/dev
// helper.
func (m *MemoryStore) SetTranslation(kind Kind, id int32, lang, name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.trs[kind] == nil {
		m.trs[kind] = make(map[int32]map[string]*Translation)
	}
	if m.trs[kind][id] == nil {
		m.trs[kind][id] = make(map[string]*Translation)
	}
	m.trs[kind][id][lang] = &Translation{
		EntityID:  id,
		Lang:      lang,
		Name:      name,
		Status:    1,
		Source:    "manual",
		UpdatedAt: time.Now(),
	}
}

// DefaultName implements Store.
func (m *MemoryStore) DefaultName(_ context.Context, kind Kind, id int32) (string, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	name, ok := m.names[kind][id]
	return name, ok, nil
}

// Translation implements Store.
func (m *MemoryStore) Translation(_ context.Context, kind Kind, id int32, lang string) (*Translation, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if tr := m.trs[kind][id][lang]; tr != nil {
		cp := *tr
		return &cp, nil
	}
	return nil, nil
}

// Translations implements Store.
func (m *MemoryStore) Translations(_ context.Context, kind Kind, id int32) (map[string]*Translation, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	src := m.trs[kind][id]
	out := make(map[string]*Translation, len(src))
	for lang, tr := range src {
		if tr != nil {
			cp := *tr
			out[lang] = &cp
		}
	}
	return out, nil
}

// Upsert implements Store, overwriting the (kind, id, lang) row atomically in
// memory (the GORM adapter uses INSERT ... ON DUPLICATE KEY UPDATE on the
// composite primary key). The UpdatedAt timestamp is refreshed on every write,
// matching v11's write of `updated_at` = $now.
func (m *MemoryStore) Upsert(_ context.Context, kind Kind, id int32, lang, name string) (*Translation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.trs[kind] == nil {
		m.trs[kind] = make(map[int32]map[string]*Translation)
	}
	if m.trs[kind][id] == nil {
		m.trs[kind][id] = make(map[string]*Translation)
	}
	tr := &Translation{
		EntityID:  id,
		Lang:      lang,
		Name:      name,
		Status:    1,
		Source:    "manual",
		UpdatedAt: time.Now(),
	}
	m.trs[kind][id][lang] = tr
	return tr, nil
}
