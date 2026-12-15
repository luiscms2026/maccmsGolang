package config

import (
	"context"
	"errors"
	"testing"
)

// spyInvalidator records invalidation calls and can inject an error.
type spyInvalidator struct {
	calls int
	err   error
}

func (s *spyInvalidator) InvalidateDefaultSite(context.Context) error {
	s.calls++
	return s.err
}

// allFieldTypes returns one Field per supported type, with permissive bounds so
// a valid value of each type can be submitted.
func allFieldTypes() []Field {
	return []Field{
		{Key: "s", Type: TypeString, Default: ""},
		{Key: "i", Type: TypeInt, Default: int64(0)},
		{Key: "b", Type: TypeBool, Default: false},
		{Key: "sl", Type: TypeStringList, Default: []string{}},
		{Key: "u", Type: TypeURL, Default: ""},
		{Key: "e", Type: TypeEnum, Options: []string{"a", "b"}, Default: "a"},
		{Key: "t", Type: TypeTypeID, Default: int64(0)},
		{Key: "tm", Type: TypeTypeID, Multiple: true, Default: ""},
		{Key: "mr", Type: TypeMediaRows, Default: []map[string]any{}},
	}
}

func newService(fields []Field) (*Service, *MemoryStore) {
	schema := NewSchema()
	schema.Register("demo", fields...)
	store := NewMemoryStore()
	return New(schema, store), store
}

func TestConfigFieldTypesMatchV11Vocabulary(t *testing.T) {
	if len(ConfigFieldTypes) != 8 {
		t.Fatalf("len(ConfigFieldTypes) = %d, want 8", len(ConfigFieldTypes))
	}
	for _, ft := range ConfigFieldTypes {
		if !IsKnownFieldType(ft) {
			t.Fatalf("IsKnownFieldType(%q) = false, want true", ft)
		}
	}
	if IsKnownFieldType("multiline_string") || IsKnownFieldType("seo_template") || IsKnownFieldType("decimal") {
		t.Fatalf("plugin field vocabulary must exclude ConfigService-only types")
	}
}

// —— acceptance: unknown declared type → 422 (ErrUnknownFieldType) ——

func TestUnknownFieldTypeRejected(t *testing.T) {
	fields := []Field{
		{Key: "ok", Type: TypeString},
		{Key: "bad", Type: FieldType("multiline_string")},
	}
	svc, _ := newService(fields)
	ctx := context.Background()

	_, err := svc.GetConfig(ctx, "demo")
	if !errors.Is(err, ErrUnknownFieldType) {
		t.Fatalf("GetConfig err = %v, want ErrUnknownFieldType", err)
	}
	if got := Code(err); got != CodeValidation {
		t.Fatalf("machine code = %q, want %q", got, CodeValidation)
	}

	_, err = svc.UpdateConfig(ctx, "demo", map[string]any{"ok": "x"})
	if !errors.Is(err, ErrUnknownFieldType) {
		t.Fatalf("UpdateConfig err = %v, want ErrUnknownFieldType", err)
	}
	if got := Code(err); got != CodeValidation {
		t.Fatalf("machine code = %q, want %q", got, CodeValidation)
	}
}

func TestUnknownSlugIsNotFound(t *testing.T) {
	svc, _ := newService(allFieldTypes())
	_, err := svc.GetConfig(context.Background(), "nope")
	if !errors.Is(err, ErrUnknownPlugin) {
		t.Fatalf("err = %v, want ErrUnknownPlugin", err)
	}
	if got := Code(err); got != CodeNotFound {
		t.Fatalf("machine code = %q, want %q", got, CodeNotFound)
	}
}

// —— acceptance: secret masked on echo + placeholder does not overwrite ——

func TestSecretMaskedOnReadAndPlaceholderDoesNotOverwrite(t *testing.T) {
	fields := []Field{
		{Key: "api_key", Type: TypeString, Secret: true, Default: ""},
		{Key: "title", Type: TypeString, Default: ""},
	}
	svc, store := newService(fields)
	store.Seed(Scope("demo"), "api_key", "real-secret-123")
	store.Seed(Scope("demo"), "title", "hello")
	ctx := context.Background()

	cfg, err := svc.GetConfig(ctx, "demo")
	if err != nil {
		t.Fatalf("GetConfig: %v", err)
	}
	if got := cfg.Values["api_key"]; got != SecretMask {
		t.Fatalf("masked api_key = %v, want %q", got, SecretMask)
	}
	if got := cfg.Values["title"]; got != "hello" {
		t.Fatalf("title = %v, want hello", got)
	}

	// Submit the placeholder back: the real secret must be preserved.
	_, err = svc.UpdateConfig(ctx, "demo", map[string]any{
		"api_key": SecretMask,
		"title":   "updated",
	})
	if err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	if raw, ok := store.GetRaw(Scope("demo"), "api_key"); !ok || raw != "real-secret-123" {
		t.Fatalf("api_key after placeholder submit = %v, want real-secret-123", raw)
	}
	if raw, ok := store.GetRaw(Scope("demo"), "title"); !ok || raw != "updated" {
		t.Fatalf("title after submit = %v, want updated", raw)
	}

	// Empty string on a secret clears it (v11 SecretMask::isMask matches only
	// the placeholder, so "" is written through and stored as "").
	_, err = svc.UpdateConfig(ctx, "demo", map[string]any{"api_key": ""})
	if err != nil {
		t.Fatalf("UpdateConfig empty secret: %v", err)
	}
	if raw, _ := store.GetRaw(Scope("demo"), "api_key"); raw != "" {
		t.Fatalf("api_key after empty submit = %v, want cleared (empty string)", raw)
	}

	// A literal non-placeholder value does overwrite the secret.
	_, err = svc.UpdateConfig(ctx, "demo", map[string]any{"api_key": "new-secret"})
	if err != nil {
		t.Fatalf("UpdateConfig literal secret: %v", err)
	}
	if raw, _ := store.GetRaw(Scope("demo"), "api_key"); raw != "new-secret" {
		t.Fatalf("api_key after literal submit = %v, want new-secret", raw)
	}
}

func TestUnsetSecretEchoesEmpty(t *testing.T) {
	fields := []Field{{Key: "token", Type: TypeString, Secret: true, Default: ""}}
	svc, _ := newService(fields)
	cfg, err := svc.GetConfig(context.Background(), "demo")
	if err != nil {
		t.Fatalf("GetConfig: %v", err)
	}
	if got := cfg.Values["token"]; got != "" {
		t.Fatalf("unset secret = %v, want empty string", got)
	}
}

// —— acceptance: only declared fields are updated ——

func TestOnlyDeclaredFieldsUpdated(t *testing.T) {
	fields := []Field{
		{Key: "title", Type: TypeString, Default: ""},
		{Key: "count", Type: TypeInt, Default: int64(0)},
	}
	svc, store := newService(fields)
	ctx := context.Background()

	_, err := svc.UpdateConfig(ctx, "demo", map[string]any{
		"title": "ok",
		"hack":  "should-be-rejected",
	})
	if !errors.Is(err, ErrUnknownKey) {
		t.Fatalf("err = %v, want ErrUnknownKey", err)
	}
	if got := Code(err); got != CodeValidation {
		t.Fatalf("machine code = %q, want %q", got, CodeValidation)
	}
	// The whole patch must be rejected: nothing may be written.
	if _, ok := store.GetRaw(Scope("demo"), "title"); ok {
		t.Fatalf("title was written despite the undeclared key in the same patch")
	}

	// A declared-only patch writes exactly those keys and leaves the rest at
	// their default.
	if _, err := svc.UpdateConfig(ctx, "demo", map[string]any{"title": "ok"}); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	if raw, _ := store.GetRaw(Scope("demo"), "title"); raw != "ok" {
		t.Fatalf("title = %v, want ok", raw)
	}
	if raw, _ := store.GetRaw(Scope("demo"), "count"); raw != int64(0) {
		t.Fatalf("count default = %v, want 0", raw)
	}
}

// —— acceptance: PUT invalidates the whole default-site page cache ——

func TestUpdateInvalidatesDefaultSiteCache(t *testing.T) {
	spy := &spyInvalidator{}
	fields := []Field{{Key: "title", Type: TypeString, Default: ""}}
	schema := NewSchema()
	schema.Register("demo", fields...)
	svc := New(schema, NewMemoryStore(), WithCacheInvalidator(spy))
	ctx := context.Background()

	if _, err := svc.UpdateConfig(ctx, "demo", map[string]any{"title": "x"}); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	if spy.calls != 1 {
		t.Fatalf("invalidateDefaultSite calls = %d, want 1", spy.calls)
	}
}

func TestInvalidateNotCalledOnValidationFailure(t *testing.T) {
	spy := &spyInvalidator{}
	fields := []Field{{Key: "count", Type: TypeInt, Default: int64(0)}}
	schema := NewSchema()
	schema.Register("demo", fields...)
	svc := New(schema, NewMemoryStore(), WithCacheInvalidator(spy))
	ctx := context.Background()

	_, err := svc.UpdateConfig(ctx, "demo", map[string]any{"count": "not-an-int"})
	if !errors.Is(err, ErrTypeMismatch) {
		t.Fatalf("err = %v, want ErrTypeMismatch", err)
	}
	if spy.calls != 0 {
		t.Fatalf("invalidate called %d times on a failed update, want 0", spy.calls)
	}
}

func TestInvalidateErrorPropagatesAfterSave(t *testing.T) {
	spy := &spyInvalidator{err: errors.New("cache down")}
	fields := []Field{{Key: "title", Type: TypeString, Default: ""}}
	schema := NewSchema()
	schema.Register("demo", fields...)
	store := NewMemoryStore()
	svc := New(schema, store, WithCacheInvalidator(spy))
	ctx := context.Background()

	_, err := svc.UpdateConfig(ctx, "demo", map[string]any{"title": "x"})
	if err == nil || !errors.Is(err, spy.err) {
		t.Fatalf("err = %v, want the invalidator error to propagate", err)
	}
	// The config write still succeeded before the invalidation failure.
	if raw, _ := store.GetRaw(Scope("demo"), "title"); raw != "x" {
		t.Fatalf("title = %v, want x (saved before invalidation)", raw)
	}
}

// —— all eight types validate their submitted values ——

func TestValidateEachFieldType(t *testing.T) {
	svc, _ := newService(allFieldTypes())
	ctx := context.Background()

	valid := map[string]any{
		"s":  "hello",
		"i":  float64(42), // JSON number shape
		"b":  true,
		"sl": []any{"a", "a", "b"}, // dedupes to [a b]
		"u":  "https://example.com/x",
		"e":  "b",
		"t":  float64(3),
		"tm": "1,2,3",
		"mr": []any{
			map[string]any{"id": float64(1), "image": "https://x/i.jpg", "link": "/go", "text": "t"},
		},
	}
	cfg, err := svc.UpdateConfig(ctx, "demo", valid)
	if err != nil {
		t.Fatalf("UpdateConfig(valid) err = %v", err)
	}
	if got := cfg.Values["i"]; got != int64(42) {
		t.Fatalf("int canonical = %v (%T), want int64(42)", got, got)
	}
	if got := cfg.Values["b"]; got != true {
		t.Fatalf("bool = %v, want true", got)
	}
	if got, ok := cfg.Values["sl"].([]string); !ok || len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("string_list = %v, want [a b]", cfg.Values["sl"])
	}

	// A bad value for each type must be rejected.
	bad := []map[string]any{
		{"s": 1},
		{"i": "42"},
		{"b": 1},
		{"sl": []any{1}},
		{"u": "javascript:alert(1)"},
		{"e": "zzz"},
		{"t": -1},
		{"tm": "1,,2"},
		{"mr": []any{map[string]any{"image": "x", "link": "y", "extra": 1}}},
	}
	for _, patch := range bad {
		_, err := svc.UpdateConfig(ctx, "demo", patch)
		if err == nil {
			t.Fatalf("UpdateConfig(%v) err = nil, want a validation error", patch)
		}
	}
}

func TestTypeIDMultipleForms(t *testing.T) {
	fields := []Field{{Key: "t", Type: TypeTypeID, Multiple: true, Default: ""}}
	svc, _ := newService(fields)
	ctx := context.Background()

	if _, err := svc.UpdateConfig(ctx, "demo", map[string]any{"t": ""}); err != nil {
		t.Fatalf("empty multiple type_id should be valid: %v", err)
	}
	// Non-string rejected.
	if _, err := svc.UpdateConfig(ctx, "demo", map[string]any{"t": []any{"1"}}); !errors.Is(err, ErrTypeMismatch) {
		t.Fatalf("multiple type_id [] = %v, want ErrTypeMismatch", err)
	}
	// Zero id rejected.
	if _, err := svc.UpdateConfig(ctx, "demo", map[string]any{"t": "1,0"}); !errors.Is(err, ErrInvalidTypeID) {
		t.Fatalf("multiple type_id 1,0 = %v, want ErrInvalidTypeID", err)
	}
}

func TestEnumAndStringListOptionsWhitelist(t *testing.T) {
	fields := []Field{
		{Key: "mode", Type: TypeEnum, Options: []string{"a", "b"}, Default: "a"},
		{Key: "srcs", Type: TypeStringList, Options: []string{"x", "y"}, Default: []string{}},
	}
	svc, _ := newService(fields)
	ctx := context.Background()

	if _, err := svc.UpdateConfig(ctx, "demo", map[string]any{"mode": "c"}); !errors.Is(err, ErrInvalidEnum) {
		t.Fatalf("enum mode=c err = %v, want ErrInvalidEnum", err)
	}
	if _, err := svc.UpdateConfig(ctx, "demo", map[string]any{"srcs": []any{"x", "z"}}); !errors.Is(err, ErrInvalidEnum) {
		t.Fatalf("string_list srcs=[x z] err = %v, want ErrInvalidEnum", err)
	}
	cfg, err := svc.UpdateConfig(ctx, "demo", map[string]any{"srcs": []any{"y", "x", "y"}})
	if err != nil {
		t.Fatalf("valid string_list err = %v", err)
	}
	if got := cfg.Values["srcs"].([]string); len(got) != 2 || got[0] != "y" || got[1] != "x" {
		t.Fatalf("string_list = %v, want [y x]", got)
	}
}

func TestMediaRowsDefaultsAndValidation(t *testing.T) {
	fields := []Field{{Key: "ads", Type: TypeMediaRows, Default: []map[string]any{}}}
	svc, _ := newService(fields)
	ctx := context.Background()

	cfg, err := svc.UpdateConfig(ctx, "demo", map[string]any{
		"ads": []any{
			map[string]any{"image": "https://x/a.jpg", "link": "https://x/", "text": "", "note": ""},
		},
	})
	if err != nil {
		t.Fatalf("valid media_rows err = %v", err)
	}
	rows := cfg.Values["ads"].([]map[string]any)
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}

	// link missing → rejected (image/link must be strings).
	if _, err := svc.UpdateConfig(ctx, "demo", map[string]any{"ads": []any{map[string]any{"image": "https://x/a.jpg"}}}); !errors.Is(err, ErrInvalidMediaRow) {
		t.Fatalf("media_rows missing link err = %v, want ErrInvalidMediaRow", err)
	}
	// Extra key → rejected.
	if _, err := svc.UpdateConfig(ctx, "demo", map[string]any{"ads": []any{map[string]any{"image": "x", "link": "y", "bogus": 1}}}); !errors.Is(err, ErrInvalidMediaRow) {
		t.Fatalf("media_rows extra key err = %v, want ErrInvalidMediaRow", err)
	}
}

// TestD07 is the D07 domain entry point for this slice. It runs the four
// acceptance assertions of the plugin config read/write (07-plugin.md §A2):
// unknown declared type → 422, secret mask echo with placeholder not
// overwriting the stored value, only-declared-field updates, and page-cache
// invalidation after a successful PUT.
func TestD07(t *testing.T) {
	t.Run("A2_unknown_type_422", TestUnknownFieldTypeRejected)
	t.Run("A2_secret_mask_placeholder_not_overwrite", TestSecretMaskedOnReadAndPlaceholderDoesNotOverwrite)
	t.Run("A2_secret_empty_string_clears", TestSecretEmptyStringClears)
	t.Run("A2_string_url_maxlen_counts_characters", TestStringAndURLMaxLenCountsCharacters)
	t.Run("A2_only_declared_fields", TestOnlyDeclaredFieldsUpdated)
	t.Run("A2_cache_invalidation_after_put", TestUpdateInvalidatesDefaultSiteCache)
	t.Run("A2_http_unknown_type_422", TestHTTPUnknownDeclaredType422)
	t.Run("A2_http_endpoint_contract", TestHTTPConfigEndpointContract)
	t.Run("A2_http_permission_default_deny", TestHTTPDefaultDenyAndPermissions)
}

// —— acceptance: empty string clears a secret, placeholder does not ——

func TestSecretEmptyStringClears(t *testing.T) {
	fields := []Field{{Key: "api_key", Type: TypeString, Secret: true, Default: ""}}
	svc, store := newService(fields)
	store.Seed(Scope("demo"), "api_key", "real-secret")
	ctx := context.Background()

	// Placeholder is "unchanged": the real secret survives.
	if _, err := svc.UpdateConfig(ctx, "demo", map[string]any{"api_key": SecretMask}); err != nil {
		t.Fatalf("placeholder submit: %v", err)
	}
	if raw, _ := store.GetRaw(Scope("demo"), "api_key"); raw != "real-secret" {
		t.Fatalf("secret after placeholder = %v, want real-secret", raw)
	}

	// Empty string clears the secret (stored as "").
	if _, err := svc.UpdateConfig(ctx, "demo", map[string]any{"api_key": ""}); err != nil {
		t.Fatalf("empty-string submit: %v", err)
	}
	if raw, ok := store.GetRaw(Scope("demo"), "api_key"); !ok || raw != "" {
		t.Fatalf("secret after empty submit = %v (ok=%v), want cleared empty string", raw, ok)
	}

	// The admin read must echo the cleared secret as empty (not a mask).
	cfg, err := svc.GetConfig(ctx, "demo")
	if err != nil {
		t.Fatalf("GetConfig after clear: %v", err)
	}
	if got := cfg.Values["api_key"]; got != "" {
		t.Fatalf("masked cleared secret = %v, want empty string", got)
	}
}

// —— acceptance: string/url MaxLen is a character count, not a byte count ——

func TestStringAndURLMaxLenCountsCharacters(t *testing.T) {
	// "你好" is 2 characters but 6 UTF-8 bytes; with a byte limit of 3 it
	// would be rejected, but v11 isValidString uses mb_strlen, so it must pass.
	fields := []Field{
		{Key: "title", Type: TypeString, MaxLen: 3, Default: ""},
		{Key: "link", Type: TypeURL, MaxLen: 3, Default: ""},
	}
	svc, _ := newService(fields)
	ctx := context.Background()

	if _, err := svc.UpdateConfig(ctx, "demo", map[string]any{"title": "你好"}); err != nil {
		t.Fatalf("2-char / 6-byte string within 3-char limit rejected: %v", err)
	}
	// "/你好" is 3 characters but 7 UTF-8 bytes; with a byte limit of 3 it
	// would be rejected, but mb_strlen semantics must accept it.
	if _, err := svc.UpdateConfig(ctx, "demo", map[string]any{"link": "/你好"}); err != nil {
		t.Fatalf("url with multibyte path rejected: %v", err)
	}

	// Four characters exceeds the 3-character limit and must be rejected.
	_, err := svc.UpdateConfig(ctx, "demo", map[string]any{"title": "你好世界"})
	if !errors.Is(err, ErrTooLong) {
		t.Fatalf("4-char string err = %v, want ErrTooLong", err)
	}
	if got := Code(err); got != CodeValidation {
		t.Fatalf("machine code = %q, want %q", got, CodeValidation)
	}
}

func TestSecretIsNotMaskedInStore(t *testing.T) {
	// The masked view must never alias the stored values: after Update returns
	// the mask, the store still holds the real value.
	fields := []Field{{Key: "k", Type: TypeString, Secret: true, Default: ""}}
	svc, store := newService(fields)
	cfg, err := svc.UpdateConfig(context.Background(), "demo", map[string]any{"k": "real"})
	if err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	if cfg.Values["k"] != SecretMask {
		t.Fatalf("masked view = %v, want %q", cfg.Values["k"], SecretMask)
	}
	if raw, _ := store.GetRaw(Scope("demo"), "k"); raw != "real" {
		t.Fatalf("stored value = %v, want real", raw)
	}
}
