package config

import (
	"context"
	"fmt"
	"sync"
)

// FieldProvider supplies a plugin's declared config fields (v11
// PluginRegistry::configFieldsFor). It returns ErrUnknownPlugin for a slug that
// is not a registered plugin (v11 ConfigService::assertKnownScope maps that to
// 404). The concrete adapter reads from the compile-time plugin registry; the
// Schema map below backs tests and local dev.
type FieldProvider interface {
	Fields(slug string) ([]Field, error)
}

// Store is the persistence boundary for one config scope. A config-table
// adapter implements it in production; MemoryStore backs tests and local dev.
// The scope name handed to Load/Save is "plugin.<slug>".
type Store interface {
	// Load returns the stored values for a scope, or an empty map when none
	// exist.
	Load(ctx context.Context, scope string) (map[string]any, error)
	// Save atomically replaces the stored values for a scope.
	Save(ctx context.Context, scope string, values map[string]any) error
}

// CacheInvalidator mirrors the single method the plugin config update needs
// from v11 TemplateCacheInvalidationService: invalidating the whole default
// site's page cache after a successful update (Plugin.php:154 tail call). The
// real template cache service satisfies it when wired (待联调).
type CacheInvalidator interface {
	InvalidateDefaultSite(ctx context.Context) error
}

// Config is the admin-facing view of a plugin's configuration: the declared
// fields (schema) and the values, with non-empty secret fields masked.
type Config struct {
	// Fields is the declared configFields() set in declaration order.
	Fields []Field
	// Values maps each declared key to its masked value (SecretMask for a
	// non-empty secret, the empty string for an unset secret, the stored or
	// default value otherwise).
	Values map[string]any
}

// Service implements the plugin config slice: the admin read and the partial
// update, with the eight-type vocabulary check, secret masking, only-declared
// field writes and the post-update page-cache invalidation.
type Service struct {
	fields FieldProvider
	store  Store
	cache  CacheInvalidator
}

// Option configures a Service.
type Option func(*Service)

// WithCacheInvalidator injects the page-cache invalidator (default: no-op until
// the template cache service is wired). It is called exactly once after a
// successful update.
func WithCacheInvalidator(c CacheInvalidator) Option {
	return func(s *Service) { s.cache = c }
}

// New returns a Service backed by the given field provider and store. cache
// defaults to a no-op; production wiring must inject the real
// TemplateCacheInvalidationService adapter via WithCacheInvalidator (待联调).
func New(fields FieldProvider, store Store, opts ...Option) *Service {
	s := &Service{
		fields: fields,
		store:  store,
		cache:  nopCacheInvalidator{},
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Scope returns the config scope name for a slug ("plugin.<slug>").
func Scope(slug string) string { return "plugin." + slug }

// GetConfig returns the declared fields and the admin-masked values for a
// plugin. An unknown slug yields ErrUnknownPlugin; a field declaration using a
// type outside the eight ConfigFieldTypes yields ErrUnknownFieldType.
func (s *Service) GetConfig(ctx context.Context, slug string) (Config, error) {
	fields, err := s.loadFields(slug)
	if err != nil {
		return Config{}, err
	}
	values, err := s.effectiveValues(ctx, slug, fields)
	if err != nil {
		return Config{}, err
	}
	return Config{Fields: cloneFields(fields), Values: maskSecrets(fields, values)}, nil
}

// UpdateConfig applies a partial patch to a plugin's config scope. Only the
// keys present in the patch are changed and every key must be a declared field;
// an undeclared key yields ErrUnknownKey. A secret field submitted with the
// mask placeholder is treated as "unchanged" and never overwrites the stored
// value; the empty string is a legitimate value that clears the secret
// (v11 SecretMask::isMask matches only the placeholder). After a successful
// save the default site's page cache is invalidated (v11 Plugin.php:154). The
// returned Config is the admin-masked view of the updated scope.
func (s *Service) UpdateConfig(ctx context.Context, slug string, patch map[string]any) (Config, error) {
	fields, err := s.loadFields(slug)
	if err != nil {
		return Config{}, err
	}

	normalized, err := normalizePatch(fields, patch)
	if err != nil {
		return Config{}, err
	}

	current, err := s.effectiveValues(ctx, slug, fields)
	if err != nil {
		return Config{}, err
	}
	for k, v := range normalized {
		current[k] = v
	}

	if err := s.store.Save(ctx, Scope(slug), current); err != nil {
		return Config{}, err
	}

	if err := s.cache.InvalidateDefaultSite(ctx); err != nil {
		return Config{}, fmt.Errorf("config: invalidate page cache after %q update: %w", slug, err)
	}

	return Config{Fields: cloneFields(fields), Values: maskSecrets(fields, current)}, nil
}

// loadFields fetches the declared fields and enforces the eight-type vocabulary
// (v11 PluginRegistry::Get 校验 configFields type 词汇表). An unknown type on
// any declared field is ErrUnknownFieldType.
func (s *Service) loadFields(slug string) ([]Field, error) {
	fields, err := s.fields.Fields(slug)
	if err != nil {
		return nil, err
	}
	for _, f := range fields {
		if !IsKnownFieldType(f.Type) {
			return nil, fmt.Errorf("%w: key %q type %q", ErrUnknownFieldType, f.Key, f.Type)
		}
	}
	return fields, nil
}

// effectiveValues returns the current stored values with field defaults applied
// for missing keys (v11 ConfigService::applyRows over defaultsFor).
func (s *Service) effectiveValues(ctx context.Context, slug string, fields []Field) (map[string]any, error) {
	stored, err := s.store.Load(ctx, Scope(slug))
	if err != nil {
		return nil, err
	}
	out := make(map[string]any, len(fields))
	for _, f := range fields {
		if v, ok := stored[f.Key]; ok {
			out[f.Key] = cloneValue(v)
		} else {
			out[f.Key] = cloneValue(f.Default)
		}
	}
	return out, nil
}

// normalizePatch validates each submitted key against the declared fields and
// returns the canonical values to write. Secret placeholder/empty submissions
// are dropped (unchanged). Undeclared keys are rejected before any value is
// validated or written.
func normalizePatch(fields []Field, patch map[string]any) (map[string]any, error) {
	index := make(map[string]Field, len(fields))
	for _, f := range fields {
		index[f.Key] = f
	}

	out := make(map[string]any, len(patch))
	for key, raw := range patch {
		f, ok := index[key]
		if !ok {
			return nil, fmt.Errorf("%w: %q", ErrUnknownKey, key)
		}
		if f.Secret {
			if str, isStr := raw.(string); isStr && str == SecretMask {
				// The mask placeholder means "unchanged": submitting it back
				// must never overwrite the real secret (v11 8C P2-1). Only
				// the placeholder carries this meaning — the empty string is
				// a legitimate value that clears the secret, exactly as v11
				// SecretMask::isMask matches only SecretMask::MASK.
				continue
			}
		}
		v, err := validateField(f, raw)
		if err != nil {
			return nil, fmt.Errorf("config: key %q: %w", key, err)
		}
		out[key] = v
	}
	return out, nil
}

// maskSecrets returns a copy of values with every non-empty secret field
// replaced by SecretMask. It never mutates its input, so the view returned to
// the admin can never alias (and thereby corrupt) the values handed to
// Store.Save.
func maskSecrets(fields []Field, values map[string]any) map[string]any {
	out := make(map[string]any, len(values))
	for k, v := range values {
		out[k] = v
	}
	for _, f := range fields {
		if !f.Secret {
			continue
		}
		if str, ok := out[f.Key].(string); ok && str != "" {
			out[f.Key] = SecretMask
		}
	}
	return out
}

// cloneFields returns a defensive copy of the declared field slice.
func cloneFields(fields []Field) []Field {
	out := make([]Field, len(fields))
	copy(out, fields)
	for i := range out {
		if out[i].Options != nil {
			out[i].Options = append([]string(nil), out[i].Options...)
		}
		if out[i].OptionLabels != nil {
			cp := make(map[string]string, len(out[i].OptionLabels))
			for k, v := range out[i].OptionLabels {
				cp[k] = v
			}
			out[i].OptionLabels = cp
		}
	}
	return out
}

// nopCacheInvalidator is the default: invalidating does nothing until the real
// template cache service is wired.
type nopCacheInvalidator struct{}

func (nopCacheInvalidator) InvalidateDefaultSite(context.Context) error { return nil }

// Schema is an in-memory FieldProvider for tests and local development. It is
// not shared across processes and must not be used to serve real config.
type Schema struct {
	mu     sync.RWMutex
	bySlug map[string][]Field
}

// NewSchema returns an empty Schema.
func NewSchema() *Schema {
	return &Schema{bySlug: make(map[string][]Field)}
}

// Register stores the declared fields for a slug.
func (s *Schema) Register(slug string, fields ...Field) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bySlug[slug] = cloneFields(fields)
}

// Fields implements FieldProvider. An unregistered slug returns ErrUnknownPlugin.
func (s *Schema) Fields(slug string) ([]Field, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fields, ok := s.bySlug[slug]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownPlugin, slug)
	}
	return cloneFields(fields), nil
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

// Seed stores a value directly into the store for tests that need a pre-set
// secret or other initial state.
func (m *MemoryStore) Seed(scope, key string, value any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.values[scope] == nil {
		m.values[scope] = make(map[string]any)
	}
	m.values[scope][key] = cloneValue(value)
}

// GetRaw returns the raw stored value for a scope/key (real value, not masked),
// for tests to assert the secret was not overwritten.
func (m *MemoryStore) GetRaw(scope, key string) (any, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v, ok := m.values[scope][key]
	return v, ok
}
