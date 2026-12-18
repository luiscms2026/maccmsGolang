package templatemarket

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Catalog wire / service shapes for the signed template-market catalog.

// RawCatalogItem is one catalog entry as it appears on the signed wire catalog.
// The typed fields drive Install (id / dir / package_url / package_hash) and
// validation; Fields preserves the COMPLETE original object (every field the
// signer attached, including intro / author / image / ... that the typed struct
// does not model) so mergeInstalled can strip only the three sensitive fields
// and keep the rest, exactly like v11.
type RawCatalogItem struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Dir         string `json:"dir"`
	Version     string `json:"version"`
	PackageURL  string `json:"package_url"`
	PackageHash string `json:"package_hash"`
	Signature   string `json:"signature"` // per-item signature, if the signer attached one (stripped)
	Tags        any    `json:"tags"`      // string ("a,b") or []any, else nil

	// Fields is the complete original JSON object for this item. It is only
	// used to build the caller-visible CatalogItem; package_url/package_hash/
	// signature are deleted from it before the item is returned.
	Fields map[string]any `json:"-"`
}

// UnmarshalJSON captures both the typed fields and the complete original
// object. The typed decode runs through the embedded alias; a second decode
// into a generic map preserves every field for mergeInstalled.
func (i *RawCatalogItem) UnmarshalJSON(b []byte) error {
	type alias RawCatalogItem
	var a alias
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*i = RawCatalogItem(a)

	var all map[string]any
	if err := json.Unmarshal(b, &all); err != nil {
		return err
	}
	i.Fields = all
	return nil
}

// CatalogItem is one caller-visible catalog entry. It preserves every original
// catalog field except package_url / package_hash / signature (v11
// TemplateMarketService::mergeInstalled strips only those three), with tags
// normalized to a []string and the local install state (installed /
// local_version / active) merged in. It is backed by a plain map so arbitrary
// catalog fields (intro / author / image / ...) survive the round-trip, and
// local_version is always present (null when not installed) and tags always a
// (possibly empty) array — matching the v11 wire contract.
type CatalogItem struct {
	fields map[string]any
}

// MarshalJSON encodes the caller-visible item (v11 json_encode with
// JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES, no trailing newline).
func (c CatalogItem) MarshalJSON() ([]byte, error) {
	return marshalJSON(c.fields)
}

// Get returns an arbitrary preserved catalog field (intro / author / image /
// ...), plus whether it was present. Sensitive fields are never present.
func (c CatalogItem) Get(key string) (any, bool) {
	v, ok := c.fields[key]
	return v, ok
}

// ID returns the catalog item id (nil for an "installed but no longer in
// catalog" appended row, mirroring v11's `'id' => null`).
func (c CatalogItem) ID() *string { return stringPtr(c.fields["id"]) }

// Name returns the item name.
func (c CatalogItem) Name() string { return asString(c.fields["name"]) }

// Dir returns the item dir.
func (c CatalogItem) Dir() string { return asString(c.fields["dir"]) }

// Version returns the catalog version.
func (c CatalogItem) Version() string { return asString(c.fields["version"]) }

// Tags returns the normalized tags (always non-nil).
func (c CatalogItem) Tags() []string {
	if v, ok := c.fields["tags"].([]string); ok {
		return v
	}
	return []string{}
}

// Installed reports the merged local install state.
func (c CatalogItem) Installed() bool { b, _ := c.fields["installed"].(bool); return b }

// LocalVersion returns the installed package's catalog_version, or nil.
func (c CatalogItem) LocalVersion() *string { return stringPtr(c.fields["local_version"]) }

// Active reports whether this dir is the active template.
func (c CatalogItem) Active() bool { b, _ := c.fields["active"].(bool); return b }

// InCatalog reports false on the appended "installed but no longer in catalog"
// rows (nil for regular catalog rows, mirroring v11).
func (c CatalogItem) InCatalog() *bool {
	if v, ok := c.fields["in_catalog"]; ok {
		if b, ok := v.(bool); ok {
			return &b
		}
	}
	return nil
}

// LocalTemplate is one entry of the catalog "local" list (v11 local_templates).
type LocalTemplate struct {
	Dir     string  `json:"dir"`
	Name    string  `json:"name"`
	Version *string `json:"version"`
	Active  bool    `json:"active"`
}

// CatalogResult is Catalog's payload (v11 {enabled, items, error, local}).
type CatalogResult struct {
	Enabled bool            `json:"enabled"`
	Items   []CatalogItem   `json:"items"`
	Error   *string         `json:"error"` // null on success
	Local   []LocalTemplate `json:"local"`
}

// FetchResult is one signed-catalog fetch outcome (v11
// SignedCatalogFetcher::fetch's {items, error, cached}).
type FetchResult struct {
	Items  []RawCatalogItem
	Err    string // "" on success; "fetch" / "format" / "signature" on fallback
	Cached bool
}

// MarketInstall is one market-installed package's provenance (v11
// TemplatePackageService::listMarketInstalls entry).
type MarketInstall struct {
	Version        string
	CatalogItemID  string
	Name           string
	CatalogVersion string
	InstalledAt    int64
}

// Provenance is the provenance/{version}.json object written by Install.
type Provenance struct {
	CatalogItemID  string `json:"catalog_item_id"`
	Name           string `json:"name"`
	CatalogVersion string `json:"catalog_version"`
	AdminID        int64  `json:"admin_id"`
	InstalledAt    int64  `json:"installed_at"`
}

// catalogSigAlg is the only supported catalog signature algorithm (compared
// case-insensitively, matching v11's strtoupper). v11 used RS256
// (SignedCatalogFetcher); the Go rewrite uses Ed25519 (06-builder.md D).
const catalogSigAlg = "ED25519"

// sha256HashPattern matches `sha256:<64 lowercase hex>`, v11
// TemplateCatalogItemValidator's package_hash rule (lowercased before match).
var sha256HashPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// idPattern matches v11 TemplateCatalogItemValidator::normalizeId
// (`^[a-z0-9][a-z0-9._-]{0,63}$`) after lowercasing and trimming.
var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// catalogVerifyError distinguishes the two failure categories v11
// SignedCatalogFetcher reports: "format" (JSON not decodable, items missing or
// empty, or an item fails TemplateCatalogItemValidator) and "signature" (bad
// base64, unsupported algorithm, or the Ed25519 signature does not verify).
type catalogVerifyError struct {
	category string // "format" or "signature"
	msg      string
}

func (e *catalogVerifyError) Error() string { return e.msg }

// catalogVerifyCategory returns the v11 fetch error category of err ("format"
// or "signature"), defaulting to "format" for any unexpected error.
func catalogVerifyCategory(err error) string {
	var ce *catalogVerifyError
	if errors.As(err, &ce) {
		return ce.category
	}
	return "format"
}

// marshalJSON encodes v the way v11 json_encode(..., JSON_UNESCAPED_UNICODE |
// JSON_UNESCAPED_SLASHES) does: no HTML escaping, no slash escaping, no
// trailing newline. It is the canonical encoding the catalog signature is
// computed over.
func marshalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// verifyCatalog verifies the Ed25519 signature of the raw catalog bytes and
// returns the validated items. The signature covers the canonical JSON encoding
// of {"items": [...]} — the items array re-encoded with sorted keys, no HTML /
// slash escaping, no trailing newline — which makes the check robust to key
// order in the on-wire JSON. The envelope is {items, sig_alg, signature} where
// signature is base64 (standard encoding).
//
// Failures carry a catalogVerifyError whose category mirrors v11
// SignedCatalogFetcher's error/format/signature stages: JSON decode, items
// missing/empty and per-item validation are "format"; base64 / algorithm /
// signature verification are "signature".
func verifyCatalog(raw []byte, pub ed25519.PublicKey) ([]RawCatalogItem, error) {
	var env struct {
		Items     json.RawMessage `json:"items"`
		SigAlg    string          `json:"sig_alg"`
		Signature string          `json:"signature"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, &catalogVerifyError{"format", "catalog json: " + err.Error()}
	}
	if len(env.Items) == 0 {
		return nil, &catalogVerifyError{"format", "catalog items missing"}
	}
	alg := strings.ToUpper(strings.TrimSpace(env.SigAlg))
	if alg == "" {
		alg = catalogSigAlg
	}
	if alg != catalogSigAlg {
		return nil, &catalogVerifyError{"signature", fmt.Sprintf("unsupported signature algorithm %q", alg)}
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(env.Signature))
	if err != nil {
		return nil, &catalogVerifyError{"signature", "signature base64: " + err.Error()}
	}

	var items []map[string]any
	if err := json.Unmarshal(env.Items, &items); err != nil {
		return nil, &catalogVerifyError{"format", "catalog items: " + err.Error()}
	}
	if len(items) == 0 {
		return nil, &catalogVerifyError{"format", "catalog items empty"}
	}
	payload, err := marshalJSON(map[string]any{"items": items})
	if err != nil {
		return nil, &catalogVerifyError{"format", err.Error()}
	}
	if !ed25519.Verify(pub, payload, sig) {
		return nil, &catalogVerifyError{"signature", "catalog signature verification failed"}
	}

	var typed []RawCatalogItem
	if err := json.Unmarshal(env.Items, &typed); err != nil {
		return nil, &catalogVerifyError{"format", "catalog items decode: " + err.Error()}
	}
	if len(typed) != len(items) {
		return nil, &catalogVerifyError{"format", "catalog items mismatch"}
	}
	for _, item := range typed {
		if err := validateItem(item); err != nil {
			return nil, &catalogVerifyError{"format", err.Error()}
		}
	}
	return typed, nil
}

// validateItem mirrors v11 TemplateCatalogItemValidator::isValidItem: id/name/
// dir/package_url/package_hash are non-empty strings; id normalizes to a
// non-empty id; dir is a valid template name not starting with '_'; package_url
// is https; package_hash is `sha256:<64 hex>` (case-insensitive).
func validateItem(item RawCatalogItem) error {
	for _, f := range []struct{ name, val string }{
		{"id", item.ID},
		{"name", item.Name},
		{"dir", item.Dir},
		{"package_url", item.PackageURL},
		{"package_hash", item.PackageHash},
	} {
		if strings.TrimSpace(f.val) == "" {
			return fmt.Errorf("catalog item field %s empty", f.name)
		}
	}
	dir := strings.TrimSpace(item.Dir)
	if !isValidName(dir) || strings.HasPrefix(dir, "_") {
		return fmt.Errorf("catalog item invalid dir %q", dir)
	}
	if normalizeID(item.ID) == "" {
		return fmt.Errorf("catalog item invalid id %q", item.ID)
	}
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(item.PackageURL)), "https://") {
		return fmt.Errorf("catalog item package_url must be https")
	}
	if !sha256HashPattern.MatchString(strings.ToLower(strings.TrimSpace(item.PackageHash))) {
		return fmt.Errorf("catalog item package_hash must be sha256:<64 hex>")
	}
	return nil
}

// normalizeID mirrors v11 TemplateCatalogItemValidator::normalizeId: lowercase
// and trim, then require ^[a-z0-9][a-z0-9._-]{0,63}$, else "".
func normalizeID(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	if idPattern.MatchString(id) {
		return id
	}
	return ""
}

// isValidName mirrors v11 TemplateListService::isValidName
// (^[A-Za-z0-9_-]{1,60}\z). ASCII-only, so len(name) counts characters.
func isValidName(name string) bool {
	if name == "" || len(name) > 60 {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'A' && r <= 'Z':
		case r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9':
		case r == '_' || r == '-':
		default:
			return false
		}
	}
	return true
}

// parseTags mirrors v11 TemplateMarketService::mergeInstalled's tags handling:
// a comma-separated string is split/trimmed/dedup-empty, a non-array/string is
// dropped; the result is always a (possibly empty) []string.
func parseTags(tags any) []string {
	switch v := tags.(type) {
	case string:
		out := make([]string, 0, 4)
		for _, t := range strings.Split(v, ",") {
			t = strings.TrimSpace(t)
			if t != "" {
				out = append(out, t)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(v))
		for _, t := range v {
			if s, ok := t.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	case []string:
		out := make([]string, 0, len(v))
		for _, t := range v {
			if strings.TrimSpace(t) != "" {
				out = append(out, strings.TrimSpace(t))
			}
		}
		return out
	default:
		return []string{}
	}
}

// stringPtr returns a pointer to s, or nil when v is not a string / is empty
// ("" is the Go null-equivalent the previous implementation used). For the
// catalog item id and local_version, a JSON null round-trips as a nil any, and
// an absent field is also nil — both map to nil here.
func stringPtr(v any) *string {
	if v == nil {
		return nil
	}
	s, ok := v.(string)
	if !ok {
		return nil
	}
	return &s
}

// asString returns the string form of v, or "" when v is not a string.
func asString(v any) string {
	s, _ := v.(string)
	return s
}
