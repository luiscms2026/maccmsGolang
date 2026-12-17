// Package synctypes implements the D10 collect category-sync slice: the v11
// CollectTypeSyncService::syncTypes / autoBind entry points
// (app/common/service/collect/CollectTypeSyncService.php:58,120).
//
// syncTypes builds the resource site's remote category names (or the caller's
// explicit name list) into the local `type` tree under the collect's own `mid`,
// generating a unique `en` alias from the name via pinyin (a duplicate pinyin
// base gets a numeric suffix, issue #518 casing preserved); role (mid=9) is
// refused with validation_failed. autoBind walks the three matching rounds —
// exact name, the custom `collect.vod_type_map` rule (local name = remote
// name), then fuzzy — and binds only the still-unbound remote categories, so an
// already-bound remote id is never overwritten. Both the three-level matching
// and the bind write reuse the sibling binding package (MatchUnbound +
// BindMissing); the target-type existence + mid-consistency guard
// (collect_binding_type_invalid, HTTP 422) stays in the binding slice's
// BindMany and is reused, not reimplemented here.
//
// The package is self-contained: persistence is expressed through the Store
// interface (a superset of binding.Store) so a later GORM adapter can plug the
// `collect` / `type` tables without touching this package; the remote category
// fetch goes through the RemoteFetcher interface; the pinyin table and the
// auto-bind config (vod_type_map / type_synonyms) are injected. Tests run
// against synthetic values only; no database, network or real data is
// involved.
//
// Out of scope for this slice and left to the integrator: autoBindSilently
// (the pre-run silent bind without the custom-rule round — part of the collect
// run lifecycle, not this slice), the HTTP endpoints
// (`POST /admin/collects/:id/categories/sync`,
// `POST /admin/collects/:id/binding/auto` — V26397/V26511), the
// DeadlockRetry + row-lock transaction wrapper, and the i18n message
// localization (the result Message fields carry a deterministic summary).
package synctypes

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/taxonomy"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/binding"
)

// midRole is the resource-site content type for roles (dedupe.MidRole). v11
// refuses to sync/bind a role station because roles are not a category tree.
const midRole int8 = 9

// Field bounds mirrored from v11 CollectTypeSyncService private constants.
const (
	nameMaxLength    = 30
	enMaxLength      = 60
	enSuffixAttempts = 50
)

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 to 404/422/502 responses.
// collect_binding_type_invalid and collect_source_unreachable are carried by
// the reused binding / source packages and deliberately not re-declared here.
const (
	CodeValidationFailed = "validation_failed"       // role(mid=9) 拒绝同步, HTTP 422
	CodeNotFound         = "not_found"               // collect row missing, HTTP 404
	CodeParentInvalid    = "type_parent_invalid"     // 父分类不合法, HTTP 422
	CodeEnDuplicate      = "type_en_duplicate"       // en 撞库且重试耗尽, HTTP 422
	CodeNoRemoteTypes    = "collect_no_remote_types" // 远端无分类, HTTP 502
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed = errors.New("synctypes: validation_failed")
	ErrNotFound         = errors.New("synctypes: not_found")
	ErrParentInvalid    = errors.New("synctypes: type_parent_invalid")
	ErrEnDuplicate      = errors.New("synctypes: type_en_duplicate")
	ErrNoRemoteTypes    = errors.New("synctypes: collect_no_remote_types")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters. Errors originating in the reused binding/source packages are mapped
// by their own Code functions.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrParentInvalid):
		return CodeParentInvalid
	case errors.Is(err, ErrEnDuplicate):
		return CodeEnDuplicate
	case errors.Is(err, ErrNoRemoteTypes):
		return CodeNoRemoteTypes
	default:
		return ""
	}
}

// Type is the minimal view of a local `type` row this slice reads/writes: the
// identity, the display name, the URL alias (En), the module (Mid) and the
// parent (Pid, 0 = top-level).
type Type struct {
	ID   int64
	Name string
	En   string
	Mid  int8
	Pid  int64
}

// Store is the persistence boundary for the collect category-sync slice. It is
// a superset of binding.Store (Collect / TypeExists / SaveBinding are the
// binding package's write contract), plus the type-table reads/writes syncTypes
// needs (ListTypes / FindType / FindByEn / CreateType). A GORM adapter
// implements it in production; MemoryStore backs tests and local dev. The
// adapter owns the surrounding transaction and row locks (v11 runs the type
// create and the binding write in DeadlockRetry + Db::transaction with
// lock(true)); CreateType must report ErrEnDuplicate when the `en` alias is
// already taken.
type Store interface {
	// Collect returns the collect row's mid and its current binding map
	// (remote id -> local type id), or ErrNotFound when the row does not exist.
	Collect(ctx context.Context, id int64) (mid int8, binding map[string]int64, err error)
	// TypeExists reports whether a local `type` row with the given id and mid
	// exists (the binding.BindMany mid-consistency guard).
	TypeExists(ctx context.Context, typeID int64, mid int8) (bool, error)
	// ListTypes returns the local types with the given mid, ordered by id
	// ascending (v11 `where mid order id asc`).
	ListTypes(ctx context.Context, mid int8) ([]Type, error)
	// FindType returns the type with the given id, or nil when it does not
	// exist.
	FindType(ctx context.Context, id int64) (*Type, error)
	// FindByEn returns the type whose en matches case-insensitively (matching
	// the `utf8mb4_0900_ai_ci` collation), or nil when none exists.
	FindByEn(ctx context.Context, en string) (*Type, error)
	// CreateType inserts a new type row and returns the persisted row with its
	// assigned id. It returns ErrEnDuplicate when another type already carries
	// the same en.
	CreateType(ctx context.Context, t *Type) (*Type, error)
	// SaveBinding persists the binding map for the collect row. It is only
	// called for rows the service has already loaded via Collect; adapters
	// should still report ErrNotFound for a missing row.
	SaveBinding(ctx context.Context, id int64, binding map[string]int64) error
}

// RemoteFetcher pulls the remote category list for a collect (v11
// CollectTypeSyncService::fetchRemote / CollectSourceClient::fetchCategories).
// The production implementation wraps source.CollectSourceClient.FetchCategories
// and builds the remote-id -> name map (dropping empty ids, later duplicate ids
// winning); a fetch/parse/block failure is already mapped to
// source.ErrUnreachable (collect_source_unreachable, HTTP 502) and propagated
// verbatim. A reachable site with no category list yields an empty map (no
// error).
type RemoteFetcher interface {
	FetchCategories(ctx context.Context, collectID int64) (map[string]string, error)
}

// PinyinFunc generates a URL alias from a name, mirroring v10 Pinyin::get (no
// separator, preserving case) with a rune-length cap. Production wires the v10
// pinyin table through taxonomy.Pinyin; tests inject a synthetic table.
type PinyinFunc func(name string, maxLen int) string

// SyncResult is the outcome of SyncTypes (v11 syncTypes return shape).
type SyncResult struct {
	Added   int
	Skipped int
	Message string
}

// BindResult is the outcome of AutoBind (v11 autoBind return shape).
type BindResult struct {
	Bound   int
	Total   int
	Message string
}

// Service implements the D10 collect category-sync slice.
type Service struct {
	store       Store
	remote      RemoteFetcher
	pinyin      PinyinFunc
	customRules func(ctx context.Context) (map[string]string, error)
	synonyms    func(ctx context.Context) (binding.Synonyms, error)
}

// Option configures a Service.
type Option func(*Service)

// WithPinyin injects the pinyin fallback used to derive the `en` alias from a
// category name.
func WithPinyin(p PinyinFunc) Option {
	return func(s *Service) { s.pinyin = p }
}

// WithCustomRules injects the auto-bind custom-rule table resolver
// (`collect.vod_type_map`, remote name -> local name).
func WithCustomRules(f func(ctx context.Context) (map[string]string, error)) Option {
	return func(s *Service) { s.customRules = f }
}

// WithSynonyms injects the auto-bind fuzzy-match synonym table resolver
// (`collect.type_synonyms` / built-in factory table).
func WithSynonyms(f func(ctx context.Context) (binding.Synonyms, error)) Option {
	return func(s *Service) { s.synonyms = f }
}

// New returns a Service backed by the given store and remote fetcher, applying
// any options. A nil pinyin defaults to the ASCII-only fallback
// (taxonomy.Pinyin with an empty table), which keeps ASCII letters and digits
// and drops everything else.
func New(store Store, remote RemoteFetcher, opts ...Option) *Service {
	s := &Service{
		store:       store,
		remote:      remote,
		pinyin:      func(name string, maxLen int) string { return taxonomy.Pinyin(name, nil, maxLen) },
		customRules: func(context.Context) (map[string]string, error) { return nil, nil },
		synonyms:    func(context.Context) (binding.Synonyms, error) { return nil, nil },
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// SyncTypes mirrors v11 CollectTypeSyncService::syncTypes: build the remote
// category names (or the caller's explicit name list) into the local `type`
// tree under the collect's mid, generating a unique `en` alias per name.
//
// A role station (mid=9) is refused with ErrValidationFailed (HTTP 422). A
// non-zero pid must reference an existing top-level (pid=0) same-mid type,
// otherwise ErrParentInvalid. When names is nil the remote categories are
// fetched (ErrNoRemoteTypes when the site yields none); names already present
// in the same mid are skipped, and a duplicate within one batch is skipped too.
// Names that fail sanitization (empty, over 30 runes, disallowed format chars,
// or non-tag-strippable to empty) are silently dropped, mirroring v11.
func (s *Service) SyncTypes(ctx context.Context, collectID int64, names []string, pid int64) (*SyncResult, error) {
	mid, _, err := s.store.Collect(ctx, collectID)
	if err != nil {
		return nil, err
	}
	if mid == midRole {
		return nil, ErrValidationFailed
	}

	if pid != 0 {
		parent, err := s.store.FindType(ctx, pid)
		if err != nil {
			return nil, err
		}
		if parent == nil || parent.Pid != 0 || parent.Mid != mid {
			return nil, ErrParentInvalid
		}
	}

	if names == nil {
		remote, err := s.remote.FetchCategories(ctx, collectID)
		if err != nil {
			return nil, err
		}
		if len(remote) == 0 {
			return nil, ErrNoRemoteTypes
		}
		names = remoteNames(remote)
	}

	// 已存在判定：同 mid 下名称精确相等；新建的随即并入，同批重名第二次出现即算跳过。
	existing := make(map[string]int64)
	types, err := s.store.ListTypes(ctx, mid)
	if err != nil {
		return nil, err
	}
	for _, t := range types {
		existing[t.Name] = t.ID
	}

	added, skipped := 0, 0
	for _, raw := range names {
		name, ok := sanitizeName(raw)
		if !ok {
			continue
		}
		if _, exists := existing[name]; exists {
			skipped++
			continue
		}
		id, err := s.createType(ctx, name, mid, pid)
		if err != nil {
			return nil, err
		}
		existing[name] = id
		added++
	}

	return &SyncResult{
		Added:   added,
		Skipped: skipped,
		Message: fmt.Sprintf("synced %d, skipped %d", added, skipped),
	}, nil
}

// AutoBind mirrors v11 CollectTypeSyncService::autoBind: walk the three
// matching rounds (exact -> custom `collect.vod_type_map` rule -> fuzzy) over
// the still-unbound remote categories and bind the new matches, never
// overwriting an already-bound remote id. The matching and the bind write reuse
// the binding package (MatchUnbound + BindMissing); the target-type existence +
// mid-consistency guard remains in binding.BindMany.
//
// A role station (mid=9) is refused with ErrValidationFailed; an empty remote
// category list is ErrNoRemoteTypes (HTTP 502).
func (s *Service) AutoBind(ctx context.Context, collectID int64) (*BindResult, error) {
	mid, current, err := s.store.Collect(ctx, collectID)
	if err != nil {
		return nil, err
	}
	if mid == midRole {
		return nil, ErrValidationFailed
	}

	remote, err := s.remote.FetchCategories(ctx, collectID)
	if err != nil {
		return nil, err
	}
	if len(remote) == 0 {
		return nil, ErrNoRemoteTypes
	}

	local, err := s.store.ListTypes(ctx, mid)
	if err != nil {
		return nil, err
	}
	customRules, err := s.customRules(ctx)
	if err != nil {
		return nil, err
	}
	synonyms, err := s.synonyms(ctx)
	if err != nil {
		return nil, err
	}

	localList := make([]binding.LocalType, 0, len(local))
	for _, t := range local {
		localList = append(localList, binding.LocalType{ID: t.ID, Name: t.Name})
	}

	result := binding.MatchUnbound(localList, remote, current, customRules, synonyms, true)

	// Reuse the binding slice's bind write: BindMissing only fills unbound ids,
	// so an already-bound remote id is never overwritten.
	bs := binding.New(s.store)
	if err := bs.BindMissing(ctx, collectID, result.New); err != nil {
		return nil, err
	}

	return &BindResult{
		Bound:   result.Bound,
		Total:   len(remote),
		Message: fmt.Sprintf("bound %d of %d", result.Bound, len(remote)),
	}, nil
}

// createType mirrors v11 CollectTypeSyncService::createType: derive the pinyin
// base (capped at enMaxLength-4, "type" when empty), then try base, base+"2",
// ... base+"51" until an unused `en` is found and inserted. A concurrent
// duplicate (CreateType returns ErrEnDuplicate) retries with the next suffix;
// after all attempts it gives up with ErrEnDuplicate.
func (s *Service) createType(ctx context.Context, name string, mid int8, pid int64) (int64, error) {
	base := s.pinyin(name, enMaxLength-4)
	if base == "" {
		base = "type"
	}

	for attempt := 0; attempt <= enSuffixAttempts; attempt++ {
		en := base
		if attempt > 0 {
			en = base + strconv.Itoa(attempt+1)
		}

		existing, err := s.store.FindByEn(ctx, en)
		if err != nil {
			return 0, err
		}
		if existing != nil {
			continue
		}

		created, err := s.store.CreateType(ctx, &Type{Name: name, En: en, Mid: mid, Pid: pid})
		if err != nil {
			if errors.Is(err, ErrEnDuplicate) {
				continue
			}
			return 0, err
		}
		return created.ID, nil
	}

	return 0, ErrEnDuplicate
}

// remoteNames projects the remote id -> name map to a name list in stable
// (remote-id ascending) order. The v11 fetchRemote preserves the source list
// order, which is not semantically significant for syncTypes (only the final en
// uniqueness matters), so a deterministic order is used here.
func remoteNames(remote map[string]string) []string {
	ids := make([]string, 0, len(remote))
	for id := range remote {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		names = append(names, remote[id])
	}
	return names
}

// phpTrimChars is PHP trim()'s default character list (" \t\n\r\0\x0B"), the
// set v11 sanitizeName uses.
const phpTrimChars = " \t\n\r\x00\x0B"

// sanitizeName mirrors v11 CollectTypeSyncService::sanitizeName: strip tags,
// trim (before and after), then skip a name that is empty, over 30 runes, or
// carries a disallowed format character. It returns (name, ok).
func sanitizeName(raw string) (string, bool) {
	name := strings.Trim(stripTags(strings.Trim(raw, phpTrimChars)), phpTrimChars)
	if name == "" || utf8.RuneCountInString(name) > nameMaxLength || hasDisallowedChar(name) {
		return "", false
	}
	return name, true
}

// stripTags mirrors PHP strip_tags() for the category-name sanitizer: it
// removes HTML/PHP tag spans (`<...>`) while keeping the text between them. A
// `<` only starts a tag when the byte after it is not ASCII whitespace (so
// `2 < 3` keeps its `<`), and a quoted `>` inside an attribute value is ignored.
func stripTags(s string) string {
	var b strings.Builder
	i, n := 0, len(s)
	for i < n {
		if s[i] == '<' && i+3 < n && s[i+1] == '!' && s[i+2] == '-' && s[i+3] == '-' {
			i += 4
			for i < n {
				if i+2 < n && s[i] == '-' && s[i+1] == '-' && s[i+2] == '>' {
					i += 3
					break
				}
				i++
			}
			continue
		}
		if s[i] == '<' && !(i+1 < n && isASCIISpace(s[i+1])) {
			i++
			quote := byte(0)
			for i < n {
				c := s[i]
				if c == '\'' || c == '"' {
					if quote == 0 {
						quote = c
					} else if quote == c {
						quote = 0
					}
				} else if c == '>' && quote == 0 {
					i++
					break
				}
				i++
			}
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// isASCIISpace mirrors the C isspace() set PHP's strip_tags() uses to decide
// whether `<` begins a tag.
func isASCIISpace(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\v', '\f', '\r':
		return true
	}
	return false
}

// hasDisallowedChar mirrors v11 FormatCharGuard::hasDisallowedChar: rejects
// ASCII control chars (0x00-0x1F) and DEL (0x7F), Unicode line/paragraph
// separators (U+2028/U+2029), and every Cf format char except ZWNJ (U+200C),
// ZWJ (U+200D) and soft hyphen (U+00AD).
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == '\u2028' || r == '\u2029' {
			return true
		}
		if unicode.Is(unicode.Cf, r) {
			switch r {
			case '\u200C', '\u200D', '\u00AD':
				// explicitly allowed format chars
			default:
				return true
			}
		}
	}
	return false
}

// cloneBinding returns a defensive copy of b.
func cloneBinding(b map[string]int64) map[string]int64 {
	out := make(map[string]int64, len(b))
	for k, v := range b {
		out[k] = v
	}
	return out
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real data.
type MemoryStore struct {
	mu       sync.RWMutex
	collects map[int64]*collectRow // collect id -> mid + binding
	types    map[int64]*Type       // type id -> type
	byEn     map[string]*Type      // strings.ToLower(en) -> type
	nextType int64
}

type collectRow struct {
	mid     int8
	binding map[string]int64
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		collects: make(map[int64]*collectRow),
		types:    make(map[int64]*Type),
		byEn:     make(map[string]*Type),
		nextType: 1,
	}
}

// SeedCollect registers a collect row with the given mid and initial binding.
func (m *MemoryStore) SeedCollect(id int64, mid int8, binding map[string]int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.collects[id] = &collectRow{mid: mid, binding: cloneBinding(binding)}
}

// SeedType registers a pre-existing local type. The id counter advances past
// the seeded id.
func (m *MemoryStore) SeedType(t Type) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.insert(t)
}

// insert stores a defensive copy of t and advances the id counter.
func (m *MemoryStore) insert(t Type) {
	cp := t
	if cp.ID >= m.nextType {
		m.nextType = cp.ID + 1
	}
	m.types[cp.ID] = &cp
	if cp.En != "" {
		m.byEn[strings.ToLower(cp.En)] = &cp
	}
}

// Collect implements Store.
func (m *MemoryStore) Collect(_ context.Context, id int64) (int8, map[string]int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c, ok := m.collects[id]
	if !ok {
		return 0, nil, ErrNotFound
	}
	return c.mid, cloneBinding(c.binding), nil
}

// TypeExists implements Store.
func (m *MemoryStore) TypeExists(_ context.Context, typeID int64, mid int8) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.types[typeID]
	return ok && t.Mid == mid, nil
}

// ListTypes implements Store.
func (m *MemoryStore) ListTypes(_ context.Context, mid int8) ([]Type, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []Type
	for _, t := range m.types {
		if t.Mid == mid {
			out = append(out, *t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// FindType implements Store.
func (m *MemoryStore) FindType(_ context.Context, id int64) (*Type, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.types[id]
	if !ok {
		return nil, nil
	}
	cp := *t
	return &cp, nil
}

// FindByEn implements Store.
func (m *MemoryStore) FindByEn(_ context.Context, en string) (*Type, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.byEn[strings.ToLower(en)]
	if !ok {
		return nil, nil
	}
	cp := *t
	return &cp, nil
}

// CreateType implements Store. It runs under the store mutex — the in-memory
// analogue of the transaction + unique constraint the GORM adapter owns — and
// re-checks the `en` uniqueness and the parent legality before inserting.
func (m *MemoryStore) CreateType(_ context.Context, t *Type) (*Type, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t.En != "" {
		if _, ok := m.byEn[strings.ToLower(t.En)]; ok {
			return nil, ErrEnDuplicate
		}
	}
	if t.Pid != 0 {
		parent, ok := m.types[t.Pid]
		if !ok || parent.Pid != 0 || parent.Mid != t.Mid {
			return nil, ErrParentInvalid
		}
	}
	cp := *t
	cp.ID = m.nextType
	m.nextType++
	m.types[cp.ID] = &cp
	if cp.En != "" {
		m.byEn[strings.ToLower(cp.En)] = &cp
	}
	return &cp, nil
}

// SaveBinding implements Store.
func (m *MemoryStore) SaveBinding(_ context.Context, id int64, binding map[string]int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.collects[id]
	if !ok {
		return ErrNotFound
	}
	c.binding = cloneBinding(binding)
	return nil
}

// Compile-time guarantees: MemoryStore satisfies Store, and Store satisfies
// binding.Store (so the auto-bind path reuses the binding package verbatim).
var (
	_ Store         = (*MemoryStore)(nil)
	_ binding.Store = Store(nil)
)
