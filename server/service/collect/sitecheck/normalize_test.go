package sitecheck

import "testing"

// Ports the v11 unit tests
// (tests/Unit/ResourceHub/ResourceSiteUrlNormalizerTest.php): scheme/host are
// lowercased, the default port is dropped, a non-root trailing slash is
// dropped, non-default ports and query/fragment are preserved, and
// normalized-equivalent URLs share a hash.

func TestNormalizeLowercaseAndDefaultPortAndTrailingSlash(t *testing.T) {
	cases := []struct{ in, want string }{
		{"HTTP://Example.COM:80/Api/", "http://example.com/Api"},
		{"HTTPS://Example.COM:443/api", "https://example.com/api"},
		{"http://example.com", "http://example.com/"},
	}
	for _, c := range cases {
		if got := Normalize(c.in); got != c.want {
			t.Errorf("Normalize(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestNormalizeKeepsNonDefaultPortAndQueryFragment(t *testing.T) {
	cases := []struct{ in, want string }{
		{"http://example.com:8080/api", "http://example.com:8080/api"},
		{"http://example.com/api?ac=list&appid=1", "http://example.com/api?ac=list&appid=1"},
		{"http://example.com/api#frag", "http://example.com/api#frag"},
	}
	for _, c := range cases {
		if got := Normalize(c.in); got != c.want {
			t.Errorf("Normalize(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestHashEquivalentURLsCollideAndDistinctQueriesDiffer(t *testing.T) {
	a := Hash("HTTP://Example.com:80/api/")
	b := Hash("http://example.com/api")
	c := Hash("http://example.com/api?t=1")

	if a != b {
		t.Errorf("Hash(HTTP://Example.com:80/api/) = %s, Hash(http://example.com/api) = %s, want equal", a, b)
	}
	if a == c {
		t.Errorf("Hash equal for URLs with different query, want different")
	}
	if len(a) != 64 {
		t.Errorf("Hash length = %d, want 64", len(a))
	}
}

func TestNormalizeUnparseableInputReturnsTrimmed(t *testing.T) {
	if got := Normalize("   not-a-url   "); got != "not-a-url" {
		t.Errorf("Normalize(%q) = %q, want %q", "   not-a-url   ", got, "not-a-url")
	}
}
