package sitemap

import (
	"strings"
	"testing"
)

// TestObjectKeys mirrors v11 SitemapObjectKeys key conventions at the unit
// level. Inputs are synthetic domain strings only; no database, network or
// credentials.
func TestObjectKeys(t *testing.T) {
	tests := []struct {
		name string
		got  string
		want string
	}{
		{"index key", IndexKey("main.example"), "sitemaps/main.example/sitemap-index.xml"},
		{"shard key first", ShardKey("main.example", 1), "sitemaps/main.example/sitemap-1.xml"},
		{"shard key later", ShardKey("main.example", 12), "sitemaps/main.example/sitemap-12.xml"},
		{"manifest key", ManifestKey("main.example"), "sitemaps/main.example/manifest.json"},
		{"subdomain domain", IndexKey("type.example"), "sitemaps/type.example/sitemap-index.xml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Fatalf("got %q, want %q", tt.got, tt.want)
			}
		})
	}
}

// TestObjectKeysSharePrefix asserts the three key shapes live under the same
// per-domain prefix, mirroring v11's single `sitemaps/{domain}/` root.
func TestObjectKeysSharePrefix(t *testing.T) {
	const domain = "share.example"
	const prefix = "sitemaps/share.example/"

	for name, key := range map[string]string{
		"index":    IndexKey(domain),
		"shard":    ShardKey(domain, 7),
		"manifest": ManifestKey(domain),
	} {
		if !strings.HasPrefix(key, prefix) {
			t.Fatalf("%s key %q does not start with %q", name, key, prefix)
		}
	}
}

// TestPublicBaseURL mirrors SitemapObjectKeys::publicBaseUrl(): trailing
// slashes are stripped and an unset/empty URL degrades to "" so callers skip
// the Sitemap: line / absolute index addresses.
func TestPublicBaseURL(t *testing.T) {
	tests := []struct {
		name    string
		diskURL string
		want    string
	}{
		{"bare host", "https://static.example", "https://static.example"},
		{"one trailing slash", "https://static.example/", "https://static.example"},
		{"many trailing slashes", "https://static.example///", "https://static.example"},
		{"path with trailing slash", "https://static.example/bucket/", "https://static.example/bucket"},
		{"empty", "", ""},
		{"only slash", "/", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := PublicBaseURL(tt.diskURL); got != tt.want {
				t.Fatalf("PublicBaseURL(%q) = %q, want %q", tt.diskURL, got, tt.want)
			}
		})
	}
}
