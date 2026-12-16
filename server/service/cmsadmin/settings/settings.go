// Package settings implements the D01 CMS configuration settings slice:
// scope/key whitelist, partial update and secret masking with mask
// non-overwrite. It is self-contained — persistence is expressed through the
// Store interface so a later adapter can plug the `config` table without
// touching this package. Tests run against the in-memory store with synthetic
// values only; no database, network or real credentials are involved.
package settings

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// SecretMask is the fixed placeholder returned for non-empty secret fields. It
// is a constant-length string that never leaks the original value length. Empty
// secret fields are returned as the empty string so callers can distinguish
// "configured" from "not configured".
const SecretMask = "********"

// Sentinel errors. Detail (scope/key) is wrapped via fmt.Errorf with %w so
// callers can use errors.Is.
var (
	ErrUnknownScope = errors.New("settings: unknown scope")
	ErrUnknownKey   = errors.New("settings: unknown key")
	ErrTypeMismatch = errors.New("settings: type mismatch")
	ErrInvalidEnum  = errors.New("settings: invalid enum value")
	ErrTooLong      = errors.New("settings: value too long")
	ErrOutOfRange   = errors.New("settings: value out of range")
	ErrInvalidURL   = errors.New("settings: invalid url")
)

// FieldType describes the value shape enforced for a field.
type FieldType string

const (
	TypeString  FieldType = "string"
	TypeInt     FieldType = "int"
	TypeBool    FieldType = "bool"
	TypeEnum    FieldType = "enum"
	TypeURL     FieldType = "url"
	TypeDecimal FieldType = "decimal"
)

// Field declares one config key inside a scope. It is the unit of the
// whitelist: any key not present in a scope's Fields is rejected on update.
type Field struct {
	Name    string
	Type    FieldType
	Secret  bool     // masked on admin read; mask/empty write keeps the stored value
	Enum    []string // allowed values when Type == TypeEnum
	MaxLen  int      // max bytes for string-like types (0 = unlimited)
	Min     *float64 // inclusive lower bound for int/decimal (nil = unbounded)
	Max     *float64 // inclusive upper bound for int/decimal (nil = unbounded)
	Default any      // value used when the key is absent
}

// Scope is a named group of config fields.
type Scope struct {
	Name string
	// Fields is the authoritative whitelist; order is preserved for stable
	// output.
	Fields []Field

	index map[string]Field
}

// NewScope builds a Scope and indexes its fields by name.
func NewScope(name string, fields ...Field) *Scope {
	s := &Scope{Name: name, Fields: fields}
	s.reindex()
	return s
}

func (s *Scope) reindex() {
	s.index = make(map[string]Field, len(s.Fields))
	for _, f := range s.Fields {
		s.index[f.Name] = f
	}
}

func (s *Scope) field(name string) (Field, bool) {
	f, ok := s.index[name]
	return f, ok
}

// Definition is a registry of scopes keyed by name.
type Definition struct {
	scopes map[string]*Scope
	order  []string
}

// NewDefinition builds a Definition from the given scopes. Scopes created via a
// struct literal are indexed defensively.
func NewDefinition(scopes ...*Scope) *Definition {
	d := &Definition{scopes: make(map[string]*Scope, len(scopes))}
	for _, s := range scopes {
		if s.index == nil {
			s.reindex()
		}
		d.scopes[s.Name] = s
		d.order = append(d.order, s.Name)
	}
	sort.Strings(d.order)
	return d
}

// Scope returns the scope with the given name.
func (d *Definition) Scope(name string) (*Scope, bool) {
	s, ok := d.scopes[name]
	return s, ok
}

// Store is the persistence boundary for scope values. A config-table adapter
// implements it in production; MemoryStore backs tests and local dev.
type Store interface {
	// Load returns the stored values for a scope, or an empty map when none
	// exist.
	Load(ctx context.Context, scope string) (map[string]any, error)
	// Save persists the given values for a scope. The exact semantics are the
	// implementation's: MemoryStore replaces the scope, the config-table
	// adapter upserts the given keys. Service.Update prefers ScopeUpdater (when
	// available) for the atomic partial-update path instead of Save.
	Save(ctx context.Context, scope string, values map[string]any) error
}

// ScopeUpdater is an optional Store capability. Stores that can apply a partial
// update atomically — reading the current scope and persisting only the
// submitted keys inside one transaction that holds the scope row lock — implement
// it. The config-table adapter and MemoryStore do; simple test doubles that only
// implement Load/Save fall back to the read-merge-write path.
type ScopeUpdater interface {
	// UpdateScope atomically persists the keys present in patch (keys absent
	// from patch keep their stored value) within a transaction that holds the
	// scope row lock (v11 `SELECT ... FOR UPDATE`), and returns the resulting
	// stored values.
	UpdateScope(ctx context.Context, scope string, patch map[string]any) (map[string]any, error)
}

// MemoryStore is an in-memory Store. It is intended for tests and local
// development only; it is not shared across processes and must not be used to
// persist real configuration.
type MemoryStore struct {
	mu     sync.RWMutex
	values map[string]map[string]any
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{values: make(map[string]map[string]any)}
}

// Load implements Store.
func (m *MemoryStore) Load(_ context.Context, scope string) (map[string]any, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	src, ok := m.values[scope]
	if !ok {
		return map[string]any{}, nil
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = cloneValue(v)
	}
	return out, nil
}

// Save implements Store.
func (m *MemoryStore) Save(_ context.Context, scope string, values map[string]any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make(map[string]any, len(values))
	for k, v := range values {
		cp[k] = cloneValue(v)
	}
	m.values[scope] = cp
	return nil
}

// UpdateScope implements ScopeUpdater: it merges the patch into the scope's
// stored values under the write lock and returns the resulting map. Keys absent
// from the patch keep their stored value, so concurrent partial updates to
// different keys in the same scope never lose each other's writes.
func (m *MemoryStore) UpdateScope(_ context.Context, scope string, patch map[string]any) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	src, ok := m.values[scope]
	if !ok {
		src = make(map[string]any, len(patch))
		m.values[scope] = src
	}
	for k, v := range patch {
		src[k] = cloneValue(v)
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = cloneValue(v)
	}
	return out, nil
}

// Service implements the D01 CMS settings slice: whitelist, partial update and
// secret masking.
type Service struct {
	def   *Definition
	store Store
}

// New returns a Service backed by the given definition and store.
func New(def *Definition, store Store) *Service {
	return &Service{def: def, store: store}
}

// Get returns the internal (real) values for a scope, applying field defaults
// for missing keys. Callers must never surface this directly to the admin;
// use GetForAdmin for that.
func (s *Service) Get(ctx context.Context, scope string) (map[string]any, error) {
	sc, ok := s.def.Scope(scope)
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownScope, scope)
	}
	stored, err := s.store.Load(ctx, scope)
	if err != nil {
		return nil, err
	}
	return applyDefaults(sc, stored), nil
}

// applyDefaults builds the schema-complete view of a scope: every declared field
// is present, taking the stored value (re-typed per the field schema, mirroring
// v11 ConfigService get()'s read-cast) or the field default when absent.
func applyDefaults(sc *Scope, stored map[string]any) map[string]any {
	out := make(map[string]any, len(sc.Fields))
	for _, f := range sc.Fields {
		if v, ok := stored[f.Name]; ok {
			out[f.Name] = normalizeValue(f, v)
		} else {
			out[f.Name] = cloneValue(f.Default)
		}
	}
	return out
}

// viewForAdmin is the admin-facing view of a scope for the Update response: the
// schema-complete map (defaults applied, values re-typed) with non-empty secret
// fields masked. It reuses applyDefaults so the write response is byte-identical
// in shape to GetForAdmin.
func (s *Service) viewForAdmin(sc *Scope, stored map[string]any) map[string]any {
	return s.mask(sc.Name, applyDefaults(sc, stored))
}

// normalizeValue re-types a stored value to the field's schema type. The config
// table stores every value as JSON, so numbers decode back as float64; v11
// ConfigService get() casts them per field schema on read. Without this a TypeInt
// field would read back as float64 from the config store but int64 from
// MemoryStore, breaking downstream type assertions.
func normalizeValue(f Field, v any) any {
	switch f.Type {
	case TypeInt:
		if n, ok := normalizeInt(v); ok {
			return n
		}
	case TypeDecimal:
		switch n := v.(type) {
		case int:
			return float64(n)
		case int32:
			return float64(n)
		case int64:
			return float64(n)
		case float64:
			return n
		}
	}
	return cloneValue(v)
}

// GetForAdmin returns the admin-facing view of a scope: non-empty secret fields
// are replaced with SecretMask, while empty secret fields remain the empty
// string. Non-secret fields are returned unchanged.
func (s *Service) GetForAdmin(ctx context.Context, scope string) (map[string]any, error) {
	v, err := s.Get(ctx, scope)
	if err != nil {
		return nil, err
	}
	return s.mask(scope, v), nil
}

// Update applies a partial patch to a scope. Only keys present in the patch are
// changed; every other key keeps its stored value (or its default). Unknown
// scopes and unknown keys are rejected before anything is written. A secret
// field submitted with SecretMask or the empty string is treated as "unchanged"
// and never overwrites the stored value. The returned map is the admin-masked
// view of the updated scope, matching v11's "update returns getAdminValues"
// behaviour; use Get to read real values internally.
func (s *Service) Update(ctx context.Context, scope string, patch map[string]any) (map[string]any, error) {
	sc, ok := s.def.Scope(scope)
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownScope, scope)
	}

	normalized := make(map[string]any, len(patch))
	for key, raw := range patch {
		f, ok := sc.field(key)
		if !ok {
			return nil, fmt.Errorf("%w: %q", ErrUnknownKey, key)
		}
		if f.Secret {
			if str, isStr := raw.(string); isStr && (str == "" || str == SecretMask) {
				// Mask/empty write never overwrites a secret value.
				continue
			}
		}
		v, err := validateField(f, raw)
		if err != nil {
			return nil, fmt.Errorf("settings: key %q: %w", key, err)
		}
		normalized[key] = v
	}

	// Prefer the atomic scope-lock path (config table, MemoryStore): the
	// read-merge-write happens inside the store's transaction holding the scope
	// row lock, and only the submitted keys are persisted (v11 upserts per key).
	// This makes concurrent partial updates to the same scope serialise instead
	// of losing each other's keys.
	if updater, ok := s.store.(ScopeUpdater); ok {
		stored, err := updater.UpdateScope(ctx, scope, normalized)
		if err != nil {
			return nil, err
		}
		return s.viewForAdmin(sc, stored), nil
	}

	// Legacy fallback for stores that only implement Load+Save (simple test
	// doubles): read current, merge, save the full scope.
	current, err := s.Get(ctx, scope)
	if err != nil {
		return nil, err
	}
	for k, v := range normalized {
		current[k] = v
	}
	if err := s.store.Save(ctx, scope, current); err != nil {
		return nil, err
	}
	return s.mask(scope, current), nil
}

// mask returns a shallow copy of v with non-empty secret field values replaced
// by SecretMask. It never mutates its input, so the admin view returned by
// Update can never alias (and thereby corrupt) the values handed to Store.Save
// — a Store adapter that keeps the map by reference still stores real values.
func (s *Service) mask(scope string, v map[string]any) map[string]any {
	out := make(map[string]any, len(v))
	for k, val := range v {
		out[k] = val
	}
	sc, _ := s.def.Scope(scope)
	for _, f := range sc.Fields {
		if !f.Secret {
			continue
		}
		if str, ok := out[f.Name].(string); ok && str != "" {
			out[f.Name] = SecretMask
		}
	}
	return out
}

// validateField checks a submitted value against the field schema and returns
// its canonical form.
func validateField(f Field, raw any) (any, error) {
	switch f.Type {
	case TypeString:
		s, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("%w: expected string", ErrTypeMismatch)
		}
		if f.MaxLen > 0 && len(s) > f.MaxLen {
			return nil, fmt.Errorf("%w: max %d bytes", ErrTooLong, f.MaxLen)
		}
		return s, nil
	case TypeInt:
		n, ok := normalizeInt(raw)
		if !ok {
			return nil, fmt.Errorf("%w: expected int", ErrTypeMismatch)
		}
		if f.Min != nil && float64(n) < *f.Min {
			return nil, fmt.Errorf("%w: %d below min %v", ErrOutOfRange, n, *f.Min)
		}
		if f.Max != nil && float64(n) > *f.Max {
			return nil, fmt.Errorf("%w: %d above max %v", ErrOutOfRange, n, *f.Max)
		}
		return n, nil
	case TypeDecimal:
		v, ok := normalizeDecimal(raw)
		if !ok {
			return nil, fmt.Errorf("%w: expected non-negative decimal (max 2 places)", ErrTypeMismatch)
		}
		if f.Min != nil && v < *f.Min {
			return nil, fmt.Errorf("%w: %v below min %v", ErrOutOfRange, v, *f.Min)
		}
		if f.Max != nil && v > *f.Max {
			return nil, fmt.Errorf("%w: %v above max %v", ErrOutOfRange, v, *f.Max)
		}
		return v, nil
	case TypeURL:
		s, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("%w: expected string", ErrTypeMismatch)
		}
		if f.MaxLen > 0 && len(s) > f.MaxLen {
			return nil, fmt.Errorf("%w: max %d bytes", ErrTooLong, f.MaxLen)
		}
		if !isURLOrEmpty(s) {
			return nil, fmt.Errorf("%w: %q", ErrInvalidURL, s)
		}
		return s, nil
	case TypeBool:
		b, ok := raw.(bool)
		if !ok {
			return nil, fmt.Errorf("%w: expected bool", ErrTypeMismatch)
		}
		return b, nil
	case TypeEnum:
		s, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("%w: expected string", ErrTypeMismatch)
		}
		for _, e := range f.Enum {
			if s == e {
				return s, nil
			}
		}
		return nil, fmt.Errorf("%w: %q", ErrInvalidEnum, s)
	default:
		return nil, fmt.Errorf("%w: unsupported field type %q", ErrTypeMismatch, f.Type)
	}
}

// normalizeInt accepts the integer shapes produced by JSON decoding and native
// Go code; fractional or non-finite floats are rejected.
func normalizeInt(raw any) (int64, bool) {
	switch v := raw.(type) {
	case int:
		return int64(v), true
	case int32:
		return int64(v), true
	case int64:
		return v, true
	case float64:
		if !math.IsInf(v, 0) && !math.IsNaN(v) && v == math.Trunc(v) {
			return int64(v), true
		}
	}
	return 0, false
}

// urlRelPathRe matches the bare-relative-path branch of v11
// ConfigService::URL_OR_EMPTY. The empty, absolute-URL and /-path branches are
// checked in isURLOrEmpty so the RE2-incompatible negative lookahead of the
// original regex can be expressed as a plain prefix check.
var urlRelPathRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)

// isURLOrEmpty validates a value for a `url` field per v11
// ConfigService::isUrlOrEmptyField: empty ok; reject path traversal ("..") and
// javascript:/data: pseudo-schemes; otherwise the value must be an http(s)
// absolute URL, a single-slash internal absolute path, or a bare relative
// path. This is format validation only — SSRF protection lives in the outbound
// driver, not here.
func isURLOrEmpty(s string) bool {
	if s == "" {
		return true
	}
	if strings.Contains(s, "..") {
		return false
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "javascript:") || strings.HasPrefix(lower, "data:") {
		return false
	}
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		rest := s[strings.Index(s, "://")+3:]
		return rest != "" && !strings.ContainsAny(rest, " \t\r\n")
	}
	if strings.HasPrefix(s, "/") {
		if strings.HasPrefix(s, "//") || strings.HasPrefix(s, `/\`) {
			return false
		}
		return !strings.ContainsAny(s, " \t\r\n")
	}
	return urlRelPathRe.MatchString(s)
}

// decimalStrRe accepts a non-negative decimal string with at most two
// fractional digits (v11 ConfigService::isDecimal string branch).
var decimalStrRe = regexp.MustCompile(`^\d+(\.\d{1,2})?$`)

// normalizeDecimal accepts the decimal shapes produced by JSON decoding
// (float64), native Go code (int/float64) and plain decimal strings. It rejects
// negative, non-finite and more-than-two-decimal-place values and returns the
// canonical float64 form.
func normalizeDecimal(raw any) (float64, bool) {
	switch v := raw.(type) {
	case int:
		return normalizeDecimalInt(int64(v))
	case int32:
		return normalizeDecimalInt(int64(v))
	case int64:
		return normalizeDecimalInt(v)
	case float64:
		if math.IsInf(v, 0) || math.IsNaN(v) || v < 0 {
			return 0, false
		}
		scaled := v * 100
		if math.Abs(scaled-math.Round(scaled)) > 1e-6 {
			return 0, false
		}
		return v, true
	case string:
		if !decimalStrRe.MatchString(v) {
			return 0, false
		}
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f < 0 {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

func normalizeDecimalInt(v int64) (float64, bool) {
	if v < 0 {
		return 0, false
	}
	return float64(v), true
}

// cloneValue deep-copies supported value shapes so stored data is never shared
// with callers.
func cloneValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, vv := range t {
			out[k] = cloneValue(vv)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, vv := range t {
			out[i] = cloneValue(vv)
		}
		return out
	case []string:
		out := make([]string, len(t))
		copy(out, t)
		return out
	default:
		return v
	}
}
