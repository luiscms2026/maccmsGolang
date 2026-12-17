// Config-table Store adapter: the production persistence boundary for the
// options dictionary. It reuses settings.ConfigStore (service/cmsadmin/settings)
// with the fixed scope "options", so an option value is exactly one v11 `config`
// row (scope='options', name=key, value=JSON string array) — the same table and
// upsert/lock semantics as every other config value (01-admin.md B,
// OptionsService::update → `config(scope='options')`). It replaces MemoryStore
// (tests/local dev only) for real deployments.
//
// The adapter never touches the JSON bytes directly: Load decodes the row back
// through settings.ConfigStore into a map and re-types the key's JSON array to
// []string; Save hands a single-key map to settings.ConfigStore, which upserts
// the (scope,name) row under the scope row lock (SELECT ... FOR UPDATE). The
// value is stored as a JSON array and read back as one, so a whole-value
// replace and its read-back round-trip byte-identically (JSON string order is
// preserved). All values are synthetic in tests; no credentials are read or
// written by this package.
package options

import (
	"context"
	"fmt"

	optionssvc "github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/options"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/settings"
	"gorm.io/gorm"
)

// scopeOptions is the fixed config-table scope holding every option dictionary
// row (v11 OptionsService::update writes scope='options').
const scopeOptions = "options"

// ConfigStore adapts settings.ConfigStore (scope fixed to "options") to the
// options service's Store interface (Load(key)→[]string, Save(key, values)).
type ConfigStore struct {
	scoped *settings.ConfigStore
}

// NewConfigStore returns a ConfigStore backed by db. A nil db is a programming
// error and will panic on first use.
func NewConfigStore(db *gorm.DB) *ConfigStore {
	return &ConfigStore{scoped: settings.NewConfigStore(db)}
}

// Compile-time assertion that ConfigStore satisfies the options service Store.
var _ optionssvc.Store = (*ConfigStore)(nil)

// Load implements optionssvc.Store: it reads the single options row for key and
// decodes its JSON array value into []string. A missing row (or a SQL NULL /
// JSON null value) yields nil so the service falls back to factory defaults. A
// value that is not a JSON array of strings is corruption and fails loudly.
func (s *ConfigStore) Load(ctx context.Context, key string) ([]string, error) {
	m, err := s.scoped.Load(ctx, scopeOptions)
	if err != nil {
		return nil, err
	}
	v, ok := m[key]
	if !ok || v == nil {
		return nil, nil
	}
	return toStringSlice(key, v)
}

// Save implements optionssvc.Store: it atomically replaces the stored value for
// key with values (upsert on the (scope,name) unique key under the scope row
// lock). Replaying the same write yields the same stored value and never
// touches another key's row.
func (s *ConfigStore) Save(ctx context.Context, key string, values []string) error {
	return s.scoped.Save(ctx, scopeOptions, map[string]any{key: values})
}

// toStringSlice re-types a JSON-decoded value to []string. settings.ConfigStore
// decodes a JSON array as []any; a value stored by hand as []string also passes
// through unchanged. nil maps to nil (absent row). Anything else is corruption.
func toStringSlice(key string, v any) ([]string, error) {
	switch t := v.(type) {
	case []any:
		out := make([]string, len(t))
		for i, e := range t {
			str, ok := e.(string)
			if !ok {
				return nil, fmt.Errorf("options: config %s.%s[%d]: expected string, got %T", scopeOptions, key, i, e)
			}
			out[i] = str
		}
		return out, nil
	case []string:
		return append([]string(nil), t...), nil
	case nil:
		return nil, nil
	default:
		return nil, fmt.Errorf("options: config %s.%s: expected JSON array, got %T", scopeOptions, key, v)
	}
}
