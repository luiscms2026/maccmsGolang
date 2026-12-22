package render

import "testing"

func TestPrefixPath(t *testing.T) {
	cases := []struct {
		url, lang, want string
	}{
		{"/art/1.html", "en", "/en/art/1.html"},
		{"/art/1/2", "en", "/en/art/1/2"},
		{"/type/news.html", "en", "/en/type/news.html"},
		{"/", "en", "/en"},
		{"/?page=2", "en", "/en?page=2"},
		{"/#top", "en", "/en#top"},
		{"//cdn.example.com/x.jpg", "en", "//cdn.example.com/x.jpg"}, // protocol-relative untouched
		{"https://example.com/x", "en", "https://example.com/x"},     // absolute untouched
		{"/api/arts/1/password", "en", "/api/arts/1/password"},       // non-route segment untouched
	}
	for _, c := range cases {
		if got := prefixPath(c.url, c.lang); got != c.want {
			t.Errorf("prefixPath(%q, %q) = %q, want %q", c.url, c.lang, got, c.want)
		}
	}
}

func TestLangPrefixLinks(t *testing.T) {
	html := `<a href="/art/1.html">x</a><a href="/type/news.html">y</a><form action="/search"><input></form><link rel="canonical" href="/art/1.html">`
	got := langPrefixLinks(html, "en")
	for _, want := range []string{`href="/en/art/1.html"`, `href="/en/type/news.html"`, `action="/en/search"`} {
		if !contains(got, want) {
			t.Errorf("langPrefixLinks missing %q in:\n%s", want, got)
		}
	}
	// <link> (canonical) must not be re-prefixed.
	if contains(got, `<link rel="canonical" href="/en/art/1.html">`) {
		t.Errorf("langPrefixLinks re-prefixed canonical link:\n%s", got)
	}
	// Default language is a no-op.
	if got := langPrefixLinks(html, "zh-Hans"); got != html {
		t.Errorf("langPrefixLinks(zh-Hans) changed output:\n%s", got)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
