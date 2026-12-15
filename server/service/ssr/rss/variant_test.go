package rss

import "testing"

func TestNormalizeVariant(t *testing.T) {
	cases := map[string]string{
		"index":         "index",
		"index.xml":     "index",
		"google.xml":    "google",
		"":              "",
		"Index.xml":     "Index", // case-sensitive: only lowercase ".xml" and no case folding
		"index.XML":     "index.XML",
		"index.xml.xml": "index.xml", // strips exactly one suffix
		".xml":          "",
		"index.xml\x00": "index.xml\x00",
	}
	for in, want := range cases {
		if got := NormalizeVariant(in); got != want {
			t.Errorf("NormalizeVariant(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsValidVariantWhitelist(t *testing.T) {
	for _, v := range Variants {
		if !IsValidVariant(v) {
			t.Errorf("IsValidVariant(%q) = false, want true", v)
		}
		if !IsValidVariant(v + ".xml") {
			t.Errorf("IsValidVariant(%q.xml) = false, want true", v)
		}
	}
}

func TestIsValidVariantRejectsUnknown(t *testing.T) {
	for _, v := range []string{
		"", "unknown", "unknown.xml", "Index", "INDEX", "index.xml.xml",
		" nope", "google ", "google/", "../index", "a.b",
	} {
		if IsValidVariant(v) {
			t.Errorf("IsValidVariant(%q) = true, want false", v)
		}
	}
}

func TestMatchesPath(t *testing.T) {
	positive := []string{
		"/rss", "/rss/", "rss", "rss/",
		"/en/rss", "/zh-Hans/rss", "/en/rss/index.xml", "/en/rss/",
		"/api/rss",       // any [A-Za-z-]+ prefix is accepted by the v11 regex
		"/foo-bar/rss",   // hyphen belongs to the prefix character class
		"/rss/index.xml", // no prefix, trailing path segment
	}
	for _, p := range positive {
		if !MatchesPath(p) {
			t.Errorf("MatchesPath(%q) = false, want true", p)
		}
	}

	negative := []string{
		"", "/", "/rss-other", "rss-other", "/rssx", "xrss", "/xrss",
		"/123/rss",  // prefix is [A-Za-z-]+, digits not allowed
		"/RSS",      // case-sensitive
		"/en/rss\n", // trailing newline: $ matches end of text only (D modifier)
		"/blog", "/api", "/vod",
	}
	for _, p := range negative {
		if MatchesPath(p) {
			t.Errorf("MatchesPath(%q) = true, want false", p)
		}
	}
}
