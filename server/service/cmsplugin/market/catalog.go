package market

import (
	"regexp"
	"strconv"
	"strings"
)

// CatalogItem is one entry in the market catalog: the v11 catalog fields plus
// the merged local install state. The service strips package_url/package_hash/
// signature before returning items to the caller. It is an alias for
// map[string]any so items decoded from JSON (or built in tests) are always
// plain maps and type assertions in the validators are unambiguous.
type CatalogItem = map[string]any

// CatalogResult is the read-only catalog response shape (v11
// PluginMarketService::catalog): enabled/mock flags, the (possibly empty) item
// list and a non-nil error string when the real-mode fetch failed.
type CatalogResult struct {
	Enabled bool          `json:"enabled"`
	Mock    bool          `json:"mock"`
	Items   []CatalogItem `json:"items"`
	Error   *string       `json:"error"`
}

// RefreshResult is the refresh response shape (v11
// PluginMarketService::refreshCatalog): the count of approved items and a
// non-nil error string when the fetch failed (refresh never throws on a fetch
// failure — it reports it).
type RefreshResult struct {
	Count int     `json:"count"`
	Error *string `json:"error"`
}

// InstallResult is the materialization result of a real catalog install (v11
// PluginMarketService::installUnlocked return shape). It is produced by the
// injected Installer; the service itself only validates the catalog entry.
type InstallResult struct {
	Slug              string `json:"slug"`
	Version           string `json:"version"`
	PackageHash       string `json:"package_hash"`
	CatalogItemID     string `json:"catalog_item_id"`
	SignatureVerified bool   `json:"signature_verified"`
}

// CatalogMaxItems is the maximum number of items the catalog returns (v11
// PluginMarketService::CATALOG_MAX_ITEMS).
const CatalogMaxItems = 500

// FetchError is the failure kind of a catalog fetch, mirroring v11
// SignedCatalogFetcher's error field ("fetch"/"format"/"signature").
type FetchError string

const (
	// FetchOK means the fetch, signature verification and format validation all
	// succeeded and Items carries the approved entries.
	FetchOK FetchError = ""
	// FetchNetwork is a transport/HTTP failure (catalog unreachable).
	FetchNetwork FetchError = "fetch"
	// FetchFormat is a structurally invalid catalog.
	FetchFormat FetchError = "format"
	// FetchSignature is a failed RS256 verification.
	FetchSignature FetchError = "signature"
)

// comparableVersionRe mirrors v11 PluginMarketService::COMPARABLE_VERSION: a
// program version is comparable only when it starts with a digit and is a
// dotted numeric string with an optional -/+ suffix.
var comparableVersionRe = regexp.MustCompile(`^\d+(?:\.\d+)*(?:[-+._][0-9A-Za-z.+_-]*)?$`)

// validateCatalog mirrors v11 CatalogItemValidator::validate: every approved
// item must carry a well-formed id, slug, title, version, https package_url and
// a sha256: package_hash; delisted items are skipped. It returns false when the
// catalog is not an object or any approved item is malformed.
func validateCatalog(catalog map[string]any) bool {
	if catalog == nil {
		return false
	}
	rawItems, ok := catalog["items"].([]any)
	if !ok || len(rawItems) == 0 {
		return false
	}
	for _, raw := range rawItems {
		item, ok := raw.(map[string]any)
		if !ok {
			return false
		}
		if stringOr(item["status"], "approved") == "delisted" {
			continue
		}
		if !ValidItemID(itemString(item, "id")) ||
			!ValidSlug(itemString(item, "slug")) ||
			itemString(item, "title") == "" ||
			itemString(item, "version") == "" ||
			!strings.HasPrefix(itemString(item, "package_url"), "https://") ||
			!sha256HashRe.MatchString(itemString(item, "package_hash")) {
			return false
		}
	}
	return true
}

// sha256HashRe matches the v11 package_hash shape "sha256:<64 hex>".
var sha256HashRe = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// approvedItems mirrors v11 CatalogItemValidator::approvedItems: the subset of
// items whose status (default "approved") is exactly "approved", preserving
// order.
func approvedItems(catalog map[string]any) []CatalogItem {
	rawItems, _ := catalog["items"].([]any)
	out := make([]CatalogItem, 0, len(rawItems))
	for _, raw := range rawItems {
		item, ok := raw.(map[string]any)
		if !ok || stringOr(item["status"], "approved") != "approved" {
			continue
		}
		out = append(out, CatalogItem(item))
	}
	return out
}

// approvedMockItems mirrors v11 PluginMarketService::mockItems: the mock
// catalog is a local, unsigned, read-only fixture whose entries must still be
// approved and carry a valid id and slug.
func approvedMockItems(items []CatalogItem) []CatalogItem {
	out := make([]CatalogItem, 0, len(items))
	for _, item := range items {
		if stringOr(item["status"], "approved") != "approved" {
			continue
		}
		if !ValidItemID(itemString(item, "id")) || !ValidSlug(itemString(item, "slug")) {
			continue
		}
		out = append(out, item)
	}
	return out
}

// stripSensitive removes the fields that must never reach the admin browser
// (v11 PluginMarketService::catalog): package_url, package_hash, signature.
func stripSensitive(items []CatalogItem) []CatalogItem {
	for _, item := range items {
		delete(item, "package_url")
		delete(item, "package_hash")
		delete(item, "signature")
	}
	return items
}

// searchItems filters items by a case-insensitive substring match against
// slug/name/title/intro (v11 PluginMarketService::catalog search filter).
func searchItems(items []CatalogItem, search string) []CatalogItem {
	search = strings.TrimSpace(search)
	if search == "" {
		return items
	}
	needle := strings.ToLower(search)
	out := make([]CatalogItem, 0, len(items))
	for _, item := range items {
		for _, field := range []string{"slug", "name", "title", "intro"} {
			if strings.Contains(strings.ToLower(itemString(item, field)), needle) {
				out = append(out, item)
				break
			}
		}
	}
	return out
}

// mergeInstalled merges the local install state of market plugins into the
// catalog items (v11 PluginMarketService::mergeInstalled): catalog entries gain
// compat/installed fields, and market plugins that are no longer in the catalog
// are appended with in_catalog=false.
func mergeInstalled(items []CatalogItem, rows []PluginRow, appVersion string) []CatalogItem {
	merged := make([]CatalogItem, 0, len(items)+len(rows))
	catalogSlugs := make(map[string]bool, len(items))
	for _, item := range items {
		slug := itemString(item, "slug")
		if slug != "" {
			catalogSlugs[slug] = true
		}
		ok, msg := cmsCompat(item, appVersion)
		item["compat_ok"] = ok
		item["compat_msg"] = msg
		item["installed"] = false
		item["local_version"] = nil
		item["local_market_version"] = nil
		item["local_cmp"] = nil
		item["installed_signature_verified"] = false
		merged = append(merged, item)
	}
	for _, row := range rows {
		if row.Slug == "" {
			continue
		}
		installed := map[string]any{
			"installed":                    true,
			"local_version":                nullableString(row.Version),
			"local_market_version":         nullableString(row.MarketVersion),
			"installed_signature_verified": row.SignatureVerified,
		}
		if catalogSlugs[row.Slug] {
			for _, item := range merged {
				if itemString(item, "slug") != row.Slug {
					continue
				}
				for k, v := range installed {
					item[k] = v
				}
				// local_cmp: local plugin version vs catalog version, -1 = catalog
				// newer (v10 compareLocal).
				item["local_cmp"] = localCmp(row.Version, itemString(item, "version"))
			}
			continue
		}
		title := row.Name
		if title == "" {
			title = row.Slug
		}
		extra := CatalogItem{
			"id":         nil,
			"slug":       row.Slug,
			"title":      title,
			"version":    nullableString(row.Version),
			"compat_ok":  true,
			"compat_msg": "",
			"in_catalog": false,
		}
		for k, v := range installed {
			extra[k] = v
		}
		extra["local_cmp"] = nil
		merged = append(merged, extra)
	}
	if len(merged) > CatalogMaxItems {
		merged = merged[:CatalogMaxItems]
	}
	return merged
}

// localCmp returns the version_compare result between the local plugin version
// and the catalog version, or nil when either side is empty (v10 compareLocal).
func localCmp(local, catalog string) any {
	if local == "" || catalog == "" {
		return nil
	}
	return versionCompare(local, catalog)
}

// cmsCompat mirrors v11 PluginMarketService::cmsCompat: the catalog item's
// cms_compat.min/max range is checked against the current program version. A
// non-comparable current version (e.g. "dev") always passes; otherwise the
// range is enforced and the failure message is reported.
func cmsCompat(item CatalogItem, current string) (bool, string) {
	compat, _ := item["cms_compat"].(map[string]any)
	if compat == nil {
		compat = map[string]any{}
	}
	min := strings.TrimSpace(stringOr(compat["min"], ""))
	max := strings.TrimSpace(stringOr(compat["max"], ""))
	if !comparableVersionRe.MatchString(current) {
		return true, ""
	}
	if min != "" && versionCompare(current, min) < 0 {
		return false, "plugin_market.compat_low"
	}
	if max != "" && versionCompare(current, max) > 0 {
		return false, "plugin_market.compat_high"
	}
	return true, ""
}

// versionCompare compares two program versions by their leading numeric dotted
// segments. It is a simplified version of PHP version_compare sufficient for
// the cms_compat range check; PHP's special string forms ("1.0b1", "-stable",
// "-rc") are out of scope for this slice and treated by their numeric prefix.
func versionCompare(a, b string) int {
	pa := numericParts(a)
	pb := numericParts(b)
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var x, y int64
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
	}
	return 0
}

// numericParts extracts the runs of digits from a version string ("2.9.2-stable"
// → [2,9,2]).
func numericParts(v string) []int64 {
	var parts []int64
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			if n, err := strconv.ParseInt(cur.String(), 10, 64); err == nil {
				parts = append(parts, n)
			}
			cur.Reset()
		}
	}
	for _, r := range v {
		if r >= '0' && r <= '9' {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return parts
}

// findItem returns the catalog item with the given id whose status is not
// delisted (v11 PluginMarketService::install lookup).
func findItem(items []CatalogItem, id string) (CatalogItem, bool) {
	for _, item := range items {
		if itemString(item, "id") == id && stringOr(item["status"], "approved") != "delisted" {
			return item, true
		}
	}
	return nil, false
}

// itemString reads a string field from a catalog item, or "".
func itemString(item CatalogItem, key string) string {
	return stringOr(item[key], "")
}

// nullableString converts an empty string to nil (so JSON renders null, not "").
func nullableString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
